package events

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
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

	// The date tile and the timeline, in the site's zone: "DEC", "17", "Thursday", "Thu".
	Month, Day, Weekday, Wkday string
	// Clock is the time of day: "7:15pm", "7–9pm".
	Clock string
	// Countdown is how long until it starts, from now: "today", "in 3 days".
	Countdown string
}

func (a *App) card(e Public) card {
	start, end := e.Start.In(a.loc), e.End.In(a.loc)
	return card{
		Public:    e,
		When:      when(start, end, !e.End.IsZero()),
		Datetime:  e.Start.Format(time.RFC3339),
		HostNames: hostNames(e.Hosts),
		Month:     strings.ToUpper(start.Format("Jan")),
		Day:       start.Format("2"),
		Weekday:   start.Format("Monday"),
		Wkday:     start.Format("Mon"),
		Clock:     clockRange(start, end, !e.End.IsZero()),
		Countdown: countdown(start, a.now().In(a.loc)),
	}
}

// RoomLeft is how many more can tag along in words ("2 spots left", "Full"), or "" with no limit.
func (c card) RoomLeft() string {
	if c.Capacity == 0 {
		return ""
	}
	switch left := c.Capacity - c.Turnout.TagAlong; {
	case left <= 0:
		return "Full"
	case left == 1:
		return "1 spot left"
	default:
		return strconv.Itoa(left) + " spots left"
	}
}

// countdown is how long from now until start in words, by calendar days in start's zone:
// "today", "tomorrow", "in 3 days", "in 2 weeks", "in 3 months".
func countdown(start, now time.Time) string {
	now = now.In(start.Location())
	day := func(t time.Time) time.Time {
		y, m, d := t.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	days := int(day(start).Sub(day(now)).Hours() / 24)
	switch {
	case days <= 0:
		return "today"
	case days == 1:
		return "tomorrow"
	case days < 14:
		return "in " + strconv.Itoa(days) + " days"
	case days < 60:
		return "in " + strconv.Itoa(days/7) + " weeks"
	default:
		return "in " + strconv.Itoa(days/30) + " months"
	}
}

// month is a timeline's month: its name ("January 2027", or "December" in this year) and its
// events.
type month struct {
	Name   string
	Events []card
}

// byMonth groups cards, in order, under the months they start in (in the site's zone), naming
// each month with its year only when that isn't now's year.
func (a *App) byMonth(cards []card) []month {
	var out []month
	thisYear := a.now().In(a.loc).Year()
	for _, c := range cards {
		start := c.Start.In(a.loc)
		name := start.Format("January")
		if start.Year() != thisYear {
			name = start.Format("January 2006")
		}
		if len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, month{Name: name})
		}
		out[len(out)-1].Events = append(out[len(out)-1].Events, c)
	}
	return out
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
	if hasEnd && !sameDay(start, end) {
		return start.Format("Mon 2 Jan, ") + clock(start) + " to " + end.Format("Mon 2 Jan, ") + clock(end)
	}
	return start.Format("Mon 2 Jan, ") + clockRange(start, end, hasEnd)
}

// clockRange is an event's time of day: "7:15pm", "7–9pm", "11am–2pm"; an event that ends on
// another day shows its start alone.
func clockRange(start, end time.Time, hasEnd bool) string {
	if !hasEnd || !sameDay(start, end) {
		return clock(start)
	}
	if start.Format("pm") == end.Format("pm") {
		return strings.TrimSuffix(clock(start), start.Format("pm")) + "–" + clock(end)
	}
	return clock(start) + "–" + clock(end)
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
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
