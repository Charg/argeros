package main

import (
	"bytes"
	"image/color"
	"slices"
	"strings"
	"testing"
)

// lint finds a lone pixel and an orphan, and leaves a clean block alone.
func TestLint(t *testing.T) {
	c := NewCanvas(12, 8)
	red, blue := hex("#d0433a"), hex("#3a5ad0")
	c.Set(1, 1, red) // lone
	for y := 3; y <= 5; y++ {
		for x := 6; x <= 8; x++ {
			c.Set(x, y, blue) // a clean 3x3 block
		}
	}
	c.Set(9, 6, red) // an orphan: touches the block's corner, shares no colour
	got := lint(c)
	want := []Stray{{1, 1, strayLone}, {9, 6, strayOrphan}}
	if !slices.Equal(got, want) {
		t.Errorf("lint = %v, want %v", got, want)
	}
	if got := lint(NewCanvas(3, 3)); len(got) != 0 {
		t.Errorf("lint of an empty canvas = %v, want nothing", got)
	}
	c = NewCanvas(2, 1)
	c.Set(0, 0, color.RGBA{R: 1, A: 255})
	c.Set(1, 0, color.RGBA{R: 1, A: 255})
	if got := lint(c); len(got) != 0 {
		t.Errorf("lint of a two-pixel run = %v, want nothing", got)
	}
}

// The -lint report names a layer or prop, day or night, and the pixel, then counts them.
func TestLintReport(t *testing.T) {
	var b bytes.Buffer
	if err := lintReport(&b, 9.5); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	last := lines[len(lines)-1]
	if !strings.HasSuffix(last, " stray pixels") {
		t.Fatalf("the report ends %q, not a count", last)
	}
	for _, l := range lines[:len(lines)-1] {
		f := strings.Fields(l)
		if len(f) != 4 || (f[1] != "day" && f[1] != "night") || !strings.Contains(f[2], ",") || (f[3] != strayLone && f[3] != strayOrphan) {
			t.Errorf("malformed report line %q", l)
		}
	}
}
