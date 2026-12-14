package hosts

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

func (h *Hosts) loginPage(w http.ResponseWriter, r *http.Request) {
	next := nextOr(r.URL.Query().Get("next"), defaultNext)
	if _, ok := h.Current(r); ok {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	h.render(w, "login", map[string]any{
		"Title":  "Sign in",
		"Finish": "/hosts/login/finish?" + url.Values{"next": {next}}.Encode(),
	})
}

// loginBegin asks for any of the site's passkeys: discoverable login, so no name to type.
func (h *Hosts) loginBegin(w http.ResponseWriter, r *http.Request) {
	assertion, session, err := h.webauthn.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		h.fail(w, r, "beginning a sign-in", err)
		return
	}
	if err := h.beginCeremony(r.Context(), w, ceremony{kind: "login", data: *session}); err != nil {
		h.fail(w, r, "beginning a sign-in", err)
		return
	}
	writeJSON(w, assertion)
}

// loginFinish checks the passkey's answer and signs its host in.
func (h *Hosts) loginFinish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := h.takeCeremony(ctx, w, r, "login")
	if err != nil {
		h.refuse(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	found, cred, err := h.webauthn.FinishPasskeyLogin(func(_, handle []byte) (webauthn.User, error) {
		return h.userByHandle(ctx, handle)
	}, c.data, r)
	if err != nil {
		h.refuse(w, r, err)
		return
	}
	u, _ := found.(*user)
	if u == nil {
		h.refuse(w, r, errors.New("no host"))
		return
	}
	if cred.Authenticator.CloneWarning {
		h.refuse(w, r, errors.New("the passkey's sign count went backwards: it may have been cloned"))
		return
	}
	if err := h.usedCredential(ctx, u.ID, cred); err != nil {
		h.fail(w, r, "recording a sign-in", err)
		return
	}
	if err := h.startSession(ctx, h.db, w, u.ID); err != nil {
		h.fail(w, r, "starting a session", err)
		return
	}
	h.logger.InfoContext(ctx, "host signed in", "host", u.Name)
	writeJSON(w, map[string]string{"redirect": nextOr(r.URL.Query().Get("next"), defaultNext)})
}

func (h *Hosts) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.endSession(r.Context(), w, r); err != nil {
		h.fail(w, r, "signing out", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// refuse answers a passkey response that didn't check out.
func (h *Hosts) refuse(w http.ResponseWriter, r *http.Request, err error) {
	msg := err.Error()
	var perr *protocol.Error
	if errors.As(err, &perr) && perr.DevInfo != "" {
		msg += ": " + perr.DevInfo
	}
	h.logger.WarnContext(r.Context(), "passkey refused", "err", msg)
	http.Error(w, "That passkey didn't work here. Try again, or ask the other host for a new link.", http.StatusUnauthorized)
}

func (h *Hosts) fail(w http.ResponseWriter, r *http.Request, doing string, err error) {
	h.logger.ErrorContext(r.Context(), doing, "err", err)
	http.Error(w, "Something went wrong. Try again.", http.StatusInternalServerError)
}
