package main

import (
	"io"
	"testing"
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
	c, err := parseFlags([]string{"-base-url", "https://argeros.net/"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.baseURL.String() != "https://argeros.net" {
		t.Errorf("base URL %s", c.baseURL)
	}
	if _, err := newHandler(c, nil); err != nil {
		t.Fatal(err)
	}
}
