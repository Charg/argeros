package hosts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-webauthn/webauthn/protocol"

	"argeros.net/internal/site"
	"argeros.net/internal/store"
)

const origin = "https://argeros.net"

// guarded is an app with a host-only page, as other apps use the hosts.
type guarded struct{}

func (guarded) Name() string   { return "guarded" }
func (guarded) Prefix() string { return "/guarded/" }
func (guarded) Register(mux *http.ServeMux, deps site.Deps) {
	secret := deps.Hosts.RequireHost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, ok := deps.Hosts.Current(r)
		if !ok {
			http.Error(w, "no host in a RequireHost handler", http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, "hello "+host.Name)
	}))
	mux.Handle("GET /guarded/secret", secret)
	mux.Handle("POST /guarded/secret", secret)
}

type testSite struct {
	t       *testing.T
	hosts   *Hosts
	handler http.Handler
	clock   time.Time
}

func newTestSite(t *testing.T) *testSite {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	base, _ := url.Parse(origin)
	h, err := New(st, base)
	if err != nil {
		t.Fatal(err)
	}
	ts := &testSite{t: t, hosts: h, clock: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	h.now = func() time.Time { return ts.clock }
	ts.handler, err = site.New(ctx, site.Config{
		Static: fstest.MapFS{"index.html": {Data: []byte("home")}},
		Apps:   []site.App{h, guarded{}},
		Deps:   site.Deps{Store: st, BaseURL: base, Hosts: h, Logger: slog.New(slog.NewTextHandler(t.Output(), nil))},
	})
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// browser is a client of the test site with its own cookies, on the site's origin.
type browser struct {
	site *testSite
	jar  http.CookieJar
	// addr is the client's address, httptest's default when empty.
	addr string
}

func (ts *testSite) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{site: ts, jar: jar}
}

type response struct {
	*http.Response
	body string
}

// do sends a same-origin request, as fetch or a form on the site's pages would.
func (b *browser) do(method, target string, body []byte, header ...string) response {
	b.site.t.Helper()
	req := httptest.NewRequest(method, origin+target, bytes.NewReader(body))
	if b.addr != "" {
		req.RemoteAddr = b.addr
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	for _, c := range b.jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	b.site.handler.ServeHTTP(rec, req)
	res := rec.Result()
	b.jar.SetCookies(req.URL, res.Cookies())
	data, _ := io.ReadAll(res.Body)
	return response{res, string(data)}
}

func (r response) decode(t *testing.T, v any) {
	t.Helper()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %s: %s", r.Request.Method, r.Request.URL, r.Status, r.body)
	}
	if err := json.Unmarshal([]byte(r.body), v); err != nil {
		t.Fatalf("%s: %v", r.body, err)
	}
}

// addHost makes a host with a passkey on a, registered straight through the library.
func (ts *testSite) addHost(name, email string, a *authenticator) site.Host {
	t := ts.t
	t.Helper()
	ctx := context.Background()
	host, err := createHost(ctx, ts.hosts.db, name, email, ts.clock)
	if err != nil {
		t.Fatal(err)
	}
	u, err := ts.hosts.userByID(ctx, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	creation, session, err := ts.hosts.webauthn.BeginRegistration(u)
	if err != nil {
		t.Fatal(err)
	}
	// Round-trip the options through JSON, as the browser sees them.
	data, _ := json.Marshal(creation)
	var options protocol.CredentialCreation
	if err := json.Unmarshal(data, &options); err != nil {
		t.Fatal(err)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(a.create(options))
	if err != nil {
		t.Fatal(err)
	}
	cred, err := ts.hosts.webauthn.CreateCredential(u, *session, parsed)
	if err != nil {
		t.Fatal(err)
	}
	if err := addCredential(ctx, ts.hosts.db, host.ID, cred, ts.clock); err != nil {
		t.Fatal(err)
	}
	return host
}

// signIn signs in with a's passkey through the login endpoints.
func (b *browser) signIn(a *authenticator, next string) response {
	b.site.t.Helper()
	var options protocol.CredentialAssertion
	b.do(http.MethodPost, "/hosts/login/begin", nil).decode(b.site.t, &options)
	finish := "/hosts/login/finish"
	if next != "" {
		finish += "?" + url.Values{"next": {next}}.Encode()
	}
	return b.do(http.MethodPost, finish, a.get(options))
}

func TestLoginWithPasskey(t *testing.T) {
	ts := newTestSite(t)
	a := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", a)
	b := ts.browser()

	page := b.do(http.MethodGet, "/hosts/login?next=/guarded/secret", nil)
	if page.StatusCode != http.StatusOK || !strings.Contains(page.body, "Sign in with a passkey") {
		t.Fatalf("login page: %s\n%s", page.Status, page.body)
	}
	if !strings.Contains(page.body, `data-finish="/hosts/login/finish?next=%2Fguarded%2Fsecret"`) {
		t.Errorf("login page doesn't carry next:\n%s", page.body)
	}

	var done struct{ Redirect string }
	b.signIn(a, "/guarded/secret").decode(t, &done)
	if done.Redirect != "/guarded/secret" {
		t.Errorf("redirect %q", done.Redirect)
	}
	if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusOK || res.body != "hello Grace" {
		t.Errorf("signed in: %s %q", res.Status, res.body)
	}

	// The sign count is kept, and a second sign-in moves it on.
	b.signIn(a, "").decode(t, &done)
	var count int
	if err := ts.hosts.db.QueryRow(`SELECT sign_count FROM hosts_credentials`).Scan(&count); err != nil || count != 2 {
		t.Errorf("sign count %d, %v; want 2", count, err)
	}
	if done.Redirect != defaultNext {
		t.Errorf("redirect without next: %q", done.Redirect)
	}
	if res := b.do(http.MethodGet, "/hosts/login?next=/guarded/secret", nil); res.StatusCode != http.StatusSeeOther ||
		res.Header.Get("Location") != "/guarded/secret" {
		t.Errorf("login page when signed in: %s %s", res.Status, res.Header.Get("Location"))
	}
}

func TestBeginsAreRateLimited(t *testing.T) {
	ts := newTestSite(t)
	link := "/hosts/enroll/" + ts.enroll("Grace", "grace@example.com")
	b := ts.browser()
	ceremonies := func() int { return ts.count(`SELECT count(*) FROM hosts_ceremonies`) }

	// Sign-in and enrolment begins share one limit.
	for i := range beginLimit {
		target := "/hosts/login/begin"
		if i%2 == 1 {
			target = link + "/begin"
		}
		if res := b.do(http.MethodPost, target, nil); res.StatusCode != http.StatusOK {
			t.Fatalf("begin %d (%s): %s %s", i+1, target, res.Status, res.body)
		}
	}
	before := ceremonies()
	for _, target := range []string{"/hosts/login/begin", link + "/begin"} {
		res := b.do(http.MethodPost, target, nil)
		if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
			t.Errorf("%s past the limit: %s, Retry-After %q", target, res.Status, res.Header.Get("Retry-After"))
		}
	}
	if n := ceremonies(); n != before {
		t.Errorf("%d ceremonies after limited begins, want %d", n, before)
	}

	// Another client still gets its options, and finishes aren't limited.
	other := ts.browser()
	other.addr = "203.0.113.9:4000"
	var options protocol.CredentialAssertion
	other.do(http.MethodPost, "/hosts/login/begin", nil).decode(t, &options)
	if res := b.do(http.MethodPost, "/hosts/login/finish", []byte("{}")); res.StatusCode == http.StatusTooManyRequests {
		t.Errorf("finish limited: %s", res.Status)
	}

	// A minute on, the first client may begin again.
	ts.clock = ts.clock.Add(time.Minute)
	if res := b.do(http.MethodPost, "/hosts/login/begin", nil); res.StatusCode != http.StatusOK {
		t.Errorf("begin after a minute: %s", res.Status)
	}
}

func TestLoginRefuses(t *testing.T) {
	ts := newTestSite(t)
	a := newAuthenticator(t, origin)
	ts.addHost("Chris", "chris@example.com", a)

	t.Run("wrong origin", func(t *testing.T) {
		evil := *a
		evil.origin = "https://evil.example"
		b := ts.browser()
		if res := b.signIn(&evil, ""); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("finish: %s %s", res.Status, res.body)
		}
		if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusSeeOther {
			t.Errorf("signed in anyway: %s", res.Status)
		}
	})

	t.Run("unknown passkey", func(t *testing.T) {
		stranger := newAuthenticator(t, origin)
		stranger.userHandle = []byte("nobody")
		if res := ts.browser().signIn(stranger, ""); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("finish: %s %s", res.Status, res.body)
		}
	})

	t.Run("replayed answer", func(t *testing.T) {
		// Synced, so the sign count can't catch the replay: the ceremony must be single-use.
		synced := newAuthenticator(t, origin)
		synced.synced = true
		ts.addHost("Synced", "synced@example.com", synced)
		a := synced
		b := ts.browser()
		var options protocol.CredentialAssertion
		b.do(http.MethodPost, "/hosts/login/begin", nil).decode(t, &options)
		answer := a.get(options)
		// An eavesdropper keeps the ceremony cookie and the answer, and replays both.
		hostsURL := &url.URL{Scheme: "https", Host: "argeros.net", Path: "/hosts/login/finish"}
		ceremonyCookies := b.jar.Cookies(hostsURL)
		if len(ceremonyCookies) == 0 {
			t.Fatal("no ceremony cookie")
		}
		if res := b.do(http.MethodPost, "/hosts/login/finish", answer); res.StatusCode != http.StatusOK {
			t.Fatalf("first finish: %s %s", res.Status, res.body)
		}
		replay := ts.browser()
		replay.jar.SetCookies(hostsURL, ceremonyCookies)
		if res := replay.do(http.MethodPost, "/hosts/login/finish", answer); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("replayed finish: %s", res.Status)
		}
		if res := replay.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusSeeOther {
			t.Errorf("signed in by a replay: %s", res.Status)
		}
	})

	t.Run("sign count going backwards", func(t *testing.T) {
		clone := newAuthenticator(t, origin)
		ts.addHost("Clone", "clone@example.com", clone)
		if res := ts.browser().signIn(clone, ""); res.StatusCode != http.StatusOK {
			t.Fatalf("first sign-in: %s", res.Status)
		}
		clone.count = 0 // a copy of the key that hasn't seen the first sign-in
		b := ts.browser()
		if res := b.signIn(clone, ""); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("cloned sign-in: %s", res.Status)
		}
		if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusSeeOther {
			t.Errorf("signed in by a clone: %s", res.Status)
		}
		var count int
		if err := ts.hosts.db.QueryRow(`SELECT sign_count FROM hosts_credentials WHERE id = ?`, clone.credID).Scan(&count); err != nil || count != 1 {
			t.Errorf("sign count %d, %v; want 1", count, err)
		}
	})

	t.Run("slow answer", func(t *testing.T) {
		b := ts.browser()
		var options protocol.CredentialAssertion
		b.do(http.MethodPost, "/hosts/login/begin", nil).decode(t, &options)
		ts.clock = ts.clock.Add(ceremonyLifetime)
		if res := b.do(http.MethodPost, "/hosts/login/finish", a.get(options)); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("finish: %s", res.Status)
		}
	})
}

func TestRequireHost(t *testing.T) {
	ts := newTestSite(t)
	a := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", a)
	b := ts.browser()

	res := b.do(http.MethodGet, "/guarded/secret?x=1", nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/hosts/login?next=%2Fguarded%2Fsecret%3Fx%3D1" {
		t.Errorf("page without a session: %s, Location %q", res.Status, res.Header.Get("Location"))
	}
	if res := b.do(http.MethodPost, "/guarded/secret", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST without a session: %s", res.Status)
	}
	b.jar.SetCookies(&url.URL{Scheme: "https", Host: "argeros.net"}, []*http.Cookie{{Name: sessionCookie, Value: "made-up"}})
	if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("made-up session: %s", res.Status)
	}

	b.signIn(a, "")
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if res := b.do(method, "/guarded/secret", nil); res.StatusCode != http.StatusOK || res.body != "hello Grace" {
			t.Errorf("%s with a session: %s %q", method, res.Status, res.body)
		}
	}

	ts.clock = ts.clock.Add(SessionLifetime - time.Minute)
	if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusOK {
		t.Errorf("session on its last day: %s", res.Status)
	}
	ts.clock = ts.clock.Add(time.Minute)
	if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("expired session: %s", res.Status)
	}
	var n int
	if err := ts.hosts.db.QueryRow(`SELECT count(*) FROM hosts_sessions`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d sessions left, %v", n, err)
	}
}

func TestSessionCookie(t *testing.T) {
	ts := newTestSite(t)
	a := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", a)
	res := ts.browser().signIn(a, "")
	var c *http.Cookie
	for _, k := range res.Cookies() {
		if k.Name == sessionCookie {
			c = k
		}
	}
	if c == nil {
		t.Fatal("no session cookie")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 30*24*60*60 || c.Path != "/" {
		t.Errorf("session cookie %+v", c)
	}
}

func TestNextStaysOnTheSite(t *testing.T) {
	for next, want := range map[string]string{
		"/guarded/secret?x=1":  "/guarded/secret?x=1",
		"/":                    "/",
		"https://evil.example": "",
		"//evil.example/path":  "",
		"/\\evil.example":      "",
		"evil.example":         "",
		"javascript:alert(1)":  "",
		"/ok\r\nSet-Cookie: x": "",
		"":                     "",
	} {
		if got := safeNext(next); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", next, got, want)
		}
	}

	ts := newTestSite(t)
	a := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", a)
	b := ts.browser()
	if page := b.do(http.MethodGet, "/hosts/login?next=https://evil.example", nil); strings.Contains(page.body, "evil") {
		t.Errorf("login page carries next=https://evil.example:\n%s", page.body)
	}
	var done struct{ Redirect string }
	b.signIn(a, "https://evil.example").decode(t, &done)
	if done.Redirect != defaultNext {
		t.Errorf("redirect %q, want %s", done.Redirect, defaultNext)
	}
	if res := b.do(http.MethodGet, "/hosts/login?next=https://evil.example", nil); res.Header.Get("Location") != defaultNext {
		t.Errorf("signed-in login page sends to %q", res.Header.Get("Location"))
	}
}

func TestCrossOriginPostsRefused(t *testing.T) {
	ts := newTestSite(t)
	a := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", a)
	b := ts.browser()
	b.signIn(a, "")

	for _, header := range [][]string{
		{"Origin", "https://evil.example", "Sec-Fetch-Site", ""},
		{"Sec-Fetch-Site", "cross-site", "Origin", ""},
	} {
		for _, path := range []string{"/guarded/secret", "/hosts/logout", "/hosts/login/begin"} {
			if res := b.do(http.MethodPost, path, nil, header...); res.StatusCode != http.StatusForbidden {
				t.Errorf("POST %s with %q: %s", path, header, res.Status)
			}
		}
	}
	if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusOK {
		t.Errorf("still signed in after refused posts: %s", res.Status)
	}
}

func TestLogout(t *testing.T) {
	ts := newTestSite(t)
	a := newAuthenticator(t, origin)
	ts.addHost("Grace", "grace@example.com", a)
	b := ts.browser()
	b.signIn(a, "")
	stolen := b.jar.Cookies(&url.URL{Scheme: "https", Host: "argeros.net", Path: "/"})

	res := b.do(http.MethodPost, "/hosts/logout", nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Errorf("logout: %s %s", res.Status, res.Header.Get("Location"))
	}
	if res := b.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("after logout: %s", res.Status)
	}
	// The session is gone from the store, not just the browser.
	again := ts.browser()
	again.jar.SetCookies(&url.URL{Scheme: "https", Host: "argeros.net"}, stolen)
	if res := again.do(http.MethodGet, "/guarded/secret", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("old cookie after logout: %s", res.Status)
	}
}

func TestServesScript(t *testing.T) {
	ts := newTestSite(t)
	res := ts.browser().do(http.MethodGet, "/hosts/static/hosts.js", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("hosts.js: %s %s", res.Status, res.Header.Get("Content-Type"))
	}
}
