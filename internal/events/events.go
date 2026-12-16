// Package events is argeros.net/events, mounted at /events/: Chris and Grace post what they're up
// to, and anyone with the link sees it.
//
// An event's meeting details are private. The public pages only ever get a Public, which has no
// field for them; only the hosts' pages read an Event.
package events

import (
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"argeros.net/internal/site"
)

// App is the events app. Make it with New and mount it among the site's apps, after the hosts app,
// whose table an event's hosts reference.
type App struct {
	repo   *Repo
	deps   site.Deps
	logger *slog.Logger
	loc    *time.Location
	now    func() time.Time
	// swept is when Run last swept the image directory; only Run's goroutine touches it.
	swept time.Time
	// csrf refuses cross-origin POSTs from friends' pages; the hosts' go through RequireHost.
	csrf *http.CrossOriginProtection
}

var (
	_ site.Migrator = (*App)(nil)
	_ site.Runner   = (*App)(nil)
)

// New makes the events app.
func New() *App {
	return &App{logger: slog.New(slog.DiscardHandler), loc: time.Local, now: time.Now, csrf: http.NewCrossOriginProtection()}
}

// Name implements site.App.
func (*App) Name() string { return "events" }

// Prefix implements site.App.
func (*App) Prefix() string { return "/events/" }

// Migrations implements site.Migrator.
func (*App) Migrations() []string { return migrations }

// Register implements site.App.
func (a *App) Register(mux *http.ServeMux, deps site.Deps) {
	a.deps = deps
	a.repo = NewRepo(deps.Store)
	if deps.Logger != nil {
		a.logger = deps.Logger
	}
	if deps.Location != nil {
		a.loc = deps.Location
	}
	static, _ := fs.Sub(staticFiles, "static")
	mux.Handle("GET /events/static/", http.StripPrefix("/events/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /events/{$}", a.list)
	mux.HandleFunc("GET /events/{id}", a.event)
	mux.HandleFunc("GET /events/images/{name}", a.image)

	// Friends: ask to come, confirm by the emailed link, manage the request by its secret link.
	friend := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, a.csrf.Handler(f)) }
	friend("POST /events/ask/{id}", a.ask)
	mux.HandleFunc("GET /events/c/{token}", a.confirmation)
	friend("POST /events/c/{token}", a.confirm)
	mux.HandleFunc("GET /events/r/{token}", a.manage)
	friend("POST /events/r/{token}", a.change)

	host := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, deps.Hosts.RequireHost(f)) }
	host("GET /events/admin", a.admin)
	host("GET /events/admin/new", a.newEvent)
	host("POST /events/admin/new", a.saveEvent)
	host("GET /events/admin/{id}", a.editEvent)
	host("POST /events/admin/{id}", a.saveEvent)
	host("GET /events/admin/{id}/cancel", a.confirmCancel)
	host("POST /events/admin/{id}/cancel", a.cancel)
	host("GET /events/admin/requests", a.inbox)
	host("POST /events/admin/requests/{rid}/decide", a.decide)
	host("GET /events/admin/trusted", a.trusted)
	host("POST /events/admin/trusted", a.addTrusted)
	host("POST /events/admin/trusted/remove", a.removeTrusted)
}
