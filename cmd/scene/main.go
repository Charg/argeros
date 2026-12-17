// Command scene draws the home page's pixel-art scene: the room, the parts of it that move (the
// clouds past the window, the swaying plant, Chris's screen, the dust in the sunbeam) and the three
// of us, each by day and by night. Every moving layer is a PNG sprite sheet of its distinct frames;
// scene.css places the layers and steps through the sheets with CSS animations, so the page can
// switch them to night and play a character's reaction when it's tapped.
//
// It also draws the props for the events pages (props.go) into -props: a PNG per prop by day and
// by night, and pixel.css, which sizes them and shows the night ones when the visitor's OS is dark.
//
//	go run ./cmd/scene -out assets/scene -props internal/events/static/pixel
//	go run ./cmd/scene -out assets/scene -preview preview.png -at 9.5 -night
//	go run ./cmd/scene -props-preview props.png
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// eps nudges sample times past the edges of the moments they fall on, so float rounding can't
// drop them into the moment before.
const eps = 1e-6

// A Clip is an animation Loop seconds long, sampled every Step seconds. Frame draws it t seconds
// in, by day or by night. Key is the moment shown when the viewer asks for reduced motion.
type Clip struct {
	Loop, Step, Key float64
	Frame           func(t float64, night bool) *Canvas
}

// A Layer is one element of the scene, its top-left corner at (X, Y) in the room. Characters
// have a React clip, which plays once when they're tapped.
type Layer struct {
	Name  string
	X, Y  int
	Idle  Clip
	React *Clip
}

var layers = []Layer{
	roomPart("room", image.Rect(0, 0, roomW, roomH), 0, 0),
	roomPart("window", image.Rect(glassX0, glassY0, glassX1+1, glassY1+1), glassW*0.4, 0.4),
	roomPart("plant", image.Rect(54, 5, 75, 38), 6, 0.5),
	roomPart("screen", image.Rect(10, 41, 37, 58), chrisLoop, typeStep),
	roomPart("motes", image.Rect(124, 58, 176, 81), 12, 0.3),
	character("chris", 16, 40, "CHRIS", 14, moves(chrisLoop, typeStep, 0, chrisIdle), moves(2.4, 0.2, 1, chrisWave)),
	character("grace", 84, 48, "GRACE", 14, moves(20, 0.2, 0, graceIdle), moves(2.4, 0.2, 1, graceWave)),
	character("milk", 145, 75, "MILK", 13, moves(18, 0.15, 0, milkIdle), moves(1.8, 0.15, 0.3, milkHappy)),
}

// roomPart is the room inside r, animated over loop seconds; a loop of 0 holds it still.
func roomPart(name string, r image.Rectangle, loop, step float64) Layer {
	return Layer{Name: name, X: r.Min.X, Y: r.Min.Y, Idle: Clip{Loop: loop, Step: step, Frame: func(t float64, night bool) *Canvas {
		return Room(t, night, r).Crop(r)
	}}}
}

func moves(loop, step, key float64, draw func(t float64) *Canvas) Clip {
	return Clip{Loop: loop, Step: step, Key: key, Frame: func(t float64, _ bool) *Canvas { return draw(t) }}
}

// character lights its clips for the night and hangs its nameplate under them.
func character(name string, x, y int, label string, labelX int, idle, react Clip) Layer {
	dress := func(cl Clip) Clip {
		art := cl.Frame
		cl.Frame = func(t float64, night bool) *Canvas {
			a := art(t, night)
			if night {
				Light(a, x, y)
			}
			c := NewCanvas(a.W, a.H+plateH)
			c.Over(a, 0, 0)
			c.Nameplate(label, labelX, a.H)
			return c
		}
		return cl
	}
	react = dress(react)
	return Layer{Name: name, X: x, Y: y, Idle: dress(idle), React: &react}
}

func main() {
	out := flag.String("out", "assets/scene", "directory to write the sprite sheets and scene.css into")
	preview := flag.String("preview", "", "also write a PNG of the whole scene at one moment, for checking the art")
	at := flag.Float64("at", 0, "the moment -preview shows, in seconds")
	night := flag.Bool("night", false, "preview the scene at night")
	react := flag.Bool("react", false, "preview the characters reacting to a tap")
	scale := flag.Int("scale", 4, "how much -preview and -props-preview enlarge the art")
	grid := flag.Bool("grid", false, "draw a pixel grid on -preview and -props-preview, with rulers labelled every 10 art pixels")
	region := flag.String("region", "", "crop -preview to x,y,w,h in art pixels before enlarging it")
	propsDir := flag.String("props", "internal/events/static/pixel", "directory to write the events props and pixel.css into")
	propsPrev := flag.String("props-preview", "", "also write a PNG of every prop, day above night, for checking the art")
	lintArt := flag.Bool("lint", false, "also print the stray pixels (lone, or sharing no neighbour's colour) of every layer at -at and every prop")
	flag.Parse()

	v := view{Scale: *scale, Grid: *grid}
	var err error
	if v.Region, err = parseRegion(*region); err != nil {
		log.Fatal(err)
	}
	if err := run(*out, *preview, *at, *night, *react, v); err != nil {
		log.Fatal(err)
	}
	if err := writeProps(*propsDir); err != nil {
		log.Fatal(err)
	}
	if *propsPrev != "" {
		if err := propsPreview(*propsPrev, view{Scale: v.Scale, Grid: v.Grid}); err != nil {
			log.Fatal(err)
		}
	}
	if *lintArt {
		if err := lintReport(os.Stdout, *at); err != nil {
			log.Fatal(err)
		}
	}
}

func run(out, preview string, at float64, night, react bool, v view) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var css strings.Builder
	css.WriteString("/* Code generated by cmd/scene (just scene). DO NOT EDIT. */\n\n")
	fmt.Fprintf(&css, ".scene {\n  aspect-ratio: %d / %d;\n  --art-px: calc(100cqw / %d);\n}\n", roomW, roomH, roomW)
	r := lampSwitch
	fmt.Fprintf(&css, "\n.scene .lamp-switch {\n  --x: %d;\n  --y: %d;\n  --w: %d;\n  --h: %d;\n}\n", r.Min.X, r.Min.Y, r.Dx(), r.Dy())
	for _, l := range layers {
		idle := l.Idle.sample()
		w, h := idle.day[0].W, idle.day[0].H
		fmt.Fprintf(&css, "\n.scene .%s {\n  --x: %d;\n  --y: %d;\n  --w: %d;\n  --h: %d;\n", l.Name, l.X, l.Y, w, h)
		if l.React != nil {
			fmt.Fprintf(&css, "  --react-duration: %gs;\n", l.React.Loop)
		}
		css.WriteString("}\n")
		if l.React == nil {
			if err := idle.emit(&css, out, l.Name, ".scene ."+l.Name, ".scene ."+l.Name, true); err != nil {
				return err
			}
			continue
		}
		if err := idle.emit(&css, out, l.Name, ".scene ."+l.Name+" .idle", ".scene ."+l.Name+" .idle", true); err != nil {
			return err
		}
		r := l.React.sample()
		if err := r.emit(&css, out, l.Name+"-react", ".scene ."+l.Name+" .react", ".scene ."+l.Name+".reacting .react", false); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(out, "scene.css"), []byte(css.String()), 0o644); err != nil {
		return err
	}
	if preview == "" {
		return nil
	}

	return writePreview(preview, scenePreview(at, night, react), v)
}

// scenePreview is the whole scene at moment at, the characters reacting to a tap if react is set.
func scenePreview(at float64, night, react bool) *Canvas {
	scene := Room(at+eps, night, image.Rect(0, 0, roomW, roomH))
	for _, l := range layers[1:] {
		cl := l.Idle
		if react && l.React != nil {
			cl = *l.React
		}
		scene.Over(cl.Frame(math.Mod(at, cl.Loop)+eps, night), l.X, l.Y)
	}
	return scene
}

// A sampled clip holds its distinct frames, by day and by night, and the runs of time each shows.
type sampled struct {
	clip       Clip
	day, night []*Canvas
	runs       []span
}

type span struct {
	frame int
	from  float64
}

// sample draws the clip every Step seconds and keeps each distinct frame once, the Key moment's
// first: a sheet with no animation shows its first frame.
func (cl Clip) sample() sampled {
	s := sampled{clip: cl}
	seen := map[string]int{}
	add := func(t float64) int {
		d, n := cl.Frame(t, false), cl.Frame(t, true)
		k := pixels(d) + pixels(n)
		if i, ok := seen[k]; ok {
			return i
		}
		seen[k] = len(s.day)
		s.day = append(s.day, d)
		s.night = append(s.night, n)
		return seen[k]
	}
	add(cl.Key + eps)
	steps := 1
	if cl.Loop > 0 {
		steps = int(math.Round(cl.Loop / cl.Step))
	}
	for i := range steps {
		from := float64(i) * cl.Step
		if f := add(from + eps); len(s.runs) == 0 || s.runs[len(s.runs)-1].frame != f {
			s.runs = append(s.runs, span{frame: f, from: from})
		}
	}
	return s
}

func pixels(c *Canvas) string {
	b := make([]byte, 0, 4*len(c.Pix))
	for _, p := range c.Pix {
		b = append(b, p.R, p.G, p.B, p.A)
	}
	return string(b)
}

// emit writes the day and night sheets as <stem>.png and <stem>-night.png, and the CSS that shows
// them on target and animates them on animated: round and round, or once.
func (s sampled) emit(css *strings.Builder, out, stem, target, animated string, loop bool) error {
	if err := writeSheet(filepath.Join(out, stem+".png"), s.day); err != nil {
		return err
	}
	if err := writeSheet(filepath.Join(out, stem+"-night.png"), s.night); err != nil {
		return err
	}
	fmt.Fprintf(css, "%s { background-image: url(\"%s.png\"); }\n", target, stem)
	fmt.Fprintf(css, ".night %s { background-image: url(\"%s-night.png\"); }\n", target, stem)
	if len(s.day) == 1 {
		return nil
	}
	repeat := "infinite"
	if !loop {
		repeat = "forwards"
	}
	fmt.Fprintf(css, "%s { animation: %s %gs step-end %s; }\n", animated, stem, s.clip.Loop, repeat)
	w := s.day[0].W
	shift := func(frame int) string {
		if frame == 0 {
			return "0"
		}
		return fmt.Sprintf("calc(%d * var(--art-px))", -frame*w)
	}
	fmt.Fprintf(css, "@keyframes %s {\n", stem)
	for _, r := range s.runs {
		pct := strconv.FormatFloat(math.Round(r.from/s.clip.Loop*1e5)/1e3, 'f', -1, 64)
		fmt.Fprintf(css, "  %s%% { background-position-x: %s; }\n", pct, shift(r.frame))
	}
	fmt.Fprintf(css, "  100%% { background-position-x: %s; }\n}\n", shift(s.runs[len(s.runs)-1].frame))
	return nil
}

// writeSheet lays frames side by side in one PNG, with a palette when they fit one.
func writeSheet(path string, frames []*Canvas) error {
	w, h := frames[0].W, frames[0].H
	bounds := image.Rect(0, 0, w*len(frames), h)
	pal := color.Palette{color.NRGBA{}}
	index := map[color.RGBA]bool{{}: true}
	for _, f := range frames {
		for _, p := range f.Pix {
			if p.A > 0 && !index[p] {
				index[p] = true
				pal = append(pal, color.NRGBA(p))
			}
		}
	}
	var img draw.Image = image.NewNRGBA(bounds)
	if len(pal) <= 256 {
		img = image.NewPaletted(bounds, pal)
	}
	for i, f := range frames {
		for y := range h {
			for x := range w {
				p := f.At(x, y)
				if p.A == 0 {
					p = color.RGBA{}
				}
				img.Set(i*w+x, y, color.NRGBA(p))
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(file, img); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
