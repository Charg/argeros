package events

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"argeros.net/internal/site"
)

const origin = "https://argeros.net"

// fakeHosts is site.Hosts as internal/hosts behaves: the host is whoever the test_host cookie
// names, standing in for a session.
type fakeHosts struct {
	hosts map[string]site.Host
	csrf  *http.CrossOriginProtection
}

type fakeHostKey struct{}

func (f *fakeHosts) RequireHost(next http.Handler) http.Handler {
	return f.csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, ok := f.Current(r)
		if !ok {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, "/hosts/login?"+url.Values{"next": {r.URL.RequestURI()}}.Encode(), http.StatusSeeOther)
				return
			}
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), fakeHostKey{}, host)))
	}))
}

func (f *fakeHosts) Current(r *http.Request) (site.Host, bool) {
	if h, ok := r.Context().Value(fakeHostKey{}).(site.Host); ok {
		return h, true
	}
	c, err := r.Cookie("test_host")
	if err != nil {
		return site.Host{}, false
	}
	h, ok := f.hosts[c.Value]
	return h, ok
}

type testSite struct {
	t       *testing.T
	mail    *fakeMailer
	app     *App
	repo    *Repo
	hosts   testHosts
	data    string
	handler http.Handler
	clock   time.Time
}

var copenhagen = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		panic(err)
	}
	return loc
}()

func newTestSite(t *testing.T) *testSite {
	t.Helper()
	st, h := newTestStore(t)
	ts := &testSite{t: t, app: New(), repo: NewRepo(st), hosts: h, data: t.TempDir(), clock: testNow, mail: &fakeMailer{}}
	ts.app.now = func() time.Time { return ts.clock }
	fake := &fakeHosts{
		hosts: map[string]site.Host{
			"chris": {ID: h.Chris, Name: "Chris", Email: "chris@example.com"},
			"grace": {ID: h.Grace, Name: "Grace", Email: "grace@example.com"},
		},
		csrf: http.NewCrossOriginProtection(),
	}
	base, _ := url.Parse(origin)
	var err error
	ts.handler, err = site.New(context.Background(), site.Config{
		Static: fstest.MapFS{"index.html": {Data: []byte("home")}},
		Apps:   []site.App{ts.app},
		Deps: site.Deps{
			Store: st, BaseURL: base, Hosts: fake, Data: ts.data, Location: copenhagen, Mailer: ts.mail,
			Logger: slog.New(slog.NewTextHandler(t.Output(), nil)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

type response struct {
	*http.Response
	body string
}

// get fetches target as host ("" for anyone).
func (ts *testSite) get(host, target string) response {
	ts.t.Helper()
	return ts.do(host, httptest.NewRequest(http.MethodGet, origin+target, nil))
}

// do sends req as host ("" for anyone), from the site's own pages unless req says otherwise.
func (ts *testSite) do(host string, req *http.Request) response {
	ts.t.Helper()
	if req.Method != http.MethodGet && req.Header.Get("Sec-Fetch-Site") == "" {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if host != "" {
		req.AddCookie(&http.Cookie{Name: "test_host", Value: host})
	}
	rec := httptest.NewRecorder()
	ts.handler.ServeHTTP(rec, req)
	res := rec.Result()
	data, _ := io.ReadAll(res.Body)
	return response{res, string(data)}
}

func (ts *testSite) create(d Draft) int64 {
	ts.t.Helper()
	id, err := ts.repo.Create(context.Background(), d, testNow)
	if err != nil {
		ts.t.Fatal(err)
	}
	return id
}

// inOrder checks that each of want appears in body, in that order.
func inOrder(t *testing.T, body string, want ...string) {
	t.Helper()
	at := 0
	for _, w := range want {
		i := strings.Index(body[at:], w)
		if i < 0 {
			t.Errorf("%q missing, or out of order, in:\n%s", w, body)
			return
		}
		at += i + len(w)
	}
}

const secret = "Ring the green door, code 4471"

func TestEventsPage(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	park := draft("Picnic in the park", testNow.Add(5*24*time.Hour), h.Chris, h.Grace)
	park.MeetingDetails = secret
	park.Blurb = "Bring a blanket."
	ts.create(park)
	bowling := draft("Bowling", time.Date(2026, 12, 17, 18, 15, 0, 0, time.UTC), h.Grace)
	bowling.MeetingDetails = secret
	bowling.VenueAddress = "Vesterbrogade 1"
	ts.create(bowling)
	off := draft("Called off", testNow.Add(24*time.Hour), h.Chris)
	off.MeetingDetails = secret
	offID := ts.create(off)
	if err := ts.repo.Cancel(context.Background(), offID, testNow); err != nil {
		t.Fatal(err)
	}
	past := draft("Ice skating", testNow.Add(-72*time.Hour), h.Chris)
	past.MeetingDetails = secret
	ts.create(past)

	res := ts.get("", "/events/")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /events/: %s\n%s", res.Status, res.body)
	}
	upcoming, recent, _ := strings.Cut(res.body, "Recently")
	// Soonest first, in the site's zone; the cancelled event isn't among them.
	// The soonest is the hero, the rest on the timeline.
	inOrder(t, upcoming, `class="hero`, "Bowling", "Thursday · 7:15pm", "in 3 days", "The park", "Vesterbrogade 1", "Grace",
		`class="timeline"`, "Picnic in the park", "Chris and Grace")
	if strings.Contains(upcoming, "Called off") {
		t.Error("the cancelled event is upcoming")
	}
	if !strings.Contains(recent, "Ice skating") || !strings.Contains(res.body, "<details") {
		t.Error("no collapsed Recently section with the past event")
	}
	if strings.Contains(res.body, "Nothing pinned up") {
		t.Error("empty state shown with events")
	}
	if strings.Contains(res.body, secret) {
		t.Error("the events page shows meeting details")
	}
	inOrder(t, res.body, `<meta property="og:title" content="What we&#39;re up to">`, `<meta property="og:url" content="https://argeros.net/events/">`)

	if res := ts.get("", "/events"); res.StatusCode/100 != 3 || res.Header.Get("Location") != "/events/" {
		t.Errorf("GET /events: %s %s", res.Status, res.Header.Get("Location"))
	}
}

// The soonest event is the hero, with its date tile and countdown; the rest go under their
// months, in order, the year shown only when it isn't this one.
func TestEventsPageHeroAndTimeline(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	ts.create(draft("New year walk", time.Date(2027, 1, 8, 10, 0, 0, 0, copenhagen), h.Chris))
	ts.create(draft("Bowling", time.Date(2026, 12, 17, 19, 15, 0, 0, copenhagen), h.Grace))
	ts.create(draft("Choir", time.Date(2026, 12, 20, 16, 0, 0, 0, copenhagen), h.Chris))

	body := ts.get("", "/events/").body
	inOrder(t, body,
		`class="hero`, `class="tile-month">DEC<`, `class="tile-day">17<`, "Thursday", "Bowling", "in 3 days",
		`<h3 id="month-`, ">December<", ">DEC<", ">20<", "Sun", "Choir",
		">January 2027<", "New year walk")
	if strings.Count(body, `<article class="hero`) != 1 || strings.Count(body, `<li class="row`) != 2 {
		t.Errorf("want one hero and two rows:\n%s", body)
	}
}

// A cancelled upcoming event stays on the page, struck through with its banner, and takes no
// Tag along; the page's og:image comes from the first event that is still on.
func TestEventsPageCancelledUpcoming(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	a := draft("Bowling", time.Date(2026, 12, 17, 19, 15, 0, 0, copenhagen), h.Grace)
	a.Image = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.jpg"
	aID := ts.create(a)
	b := draft("Choir", time.Date(2026, 12, 20, 16, 0, 0, 0, copenhagen), h.Chris)
	b.Image = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.jpg"
	ts.create(b)
	c := draft("New year walk", time.Date(2027, 1, 8, 10, 0, 0, 0, copenhagen), h.Chris)
	cID := ts.create(c)
	for _, id := range []int64{aID, cID} {
		if err := ts.repo.Cancel(context.Background(), id, testNow); err != nil {
			t.Fatal(err)
		}
	}

	body := ts.get("", "/events/").body
	inOrder(t, body,
		`<article class="hero cancelled"`, "This event is cancelled.", "Bowling",
		`<li class="row"`, "Choir",
		`<li class="row cancelled"`, "New year walk")
	hero, _, _ := strings.Cut(body, "</article>")
	if strings.Contains(hero, "Tag along") {
		t.Error("a cancelled hero offers Tag along")
	}
	if want := `<meta property="og:image" content="https://argeros.net/events/images/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.jpg">`; !strings.Contains(body, want) {
		t.Errorf("no %s in:\n%s", want, body)
	}
}

func TestCountdown(t *testing.T) {
	now := time.Date(2026, 12, 14, 19, 0, 0, 0, copenhagen)
	for _, c := range []struct {
		start time.Time
		want  string
	}{
		{time.Date(2026, 12, 14, 23, 30, 0, 0, copenhagen), "today"},
		{time.Date(2026, 12, 14, 9, 0, 0, 0, copenhagen), "today"},
		// Ten past midnight in Copenhagen is still the 14th in UTC.
		{time.Date(2026, 12, 15, 0, 10, 0, 0, copenhagen), "tomorrow"},
		{time.Date(2026, 12, 17, 18, 0, 0, 0, copenhagen), "in 3 days"},
		{time.Date(2026, 12, 27, 18, 0, 0, 0, copenhagen), "in 13 days"},
		{time.Date(2026, 12, 28, 18, 0, 0, 0, copenhagen), "in 2 weeks"},
		{time.Date(2027, 1, 4, 18, 0, 0, 0, copenhagen), "in 3 weeks"},
		{time.Date(2027, 3, 14, 18, 0, 0, 0, copenhagen), "in 3 months"},
	} {
		if got := countdown(c.start, now.In(time.UTC)); got != c.want {
			t.Errorf("countdown to %s: %q, want %q", c.start, got, c.want)
		}
	}
}

func TestCalendar(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	bowling := draft("Bowling", time.Date(2026, 12, 17, 19, 15, 0, 0, copenhagen), h.Grace)
	bowling.Emoji = "🎳"
	bowling.MeetingDetails = secret
	bowlingID := ts.create(bowling)
	off := draft("Board games", time.Date(2026, 12, 19, 18, 0, 0, 0, copenhagen), h.Chris)
	offID := ts.create(off)
	if err := ts.repo.Cancel(context.Background(), offID, testNow); err != nil {
		t.Fatal(err)
	}
	ts.create(draft("Next year", time.Date(2027, 1, 20, 18, 0, 0, 0, copenhagen), h.Chris))

	res := ts.get("", "/events/?view=calendar&month=2026-12")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("calendar: %s\n%s", res.Status, res.body)
	}
	body := res.body
	// The switch, with the calendar current.
	inOrder(t, body, `<a href="/events/">List</a>`, `<a href="/events/?view=calendar" aria-current="page">Calendar</a>`)
	inOrder(t, body, `month=2026-11"`, "<h2 id=\"month\">December 2026</h2>", `month=2027-01"`)
	// Weeks start on Monday: the grid opens on Monday 30 November and ends on Sunday 3 January.
	_, grid, _ := strings.Cut(body, "<tbody>")
	grid, _, _ = strings.Cut(grid, "</tbody>")
	inOrder(t, grid, `<td class="out past ">`, `<span class="num">30</span>`, `<span class="num">1</span>`)
	if !strings.HasSuffix(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(grid), "</tr>")), `<span class="num">3</span>
</td>`) {
		t.Errorf("the grid doesn't end on 3 January:\n%s", grid)
	}
	if n := strings.Count(grid, "<tr>"); n != 5 {
		t.Errorf("%d weeks, want 5", n)
	}
	inOrder(t, grid, `aria-current="date"`, ">14<", `href="#d-2026-12-17"`, `href="/events/`+strconv.FormatInt(bowlingID, 10)+`"`, "🎳", "Bowling",
		`<li class="cancelled"><a href="/events/`+strconv.FormatInt(offID, 10)+`"`, "Board games")
	if strings.Contains(body, "Next year") {
		t.Error("an event from another month")
	}
	if strings.Contains(body, secret) {
		t.Error("the calendar shows meeting details")
	}
	// Narrow screens list the month's days with events.
	inOrder(t, body, `<li id="d-2026-12-17">`, "Thursday 17 December", "Bowling", "7:15pm", `<li id="d-2026-12-19">`, "Cancelled")

	// A bad month is this month; an empty one says so.
	if body := ts.get("", "/events/?view=calendar&month=nope").body; !strings.Contains(body, "December 2026</h2>") || !strings.Contains(body, `aria-current="date"`) {
		t.Errorf("a bad month:\n%s", body)
	}
	if body := ts.get("", "/events/?view=calendar&month=2027-03").body; !strings.Contains(body, "Nothing pinned up for March 2027") || strings.Contains(body, `aria-current="date"`) {
		t.Errorf("an empty month:\n%s", body)
	}
	// The list has the switch too, with the list current.
	inOrder(t, ts.get("", "/events/").body, `<a href="/events/" aria-current="page">List</a>`, `<a href="/events/?view=calendar">Calendar</a>`)
}

func TestEventsPageEmpty(t *testing.T) {
	ts := newTestSite(t)
	res := ts.get("", "/events/")
	if res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Nothing pinned up right now") {
		t.Errorf("empty events page: %s\n%s", res.Status, res.body)
	}
	if strings.Contains(res.body, `class="hero`) {
		t.Error("a hero with nothing coming up")
	}
	if strings.Contains(res.body, "Recently") {
		t.Error("an empty Recently section")
	}
}

func TestEventPage(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	d := draft("Bowling", time.Date(2026, 12, 17, 18, 15, 0, 0, time.UTC), h.Grace)
	d.End = d.Start.Add(105 * time.Minute)
	d.MeetingDetails = secret
	d.Blurb = "League night."
	d.Image, d.ImageAlt = "0123456789abcdef0123456789abcdef.jpg", "Grace mid-throw"
	id := ts.create(d)
	path := "/events/" + strconv.FormatInt(id, 10)

	res := ts.get("", path)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s", path, res.Status)
	}
	inOrder(t, res.body, "<h1>Bowling</h1>", `alt="Grace mid-throw"`, "Thu 17 Dec, 7:15–9pm", "Grace", "League night.")
	for _, want := range []string{
		`<meta property="og:title" content="Bowling">`,
		`<meta property="og:description" content="Thu 17 Dec, 7:15–9pm · The park. League night.">`,
		`<meta property="og:image" content="https://argeros.net/events/images/0123456789abcdef0123456789abcdef.jpg">`,
		`<meta property="og:url" content="https://argeros.net` + path + `">`,
	} {
		if !strings.Contains(res.body, want) {
			t.Errorf("no %s in:\n%s", want, res.body)
		}
	}
	if strings.Contains(res.body, secret) {
		t.Error("the event page shows meeting details")
	}
	if strings.Contains(res.body, "cancelled") || strings.Contains(res.body, "Edit") {
		t.Errorf("a scheduled event's page, to anyone:\n%s", res.body)
	}

	if err := ts.repo.Cancel(context.Background(), id, testNow); err != nil {
		t.Fatal(err)
	}
	res = ts.get("", path)
	if res.StatusCode != http.StatusOK || !strings.Contains(res.body, "This event is cancelled.") {
		t.Errorf("cancelled event's page: %s\n%s", res.Status, res.body)
	}
	if strings.Contains(ts.get("", "/events/").body, "Bowling") {
		t.Error("the cancelled event is listed")
	}

	for _, missing := range []string{"/events/999", "/events/nope", "/events/-1"} {
		if res := ts.get("", missing); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %s", missing, res.Status)
		}
	}
}

func TestWhen(t *testing.T) {
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	for _, c := range []struct {
		start, end time.Time
		want       string
	}{
		{at(17, 19, 15), time.Time{}, "Thu 17 Dec, 7:15pm"},
		{at(17, 19, 0), time.Time{}, "Thu 17 Dec, 7pm"},
		{at(17, 19, 15), at(17, 21, 0), "Thu 17 Dec, 7:15–9pm"},
		{at(17, 11, 0), at(17, 14, 30), "Thu 17 Dec, 11am–2:30pm"},
		{at(17, 20, 0), at(18, 2, 0), "Thu 17 Dec, 8pm to Fri 18 Dec, 2am"},
	} {
		if got := when(c.start, c.end, !c.end.IsZero()); got != c.want {
			t.Errorf("when(%v, %v) = %q, want %q", c.start, c.end, got, c.want)
		}
	}
}

func TestStyles(t *testing.T) {
	ts := newTestSite(t)
	res := ts.get("", "/events/static/events.css")
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Type"), "text/css") {
		t.Errorf("events.css: %s %s", res.Status, res.Header.Get("Content-Type"))
	}
	if !bytes.Contains([]byte(res.body), []byte("prefers-reduced-motion")) {
		t.Error("events.css ignores prefers-reduced-motion")
	}
}
