// Package hosts is passkey (WebAuthn) sign-in for the site's hosts, Chris and Grace, mounted at
// /hosts/. Hosts have no passwords and there is no sign-up: a host is a row in the store, and a
// signed-in host has a session cookie whose random ID the store keeps (hashed) for 30 days.
//
// Apps use it through site.Deps.Hosts: RequireHost guards a host-only handler, and Current says
// who is signed in.
package hosts

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"

	"argeros.net/internal/site"
	"argeros.net/internal/store"
)

const (
	// SessionLifetime is how long a sign-in lasts.
	SessionLifetime = 30 * 24 * time.Hour
	// ceremonyLifetime is how long a passkey prompt may take, from begin to finish.
	ceremonyLifetime = 5 * time.Minute

	sessionCookie  = "hosts_session"
	ceremonyCookie = "hosts_ceremony"

	// defaultNext is where a host lands after signing in when no page asked for it.
	defaultNext = "/hosts/settings"
	// maxBody bounds a WebAuthn response.
	maxBody = 64 << 10
	// beginLimit is how many sign-in and enrolment begins one client IP may make a minute.
	beginLimit = 10
)

//go:embed static
var staticFiles embed.FS

// Hosts is the hosts app and the site's site.Hosts. Make it with New, mount it among the apps and
// put it in site.Deps.Hosts.
type Hosts struct {
	webauthn *webauthn.WebAuthn
	csrf     *http.CrossOriginProtection
	db       *store.Store
	logger   *slog.Logger
	now      func() time.Time
	// begins limits the sign-in and enrolment begins, which need no sign-in but write a ceremony.
	begins *site.RateLimit
}

var _ site.Hosts = (*Hosts)(nil)

// New makes the hosts app, keeping its tables in db, for the site at baseURL, the relying party for
// passkeys: its host name is the passkeys' RP ID (argeros.net), and only pages from its origin may
// use them.
func New(db *store.Store, baseURL *url.URL) (*Hosts, error) {
	if db == nil {
		return nil, errors.New("hosts: no store")
	}
	if baseURL == nil || baseURL.Hostname() == "" {
		return nil, errors.New("hosts: no base URL")
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          baseURL.Hostname(),
		RPDisplayName: "argeros.net",
		RPOrigins:     []string{baseURL.Scheme + "://" + baseURL.Host},
	})
	if err != nil {
		return nil, fmt.Errorf("hosts: %w", err)
	}
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
	}))
	h := &Hosts{
		webauthn: wa,
		csrf:     csrf,
		db:       db,
		logger:   slog.New(slog.DiscardHandler),
		now:      time.Now,
		begins:   site.NewRateLimit(beginLimit, time.Minute),
	}
	h.begins.Now = func() time.Time { return h.now() }
	return h, nil
}

// Name implements site.App.
func (*Hosts) Name() string { return "hosts" }

// Prefix implements site.App.
func (*Hosts) Prefix() string { return "/hosts/" }

// Migrations implements site.Migrator.
func (*Hosts) Migrations() []string { return migrations }

// Register implements site.App.
func (h *Hosts) Register(mux *http.ServeMux, deps site.Deps) {
	if deps.Logger != nil {
		h.logger = deps.Logger
	}
	static, _ := fs.Sub(staticFiles, "static")
	mux.Handle("GET /hosts/static/", http.StripPrefix("/hosts/static/", http.FileServerFS(static)))

	// Every write is refused from another origin; the session cookie is SameSite=Lax as well.
	post := func(pattern string, f http.HandlerFunc) { mux.Handle("POST "+pattern, h.csrf.Handler(f)) }
	// The begins need no sign-in and each writes a ceremony, so one client may only make so many.
	begin := func(pattern string, f http.HandlerFunc) { post(pattern, h.begins.Handler(f).ServeHTTP) }
	mux.HandleFunc("GET /hosts/login", h.loginPage)
	begin("/hosts/login/begin", h.loginBegin)
	post("/hosts/login/finish", h.loginFinish)
	post("/hosts/logout", h.logout)

	mux.HandleFunc("GET /hosts/enroll/{token}", h.enrolPage)
	begin("/hosts/enroll/{token}/begin", h.enrolBegin)
	post("/hosts/enroll/{token}/finish", h.enrolFinish)

	host := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, h.RequireHost(f)) }
	host("GET /hosts/settings", h.settingsPage)
	host("POST /hosts/settings/passkeys/begin", h.addBegin)
	host("POST /hosts/settings/passkeys/finish", h.addFinish)
	host("POST /hosts/settings/passkeys/{id}/remove", h.remove)
}

type hostKey struct{}

// RequireHost implements site.Hosts.
func (h *Hosts) RequireHost(next http.Handler) http.Handler {
	return h.csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, ok := h.Current(r)
		if !ok {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, "/hosts/login?"+url.Values{"next": {r.URL.RequestURI()}}.Encode(), http.StatusSeeOther)
				return
			}
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), hostKey{}, host)))
	}))
}

// Current implements site.Hosts.
func (h *Hosts) Current(r *http.Request) (site.Host, bool) {
	if host, ok := r.Context().Value(hostKey{}).(site.Host); ok {
		return host, true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return site.Host{}, false
	}
	host, ok, err := h.sessionHost(r.Context(), c.Value)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "reading the session", "err", err)
		return site.Host{}, false
	}
	return host, ok
}

// safeNext is next if it is a path on this site, otherwise "".
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\") {
		return ""
	}
	for _, c := range next {
		if c < 0x20 || c == 0x7f {
			return ""
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return ""
	}
	return next
}

func nextOr(next, fallback string) string {
	if s := safeNext(next); s != "" {
		return s
	}
	return fallback
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
