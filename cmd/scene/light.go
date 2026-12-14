package main

import (
	"image/color"
	"math"
)

// At night the room is lit by the floor lamp beside the couch, a little by Chris's monitor, and by
// the moonlight falling through the window onto the floor.
var (
	lampAt    = [2]float64{66, 46}
	monitorAt = [2]float64{23, 50}
	// lightPatch is where the window's light lands on the floor: sun by day, moon by night.
	lightPatch = Poly(124, 81, 174, 81, 199, 106, 199, 111, 150, 111)
)

// Light turns c to night, as if its top-left corner sat at (ox, oy) in the room: everything dims
// to a cool blue except what gives off its own light, and the lamp, the monitor and the moon
// light it up again in hard-edged rings, the way pixel art draws light.
func Light(c *Canvas, ox, oy int) {
	for y := c.Clip.Min.Y; y < c.Clip.Max.Y; y++ {
		for x := c.Clip.Min.X; x < c.Clip.Max.X; x++ {
			i := y*c.W + x
			if !c.in(x, y) || c.Pix[i].A == 0 || c.Emit[i] {
				continue
			}
			rx, ry := float64(x+ox)+0.5, float64(y+oy)+0.5
			k := [3]float64{0.30, 0.32, 0.50}
			add := func(w float64, tint [3]float64) {
				for j := range k {
					k[j] += w * tint[j]
				}
			}
			add(rings(rx, ry, lampAt, 80), [3]float64{0.85, 0.68, 0.42})
			add(rings(rx, ry, monitorAt, 26), [3]float64{0.25, 0.36, 0.5})
			if lightPatch(rx, ry) {
				add(1, [3]float64{0.12, 0.14, 0.2})
			}
			p := c.Pix[i]
			c.Pix[i] = color.RGBA{R: scale(p.R, k[0]), G: scale(p.G, k[1]), B: scale(p.B, k[2]), A: p.A}
		}
	}
}

// rings is how strongly a light at at with reach r lights (x, y): stepped into four rings.
func rings(x, y float64, at [2]float64, r float64) float64 {
	w := 1 - math.Hypot(x-at[0], y-at[1])/r
	if w <= 0 {
		return 0
	}
	return math.Ceil(w*w*4) / 4
}

func scale(v uint8, k float64) uint8 {
	return uint8(math.Min(255, math.Round(float64(v)*k)))
}
