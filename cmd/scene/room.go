package main

import (
	"image"
	"math"
)

const (
	roomW, roomH = 200, 112
	// The window's glass, which the clouds drift across.
	glassX0, glassY0, glassX1, glassY1 = 127, 15, 168, 54
	glassW                             = glassX1 - glassX0 + 1
)

var (
	wood      = lit(hex("#a86e45"), hex("#8f5b38"), hex("#c88f5f"), hex("#6e4630"))
	darkWood  = lined(hex("#8a5a3a"), hex("#6e4630"))
	floorBase = hex("#c08a5a")
	floorSeam = hex("#a8754a")
	sunFloor  = hex("#dcaa74")
	sunSeam   = hex("#c4925e")
	shadow    = hex("#a06d43")
	leaf      = lit(hex("#68a85c"), hex("#4f8c4a"), hex("#8cc475"), hex("#3d6e3a"))
	terracota = lit(hex("#c96f4a"), hex("#a9583a"), hex("#de8a62"), hex("#7f4029"))
)

// Room draws the room t seconds in, by day or by night. Only the pixels inside clip are drawn: the
// page shows the whole room once, then animates small parts of it over the top.
func Room(t float64, night bool, clip image.Rectangle) *Canvas {
	c := NewCanvas(roomW, roomH)
	c.Clip = clip
	wall(c, night)
	window(c, t, night)
	floor(c, night)
	desk(c)
	screen(c, t, night)
	lamp(c, night)
	couch(c)
	dogBed(c)
	plants(c, t)
	if night {
		Light(c, 0, 0)
	} else {
		motes(c, t)
	}
	return c
}

func wall(c *Canvas, night bool) {
	c.Draw(Box(0, 0, roomW-1, 80), flat(hex("#efdcb9")))
	if !night {
		// A warm glow on the wall around the window.
		c.Draw(Ellipse(148, 36, 62, 40), flat(hex("#f4e4c4")))
	}
	// Wainscot panelling and its rail.
	c.Draw(Box(0, 66, roomW-1, 77), flat(hex("#d9b48a")))
	for x := 4; x < roomW; x += 9 {
		c.Draw(Box(x, 67, x, 77), flat(hex("#c79f74")))
	}
	c.Draw(Box(0, 65, roomW-1, 65), flat(hex("#b5865c")))
	c.Draw(Box(0, 78, roomW-1, 80), flat(hex("#8a5a3a")))
	// Ceiling beam.
	c.Draw(Box(0, 0, roomW-1, 3), flat(hex("#8a5a3a")))
	c.Draw(Box(0, 4, roomW-1, 4), flat(hex("#6e4630")))

	// A framed seaside picture above the desk.
	c.Draw(Box(12, 12, 34, 27), darkWood)
	c.Draw(Box(14, 14, 32, 21), flat(hex("#f6d3a1")))
	c.Draw(Ellipse(27, 19, 2.5, 2.5), flat(hex("#f2a86b")))
	c.Draw(Box(14, 21, 32, 25), flat(hex("#7fb0c4")))
	c.Draw(Box(14, 21, 32, 21), flat(hex("#a9cfd9")))
	c.Draw(Poly(14, 25, 14, 20, 20, 25), flat(hex("#7aa865")))
}

func window(c *Canvas, t float64, night bool) {
	// tone is a colour outside: its day one, or by night its night one, which the night doesn't dim.
	tone := func(day, nightCol string) Paint {
		if night {
			return glow(hex(nightCol), true)
		}
		return flat(hex(day))
	}
	sky := []struct {
		y          int
		day, night string
	}{
		{glassY0, "#86bde3", "#1c2448"}, {22, "#97c9e9", "#222c52"}, {29, "#a9d3ee", "#29345c"},
		{36, "#bfdff2", "#313e66"}, {43, "#d4eaf4", "#3a4870"},
	}
	for i, band := range sky {
		end := glassY1
		if i+1 < len(sky) {
			end = sky[i+1].y - 1
		}
		c.Draw(Box(glassX0, band.y, glassX1, end), tone(band.day, band.night))
	}

	// The clouds move a pixel every 0.4 s.
	step := int(math.Floor(t / 0.4))
	glass := Box(glassX0, glassY0, glassX1, glassY1)
	if night {
		// Stars, twinkling in turn, and a crescent moon.
		stars := [][2]int{{131, 18}, {136, 25}, {145, 17}, {150, 30}, {157, 16}, {166, 31}, {133, 31}, {167, 17}, {145, 27}, {159, 30}}
		for i, s := range stars {
			col := "#fdf6d8"
			if (step+i*3)%9 < 2 {
				col = "#7d88ae"
			}
			c.Draw(Box(s[0], s[1], s[0], s[1]), glow(hex(col), true))
		}
		c.Draw(Minus(Ellipse(140.5, 21.5, 3.6, 3.6), Ellipse(142.5, 20.2, 3, 3)), glow(hex("#fbf1c7"), true))
	}

	// Clouds live on a strip glassW wide that wraps, shifted one pixel a step.
	cloud := Union(
		Ellipse(9, 22, 6.5, 2.6), Ellipse(11, 19.8, 3.8, 2.8), Ellipse(5.5, 21, 3, 2.2),
		Ellipse(30, 30, 5, 2), Ellipse(32, 28.2, 3, 2.2), Ellipse(27, 29.5, 2.2, 1.6),
	)
	strip := func(x, y float64) bool {
		u := math.Mod(x-glassX0-float64(step), glassW)
		if u < 0 {
			u += glassW
		}
		return cloud(u, y) || cloud(u+glassW, y) || cloud(u-glassW, y)
	}
	puff := Paint{Fill: hex("#ffffff"), Shade: hex("#dce9f2"), ShadeAt: [2]int{0, 1}}
	if night {
		puff = Paint{Fill: hex("#4b5880"), Shade: hex("#3d4970"), ShadeAt: [2]int{0, 1}, Glow: true}
	}
	c.Draw(Inter(glass, strip), puff)

	goldenGate(c, step, night, tone)

	if !night {
		// Glints on the glass.
		glint := flat(hex("#eaf5fb"))
		for i := range 4 {
			c.Draw(Box(130+i, 27-i, 130+i, 27-i), glint)
			c.Draw(Box(151+i, 51-i, 151+i, 51-i), glint)
		}
		c.Draw(Box(132, 27, 132, 27), glint)
	}

	frameP := lined(hex("#f6eddc"), hex("#a38469"))
	c.Draw(Minus(Box(124, 12, 171, 57), glass), frameP)
	c.Draw(Union(Box(147, glassY0, 148, glassY1), Box(glassX0, 34, glassX1, 35)), flat(hex("#f6eddc")))
	c.Draw(Box(120, 56, 175, 59), Paint{Fill: hex("#eee2cc"), Shade: hex("#d9c8aa"), Line: hex("#a38469"), ShadeAt: [2]int{0, 2}})

	// A pot plant on the sill.
	c.Draw(Union(Ellipse(132, 48, 1.6, 3), Ellipse(135, 47, 1.8, 3), Ellipse(129.5, 50, 1.6, 2)), leaf)
	c.Draw(Box(130, 51, 134, 55), terracota)

	// Curtains on a rod.
	curtain := Paint{
		Fill: hex("#f2c4a6"), Shade: hex("#dca184"), Light: hex("#f8d8c0"), Line: hex("#b9806a"),
		ShadeAt: [2]int{-2, 0}, LightAt: [2]int{1, 0},
	}
	c.Draw(Poly(114, 10, 127, 10, 126, 28, 122, 64, 113, 64), curtain)
	c.Draw(Poly(168, 10, 181, 10, 182, 64, 173, 64, 169, 28), curtain)
	fold := hex("#e3ad90")
	for y := 14; y < 63; y++ {
		c.Set(118, y, fold)
		c.Set(177, y, fold)
	}
	c.Draw(Box(111, 8, 184, 9), darkWood)
}

func floor(c *Canvas, night bool) {
	for y := max(81, c.Clip.Min.Y); y < min(roomH, c.Clip.Max.Y); y++ {
		row := (y - 81) / 5
		for x := c.Clip.Min.X; x < c.Clip.Max.X; x++ {
			seam := (y-81)%5 == 4 || (x+row*23)%41 == 0
			in := !night && hit(lightPatch, x, y)
			switch {
			case seam && in:
				c.Set(x, y, sunSeam)
			case seam:
				c.Set(x, y, floorSeam)
			case in:
				c.Set(x, y, sunFloor)
			default:
				c.Set(x, y, floorBase)
			}
		}
	}
	// Rug under the couch.
	c.Draw(Ellipse(104, 99, 32, 6.5), flat(hex("#c4705a")))
	c.Draw(Ellipse(104, 99, 27, 4.6), flat(hex("#e2a184")))
	c.Draw(Ellipse(104, 99, 20, 2.8), flat(hex("#d4876d")))
}

func desk(c *Canvas) {
	c.Draw(Ellipse(28, 91, 26, 2), flat(shadow))
	c.Draw(Ellipse(30, 92, 11, 1.6), flat(hex("#94613a")))
	legs := lined(hex("#93603b"), hex("#6e4630"))
	c.Draw(Box(6, 68, 8, 90), legs)
	c.Draw(Box(48, 68, 50, 90), legs)
	c.Draw(Box(9, 68, 24, 78), lined(hex("#9c6640"), hex("#6e4630")))
	c.Draw(Box(15, 72, 18, 72), flat(hex("#e0b36a")))
	c.Draw(Box(4, 64, 52, 67), wood)

	// Monitor, its stand and a keyboard.
	c.Draw(Box(22, 60, 26, 62), lined(hex("#3c4250"), hex("#262a33")))
	c.Draw(Box(18, 63, 30, 63), flat(hex("#3c4250")))
	c.Draw(Box(8, 39, 38, 59), lined(hex("#3c4250"), hex("#262a33")))
	c.Draw(Box(17, 62, 35, 63), Paint{Fill: hex("#e8e2d6"), Shade: hex("#c9c1b1"), ShadeAt: [2]int{0, 1}})
}

// code is the listing Chris types, one coloured bar a line. He types all of it once a loop.
var code = []struct {
	col            string
	indent, length int
}{
	{"#8fd1c1", 0, 12}, {"#f2c879", 2, 16}, {"#e49a8c", 4, 9}, {"#a7b8e8", 4, 14},
	{"#8fd1c1", 2, 18}, {"#f2c879", 4, 7}, {"#a7b8e8", 2, 11}, {"#e49a8c", 0, 15},
}

// screen is Chris's monitor t seconds into his loop: the last lines of code, the one he's on
// typed as far as he's got, and the cursor, which blinks while he stops to think.
func screen(c *Canvas, t float64, night bool) {
	c.Draw(Box(10, 41, 36, 57), glow(hex("#23384a"), night))
	line, chars := typed(t)
	for row := range 8 {
		l := code[mod(line-7+row, len(code))]
		n, y, x := l.length, 42+2*row, 12+l.indent
		if row == 7 {
			n = chars
		}
		if n > 0 {
			c.Draw(Box(x, y, x+n-1, y), glow(hex(l.col), night))
		}
		if row == 7 && (chrisAt(t).typing || int(t/0.4)%2 == 0) {
			c.Draw(Box(x+n, y-1, x+n, y), glow(hex("#fdf6e3"), night))
		}
	}
}

// typed is how far Chris has got t seconds into his loop: whole lines, then characters of the next.
func typed(t float64) (line, chars int) {
	total, done := 0, 0
	for i := range int(math.Round(chrisLoop / typeStep)) {
		at := float64(i)*typeStep + eps
		if chrisAt(at).typing {
			total++
			if at < t {
				done++
			}
		}
	}
	sum := 0
	for _, l := range code {
		sum += l.length
	}
	chars = done * sum / total
	for chars >= code[mod(line, len(code))].length {
		chars -= code[mod(line, len(code))].length
		line++
	}
	return line, chars
}

func mod(a, n int) int { return ((a % n) + n) % n }

// lampSwitch covers the floor lamp: the page makes it a button that turns night on and off.
var lampSwitch = image.Rect(59, 40, 74, 91)

// lamp is the floor lamp between the desk and the couch, lit at night.
func lamp(c *Canvas, night bool) {
	c.Draw(Ellipse(67, 89.5, 6, 1.2), flat(shadow))
	c.Draw(Box(66, 50, 66, 87), flat(hex("#6e5a46")))
	c.Draw(Ellipse(66, 88.5, 3.5, 1.2), lined(hex("#7d6650"), hex("#4f3f31")))
	shade := lit(hex("#f3e3c3"), hex("#ddc8a2"), hex("#fbf1dc"), hex("#a38469"))
	if night {
		shade = Paint{
			Fill: hex("#ffd98a"), Shade: hex("#f5c26a"), Light: hex("#ffeab8"), Line: hex("#b9874a"),
			ShadeAt: [2]int{-2, 2}, LightAt: [2]int{1, -1}, Glow: true,
		}
	}
	c.Draw(Poly(60.5, 50.5, 71.5, 50.5, 69, 41, 63, 41), shade)
}

func couch(c *Canvas) {
	c.Draw(Ellipse(105, 90, 30, 2), flat(shadow))
	p := lit(hex("#7ea58f"), hex("#63887a"), hex("#9dc2ad"), hex("#4e6c60"))
	feet := flat(hex("#6e4630"))
	c.Draw(Box(83, 87, 84, 89), feet)
	c.Draw(Box(126, 87, 127, 89), feet)
	c.Draw(Union(Capsule(86, 65, 124, 65, 4), Box(82, 65, 128, 76)), p)
	c.Draw(Box(81, 80, 129, 87), p)
	c.Draw(Box(85, 74, 104, 80), p)
	c.Draw(Box(106, 74, 125, 80), p)
	c.Draw(Capsule(81, 71, 81, 85, 3.5), p)
	c.Draw(Capsule(129, 71, 129, 85, 3.5), p)
	c.Draw(Ellipse(121, 70, 4.2, 3.6), lit(hex("#e8c36a"), hex("#cfa64f"), hex("#f4d88f"), hex("#9b7a35")))
}

func dogBed(c *Canvas) {
	c.Draw(Ellipse(158, 103, 24, 3), flat(sunSeam))
	c.Draw(Ellipse(158, 97, 22, 8.5), lit(hex("#7d9bc0"), hex("#64819f"), hex("#9cb7d6"), hex("#4b6282")))
	c.Draw(Ellipse(158, 95.5, 16.5, 5), Paint{
		Fill: hex("#5f7ca0"), Shade: hex("#4f6a8c"), Line: hex("#41587a"), ShadeAt: [2]int{0, -2},
	})
}

func plants(c *Canvas, t float64) {
	// A big leafy plant in the corner.
	stem := flat(hex("#4f7d3f"))
	c.Draw(Capsule(190, 92, 186, 80, 0.6), stem)
	c.Draw(Capsule(190, 92, 193, 74, 0.6), stem)
	c.Draw(Capsule(190, 92, 196, 84, 0.6), stem)
	for _, l := range [][4]float64{{185, 80, 5, 3}, {193, 74, 5, 3.2}, {188, 69, 4, 2.6}, {196, 84, 4, 2.5}, {183, 88, 4, 2}, {195, 66, 3, 2.4}} {
		c.Draw(Ellipse(l[0], l[1], l[2], l[3]), leaf)
	}
	c.Draw(Union(Box(185, 92, 196, 103), Box(184, 92, 197, 94)), terracota)

	// A hanging plant on a cord from the beam.
	c.Draw(Box(64, 5, 64, 10), flat(hex("#8a5a3a")))
	// The vines sway, the lower leaves furthest, through a 6 s swing.
	swing := 2 * math.Sin(2*math.Pi*t/6)
	sway := func(y float64) float64 { return math.Round(swing * (y - 12) / 22) }
	vine := flat(hex("#4f8c4a"))
	c.Draw(Capsule(61, 13, 59+sway(30), 30, 0.5), vine)
	c.Draw(Capsule(64, 14, 65+sway(24), 24, 0.5), vine)
	c.Draw(Capsule(67, 13, 69+sway(34), 34, 0.5), vine)
	for _, l := range [][2]float64{{59, 18}, {60, 24}, {58.5, 29}, {65, 19}, {65.5, 23}, {68, 18}, {68.5, 25}, {69.5, 31}} {
		c.Draw(Ellipse(l[0]+sway(l[1]), l[1], 1.4, 1.1), flat(hex("#68a85c")))
	}
	c.Draw(Ellipse(64, 12.5, 4.5, 3), lit(hex("#efe6d6"), hex("#d9cdb8"), hex("#fbf6ec"), hex("#a38469")))
}

// motes are specks of dust drifting down through the sunbeam, round a 12 s loop.
func motes(c *Canvas, t float64) {
	beam := Poly(127, 58, 168, 58, 174, 81, 124, 81)
	for _, m := range [][3]float64{{132, 0, 0}, {140, 9, 0.3}, {149, 4, 0.6}, {157, 15, 0.2}, {163, 7, 0.8}, {145, 18, 0.45}, {136, 13, 0.7}} {
		x := int(math.Round(m[0] + 2*math.Sin(2*math.Pi*(t/6+m[2]))))
		y := 59 + int(math.Mod(m[1]+t*21/12, 21))
		if hit(beam, x, y) {
			c.Draw(Box(x, y, x, y), flat(hex("#fffbf0")))
		}
	}
}

// goldenGate is the view from the window: the Golden Gate Bridge over the bay, the Marin headlands
// behind it and fog rolling in under the towers, a pixel every step. At night the deck is lit.
func goldenGate(c *Canvas, step int, night bool, tone func(day, night string) Paint) {
	glass := Box(glassX0, glassY0, glassX1, glassY1)
	in := func(m Mask) Mask { return Inter(glass, m) }
	px := func(x, y int, p Paint) { c.Draw(in(Box(x, y, x, y)), p) }

	// The headlands, then the water in front of them.
	c.Draw(in(Union(Ellipse(128, 46, 15, 7), Ellipse(168, 45, 12, 6.5))), tone("#8fae6e", "#2b4544"))
	c.Draw(in(Box(glassX0, 45, glassX1, glassY1)), tone("#5b8fb5", "#1c2a48"))
	for _, g := range [][2]int{{131, 50}, {144, 48}, {152, 52}, {158, 49}, {165, 53}, {137, 53}} {
		px(g[0], g[1], tone("#a9d0e6", "#2c3d62"))
	}

	// Seen from the shore, as from Baker Beach: the near tower big on the right, the far one small
	// on the left, the deck between them and the main cable sweeping down from one to the other.
	red, dark := tone("#c0362c", "#6a2b30"), tone("#8e2a22", "#43202a")
	const deck = 42
	c.Draw(in(Union(Box(132, 27, 132, 46), Box(135, 27, 135, 46), Box(132, 27, 135, 27), Box(132, 31, 135, 31), Box(132, 38, 135, 38))), red)
	c.Draw(in(Box(glassX0, deck, glassX1, deck)), red)
	c.Draw(in(Box(glassX0, deck+1, glassX1, deck+1)), dark)
	cable := map[int]int{} // the cable's height in each column of the main span
	curve := func(x0, y0, cx, cy, x1, y1 float64, main bool) {
		for i := range 400 {
			t := float64(i) / 399
			x := int(math.Round((1-t)*(1-t)*x0 + 2*(1-t)*t*cx + t*t*x1))
			y := int(math.Round((1-t)*(1-t)*y0 + 2*(1-t)*t*cy + t*t*y1))
			if y >= deck {
				continue
			}
			px(x, y, red)
			if main {
				if old, ok := cable[x]; !ok || y > old {
					cable[x] = y
				}
			}
		}
	}
	curve(158.5, 17, 142, 50, 133.5, 27, true)
	curve(158.5, 17, 163, 25, 170, 33, false)
	curve(133.5, 27, 130, 31, 126, 35, false)
	for x, y := range cable {
		// Suspender cables down to the deck, every third column.
		if x > 136 && x < 156 && x%3 == 0 {
			c.Draw(in(Box(x, y+1, x, deck-1)), tone("#d98275", "#55282d"))
		}
	}
	c.Draw(in(Union(Box(156, 17, 157, 48), Box(160, 17, 161, 48))), red)
	for _, y := range []int{17, 22, 28, 35} {
		c.Draw(in(Box(156, y, 161, y)), red)
	}
	c.Draw(in(Box(156, 16, 157, 16)), dark)
	c.Draw(in(Box(160, 16, 161, 16)), dark)
	if night {
		for x := glassX0 + 1; x <= glassX1; x += 3 {
			px(x, deck-1, tone("", "#ffd27a"))
			px(x, deck+4, tone("", "#7a6a4a")) // their reflections in the water
		}
		px(133, 26, tone("", "#ff6a55"))
		px(158, 15, tone("", "#ff6a55"))
	}

	// Fog rolls in low over the water, under the tops of the towers.
	bank := Union(
		Ellipse(6, 46, 7, 2.4), Ellipse(11, 44.6, 4, 2), Ellipse(17, 46.5, 5, 1.8),
		Ellipse(27, 45.5, 6, 2.2), Ellipse(31, 44, 3.5, 1.8), Ellipse(38, 47, 4, 1.4),
	)
	fog := func(x, y float64) bool {
		u := math.Mod(x-glassX0-float64(step), glassW)
		if u < 0 {
			u += glassW
		}
		return bank(u, y) || bank(u+glassW, y) || bank(u-glassW, y)
	}
	puff := Paint{Fill: hex("#f4f6f8"), Shade: hex("#dfe6ec"), ShadeAt: [2]int{0, 1}}
	if night {
		puff = Paint{Fill: hex("#5d6888"), Shade: hex("#4b5577"), ShadeAt: [2]int{0, 1}, Glow: true}
	}
	c.Draw(in(fog), puff)
}
