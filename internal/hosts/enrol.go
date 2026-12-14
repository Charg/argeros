package hosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// EnrolmentLifetime is how long an enrolment link works (once).
const EnrolmentLifetime = 24 * time.Hour

// Enroll creates the host with email (or renames the one there is) and returns the token of a
// new one-time enrolment link, /hosts/enroll/<token>, which registers a passkey for them. Any
// unused link the host had stops working, so running it again is how a host who lost their
// passkeys gets back in. It brings the app's tables up to date first, so it works on a store the
// server hasn't opened yet.
func (h *Hosts) Enroll(ctx context.Context, name, email string) (token string, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("hosts: enroll: no name")
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Name != "" {
		return "", fmt.Errorf("hosts: enroll: email %q: want a bare address", email)
	}
	if err := h.db.Migrate(ctx, h.Name(), h.Migrations()); err != nil {
		return "", err
	}
	now := h.now()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	host, err := createHost(ctx, tx, name, addr.Address, now)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hosts_enrolments WHERE host_id = ? AND used_at IS NULL`, host.ID); err != nil {
		return "", err
	}
	token, hash := secret()
	if _, err := tx.ExecContext(ctx, `INSERT INTO hosts_enrolments (token_hash, host_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		hash, host.ID, now.Unix(), now.Add(EnrolmentLifetime).Unix()); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

var errBadLink = errors.New("enrolment link unknown, used or expired")

// enrolee is the host whose enrolment token this is, while it is unused and unexpired.
func (h *Hosts) enrolee(ctx context.Context, token string) (*user, error) {
	var hostID int64
	err := h.db.QueryRowContext(ctx, `SELECT host_id FROM hosts_enrolments WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		hashOf(token), h.now().Unix()).Scan(&hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errBadLink
	}
	if err != nil {
		return nil, err
	}
	return h.userByID(ctx, hostID)
}

func (h *Hosts) enrolPage(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	u, err := h.enrolee(r.Context(), token)
	if errors.Is(err, errBadLink) {
		w.WriteHeader(http.StatusGone)
		h.render(w, "message", map[string]any{
			"Title":   "Link expired",
			"Message": "This link has expired or has already been used. Ask for a new one.",
		})
		return
	}
	if err != nil {
		h.fail(w, r, "reading an enrolment", err)
		return
	}
	base := "/hosts/enroll/" + token
	h.render(w, "enrol", map[string]any{
		"Title":  "Welcome",
		"Name":   u.Name,
		"Begin":  base + "/begin",
		"Finish": base + "/finish",
	})
}

// registrationOptions ask for a discoverable passkey that checks it is its owner (biometrics or a
// PIN), and not one the host already has here.
func registrationOptions(u *user) []webauthn.RegistrationOption {
	exclude := make([]protocol.CredentialDescriptor, len(u.credentials))
	for i := range u.credentials {
		exclude[i] = u.credentials[i].Descriptor()
	}
	required := true
	return []webauthn.RegistrationOption{
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			RequireResidentKey: &required,
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(exclude),
	}
}

// beginRegistration starts adding a passkey for u, for a ceremony of kind.
func (h *Hosts) beginRegistration(w http.ResponseWriter, r *http.Request, u *user, kind string, enrolment []byte) {
	creation, session, err := h.webauthn.BeginRegistration(u, registrationOptions(u)...)
	if err != nil {
		h.fail(w, r, "beginning a registration", err)
		return
	}
	c := ceremony{kind: kind, hostID: sql.NullInt64{Int64: u.ID, Valid: true}, enrolment: enrolment, data: *session}
	if err := h.beginCeremony(r.Context(), w, c); err != nil {
		h.fail(w, r, "beginning a registration", err)
		return
	}
	writeJSON(w, creation)
}

// finishRegistration checks the new passkey's answer to the ceremony of kind and returns its
// host and the credential, or answers r itself and returns nil.
func (h *Hosts) finishRegistration(w http.ResponseWriter, r *http.Request, kind string) (*ceremony, *user, *webauthn.Credential) {
	ctx := r.Context()
	c, err := h.takeCeremony(ctx, w, r, kind)
	if err != nil {
		h.refuse(w, r, err)
		return nil, nil, nil
	}
	u, err := h.userByID(ctx, c.hostID.Int64)
	if err != nil {
		h.refuse(w, r, err)
		return nil, nil, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	cred, err := h.webauthn.FinishRegistration(u, c.data, r)
	if err != nil {
		h.refuse(w, r, err)
		return nil, nil, nil
	}
	return &c, u, cred
}

func (h *Hosts) enrolBegin(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	u, err := h.enrolee(r.Context(), token)
	if err != nil {
		h.refuse(w, r, err)
		return
	}
	h.beginRegistration(w, r, u, "enrol", hashOf(token))
}

// enrolFinish adds the passkey, uses up the link and signs the host in, all or nothing.
func (h *Hosts) enrolFinish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, u, cred := h.finishRegistration(w, r, "enrol")
	if c == nil {
		return
	}
	if string(c.enrolment) != string(hashOf(r.PathValue("token"))) {
		h.refuse(w, r, errors.New("the passkey prompt was for another enrolment link"))
		return
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		h.fail(w, r, "enrolling", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	now := h.now()
	res, err := tx.ExecContext(ctx, `UPDATE hosts_enrolments SET used_at = ? WHERE token_hash = ? AND host_id = ? AND used_at IS NULL AND expires_at > ?`,
		now.Unix(), c.enrolment, u.ID, now.Unix())
	if err != nil {
		h.fail(w, r, "enrolling", err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		h.refuse(w, r, errBadLink)
		return
	}
	if err := addCredential(ctx, tx, u.ID, cred, now); err != nil {
		h.fail(w, r, "enrolling", err)
		return
	}
	// Enrolling again is how a host recovers from a lost device: sign that device out.
	if _, err := tx.ExecContext(ctx, `DELETE FROM hosts_sessions WHERE host_id = ?`, u.ID); err != nil {
		h.fail(w, r, "enrolling", err)
		return
	}
	if err := h.startSession(ctx, tx, w, u.ID); err != nil {
		h.fail(w, r, "enrolling", err)
		return
	}
	if err := tx.Commit(); err != nil {
		h.fail(w, r, "enrolling", err)
		return
	}
	h.logger.InfoContext(ctx, "host enrolled a passkey", "host", u.Name)
	writeJSON(w, map[string]string{"redirect": "/hosts/settings"})
}
