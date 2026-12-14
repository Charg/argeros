package hosts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"

	"argeros.net/internal/site"
)

// Migrations is the hosts app's schema history. Times are Unix seconds. Secrets handed out in
// cookies and links (sessions, ceremonies, enrolment tokens) are stored as their SHA-256.
var Migrations = []string{
	`CREATE TABLE hosts_hosts (
	id          INTEGER PRIMARY KEY,
	name        TEXT    NOT NULL,
	email       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
	webauthn_id BLOB    NOT NULL UNIQUE,
	created_at  INTEGER NOT NULL
);
CREATE TABLE hosts_credentials (
	id           BLOB    PRIMARY KEY,
	host_id      INTEGER NOT NULL REFERENCES hosts_hosts (id) ON DELETE CASCADE,
	credential   TEXT    NOT NULL,
	sign_count   INTEGER NOT NULL, -- a copy of credential's, to read without decoding it
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER
);
CREATE INDEX hosts_credentials_host ON hosts_credentials (host_id);
CREATE TABLE hosts_sessions (
	id_hash    BLOB    PRIMARY KEY,
	host_id    INTEGER NOT NULL REFERENCES hosts_hosts (id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE hosts_enrolments (
	token_hash BLOB    PRIMARY KEY,
	host_id    INTEGER NOT NULL REFERENCES hosts_hosts (id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_at    INTEGER
);
CREATE TABLE hosts_ceremonies (
	id_hash    BLOB    PRIMARY KEY,
	kind       TEXT    NOT NULL,
	host_id    INTEGER REFERENCES hosts_hosts (id) ON DELETE CASCADE,
	enrolment  BLOB,
	data       TEXT    NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE INDEX hosts_ceremonies_expires ON hosts_ceremonies (expires_at)`,
}

// secret is a new random token and the hash the store keeps of it.
func secret() (token string, hash []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashOf(token)
}

func hashOf(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// user is a host as the webauthn library sees one.
type user struct {
	site.Host
	handle      []byte
	credentials []webauthn.Credential
}

func (u *user) WebAuthnID() []byte                         { return u.handle }
func (u *user) WebAuthnName() string                       { return u.Email }
func (u *user) WebAuthnDisplayName() string                { return u.Name }
func (u *user) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// CreateHost adds a host, or renames the one with that email.
func CreateHost(ctx context.Context, db querier, name, email string, now time.Time) (site.Host, error) {
	handle := make([]byte, 32)
	_, _ = rand.Read(handle)
	host := site.Host{Name: name}
	err := db.QueryRowContext(ctx, `INSERT INTO hosts_hosts (name, email, webauthn_id, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT (email) DO UPDATE SET name = excluded.name
RETURNING id, email`, name, email, handle, now.Unix()).Scan(&host.ID, &host.Email)
	if err != nil {
		return site.Host{}, fmt.Errorf("hosts: create host %s: %w", email, err)
	}
	return host, nil
}

// loadUser is the host matching the WHERE clause where (with one placeholder, for arg), with
// their credentials.
func (h *Hosts) loadUser(ctx context.Context, where string, arg any) (*user, error) {
	u := &user{}
	err := h.db.QueryRowContext(ctx, `SELECT id, name, email, webauthn_id FROM hosts_hosts WHERE `+where, arg).
		Scan(&u.ID, &u.Name, &u.Email, &u.handle)
	if err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT credential FROM hosts_credentials WHERE host_id = ? ORDER BY created_at, rowid`, u.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var c webauthn.Credential
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, fmt.Errorf("hosts: credential of host %d: %w", u.ID, err)
		}
		u.credentials = append(u.credentials, c)
	}
	return u, rows.Err()
}

func (h *Hosts) userByID(ctx context.Context, id int64) (*user, error) {
	return h.loadUser(ctx, "id = ?", id)
}

func (h *Hosts) userByHandle(ctx context.Context, handle []byte) (*user, error) {
	return h.loadUser(ctx, "webauthn_id = ?", handle)
}

// execer is the store or a transaction in it.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type querier interface {
	execer
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// addCredential stores a newly registered passkey of a host.
func addCredential(ctx context.Context, db execer, hostID int64, c *webauthn.Credential, now time.Time) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO hosts_credentials (id, host_id, credential, sign_count, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.ID, hostID, data, c.Authenticator.SignCount, now.Unix())
	return err
}

// usedCredential records a sign-in with c: its new sign count, and when.
func (h *Hosts) usedCredential(ctx context.Context, hostID int64, c *webauthn.Credential) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = h.db.ExecContext(ctx, `UPDATE hosts_credentials SET credential = ?, sign_count = ?, last_used_at = ? WHERE id = ? AND host_id = ?`,
		data, c.Authenticator.SignCount, h.now().Unix(), c.ID, hostID)
	return err
}

// startSession signs hostID in on w, in db (the store, or a transaction in it).
func (h *Hosts) startSession(ctx context.Context, db execer, w http.ResponseWriter, hostID int64) error {
	now := h.now()
	if _, err := db.ExecContext(ctx, `DELETE FROM hosts_sessions WHERE expires_at <= ?`, now.Unix()); err != nil {
		return err
	}
	token, hash := secret()
	expires := now.Add(SessionLifetime)
	if _, err := db.ExecContext(ctx, `INSERT INTO hosts_sessions (id_hash, host_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		hash, hostID, now.Unix(), expires.Unix()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(SessionLifetime / time.Second),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// sessionHost is the host signed in with session token, unless it has expired (and is deleted).
func (h *Hosts) sessionHost(ctx context.Context, token string) (site.Host, bool, error) {
	var host site.Host
	var expires int64
	hash := hashOf(token)
	err := h.db.QueryRowContext(ctx, `SELECT h.id, h.name, h.email, s.expires_at
FROM hosts_sessions s JOIN hosts_hosts h ON h.id = s.host_id WHERE s.id_hash = ?`, hash).
		Scan(&host.ID, &host.Name, &host.Email, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return site.Host{}, false, nil
	}
	if err != nil {
		return site.Host{}, false, err
	}
	if h.now().Unix() >= expires {
		_, err := h.db.ExecContext(ctx, `DELETE FROM hosts_sessions WHERE id_hash = ?`, hash)
		return site.Host{}, false, err
	}
	return host, true, nil
}

func (h *Hosts) endSession(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	_, err = h.db.ExecContext(ctx, `DELETE FROM hosts_sessions WHERE id_hash = ?`, hashOf(c.Value))
	return err
}

// ceremony is a passkey prompt in progress: the challenge and what it is for.
type ceremony struct {
	kind      string
	hostID    sql.NullInt64
	enrolment []byte
	data      webauthn.SessionData
}

var errNoCeremony = errors.New("no passkey prompt in progress, or it took too long")

// beginCeremony keeps c server-side, under a short-lived cookie.
func (h *Hosts) beginCeremony(ctx context.Context, w http.ResponseWriter, c ceremony) error {
	now := h.now()
	if _, err := h.db.ExecContext(ctx, `DELETE FROM hosts_ceremonies WHERE expires_at <= ?`, now.Unix()); err != nil {
		return err
	}
	data, err := json.Marshal(c.data)
	if err != nil {
		return err
	}
	token, hash := secret()
	if _, err := h.db.ExecContext(ctx, `INSERT INTO hosts_ceremonies (id_hash, kind, host_id, enrolment, data, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
		hash, c.kind, c.hostID, c.enrolment, data, now.Add(ceremonyLifetime).Unix()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     ceremonyCookie,
		Value:    token,
		Path:     "/hosts/",
		MaxAge:   int(ceremonyLifetime / time.Second),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	return nil
}

// takeCeremony ends the ceremony of kind that r's cookie names: it can be finished once.
func (h *Hosts) takeCeremony(ctx context.Context, w http.ResponseWriter, r *http.Request, kind string) (ceremony, error) {
	http.SetCookie(w, &http.Cookie{Name: ceremonyCookie, Path: "/hosts/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	cookie, err := r.Cookie(ceremonyCookie)
	if err != nil {
		return ceremony{}, errNoCeremony
	}
	var c ceremony
	var data []byte
	var expires int64
	err = h.db.QueryRowContext(ctx, `DELETE FROM hosts_ceremonies WHERE id_hash = ? RETURNING kind, host_id, enrolment, data, expires_at`,
		hashOf(cookie.Value)).Scan(&c.kind, &c.hostID, &c.enrolment, &data, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ceremony{}, errNoCeremony
	}
	if err != nil {
		return ceremony{}, err
	}
	if c.kind != kind || h.now().Unix() >= expires {
		return ceremony{}, errNoCeremony
	}
	if err := json.Unmarshal(data, &c.data); err != nil {
		return ceremony{}, err
	}
	return c, nil
}
