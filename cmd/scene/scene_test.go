package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The committed assets must be exactly what the code draws, and nothing more.
func TestAssetsUpToDate(t *testing.T) {
	dir := t.TempDir()
	if err := run(dir, "", 0, false, false, view{Scale: 1}); err != nil {
		t.Fatal(err)
	}
	sameFiles(t, dir, "assets/scene")
}

// So must the events props.
func TestPropsUpToDate(t *testing.T) {
	dir := t.TempDir()
	if err := writeProps(dir); err != nil {
		t.Fatal(err)
	}
	sameFiles(t, dir, "internal/events/static/pixel")
}

// pixel.css sizes every prop and switches each to its night PNG when the visitor's OS is dark.
func TestPixelCSS(t *testing.T) {
	dir := t.TempDir()
	if err := writeProps(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "pixel.css"))
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, want := range []string{
		"DO NOT EDIT",
		".px {\n  width: calc(var(--w) * var(--px, 3px));\n  height: calc(var(--h) * var(--px, 3px));\n  background-size: 100% 100%;\n  image-rendering: pixelated;\n}",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("pixel.css has no %q", want)
		}
	}
	for _, p := range props {
		for _, a := range p.Areas {
			want := fmt.Sprintf("--%[1]s-x: %[2]d;\n  --%[1]s-y: %[3]d;\n  --%[1]s-w: %[4]d;\n  --%[1]s-h: %[5]d;\n",
				a.Name, a.R.Min.X, a.R.Min.Y, a.R.Dx(), a.R.Dy())
			if !strings.Contains(css, want) {
				t.Errorf("pixel.css doesn't place .px-%s's %s area at %v", p.Name, a.Name, a.R)
			}
		}
	}
	_, dark, ok := strings.Cut(css, "@media (prefers-color-scheme: dark)")
	if !ok {
		t.Fatal("pixel.css has no prefers-color-scheme: dark rules")
	}
	for _, p := range props {
		c := p.Draw()
		_, rule, ok := strings.Cut(css, "\n.px-"+p.Name+" {\n")
		rule, _, _ = strings.Cut(rule, "}")
		if !ok {
			t.Errorf("pixel.css has no .px-%s rule", p.Name)
			continue
		}
		for _, want := range []string{
			fmt.Sprintf("  --w: %d;\n", c.W),
			fmt.Sprintf("  --h: %d;\n", c.H),
			`  background-image: url("` + p.Name + `.png");`,
		} {
			if !strings.Contains(rule, want) {
				t.Errorf(".px-%s has no %q", p.Name, want)
			}
		}
		if !strings.Contains(dark, ".px-"+p.Name+` { background-image: url("`+p.Name+`-night.png"); }`) {
			t.Errorf("pixel.css doesn't switch .px-%s to %s-night.png in the dark", p.Name, p.Name)
		}
	}
}

// The areas the page lays text over hold nothing but their clear colours, by day and by night: no
// outline, ring, curl or gap.
func TestAreasAreClear(t *testing.T) {
	for _, p := range props {
		day, night := p.Draw(), p.night()
		for _, a := range p.Areas {
			if a.R.Empty() || !a.R.In(image.Rect(0, 0, day.W, day.H)) {
				t.Errorf("%s's %s area %v is empty or off the prop", p.Name, a.Name, a.R)
				continue
			}
			for y := a.R.Min.Y; y < a.R.Max.Y; y++ {
				for x := a.R.Min.X; x < a.R.Max.X; x++ {
					if !slices.Contains(a.Clear, day.At(x, y)) {
						t.Errorf("%s's %s area has %v at (%d, %d) by day", p.Name, a.Name, day.At(x, y), x, y)
					}
					if night.At(x, y).A != 255 {
						t.Errorf("%s's %s area is see-through at (%d, %d) by night", p.Name, a.Name, x, y)
					}
				}
			}
		}
	}
}

// -props-preview lays every prop out, day above night.
func TestPropsPreview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "props.png")
	if err := propsPreview(path, view{Scale: 2}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	w, h := 0, 0
	for _, p := range props {
		c := p.Draw()
		w += c.W
		h = max(h, c.H)
	}
	if b := img.Bounds(); b.Dx() < 2*w || b.Dy() < 2*2*h {
		t.Errorf("the preview is %v, too small for every prop day and night at scale 2", b.Size())
	}
}

// sameFiles fails unless the repo's dir (from its root) holds exactly the files drawn into drawn.
func sameFiles(t *testing.T, drawn, dir string) {
	t.Helper()
	committed := filepath.Join("..", "..", filepath.FromSlash(dir))
	want, have := names(t, drawn), names(t, committed)
	if !slices.Equal(want, have) {
		t.Fatalf("%s holds %v but the code draws %v: run just scene", dir, have, want)
	}
	for _, name := range want {
		got, err := os.ReadFile(filepath.Join(drawn, name))
		if err != nil {
			t.Fatal(err)
		}
		was, err := os.ReadFile(filepath.Join(committed, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(was) {
			t.Errorf("%s/%s is stale: run just scene", dir, name)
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
