package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func decode(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// -grid adds the ruler margins and draws a line between art pixels.
func TestGridPreview(t *testing.T) {
	const s = 4
	c := scenePreview(9.5, false, false)
	plain, err := view{Scale: s}.render(c)
	if err != nil {
		t.Fatal(err)
	}
	grid, err := view{Scale: s, Grid: true}.render(c)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := grid.Bounds().Size(), plain.Bounds().Size().Add(image.Pt(rulerLeft, rulerTop)); got != want {
		t.Fatalf("the grid preview is %v, want %v (the plain one plus the rulers)", got, want)
	}
	// Art pixel (13, 7) is the block from (13*s, 7*s) in the plain preview; in the grid one its
	// top-left column is a grid line and the pixel beside it is the art.
	x, y := rulerLeft+13*s, rulerTop+7*s
	if line, art := grid.RGBAAt(x, y+1), grid.RGBAAt(x+1, y+1); line == art {
		t.Errorf("the grid line at (%d, %d) is the art's colour %v", x, y+1, art)
	}
	if art, was := grid.RGBAAt(x+1, y+1), plain.RGBAAt(13*s+1, 7*s+1); art != was {
		t.Errorf("the art beside the grid line is %v, want %v", art, was)
	}
}

// -region crops to art pixels before enlarging.
func TestRegionPreview(t *testing.T) {
	const s = 3
	region, err := parseRegion("40,20,30,25")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, grid := range []bool{false, true} {
		path := filepath.Join(dir, "region.png")
		if err := run(dir, path, 9.5, false, false, view{Scale: s, Grid: grid, Region: region}); err != nil {
			t.Fatal(err)
		}
		want := image.Pt(30*s, 25*s)
		if grid {
			want = want.Add(image.Pt(rulerLeft, rulerTop))
		}
		if got := decode(t, path).Bounds().Size(); got != want {
			t.Errorf("with grid %v the region preview is %v, want %v", grid, got, want)
		}
	}
	// The region's art is the scene's: its top-left pixel is the scene's (40, 20).
	img, err := view{Scale: 1, Region: region}.render(scenePreview(9.5, false, false))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := img.RGBAAt(0, 0), scenePreview(9.5, false, false).At(40, 20); got != want {
		t.Errorf("the region starts with %v, want the scene's (40, 20), %v", got, want)
	}
}

func TestParseRegion(t *testing.T) {
	for _, bad := range []string{"1,2,3", "1,2,3,4,5", "a,2,3,4", "1,2,0,4", "1,2,3,-4"} {
		if _, err := parseRegion(bad); err == nil {
			t.Errorf("parseRegion(%q) is no error", bad)
		}
	}
	if r, err := parseRegion("1,2,3,4"); err != nil || r != image.Rect(1, 2, 4, 6) {
		t.Errorf("parseRegion(\"1,2,3,4\") = %v, %v", r, err)
	}
	if _, err := (view{Scale: 1, Region: image.Rect(190, 0, 210, 10)}).render(NewCanvas(roomW, roomH)); err == nil {
		t.Error("a region off the canvas is no error")
	}
}
