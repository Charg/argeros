package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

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
	_, st, err := newHandler(context.Background(), c, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := os.Stat(filepath.Join(data, store.FileName)); err != nil {
		t.Errorf("no database in -data: %v", err)
	}
}
