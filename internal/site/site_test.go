package site

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"argeros.net"
	"argeros.net/internal/store"
)

func newTestHandler(t *testing.T, apps ...App) http.Handler {
	t.Helper()
	trusted, err := ParsePrefixes("10.42.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(context.Background(), Config{Static: argeros.Static, Apps: apps, TrustedProxies: trusted})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(t *testing.T, h http.Handler, method, target string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

func checkSecurityHeaders(t *testing.T, res *http.Response) {
	t.Helper()
	want := map[string]string{
		"Content-Security-Policy": ContentSecurityPolicy,
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "same-origin",
	}
	for k, v := range want {
		if got := res.Header.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	csp := res.Header.Get("Content-Security-Policy")
	for _, d := range []string{"script-src 'self'", "style-src 'self'", "img-src 'self'"} {
		if !strings.Contains(csp, d) {
			t.Errorf("CSP %q lacks %q", csp, d)
		}
	}
}

func TestServesHomePage(t *testing.T) {
	h := newTestHandler(t)
	index, _ := argeros.Static.ReadFile("index.html")
	css, _ := argeros.Static.ReadFile("assets/site.css")

	for _, tc := range []struct {
		path, body, contentType string
	}{
		{"/", string(index), "text/html; charset=utf-8"},
		{"/assets/site.css", string(css), "text/css; charset=utf-8"},
	} {
		res, body := get(t, h, http.MethodGet, tc.path)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %s", tc.path, res.Status)
		}
		if body != tc.body {
			t.Errorf("GET %s: body differs from the embedded file", tc.path)
		}
		if got := res.Header.Get("Content-Type"); got != tc.contentType {
			t.Errorf("GET %s: Content-Type %q, want %q", tc.path, got, tc.contentType)
		}
		checkSecurityHeaders(t, res)
	}
}

func TestStaticRefusesListingsAndWrites(t *testing.T) {
	h := newTestHandler(t)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/assets/", http.StatusNotFound},
		{http.MethodGet, "/assets/scene/", http.StatusNotFound},
		{http.MethodGet, "/nope.html", http.StatusNotFound},
		{http.MethodPost, "/", http.StatusMethodNotAllowed},
	} {
		res, _ := get(t, h, tc.method, tc.path)
		if res.StatusCode != tc.status {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, res.StatusCode, tc.status)
		}
		checkSecurityHeaders(t, res)
	}
}

type stubApp struct{ deps Deps }

func (*stubApp) Name() string   { return "stub" }
func (*stubApp) Prefix() string { return "/stub/" }
func (a *stubApp) Register(mux *http.ServeMux, deps Deps) {
	a.deps = deps
	mux.HandleFunc("GET /stub/hello", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from stub")
	})
	// Outside the prefix: never reached.
	mux.HandleFunc("GET /escape", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "escaped")
	})
}

func TestMountsApps(t *testing.T) {
	app := &stubApp{}
	h := newTestHandler(t, app)

	res, body := get(t, h, http.MethodGet, "/stub/hello")
	if res.StatusCode != http.StatusOK || body != "hello from stub" {
		t.Errorf("GET /stub/hello: %s %q", res.Status, body)
	}
	checkSecurityHeaders(t, res)

	if res, _ := get(t, h, http.MethodGet, "/stub/other"); res.StatusCode != http.StatusNotFound {
		t.Errorf("GET /stub/other: %s, want 404", res.Status)
	}
	if res, body := get(t, h, http.MethodGet, "/escape"); body == "escaped" {
		t.Errorf("GET /escape reached the app: %s", res.Status)
	}
	if res, _ := get(t, h, http.MethodGet, "/"); res.StatusCode != http.StatusOK {
		t.Errorf("GET / with an app mounted: %s", res.Status)
	}
	if app.deps.Logger == nil {
		t.Error("app got no logger")
	}
}

type namedApp struct{ name, prefix string }

func (a namedApp) Name() string                { return a.name }
func (a namedApp) Prefix() string              { return a.prefix }
func (namedApp) Register(*http.ServeMux, Deps) {}

func TestRejectsBadApps(t *testing.T) {
	for _, apps := range [][]App{
		{namedApp{"Bad-Name", "/bad/"}},
		{namedApp{"noslash", "/noslash"}},
		{namedApp{"root", "/"}},
		{namedApp{"dots", "/a/../b/"}},
		{namedApp{"twice", "/a/"}, namedApp{"twice", "/b/"}},
		{namedApp{"a", "/same/"}, namedApp{"b", "/same/"}},
	} {
		if _, err := New(context.Background(), Config{Static: argeros.Static, Apps: apps}); err == nil {
			t.Errorf("New accepted %v", apps)
		}
	}
}

func TestClientIP(t *testing.T) {
	trusted, err := ParsePrefixes("10.42.0.0/16, 192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	var got netip.Addr
	h, err := New(context.Background(), Config{Static: argeros.Static, TrustedProxies: trusted, Apps: []App{ipApp{&got}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, peer, xff, want string
	}{
		{"untrusted peer, header ignored", "203.0.113.9:4000", "198.51.100.7", "203.0.113.9"},
		{"trusted peer, no header", "10.42.1.5:4000", "", "10.42.1.5"},
		{"trusted peer", "10.42.1.5:4000", "198.51.100.7", "198.51.100.7"},
		{"spoofed left hops ignored", "10.42.1.5:4000", "1.1.1.1, 198.51.100.7", "198.51.100.7"},
		{"chain of trusted proxies", "10.42.1.5:4000", "198.51.100.7, 192.0.2.1, 10.42.0.9", "198.51.100.7"},
		{"garbage stops the walk", "10.42.1.5:4000", "198.51.100.7, nonsense", "10.42.1.5"},
		{"ipv6 client", "10.42.1.5:4000", "2001:db8::1", "2001:db8::1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/ip/", nil)
			req.RemoteAddr = tc.peer
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			h.ServeHTTP(httptest.NewRecorder(), req)
			if got.String() != tc.want {
				t.Errorf("ClientIP = %s, want %s", got, tc.want)
			}
		})
	}
}

type ipApp struct{ got *netip.Addr }

func (ipApp) Name() string   { return "ip" }
func (ipApp) Prefix() string { return "/ip/" }
func (a ipApp) Register(mux *http.ServeMux, _ Deps) {
	mux.HandleFunc("/ip/", func(_ http.ResponseWriter, r *http.Request) { *a.got = ClientIP(r) })
}

func TestHealth(t *testing.T) {
	res, body := get(t, Health(), http.MethodGet, "/healthz")
	if res.StatusCode != http.StatusOK || body != "ok\n" {
		t.Errorf("GET /healthz: %s %q", res.Status, body)
	}
}

type tableApp struct{ namedApp }

func (tableApp) Migrations() []string {
	return []string{`CREATE TABLE tables_things (x)`, `INSERT INTO tables_things VALUES (1)`}
}

func TestMigratesApps(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	app := tableApp{namedApp{"tables", "/tables/"}}
	for range 2 {
		if _, err := New(ctx, Config{Static: argeros.Static, Apps: []App{app}, Deps: Deps{Store: s}}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.QueryRow(`SELECT count(*) FROM tables_things`).Scan(&n); err != nil || n != 1 {
		t.Errorf("rows %d, %v", n, err)
	}
	if _, err := New(ctx, Config{Static: argeros.Static, Apps: []App{app}}); err == nil {
		t.Error("New migrated an app without a store")
	}
}
