package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The committed assets must be exactly what the code draws, and nothing more.
func TestAssetsUpToDate(t *testing.T) {
	dir := t.TempDir()
	if err := run(dir, "", 0, false, false, 1); err != nil {
		t.Fatal(err)
	}
	drawn, committed := names(t, dir), names(t, filepath.Join("..", "..", "assets", "scene"))
	if !slices.Equal(drawn, committed) {
		t.Fatalf("assets/scene holds %v but the code draws %v: run just scene", committed, drawn)
	}
	for _, name := range drawn {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("..", "..", "assets", "scene", name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("assets/scene/%s is stale: run just scene", name)
		}
	}
}

// Every layer needs an element on the page, in the same order: later layers draw over earlier ones.
func TestPageHasEveryLayer(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, l := range layers {
		i := strings.Index(string(page), `class="layer `+l.Name+` `)
		if i < 0 {
			i = strings.Index(string(page), `class="layer `+l.Name+`"`)
		}
		if i < 0 {
			t.Errorf("index.html has no element for the %s layer", l.Name)
			continue
		}
		if i < last {
			t.Errorf("index.html has the %s layer out of order", l.Name)
		}
		last = i
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
