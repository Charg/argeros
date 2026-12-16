package events

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"argeros.net/internal/mail"
)

// fakeMailer keeps what it is asked to send.
type fakeMailer struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}

// to is the messages sent to addr, oldest first.
func (f *fakeMailer) to(addr string) []mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []mail.Message
	for _, m := range f.sent {
		for _, to := range m.To {
			if strings.Contains(strings.ToLower(to), "<"+addr+">") || strings.EqualFold(to, addr) {
				out = append(out, m)
			}
		}
	}
	return out
}

func (f *fakeMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// linkIn is the path of the link to prefix (like /events/c/) in m's text, which must have one.
func linkIn(t *testing.T, m mail.Message, prefix string) string {
	t.Helper()
	found := regexp.MustCompile(regexp.QuoteMeta(origin+prefix) + "[A-Za-z0-9_-]{43}").FindString(m.Text)
	if found == "" {
		t.Fatalf("no %s link in %q:\n%s", prefix, m.Subject, m.Text)
	}
	if !strings.Contains(m.HTML, found) {
		t.Errorf("the HTML of %q has no %s", m.Subject, found)
	}
	return strings.TrimPrefix(found, origin)
}

// form posts v, url-encoded, from the client at ip ("" for the default).
func (ts *testSite) form(host, target string, v url.Values, ip string) response {
	ts.t.Helper()
	req := httptest.NewRequest(http.MethodPost, origin+target, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if ip != "" {
		req.RemoteAddr = ip + ":1234"
	}
	return ts.do(host, req)
}

func (ts *testSite) ask(id int64, v url.Values, ip string) response {
	ts.t.Helper()
	return ts.form("", "/events/ask/"+strconv.FormatInt(id, 10), v, ip)
}

func asking(name, email string, level Level, public bool) url.Values {
	v := url.Values{"name": {name}, "email": {email}, "level": {string(level)}, "website": {""}}
	if public {
		v.Set("public", "1")
	}
	return v
}

// confirmRequest asks to come to event id and confirms by the emailed link, and returns the
// manage page's path.
func (ts *testSite) confirmRequest(id int64, name, email string, level Level, public bool) string {
	ts.t.Helper()
	n := len(ts.mail.to(email))
	if res := ts.ask(id, asking(name, email, level, public), ""); res.StatusCode != http.StatusOK {
		ts.t.Fatalf("ask: %s\n%s", res.Status, res.body)
	}
	msgs := ts.mail.to(email)
	if len(msgs) != n+1 {
		ts.t.Fatalf("%d emails to %s, want %d", len(msgs), email, n+1)
	}
	res := ts.form("", linkIn(ts.t, msgs[n], "/events/c/"), nil, "")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/events/r/") {
		ts.t.Fatalf("confirm: %s %s\n%s", res.Status, res.Header.Get("Location"), res.body)
	}
	return res.Header.Get("Location")
}

func (ts *testSite) requests(id int64) []Request {
	ts.t.Helper()
	list, err := ts.repo.Requests(context.Background(), id)
	if err != nil {
		ts.t.Fatal(err)
	}
	return list
}

func tile(letter string) string { return `class="initial">` + letter + "<" }

func TestAskConfirmManage(t *testing.T) {
	for _, c := range []struct {
		level  Level
		status RequestStatus
		state  string
	}{
		{TagAlong, Pending, "Waiting for Grace to confirm."},
		{Interested, Approved, "You&#39;re down as interested."},
	} {
		t.Run(string(c.level), func(t *testing.T) {
			ts := newTestSite(t)
			id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
			path := "/events/" + strconv.FormatInt(id, 10)

			page := ts.get("", path)
			if !strings.Contains(page.body, `action="/events/ask/`+strconv.FormatInt(id, 10)+`"`) || !strings.Contains(page.body, "Show my initial publicly") {
				t.Fatalf("no tag-along form on the event page:\n%s", page.body)
			}
			if !strings.Contains(ts.get("", "/events/").body, `href="`+path+`?ask#tag-along"`) {
				t.Error("no Tag along button on the card")
			}

			res := ts.ask(id, asking("Sam Quill", " Sam@Quill.example ", c.level, true), "")
			if res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Check your email") {
				t.Fatalf("ask: %s\n%s", res.Status, res.body)
			}
			var cookie *http.Cookie
			for _, ck := range res.Cookies() {
				if ck.Name == friendCookie {
					cookie = ck
				}
			}
			if cookie == nil || !cookie.HttpOnly || !cookie.Secure {
				t.Fatalf("friend cookie %+v", cookie)
			}
			q := ts.requests(id)
			if len(q) != 1 || q[0].Status != Unconfirmed || q[0].Email != "sam@quill.example" || q[0].Level != c.level || !q[0].Public {
				t.Fatalf("requests %+v", q)
			}
			msgs := ts.mail.to("sam@quill.example")
			if len(msgs) != 1 || !strings.Contains(msgs[0].Subject, "Bowling") || !strings.Contains(msgs[0].Text, "You got this because") {
				t.Fatalf("confirmation emails %+v", msgs)
			}
			confirm := linkIn(t, msgs[0], "/events/c/")

			// The form remembers who asked.
			req := httptest.NewRequest(http.MethodGet, origin+path, nil)
			req.AddCookie(cookie)
			if body := ts.do("", req).body; !strings.Contains(body, `value="Sam Quill"`) || !strings.Contains(body, `value="sam@quill.example"`) {
				t.Error("the form isn't filled in from the cookie")
			}

			// Opening the link asks; posting confirms.
			if res := ts.get("", confirm); res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Bowling") {
				t.Fatalf("GET confirm: %s\n%s", res.Status, res.body)
			}
			if ts.requests(id)[0].Status != Unconfirmed {
				t.Fatal("opening the link confirmed it")
			}
			res = ts.form("", confirm, nil, "")
			if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/events/r/") {
				t.Fatalf("confirm: %s %s", res.Status, res.Header.Get("Location"))
			}
			manage := res.Header.Get("Location")
			if got := ts.requests(id)[0].Status; got != c.status {
				t.Errorf("status %s, want %s", got, c.status)
			}
			page = ts.get("", manage)
			if page.StatusCode != http.StatusOK || !strings.Contains(page.body, "Bowling") || !strings.Contains(page.body, c.state) {
				t.Errorf("manage page: %s, want %q\n%s", page.Status, c.state, page.body)
			}
			if page.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("manage page Cache-Control %q", page.Header.Get("Cache-Control"))
			}
			// The confirmation link works once.
			if res := ts.form("", confirm, nil, ""); res.StatusCode != http.StatusNotFound {
				t.Errorf("confirming twice: %s", res.Status)
			}
		})
	}
}

// The tag-along form: two choice tiles, each a label around its own radio, one send button,
// and the privacy line as the email's hint.
func TestTagAlongForm(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
	body := ts.get("", "/events/"+strconv.FormatInt(id, 10)+"?ask").body
	_, form, _ := strings.Cut(body, `<form class="editor ask-form"`)
	form, _, _ = strings.Cut(form, "</form>")
	inOrder(t, body, `<details class="ask" id="tag-along" open>`, `<summary class="button">Tag along</summary>`)
	inOrder(t, form, "<legend>",
		`<label class="choice"><input type="radio" name="level" value="tag_along" checked>`, "I'd like to come", "</label>",
		`<label class="choice"><input type="radio" name="level" value="interested">`, "Keep me posted", "</label>",
		`aria-describedby="email-hint"`, `id="email-hint">Only Chris and Grace see your name and email.`)
	if n := strings.Count(form, `type="submit"`); n != 1 || !strings.Contains(form, ">Ask to come</button>") {
		t.Errorf("%d submit buttons, want one Ask to come:\n%s", n, form)
	}

	// The full-width rule is for text-like inputs only, never radios.
	css, err := staticFiles.ReadFile("static/events.css")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(\.editor input[^{]*)\{[^}]*width: 100%`).FindSubmatch(css)
	if m == nil {
		t.Fatal("no full-width input rule in events.css")
	}
	if sel := string(m[1]); strings.Contains(sel, "radio") || strings.Contains(sel, "checkbox") || !strings.Contains(sel, "[type=email]") {
		t.Errorf("the full-width input rule's selector: %s", sel)
	}

	// A refused ask shows the form again, open, with the email's hint and error.
	res := ts.ask(id, asking("Sam", "not an email", TagAlong, false), "")
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("a bad email: %s", res.Status)
	}
	inOrder(t, res.body, `id="tag-along" open`, `aria-describedby="email-hint email-error" aria-invalid="true"`, `id="email-error"`)
}

func TestInitials(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
	path := "/events/" + strconv.FormatInt(id, 10)
	people := []string{"Sam Quill", "sam@quill.example", "Pat Ruse", "pat@ruse.example", "Uma Vale", "uma@vale.example", "Kit Ode", "kit@ode.example"}
	private := func() {
		t.Helper()
		for _, page := range []string{path, "/events/"} {
			body := ts.get("", page).body
			for _, p := range people {
				if strings.Contains(body, p) {
					t.Errorf("%s shows %q", page, p)
				}
			}
		}
	}

	// Unconfirmed: nothing shows.
	ts.ask(id, asking("Sam Quill", "sam@quill.example", Interested, true), "")
	if body := ts.get("", path).body; strings.Contains(body, tile("S")) || strings.Contains(body, "interested") && strings.Contains(body, `class="counts"`) {
		t.Error("an unconfirmed request shows")
	}
	// A pending tag-along: nothing shows.
	ts.confirmRequest(id, "Pat Ruse", "pat@ruse.example", TagAlong, true)
	if body := ts.get("", path).body; strings.Contains(body, tile("P")) || strings.Contains(body, "tagging along") {
		t.Error("a pending tag-along shows")
	}
	// A confirmed public interested one shows its initial, a private one only in the count.
	ts.confirmRequest(id, "uma vale", "uma@vale.example", Interested, true)
	ts.confirmRequest(id, "Kit Ode", "kit@ode.example", Interested, false)
	for _, page := range []string{path, "/events/"} {
		body := ts.get("", page).body
		if !strings.Contains(body, tile("U")) || !strings.Contains(body, "2 interested") {
			t.Errorf("%s: no U tile or count:\n%s", page, body)
		}
		if strings.Contains(body, tile("K")) || strings.Contains(body, tile("P")) || strings.Contains(body, tile("S")) {
			t.Errorf("%s shows a private or unconfirmed initial", page)
		}
	}
	private()
}

func TestWithdrawAndChange(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
	path := "/events/" + strconv.FormatInt(id, 10)
	manage := ts.confirmRequest(id, "Uma Vale", "uma@vale.example", Interested, true)
	if !strings.Contains(ts.get("", path).body, tile("U")) {
		t.Fatal("no initial")
	}
	act := func(action string) {
		t.Helper()
		if res := ts.form("", manage, url.Values{"action": {action}}, ""); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != manage {
			t.Fatalf("%s: %s %s\n%s", action, res.Status, res.Header.Get("Location"), res.body)
		}
	}
	act("private")
	if strings.Contains(ts.get("", path).body, tile("U")) {
		t.Error("hidden, the initial still shows")
	}
	act("public")
	act("tag_along")
	if q := ts.requests(id)[0]; q.Level != TagAlong || q.Status != Pending {
		t.Errorf("switched to tag along: %+v", q)
	}
	if strings.Contains(ts.get("", path).body, tile("U")) {
		t.Error("a pending tag-along shows")
	}
	act("interested")
	act("withdraw")
	if q := ts.requests(id)[0]; q.Status != Withdrawn {
		t.Errorf("withdrawn: %+v", q)
	}
	if strings.Contains(ts.get("", path).body, tile("U")) {
		t.Error("withdrawn, the initial still shows")
	}
	if body := ts.get("", manage).body; !strings.Contains(body, "Ask again") {
		t.Errorf("withdrawn manage page:\n%s", body)
	}
	act("rejoin")
	if q := ts.requests(id)[0]; q.Status != Approved {
		t.Errorf("rejoined: %+v", q)
	}
	if res := ts.form("", manage, url.Values{"action": {"approve"}}, ""); res.StatusCode != http.StatusBadRequest {
		t.Errorf("a made-up action: %s", res.Status)
	}
	req := httptest.NewRequest(http.MethodPost, origin+manage, strings.NewReader("action=withdraw"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if res := ts.do("", req); res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site change: %s", res.Status)
	}
	if res := ts.get("", "/events/r/nope"); res.StatusCode != http.StatusNotFound {
		t.Errorf("a made-up manage link: %s", res.Status)
	}
}

func TestAskAgain(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
	// Unconfirmed: a second ask updates the first, and only the newest link works.
	ts.ask(id, asking("Sam", "sam@quill.example", TagAlong, false), "")
	ts.ask(id, asking("Sam Quill", "SAM@quill.example", Interested, true), "")
	q := ts.requests(id)
	if len(q) != 1 || q[0].Name != "Sam Quill" || q[0].Level != Interested || !q[0].Public {
		t.Fatalf("requests %+v", q)
	}
	msgs := ts.mail.to("sam@quill.example")
	if res := ts.form("", linkIn(t, msgs[0], "/events/c/"), nil, ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("the older link: %s", res.Status)
	}
	if res := ts.form("", linkIn(t, msgs[1], "/events/c/"), nil, ""); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the newer link: %s", res.Status)
	}
	// Confirmed: asking again changes nothing, and emails a manage link instead.
	res := ts.ask(id, asking("Mallory", "sam@quill.example", TagAlong, false), "")
	if res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Check your email") {
		t.Fatalf("asking again: %s", res.Status)
	}
	if q := ts.requests(id)[0]; q.Name != "Sam Quill" || q.Level != Interested || q.Status != Approved {
		t.Errorf("asking again changed the request: %+v", q)
	}
	msgs = ts.mail.to("sam@quill.example")
	if len(msgs) != 3 {
		t.Fatalf("%d emails", len(msgs))
	}
	if !strings.Contains(ts.get("", linkIn(t, msgs[2], "/events/r/")).body, "down as interested") {
		t.Error("the emailed manage link doesn't work")
	}
}

func TestExpiredConfirmation(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
	ts.ask(id, asking("Sam Quill", "sam@quill.example", Interested, true), "")
	confirm := linkIn(t, ts.mail.to("sam@quill.example")[0], "/events/c/")
	ts.clock = testNow.Add(ConfirmLifetime + time.Minute)
	if res := ts.get("", confirm); res.StatusCode != http.StatusGone || !strings.Contains(res.body, "expired") {
		t.Errorf("GET an expired link: %s\n%s", res.Status, res.body)
	}
	if res := ts.form("", confirm, nil, ""); res.StatusCode != http.StatusGone {
		t.Errorf("POST an expired link: %s", res.Status)
	}
	if q := ts.requests(id)[0]; q.Status != Unconfirmed {
		t.Errorf("confirmed by an expired link: %+v", q)
	}
}

func TestAntiSpam(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))

	// The honeypot: accepted, and dropped.
	bot := asking("Bot", "bot@spam.example", TagAlong, true)
	bot.Set("website", "https://spam.example")
	if res := ts.ask(id, bot, "198.51.100.9"); res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Check your email") {
		t.Errorf("honeypot: %s", res.Status)
	}
	if ts.mail.count() != 0 || len(ts.requests(id)) != 0 {
		t.Error("the honeypot request was kept or emailed")
	}

	// What gets refused, and why.
	for name, v := range map[string]url.Values{
		"bad email":   asking("Sam", "sam at quill", TagAlong, false),
		"named email": asking("Sam", "Sam <sam@quill.example>", TagAlong, false),
		"no name":     asking(" ", "sam@quill.example", TagAlong, false),
		"long name":   asking(strings.Repeat("a", maxName+1), "sam@quill.example", TagAlong, false),
		"long email":  asking("Sam", strings.Repeat("a", maxEmail)+"@quill.example", TagAlong, false),
		"line break":  asking("Sam\nBcc: x@y.example", "sam@quill.example", TagAlong, false),
	} {
		if res := ts.ask(id, v, "198.51.100.8"); res.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: %s", name, res.Status)
		}
	}
	if ts.mail.count() != 0 {
		t.Error("an invalid request was emailed")
	}

	// Five an hour from one address; the sixth is refused.
	for i := range 6 {
		res := ts.ask(id, asking("Sam", "sam"+strconv.Itoa(i)+"@quill.example", TagAlong, false), "203.0.113.7")
		want := http.StatusOK
		if i == 5 {
			want = http.StatusTooManyRequests
		}
		if res.StatusCode != want {
			t.Errorf("ask %d from one IP: %s, want %d", i+1, res.Status, want)
		}
	}
	if n := ts.mail.count(); n != 5 {
		t.Errorf("%d emails, want 5", n)
	}
	// Five an hour for one email, from anywhere.
	for i := range 6 {
		res := ts.ask(id, asking("Pat", "pat@ruse.example", TagAlong, false), "192.0.2."+strconv.Itoa(10+i))
		if want := i < 5; (res.StatusCode == http.StatusOK) != want {
			t.Errorf("ask %d for one email: %s", i+1, res.Status)
		}
	}
	// An hour on, they may ask again.
	ts.clock = testNow.Add(time.Hour + time.Second)
	if res := ts.ask(id, asking("Sam", "sam9@quill.example", TagAlong, false), "203.0.113.7"); res.StatusCode != http.StatusOK {
		t.Errorf("an hour later: %s", res.Status)
	}
}

func TestNoRequestsOnClosedEvents(t *testing.T) {
	ts := newTestSite(t)
	off := ts.create(draft("Called off", testNow.Add(24*time.Hour), ts.hosts.Chris))
	if err := ts.repo.Cancel(context.Background(), off, testNow); err != nil {
		t.Fatal(err)
	}
	past := ts.create(draft("Skating", testNow.Add(-72*time.Hour), ts.hosts.Chris))
	for _, id := range []int64{off, past} {
		path := "/events/" + strconv.FormatInt(id, 10)
		if body := ts.get("", path).body; strings.Contains(body, "/events/ask/") {
			t.Errorf("%s has a tag-along form", path)
		}
		if res := ts.ask(id, asking("Sam", "sam@quill.example", TagAlong, true), ""); res.StatusCode != http.StatusConflict {
			t.Errorf("asking on %s: %s", path, res.Status)
		}
	}
	if ts.mail.count() != 0 {
		t.Error("emailed about a closed event")
	}
	// An event cancelled between asking and confirming.
	id := ts.create(draft("Bowling", testNow.Add(72*time.Hour), ts.hosts.Grace))
	ts.ask(id, asking("Sam", "sam@quill.example", TagAlong, true), "")
	if err := ts.repo.Cancel(context.Background(), id, testNow); err != nil {
		t.Fatal(err)
	}
	if res := ts.form("", linkIn(t, ts.mail.to("sam@quill.example")[0], "/events/c/"), nil, ""); res.StatusCode != http.StatusConflict {
		t.Errorf("confirming on a cancelled event: %s", res.Status)
	}
}
