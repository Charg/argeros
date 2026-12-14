package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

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
}

func TestParseFlagsRejects(t *testing.T) {
	for _, args := range [][]string{
		{"-base-url", "argeros.net"},
		{"-base-url", "https://argeros.net/sub"},
		{"-trusted-proxies", "10.0.0.0/8,nope"},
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
	_, st, err := newHandler(context.Background(), c, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := os.Stat(filepath.Join(data, store.FileName)); err != nil {
		t.Errorf("no database in -data: %v", err)
	}
	if v, err := st.Version(context.Background(), "hosts"); err != nil || v != len(hosts.Migrations) {
		t.Errorf("hosts at version %d (%v), want %d", v, err, len(hosts.Migrations))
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
