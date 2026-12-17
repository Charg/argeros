package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// A view is how a preview shows the art: enlarged scale times, cropped to Region (art pixels, in
// canvas coordinates; empty for the whole canvas), and with Grid, a line between art pixels and
// rulers on the top and left labelled with canvas coordinates every 10 art pixels.
type view struct {
	Scale  int
	Grid   bool
	Region image.Rectangle
}

// The rulers' margins, in preview pixels: room for a three-digit label in rulerDigit-sized pixels.
const (
	rulerDigit = 2
	rulerTop   = 5*rulerDigit + 6
	rulerLeft  = 3*(3*rulerDigit+rulerDigit) + 4
)

var (
	rulerPaper = color.RGBA{R: 0xf4, G: 0xf1, B: 0xea, A: 255}
	rulerInk   = color.RGBA{R: 0x3b, G: 0x33, B: 0x46, A: 255}
)

// digits is a three-by-five pixel font for the rulers.
var digits = [10][]string{
	{"###", "#.#", "#.#", "#.#", "###"},
	{".#.", "##.", ".#.", ".#.", "###"},
	{"###", "..#", "###", "#..", "###"},
	{"###", "..#", ".##", "..#", "###"},
	{"#.#", "#.#", "###", "..#", "..#"},
	{"###", "#..", "###", "..#", "###"},
	{"###", "#..", "###", "#.#", "###"},
	{"###", "..#", ".#.", ".#.", ".#."},
	{"###", "#.#", "###", "#.#", "###"},
	{"###", "#.#", "###", "..#", "###"},
}

// parseRegion reads -region's x,y,w,h.
func parseRegion(s string) (image.Rectangle, error) {
	if s == "" {
		return image.Rectangle{}, nil
	}
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return image.Rectangle{}, fmt.Errorf("-region %q: want x,y,w,h", s)
	}
	var n [4]int
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return image.Rectangle{}, fmt.Errorf("-region %q: want x,y,w,h as whole numbers", s)
		}
		n[i] = v
	}
	if n[2] <= 0 || n[3] <= 0 {
		return image.Rectangle{}, fmt.Errorf("-region %q: width and height must be positive", s)
	}
	return image.Rect(n[0], n[1], n[0]+n[2], n[1]+n[3]), nil
}

// render enlarges c as v shows it.
func (v view) render(c *Canvas) (*image.RGBA, error) {
	r := image.Rect(0, 0, c.W, c.H)
	if !v.Region.Empty() {
		if !v.Region.In(r) {
			return nil, fmt.Errorf("-region %v is not inside the %dx%d canvas", v.Region, c.W, c.H)
		}
		r = v.Region
		c = c.Crop(r)
	}
	s := v.Scale
	ox, oy := 0, 0
	if v.Grid {
		ox, oy = rulerLeft, rulerTop
	}
	img := image.NewRGBA(image.Rect(0, 0, ox+c.W*s, oy+c.H*s))
	if v.Grid {
		draw.Draw(img, img.Bounds(), image.NewUniform(rulerPaper), image.Point{}, draw.Src)
	}
	for y := range c.H {
		for x := range c.W {
			draw.Draw(img, image.Rect(ox+x*s, oy+y*s, ox+(x+1)*s, oy+(y+1)*s), image.NewUniform(c.At(x, y)), image.Point{}, draw.Src)
		}
	}
	if !v.Grid {
		return img, nil
	}
	// A line along the top and left of every art pixel: faint, and stronger every 10.
	strength := func(at int) float64 {
		if at%10 == 0 {
			return 0.55
		}
		return 0.18
	}
	for x := range c.W {
		k := strength(r.Min.X + x)
		for py := oy; py < img.Bounds().Dy(); py++ {
			darken(img, ox+x*s, py, k)
		}
	}
	for y := range c.H {
		k := strength(r.Min.Y + y)
		for px := ox; px < img.Bounds().Dx(); px++ {
			if (px-ox)%s != 0 {
				darken(img, px, oy+y*s, k)
			}
		}
	}
	// The rulers: a tick and the canvas coordinate every 10 art pixels.
	for x := range c.W {
		if at := r.Min.X + x; at%10 == 0 {
			px := ox + x*s
			fill(img, image.Rect(px, oy-4, px+1, oy), rulerInk)
			stampNumber(img, px+1, 1, at)
		}
	}
	for y := range c.H {
		if at := r.Min.Y + y; at%10 == 0 {
			py := oy + y*s
			fill(img, image.Rect(ox-3, py, ox, py+1), rulerInk)
			w := numberWidth(at)
			stampNumber(img, ox-4-w, py+1, at)
		}
	}
	return img, nil
}

func darken(img *image.RGBA, x, y int, k float64) {
	p := img.RGBAAt(x, y)
	d := func(v uint8) uint8 { return uint8(float64(v) * (1 - k)) }
	img.SetRGBA(x, y, color.RGBA{R: d(p.R), G: d(p.G), B: d(p.B), A: 255})
}

func fill(img *image.RGBA, r image.Rectangle, col color.RGBA) {
	draw.Draw(img, r, image.NewUniform(col), image.Point{}, draw.Src)
}

func numberWidth(n int) int {
	k := len(strconv.Itoa(n))
	return k*3*rulerDigit + (k-1)*rulerDigit
}

// stampNumber writes n with its top-left corner at (x, y).
func stampNumber(img *image.RGBA, x, y, n int) {
	for _, d := range strconv.Itoa(n) {
		for gy, row := range digits[d-'0'] {
			for gx, on := range row {
				if on == '#' {
					px, py := x+gx*rulerDigit, y+gy*rulerDigit
					fill(img, image.Rect(px, py, px+rulerDigit, py+rulerDigit), rulerInk)
				}
			}
		}
		x += 4 * rulerDigit
	}
}

// writePreview writes c to path as v shows it.
func writePreview(path string, c *Canvas, v view) error {
	img, err := v.render(c)
	if err != nil {
		return err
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
