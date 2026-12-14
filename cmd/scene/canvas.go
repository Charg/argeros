package main

import (
	"image"
	"image/color"
	"math"
	"strconv"
)

// Canvas is a grid of RGBA pixels; a zero alpha is transparent.
type Canvas struct {
	W, H int
	Pix  []color.RGBA
	// Emit marks the pixels that give off their own light (a lit lamp, a screen, the night sky
	// outside), which Light leaves as they are.
	Emit []bool
	// Clip is the part of the canvas Draw and Light work on; the rest is left alone.
	Clip image.Rectangle
}

func NewCanvas(w, h int) *Canvas {
	return &Canvas{W: w, H: h, Pix: make([]color.RGBA, w*h), Emit: make([]bool, w*h), Clip: image.Rect(0, 0, w, h)}
}

func (c *Canvas) in(x, y int) bool { return x >= 0 && y >= 0 && x < c.W && y < c.H }

func (c *Canvas) Set(x, y int, col color.RGBA) { c.paint(x, y, col, false) }

func (c *Canvas) paint(x, y int, col color.RGBA, emit bool) {
	if c.in(x, y) {
		c.Pix[y*c.W+x] = col
		c.Emit[y*c.W+x] = emit
	}
}

func (c *Canvas) At(x, y int) color.RGBA {
	if !c.in(x, y) {
		return color.RGBA{}
	}
	return c.Pix[y*c.W+x]
}

// Over draws src onto c at (dx, dy), skipping transparent pixels.
func (c *Canvas) Over(src *Canvas, dx, dy int) {
	for y := range src.H {
		for x := range src.W {
			if p := src.At(x, y); p.A > 0 {
				c.paint(x+dx, y+dy, p, src.Emit[y*src.W+x])
			}
		}
	}
}

// Crop copies the part of c inside r.
func (c *Canvas) Crop(r image.Rectangle) *Canvas {
	out := NewCanvas(r.Dx(), r.Dy())
	for y := range out.H {
		for x := range out.W {
			if c.in(x+r.Min.X, y+r.Min.Y) {
				i := (y+r.Min.Y)*c.W + x + r.Min.X
				out.paint(x, y, c.Pix[i], c.Emit[i])
			}
		}
	}
	return out
}

// Mask reports whether a point (a pixel centre) is inside a shape.
type Mask func(x, y float64) bool

func hit(m Mask, x, y int) bool { return m(float64(x)+0.5, float64(y)+0.5) }

func Ellipse(cx, cy, rx, ry float64) Mask {
	return func(x, y float64) bool {
		dx, dy := (x-cx)/rx, (y-cy)/ry
		return dx*dx+dy*dy <= 1
	}
}

// Box covers the pixels from (x0, y0) to (x1, y1), inclusive.
func Box(x0, y0, x1, y1 int) Mask {
	return func(x, y float64) bool {
		px, py := int(math.Floor(x)), int(math.Floor(y))
		return px >= x0 && px <= x1 && py >= y0 && py <= y1
	}
}

// Capsule is every point within r of the segment (x0, y0)-(x1, y1).
func Capsule(x0, y0, x1, y1, r float64) Mask {
	return func(x, y float64) bool {
		vx, vy := x1-x0, y1-y0
		t := 0.0
		if l := vx*vx + vy*vy; l > 0 {
			t = math.Max(0, math.Min(1, ((x-x0)*vx+(y-y0)*vy)/l))
		}
		dx, dy := x-(x0+t*vx), y-(y0+t*vy)
		return dx*dx+dy*dy <= r*r
	}
}

// Poly is a polygon from x, y pairs.
func Poly(pts ...float64) Mask {
	return func(x, y float64) bool {
		inside := false
		n := len(pts) / 2
		for i, j := 0, n-1; i < n; j, i = i, i+1 {
			xi, yi, xj, yj := pts[2*i], pts[2*i+1], pts[2*j], pts[2*j+1]
			if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
				inside = !inside
			}
		}
		return inside
	}
}

func Union(ms ...Mask) Mask {
	return func(x, y float64) bool {
		for _, m := range ms {
			if m(x, y) {
				return true
			}
		}
		return false
	}
}

func Minus(a, b Mask) Mask { return func(x, y float64) bool { return a(x, y) && !b(x, y) } }

func Inter(a, b Mask) Mask { return func(x, y float64) bool { return a(x, y) && b(x, y) } }

// Paint fills a shape. Shade colours the pixels whose ShadeAt neighbour is outside the shape (a
// band along the far side from the light), Light those whose LightAt neighbour is, and Line draws
// a one-pixel outline around it. A Glow shape gives off its own light, so night leaves it bright.
type Paint struct {
	Fill, Shade, Light, Line color.RGBA
	ShadeAt, LightAt         [2]int
	Glow                     bool
}

// lit is the scene's lighting: the window is up and to the right.
func lit(fill, shade, light, line color.RGBA) Paint {
	return Paint{Fill: fill, Shade: shade, Light: light, Line: line, ShadeAt: [2]int{-2, 2}, LightAt: [2]int{1, -1}}
}

func flat(fill color.RGBA) Paint { return Paint{Fill: fill} }

func lined(fill, line color.RGBA) Paint { return Paint{Fill: fill, Line: line} }

// glow is a flat colour that gives off its own light when on is set (at night).
func glow(fill color.RGBA, on bool) Paint { return Paint{Fill: fill, Glow: on} }

func (c *Canvas) Draw(m Mask, p Paint) {
	r := c.Clip.Intersect(image.Rect(0, 0, c.W, c.H))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if hit(m, x, y) {
				col := p.Fill
				switch {
				case p.Light.A > 0 && !hit(m, x+p.LightAt[0], y+p.LightAt[1]):
					col = p.Light
				case p.Shade.A > 0 && !hit(m, x+p.ShadeAt[0], y+p.ShadeAt[1]):
					col = p.Shade
				}
				c.paint(x, y, col, p.Glow)
			} else if p.Line.A > 0 && (hit(m, x-1, y) || hit(m, x+1, y) || hit(m, x, y-1) || hit(m, x, y+1)) {
				c.paint(x, y, p.Line, p.Glow)
			}
		}
	}
}

// Stamp draws a small pixel pattern; '.' and ' ' are left alone.
func (c *Canvas) Stamp(x0, y0 int, rows []string, pal map[rune]color.RGBA) {
	for dy, row := range rows {
		for dx, r := range row {
			if col, ok := pal[r]; ok {
				c.Set(x0+dx, y0+dy, col)
			}
		}
	}
}

func hex(s string) color.RGBA {
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		panic(err)
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}
