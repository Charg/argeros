package site

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// RateLimit allows each client, told apart by ClientIP, at most n requests in a fixed window of
// per. It is in memory, which is enough for a single replica, and safe for concurrent use. Wrap a
// public endpoint that writes in Handler. Make it with NewRateLimit.
type RateLimit struct {
	// Now is its clock, time.Now by default. Set it, for tests, before the first request.
	Now func() time.Time

	n   int
	per time.Duration

	mu        sync.Mutex
	clients   map[netip.Addr]*rateWindow
	lastPrune time.Time
}

type rateWindow struct {
	start time.Time
	count int
}

// NewRateLimit allows at most n requests per per from one client IP.
func NewRateLimit(n int, per time.Duration) *RateLimit {
	return &RateLimit{Now: time.Now, n: n, per: per, clients: map[netip.Addr]*rateWindow{}}
}

// Allow counts a request from ip and reports whether it is within the limit; when it isn't, wait
// is how long until it would be.
func (l *RateLimit) Allow(ip netip.Addr) (ok bool, wait time.Duration) {
	now := l.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	// Clients idle for a whole window have nothing left to count: drop them, at most once a window.
	if now.Sub(l.lastPrune) >= l.per {
		for addr, w := range l.clients {
			if now.Sub(w.start) >= l.per {
				delete(l.clients, addr)
			}
		}
		l.lastPrune = now
	}
	w := l.clients[ip]
	if w == nil || now.Sub(w.start) >= l.per {
		w = &rateWindow{start: now}
		l.clients[ip] = w
	}
	if w.count >= l.n {
		return false, w.start.Add(l.per).Sub(now)
	}
	w.count++
	return true, 0
}

// Handler passes requests within the limit to next and answers the rest with 429 Too Many
// Requests and a Retry-After header.
func (l *RateLimit) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, wait := l.Allow(ClientIP(r))
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
			http.Error(w, "too many attempts, try again in a minute", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientCount is how many clients the limiter remembers.
func (l *RateLimit) clientCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.clients)
}
