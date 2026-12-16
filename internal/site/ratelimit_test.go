package site

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync"
	"testing"
	"time"

	argeros "argeros.net"
)

// limitedApp serves /limited/ behind a RateLimit.
type limitedApp struct{ limit *RateLimit }

func (limitedApp) Name() string   { return "limited" }
func (limitedApp) Prefix() string { return "/limited/" }
func (a limitedApp) Register(mux *http.ServeMux, _ Deps) {
	mux.Handle("POST /limited/", a.limit.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
}

type limitSite struct {
	t       *testing.T
	limit   *RateLimit
	clock   time.Time
	handler http.Handler
}

func newLimitSite(t *testing.T, n int, per time.Duration, trusted string) *limitSite {
	t.Helper()
	ls := &limitSite{t: t, limit: NewRateLimit(n, per), clock: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	ls.limit.Now = func() time.Time { return ls.clock }
	prefixes, err := ParsePrefixes(trusted)
	if err != nil {
		t.Fatal(err)
	}
	ls.handler, err = New(context.Background(), Config{Static: argeros.Static, TrustedProxies: prefixes, Apps: []App{limitedApp{ls.limit}}})
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

func (ls *limitSite) post(peer, xff string) *http.Response {
	ls.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/limited/", nil)
	req.RemoteAddr = peer
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	rec := httptest.NewRecorder()
	ls.handler.ServeHTTP(rec, req)
	return rec.Result()
}

func TestRateLimit(t *testing.T) {
	ls := newLimitSite(t, 3, time.Minute, "")
	const a, b = "203.0.113.9:4000", "198.51.100.7:4000"
	for i := range 3 {
		if res := ls.post(a, ""); res.StatusCode != http.StatusNoContent {
			t.Fatalf("request %d: %s", i+1, res.Status)
		}
	}
	ls.clock = ls.clock.Add(20 * time.Second)
	res := ls.post(a, "")
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %s", res.Status)
	}
	if got := res.Header.Get("Retry-After"); got != "40" {
		t.Errorf("Retry-After %q, want 40", got)
	}
	if res := ls.post(b, ""); res.StatusCode != http.StatusNoContent {
		t.Errorf("another client: %s", res.Status)
	}
	ls.clock = ls.clock.Add(40 * time.Second)
	if res := ls.post(a, ""); res.StatusCode != http.StatusNoContent {
		t.Errorf("after the window: %s", res.Status)
	}
}

func TestRateLimitBehindProxy(t *testing.T) {
	ls := newLimitSite(t, 1, time.Minute, "10.42.0.0/16")
	const proxy = "10.42.1.5:4000"
	if res := ls.post(proxy, "203.0.113.9"); res.StatusCode != http.StatusNoContent {
		t.Fatalf("first client: %s", res.Status)
	}
	if res := ls.post(proxy, "203.0.113.9"); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("first client again: %s", res.Status)
	}
	if res := ls.post(proxy, "198.51.100.7"); res.StatusCode != http.StatusNoContent {
		t.Errorf("second client through the same proxy: %s", res.Status)
	}
}

func TestRateLimitForgetsIdleClients(t *testing.T) {
	ls := newLimitSite(t, 1, time.Minute, "")
	for i := range 100 {
		ls.post(fmt.Sprintf("203.0.113.%d:4000", i), "")
	}
	if n := ls.limit.clientCount(); n != 100 {
		t.Fatalf("%d clients remembered, want 100", n)
	}
	ls.clock = ls.clock.Add(30 * time.Second)
	ls.post("198.51.100.1:4000", "")
	if n := ls.limit.clientCount(); n != 101 {
		t.Errorf("%d clients remembered within the window, want 101", n)
	}
	ls.clock = ls.clock.Add(31 * time.Second)
	ls.post("198.51.100.7:4000", "")
	// The first hundred have been idle for a window; the one from 30s in hasn't.
	if n := ls.limit.clientCount(); n != 2 {
		t.Errorf("%d clients remembered after a window, want 2", n)
	}
}

func TestRateLimitConcurrent(t *testing.T) {
	l := NewRateLimit(50, time.Minute)
	h := l.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed := map[string]int{}
	for i := range 8 {
		ip := "203.0.113." + strconv.Itoa(i%2)
		wg.Go(func() {
			for range 40 {
				req := httptest.NewRequest(http.MethodPost, "/", nil)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req.WithContext(context.WithValue(req.Context(), clientIPKey{}, netip.MustParseAddr(ip))))
				if rec.Code == http.StatusNoContent {
					mu.Lock()
					passed[ip]++
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	for ip, n := range passed {
		if n != 50 {
			t.Errorf("%s: %d passed, want 50", ip, n)
		}
	}
}
