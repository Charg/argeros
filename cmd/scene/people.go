package main

import "image/color"

var (
	skin  = Paint{Fill: hex("#f6d2b0"), Line: hex("#c08d6c")}
	eye   = hex("#3a2722")
	blush = hex("#f2a7a0")
	mouth = hex("#c6786a")
)

// Chris sits at the desk with his back to us, facing the monitor. He types, and now and then
// glances over at his coffee.
func Chris(f int) *Canvas {
	c := NewCanvas(28, 52)
	typing := 0.0
	if f < 12 && f%2 == 1 {
		typing = 1
	}
	glance := 0.0
	if f >= 14 && f <= 18 {
		glance = 1
	}

	chair := lit(hex("#6b7685"), hex("#566070"), hex("#8592a3"), hex("#3a414d"))
	metal := lined(hex("#4a525f"), hex("#3a414d"))
	c.Draw(Capsule(4, 48, 24, 48, 1), metal)
	c.Draw(Box(13, 40, 15, 46), metal)
	for _, x := range []float64{4, 14, 24} {
		c.Draw(Ellipse(x+0.5, 50.5, 1.4, 1.4), flat(hex("#2d3342")))
	}
	c.Draw(Capsule(5, 38, 23, 38, 2), chair)

	// Shoulders and arms, reaching forward to the keyboard.
	sweater := lit(hex("#e3b25a"), hex("#c4914a"), hex("#f2cd7f"), hex("#8f6634"))
	c.Draw(Capsule(6.5, 20, 5.5, 30-typing, 2.4), sweater)
	c.Draw(Capsule(21.5, 20, 22.5, 29+typing, 2.4), sweater)
	c.Draw(Union(Ellipse(14, 21, 8, 4.5), Box(7, 21, 21, 34)), sweater)

	// Neck, ears and the back of his head.
	hx := glance
	c.Draw(Box(12, 13, 16, 17), skin)
	c.Draw(Ellipse(hx+7.6, 10, 1.3, 1.8), skin)
	c.Draw(Ellipse(hx+20.4, 10, 1.3, 1.8), skin)
	hair := lit(hex("#6b4a32"), hex("#5c3f2a"), hex("#8c6646"), hex("#3e2a1d"))
	c.Draw(Union(Ellipse(hx+14, 8.6, 6.2, 6.2), Ellipse(hx+14, 13.5, 4.6, 2.2)), hair)
	strand := hex("#8c6646")
	c.Set(int(hx)+12, 5, strand)
	c.Set(int(hx)+13, 6, strand)
	c.Set(int(hx)+16, 7, strand)
	c.Set(int(hx)+17, 8, strand)
	c.Set(int(hx)+11, 10, hex("#5c3f2a"))

	// The chair back covers his lower back.
	c.Draw(Union(Ellipse(14, 26, 8.5, 3.5), Box(6, 26, 22, 35)), chair)
	c.Draw(Box(10, 28, 18, 28), flat(hex("#8592a3")))
	return c
}

// Coffee is Chris's mug on the desk, steam rising from it.
func Coffee(f int) *Canvas {
	c := NewCanvas(8, 15)
	steam(c, 2, 1, f)
	mug := Paint{Fill: hex("#fbf7ef"), Shade: hex("#ddd5c6"), Line: hex("#8c7f6e"), ShadeAt: [2]int{-2, 0}}
	c.Draw(Box(6, 11, 6, 12), lined(hex("#fbf7ef"), hex("#8c7f6e")))
	c.Draw(Box(2, 10, 5, 14), mug)
	c.Draw(Box(2, 10, 5, 10), flat(hex("#6b4226")))
	return c
}

// steam rises from a mug: a wisp pattern that scrolls up a row a frame.
func steam(c *Canvas, x, y, f int) {
	wisp := []string{".s.", "..s", "..t", ".t.", "s..", "t..", ".s.", "..."}
	pal := map[rune]color.RGBA{'s': hex("#fffdf8"), 't': hex("#f9f1e2")}
	for r := range 8 {
		row := wisp[(r+f)%len(wisp)]
		if r < 2 {
			row = map[bool]string{true: row, false: "..."}[r == 1]
		}
		c.Stamp(x, y+r, []string{row}, pal)
	}
}

// Grace reads on the couch under a blanket; now and then she looks up, or turns a page.
func Grace(f int) *Canvas {
	c := NewCanvas(28, 34)
	glance := f >= 8 && f <= 11
	page := -1
	if f >= 20 && f <= 23 {
		page = f - 20
	}

	hair := lit(hex("#2b2628"), hex("#211d1f"), hex("#4a4246"), hex("#151214"))
	c.Draw(Union(Ellipse(14, 10, 7.5, 7), Capsule(8, 11, 7.5, 23, 2.6), Capsule(20, 11, 20.5, 23, 2.6), Box(8, 11, 20, 20)), hair)

	cardigan := lit(hex("#d98f8f"), hex("#bf7474"), hex("#ecabab"), hex("#94545a"))
	c.Draw(Inter(Capsule(14, 22.5, 14, 30, 6.5), Box(0, 0, 27, 31)), cardigan)
	c.Draw(Box(13, 15, 15, 17), skin)
	c.Draw(Box(12, 17, 16, 19), lined(hex("#fbf3e4"), hex("#c9b89c")))

	blanket := lit(hex("#f3e7d1"), hex("#e2cfae"), hex("#fbf4e6"), hex("#b8a07c"))
	lap := Union(Ellipse(15, 30, 11, 3.8), Ellipse(22.5, 28.5, 4.6, 3.6))
	c.Draw(lap, blanket)
	for y := range c.H {
		for x := range c.W {
			if (x+1)%5 == 0 && hit(lap, x, y) && hit(lap, x, y-1) && hit(lap, x, y+1) {
				c.Set(x, y, hex("#e2a37d"))
			}
		}
	}

	c.Draw(Capsule(8.5, 18, 9, 24, 2.2), cardigan)
	c.Draw(Capsule(19.5, 18, 19, 24, 2.2), cardigan)

	pages := lined(hex("#fdf8ec"), hex("#b8a98f"))
	switch page {
	case 0:
		c.Draw(Box(16, 17, 18, 20), pages)
	case 1:
		c.Draw(Box(13, 15, 15, 20), pages)
	case 2:
		c.Draw(Box(10, 17, 12, 20), pages)
	}
	c.Draw(Box(9, 20, 19, 26), lit(hex("#4f8f8d"), hex("#3f7472"), hex("#6aa9a6"), hex("#2f5654")))
	c.Draw(Box(14, 20, 14, 26), flat(hex("#3f7472")))
	c.Draw(Box(11, 22, 12, 22), flat(hex("#e8c36a")))
	c.Draw(Ellipse(9.5, 24.5, 1.6, 1.6), skin)
	c.Draw(Ellipse(18.5, 24.5, 1.6, 1.6), skin)

	c.Draw(Ellipse(14, 10.5, 5, 4.8), skin)
	c.Draw(Minus(Ellipse(14, 8.4, 6.4, 5.2), Box(9, 9, 19, 20)), hair)
	if glance {
		c.Stamp(12, 10, []string{"o...o", "o...o"}, map[rune]color.RGBA{'o': eye})
	} else {
		c.Stamp(11, 11, []string{"oo.oo"}, map[rune]color.RGBA{'o': eye})
	}
	c.Set(11, 12, blush)
	c.Set(17, 12, blush)
	c.Set(14, 13, mouth)
	return c
}

// Milk sits on her bed with her back to us, watching the window. She wags, twitches an ear and
// tilts her head.
func Milk(f int) *Canvas {
	c := NewCanvas(26, 22)
	wag := 0.0
	if f < 8 {
		wag = []float64{-1, 0, 1, 0}[f%4]
	}
	twitch := f == 11 || f == 12
	tilt := 0.0
	if f >= 13 {
		tilt = 1
	}

	fur := Paint{
		Fill: hex("#fbf8f3"), Shade: hex("#e3ddd5"), Light: hex("#ffffff"), Line: hex("#8d8580"),
		ShadeAt: [2]int{0, 2}, LightAt: [2]int{0, -1},
	}
	black := Paint{Fill: hex("#2e2a2c"), Shade: hex("#221f20"), Light: hex("#575053"), Line: hex("#1a1718"), ShadeAt: [2]int{0, 2}, LightAt: [2]int{0, -1}}
	ears := black

	tail := Paint{
		Fill: hex("#f4f0ea"), Shade: hex("#ddd6cc"), Light: hex("#ffffff"), Line: hex("#8d8580"),
		ShadeAt: [2]int{0, 2}, LightAt: [2]int{0, -1},
	}

	// A round, fluffy body sitting on its haunches, with her back to us.
	c.Draw(Union(
		Ellipse(13, 15, 7, 5), Ellipse(7, 17.5, 2.8, 2.6), Ellipse(19, 17.5, 2.8, 2.6),
		Ellipse(13, 19, 7, 2.2), Ellipse(12.5, 10.8, 3.8, 2.4),
	), fur)
	c.Draw(Inter(Ellipse(10, 13.6, 3, 2.2), Ellipse(13, 15, 6.5, 4.6)), flat(black.Fill))
	// The tail curls up beside her.
	c.Draw(Union(Ellipse(19.5+wag, 12, 2, 2.6), Ellipse(20.4+wag, 9.8, 1.4, 1.4)), tail)

	// Her head is turned a little towards the window, so her snout shows.
	hx := tilt
	c.Draw(Ellipse(hx+9.5, 6.5, 1.5, 2.6), ears)
	c.Draw(Union(Ellipse(hx+12.5, 6.4, 4.4, 4), Ellipse(hx+13, 2.4, 1.8, 1.2)), fur)
	c.Draw(Inter(Ellipse(hx+14.5, 4.5, 3.4, 2.8), Ellipse(hx+12.5, 6.4, 3.6, 3.2)), flat(black.Fill))
	c.Draw(Ellipse(hx+8, 7.6, 2.2, 1.5), fur)
	if twitch {
		c.Draw(Ellipse(hx+16.6, 4.6, 1.7, 2.3), ears)
	} else {
		c.Draw(Ellipse(hx+16.4, 7.4, 1.7, 3), ears)
	}
	c.Set(int(hx)+6, 7, eye)
	c.Set(int(hx)+9, 5, eye)
	return c
}
