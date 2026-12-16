// Package site is the argeros.net web server: the embedded home page at /, and the apps, each
// mounted under its own path prefix.
//
// An app is a package with a type that implements App. Adding one is that package and one line in
// cmd/site, which lists the apps it mounts.
package site

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"argeros.net/internal/mail"
	"argeros.net/internal/store"
)

// Deps are what the server shares with every app. This struct is the one place to add a shared
// dependency: cmd/site fills it in and New hands it to each app.
type Deps struct {
	// Store is the site's database. An app's tables are its own, prefixed with its name.
	Store *store.Store
	// Mailer sends email: SMTP in production, the log locally.
	Mailer mail.Mailer
	// Logger is the server's logger, with an "app" attribute naming the app.
	Logger *slog.Logger
	// BaseURL is the site's public URL (scheme and host, no trailing slash), for links that leave
	// the site, such as in emails.
	BaseURL *url.URL
	// Hosts tells who is signed in: wrap a host-only handler in Hosts.RequireHost, and read the
	// host with Hosts.Current.
	Hosts Hosts
	// Data is the data directory (-data). An app keeps files that don't belong in the database
	// (uploaded images) in Data/<name>/.
	Data string
	// Location is the site's time zone (-tz): store times in UTC, show them in Location.
	Location *time.Location
}

// Host is one of the people who run the site (Chris and Grace), signed in with a passkey.
type Host struct {
	ID    int64
	Name  string
	Email string
}

// Hosts is host sign-in, for apps: internal/hosts implements it.
type Hosts interface {
	// RequireHost lets only a signed-in host through to next, and refuses cross-origin writes. A
	// page request without a host is sent to the sign-in page and back; any other is a 401.
	RequireHost(next http.Handler) http.Handler
	// Current is the host who made r, if one is signed in.
	Current(r *http.Request) (Host, bool)
}

// App is a part of the site mounted under its own path prefix.
type App interface {
	// Name identifies the app in logs. Lower case letters, digits and underscores, starting with
	// a letter.
	Name() string
	// Prefix is the path the app is mounted under, starting and ending with a slash ("/events/").
	// Every request under it goes to the app, and nothing else does.
	Prefix() string
	// Register adds the app's routes to mux, with their full paths ("GET /events/{id}"). Routes
	// outside Prefix are never reached. The request log shows a request's route pattern, never its
	// path, so a path segment may carry a secret (a one-time link's token).
	Register(mux *http.ServeMux, deps Deps)
}

// Runner is an App with work of its own besides serving requests, such as a ticker that sends
// reminders. cmd/site runs it once the app is registered, until the server shuts down, and waits
// for it before closing the store. The site runs a single replica, so the work happens once.
type Runner interface {
	App
	// Run works until ctx ends.
	Run(ctx context.Context)
}

// Migrator is an App with tables in the store. New applies its migrations, under its name, before
// registering it; see store.Store.Migrate.
type Migrator interface {
	App
	// Migrations is the app's ordered schema history, never edited once released.
	Migrations() []string
}

// Config configures New.
type Config struct {
	// Static is served at /, with index.html for the directory itself.
	Static fs.FS
	// Apps are mounted under their prefixes.
	Apps []App
	Deps Deps
	// TrustedProxies are the peers whose X-Forwarded-For header is believed (see ClientIP).
	TrustedProxies []netip.Prefix
}

var appName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// New returns the site's handler: the static files and the apps, behind the security headers,
// the client IP and request logging. It first applies the migrations of the apps that have them.
func New(ctx context.Context, cfg Config) (http.Handler, error) {
	if cfg.Static == nil {
		return nil, errors.New("site: no static files")
	}
	logger := cfg.Deps.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	mux := http.NewServeMux()
	mux.Handle("/", staticHandler(cfg.Static))
	names := map[string]bool{}
	prefixes := map[string]bool{}
	for _, app := range cfg.Apps {
		name, prefix := app.Name(), app.Prefix()
		if !appName.MatchString(name) {
			return nil, fmt.Errorf("site: app name %q: want lower case letters, digits and underscores", name)
		}
		if len(prefix) < 3 || !strings.HasPrefix(prefix, "/") || !strings.HasSuffix(prefix, "/") || path.Clean(prefix)+"/" != prefix {
			return nil, fmt.Errorf("site: app %s: prefix %q: want a clean path like /%s/", name, prefix, name)
		}
		if names[name] || prefixes[prefix] {
			return nil, fmt.Errorf("site: app %s (%s) mounted twice", name, prefix)
		}
		names[name], prefixes[prefix] = true, true

		if m, ok := app.(Migrator); ok {
			if cfg.Deps.Store == nil {
				return nil, fmt.Errorf("site: app %s has migrations but there is no store", name)
			}
			if err := cfg.Deps.Store.Migrate(ctx, name, m.Migrations()); err != nil {
				return nil, err
			}
		}

		deps := cfg.Deps
		deps.Logger = logger.With("app", name)
		sub := http.NewServeMux()
		app.Register(sub, deps)
		mux.Handle(prefix, recordRoute(prefix, sub))
	}
	return withClientIP(cfg.TrustedProxies, logRequests(logger, securityHeaders(mux))), nil
}

// staticHandler serves fsys read-only, with no directory listings.
func staticHandler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if name := strings.TrimPrefix(path.Clean(r.URL.Path), "/"); name != "" {
			if fi, err := fs.Stat(fsys, name); err == nil && fi.IsDir() {
				http.NotFound(w, r)
				return
			}
		}
		files.ServeHTTP(w, r)
	})
}

// ContentSecurityPolicy allows scripts, styles, images and form posts from the site itself only.
const ContentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type routeKey struct{}

// recordRoute tells logRequests which of an app's routes a request matched: its pattern, or the
// app's prefix when none did.
func recordRoute(prefix string, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route, ok := r.Context().Value(routeKey{}).(*string); ok {
			_, *route = mux.Handler(r)
			if *route == "" {
				*route = prefix
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// logRequests logs each request. An app's request is logged by its route pattern (see App.Register),
// a static file's by its path.
func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		route := new(string)
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), routeKey{}, route)))
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		pathAttr := slog.String("path", r.URL.Path)
		if *route != "" {
			pathAttr = slog.String("route", *route)
		}
		logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
			slog.String("method", r.Method),
			pathAttr,
			slog.Int("status", sw.status),
			slog.Duration("duration", time.Since(start)),
			slog.String("client_ip", ClientIP(r).String()),
		)
	})
}

// Health serves /healthz, for the health address.
func Health() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}
