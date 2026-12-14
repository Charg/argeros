package events

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed all:templates
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// pages are the app's pages, each templates/<name>.html with templates/layout.html and the
// partials (templates/_*.html).
var pages = func() map[string]*template.Template {
	m := map[string]*template.Template{}
	entries, err := fs.ReadDir(templateFiles, "templates")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		name := e.Name()
		if name == "layout.html" || strings.HasPrefix(name, "_") {
			continue
		}
		m[strings.TrimSuffix(name, ".html")] = template.Must(template.ParseFS(templateFiles,
			"templates/layout.html", "templates/_*.html", "templates/"+name))
	}
	return m
}()

// meta is what every page's layout needs: its title and its link preview.
type meta struct {
	Title       string
	Description string
	// URL and Image are absolute, for link previews; "" leaves them out.
	URL, Image string
	// Host is the signed-in host's name, "" for anyone else.
	Host string
}

// card is an event as a public page shows it. It is made from a Public only.
type card struct {
	Public
	When      string
	Datetime  string
	HostNames string
	// CanEdit shows a signed-in host an Edit link.
	CanEdit bool
	// Turnout is who is coming, as initials and counts.
	Turnout Turnout
	// Open shows a Tag along button.
	Open bool
}

func (a *App) card(e Public) card {
	return card{
		Public:    e,
		When:      when(e.Start.In(a.loc), e.End.In(a.loc), !e.End.IsZero()),
		Datetime:  e.Start.Format(time.RFC3339),
		HostNames: hostNames(e.Hosts),
	}
}

func (a *App) cards(list []Public) []card {
	out := make([]card, len(list))
	for i, e := range list {
		out[i] = a.card(e)
	}
	return out
}

// when is an event's time in words: "Thu 17 Dec, 7:15pm", "Thu 17 Dec, 7–9pm".
func when(start, end time.Time, hasEnd bool) string {
	s := start.Format("Mon 2 Jan, ") + clock(start)
	if !hasEnd {
		return s
	}
	if y, m, d := start.Date(); end.Year() == y && end.Month() == m && end.Day() == d {
		if start.Format("pm") == end.Format("pm") {
			return start.Format("Mon 2 Jan, ") + strings.TrimSuffix(clock(start), start.Format("pm")) + "–" + clock(end)
		}
		return s + "–" + clock(end)
	}
	return s + " to " + end.Format("Mon 2 Jan, ") + clock(end)
}

// clock is a time of day: "7pm", "7:15pm".
func clock(t time.Time) string {
	if t.Minute() == 0 {
		return t.Format("3pm")
	}
	return t.Format("3:04pm")
}

// hostNames is who hosts an event: "Grace", "Chris and Grace".
func hostNames(hosts []Host) string {
	names := make([]string, len(hosts))
	for i, h := range hosts {
		names[i] = h.Name
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// absolute is path on the site's public URL, or "" without one.
func (a *App) absolute(path string) string {
	if a.deps.BaseURL == nil {
		return ""
	}
	return a.deps.BaseURL.String() + path
}

// meta is a page's meta, with the signed-in host.
func (a *App) meta(r *http.Request, title, description string) meta {
	m := meta{Title: title, Description: description, URL: a.absolute(r.URL.Path)}
	if a.deps.Hosts != nil {
		if h, ok := a.deps.Hosts.Current(r); ok {
			m.Host = h.Name
		}
	}
	return m
}

func (a *App) render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	var buf bytes.Buffer
	if err := pages[name].ExecuteTemplate(&buf, "layout.html", data); err != nil {
		a.fail(w, r, "rendering "+name, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" {
		// Pages show an Edit link to a signed-in host, so no shared cache keeps them.
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (a *App) fail(w http.ResponseWriter, r *http.Request, doing string, err error) {
	a.logger.ErrorContext(r.Context(), doing, "err", err)
	http.Error(w, "Something went wrong.", http.StatusInternalServerError)
}

func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusNotFound, "notfound", struct{ Meta meta }{a.meta(r, "Not found", "")})
}
