package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"argeros.net/internal/events"
	"argeros.net/internal/hosts"
	"argeros.net/internal/mail"
	"argeros.net/internal/store"
)

func TestParseFlagsDefaults(t *testing.T) {
	c, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.addr != ":8080" || c.healthAddr != ":8081" || c.dataDir != "./data" {
		t.Errorf("defaults: %+v", c)
	}
	if c.baseURL.String() != "http://localhost:8080" {
		t.Errorf("base URL %s", c.baseURL)
	}
	if len(c.trustedProxies) != 1 || c.trustedProxies[0].String() != "10.42.0.0/16" {
		t.Errorf("trusted proxies %v", c.trustedProxies)
	}
	if c.location != time.Local {
		t.Errorf("time zone %v, want the local zone", c.location)
	}
	c, err = parseFlags([]string{"-tz", "Europe/Copenhagen"}, io.Discard)
	if err != nil || c.location.String() != "Europe/Copenhagen" {
		t.Errorf("-tz Europe/Copenhagen: %v, %v", c.location, err)
	}
}

func TestParseFlagsRejects(t *testing.T) {
	for _, args := range [][]string{
		{"-base-url", "argeros.net"},
		{"-base-url", "https://argeros.net/sub"},
		{"-trusted-proxies", "10.0.0.0/8,nope"},
		{"-tz", "Mars/Olympus_Mons"},
		{"stray"},
	} {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Errorf("parseFlags(%q) accepted", args)
		}
	}
}

func TestNewHandler(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	c, err := parseFlags([]string{"-base-url", "https://argeros.net/", "-data", data}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.baseURL.String() != "https://argeros.net" {
		t.Errorf("base URL %s", c.baseURL)
	}
	h, st, _, err := newHandler(context.Background(), c, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := os.Stat(filepath.Join(data, store.FileName)); err != nil {
		t.Errorf("no database in -data: %v", err)
	}
	hs, err := hosts.New(st, c.baseURL)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := st.Version(context.Background(), hs.Name()); err != nil || v != len(hs.Migrations()) {
		t.Errorf("hosts at version %d (%v), want %d", v, err, len(hs.Migrations()))
	}
	ev := events.New()
	if v, err := st.Version(context.Background(), ev.Name()); err != nil || v != len(ev.Migrations()) {
		t.Errorf("events at version %d (%v), want %d", v, err, len(ev.Migrations()))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/events/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET /events/: %d", rec.Code)
	}
}

func TestEnrollHost(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	var out, errOut strings.Builder
	args := []string{"-data", data, "-base-url", "https://argeros.net", "-name", "Grace", "-email", "grace@example.com"}
	if err := enrollHost(ctx, args, &out, &errOut); err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	link := strings.TrimSpace(out.String())
	token, ok := strings.CutPrefix(link, "https://argeros.net/hosts/enroll/")
	if !ok || token == "" || strings.Contains(token, "/") {
		t.Fatalf("printed %q, want one enrolment link", out.String())
	}

	// The server then serves the link.
	c, err := parseFlags([]string{"-base-url", "https://argeros.net", "-data", data}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	h, st, _, err := newHandler(ctx, c, nil, slog.New(slog.NewJSONHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, link, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Welcome, Grace") {
		t.Errorf("GET %s: %d\n%s", link, rec.Code, rec.Body.String())
	}
	begin := httptest.NewRequest(http.MethodPost, link+"/begin", nil)
	begin.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, begin)
	if rec.Code != http.StatusOK {
		t.Errorf("POST %s/begin: %d %s", link, rec.Code, rec.Body.String())
	}
	// Anyone who reads the logs could otherwise use the link.
	if strings.Contains(log.String(), token) {
		t.Errorf("the enrolment token is in the log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "/hosts/enroll/{token}") {
		t.Errorf("the log doesn't show the enrolment route:\n%s", log.String())
	}

	for _, bad := range [][]string{
		{"-data", data, "-name", "Grace"},
		{"-data", data, "-email", "grace@example.com"},
		{"-data", data, "-base-url", "argeros.net", "-name", "Grace", "-email", "grace@example.com"},
	} {
		if err := enrollHost(ctx, bad, io.Discard, io.Discard); err == nil {
			t.Errorf("enroll-host %q accepted", bad)
		}
	}
}

func TestNewMailerLogsWithoutSMTPHost(t *testing.T) {
	m, err := newMailer(func(string) string { return "" }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*mail.Log); !ok {
		t.Errorf("got %T, want *mail.Log", m)
	}
	m, err = newMailer(func(k string) string {
		return map[string]string{"SMTP_HOST": "smtp.protonmail.ch", "MAIL_FROM": "events@argeros.net"}[k]
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*mail.SMTP); !ok {
		t.Errorf("got %T, want *mail.SMTP", m)
	}
}
