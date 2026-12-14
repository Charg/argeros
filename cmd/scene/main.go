// Command scene draws the home page's pixel-art scene: the room (room.gif, with clouds drifting
// past the window) and three animated sprites that the page layers over it, plus scene.css, which
// places them.
//
//	go run ./cmd/scene -out assets/scene
//	go run ./cmd/scene -out assets/scene -preview preview.png -frame 16
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Sprite is a character the page layers over the room at (X, Y), bobbing gently.
type Sprite struct {
	Name      string
	X, Y      int
	Frames    int
	Delay     int // hundredths of a second per frame
	Draw      func(frame int) *Canvas
	BobPeriod float64 // seconds for one bob up and down; 0 keeps it still
	BobDelay  float64
	// Label is the name on the plate drawn under the character, centred on LabelX; "" for none.
	Label  string
	LabelX int
}

// Frame is one frame of the sprite with its nameplate underneath.
func (s Sprite) Frame(i int) *Canvas {
	art := s.Draw(i)
	if s.Label == "" {
		return art
	}
	c := NewCanvas(art.W, art.H+plateH)
	c.Over(art, 0, 0)
	c.Nameplate(s.Label, s.LabelX, art.H)
	return c
}

var sprites = []Sprite{
	{Name: "chris", X: 16, Y: 40, Frames: 24, Delay: 20, Draw: Chris, BobPeriod: 3.2, BobDelay: 0, Label: "CHRIS", LabelX: 14},
	{Name: "coffee", X: 39, Y: 49, Frames: 8, Delay: 20, Draw: Coffee},
	{Name: "grace", X: 84, Y: 48, Frames: 30, Delay: 20, Draw: Grace, BobPeriod: 4, BobDelay: 1.3, Label: "GRACE", LabelX: 14},
	{Name: "milk", X: 145, Y: 77, Frames: 16, Delay: 15, Draw: Milk, BobPeriod: 2.4, BobDelay: 0.6, Label: "MILK", LabelX: 13},
}

// The clouds take one frame per pixel to cross the window.
const roomFrames, roomDelay = glassW, 40

func main() {
	out := flag.String("out", "assets/scene", "directory to write the GIFs and scene.css into")
	preview := flag.String("preview", "", "also write a PNG of the whole scene at one frame, for checking the art")
	frame := flag.Int("frame", 0, "the frame -preview shows")
	scale := flag.Int("scale", 4, "how much -preview enlarges the scene")
	flag.Parse()

	if err := run(*out, *preview, *frame, *scale); err != nil {
		log.Fatal(err)
	}
}

func run(out, preview string, frame, scale int) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	room := make([]*Canvas, roomFrames)
	for i := range room {
		room[i] = Room(i)
	}
	if err := writeGIF(filepath.Join(out, "room.gif"), room, roomDelay, false); err != nil {
		return err
	}
	for _, s := range sprites {
		frames := make([]*Canvas, s.Frames)
		for i := range frames {
			frames[i] = s.Frame(i)
		}
		if err := writeGIF(filepath.Join(out, s.Name+".gif"), frames, s.Delay, true); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(out, "scene.css"), []byte(css()), 0o644); err != nil {
		return err
	}
	if preview == "" {
		return nil
	}
	scene := Room(frame % roomFrames)
	for _, s := range sprites {
		scene.Over(s.Frame(frame%s.Frames), s.X, s.Y)
	}
	return writePNG(preview, scene, scale)
}

// writeGIF encodes frames as a looping GIF. Sprites are transparent, so each frame replaces the
// last; the room's later frames hold only the window, where the clouds move.
func writeGIF(path string, frames []*Canvas, delay int, transparent bool) error {
	pal := color.Palette{}
	if transparent {
		pal = append(pal, color.RGBA{})
	}
	seen := map[color.RGBA]bool{{}: transparent}
	for _, f := range frames {
		for _, p := range f.Pix {
			if p.A > 0 && !seen[p] {
				seen[p] = true
				pal = append(pal, p)
			}
		}
	}
	if len(pal) > 256 {
		return fmt.Errorf("%s: %d colours, a GIF holds 256", path, len(pal))
	}

	w, h := frames[0].W, frames[0].H
	g := &gif.GIF{Config: image.Config{ColorModel: pal, Width: w, Height: h}}
	window := image.Rect(glassX0, glassY0, glassX1+1, glassY1+1)
	for i, f := range frames {
		bounds := image.Rect(0, 0, w, h)
		disposal := byte(gif.DisposalBackground)
		if !transparent {
			disposal = gif.DisposalNone
			if i > 0 {
				bounds = window
			}
		}
		img := image.NewPaletted(bounds, pal)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				img.Set(x, y, f.At(x, y))
			}
		}
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, delay)
		g.Disposal = append(g.Disposal, disposal)
	}

	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := gif.EncodeAll(file, g); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func writePNG(path string, c *Canvas, scale int) error {
	img := image.NewRGBA(image.Rect(0, 0, c.W*scale, c.H*scale))
	for y := range c.H {
		for x := range c.W {
			draw.Draw(img, image.Rect(x*scale, y*scale, (x+1)*scale, (y+1)*scale), image.NewUniform(c.At(x, y)), image.Point{}, draw.Src)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(file, img); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// css places each sprite over the room, as percentages of the scene so it scales with it.
func css() string {
	var b strings.Builder
	b.WriteString("/* Code generated by cmd/scene (just scene). DO NOT EDIT. */\n\n")
	fmt.Fprintf(&b, ".scene {\n  aspect-ratio: %d / %d;\n  --art-px: calc(100cqw / %d);\n}\n", roomW, roomH, roomW)
	for _, s := range sprites {
		c := s.Frame(0)
		fmt.Fprintf(&b, "\n.scene .%s {\n  left: %.4f%%;\n  top: %.4f%%;\n  width: %.4f%%;\n", s.Name, pct(s.X, roomW), pct(s.Y, roomH), pct(c.W, roomW))
		if s.BobPeriod > 0 {
			fmt.Fprintf(&b, "  animation-duration: %.1fs;\n  animation-delay: -%.1fs;\n", s.BobPeriod/2, s.BobDelay)
		} else {
			b.WriteString("  animation: none;\n")
		}
		b.WriteString("}\n")
	}
	return b.String()
}

func pct(v, of int) float64 { return float64(v) * 100 / float64(of) }
