package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The GIFs must fit a 256-colour palette, and the committed assets must match the code.
func TestAssetsUpToDate(t *testing.T) {
	dir := t.TempDir()
	if err := run(dir, "", 0, 1); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"room.gif", "chris.gif", "grace.gif", "milk.gif", "coffee.gif", "scene.css"} {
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
