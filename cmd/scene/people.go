package main

import (
	"image/color"
	"math"
)

var (
	skin  = Paint{Fill: hex("#f6d2b0"), Line: hex("#c08d6c")}
	eye   = hex("#3a2722")
	blush = hex("#f2a7a0")
	mouth = hex("#c6786a")
)

// breath is 1 while a character has breathed in: the last in seconds of every period.
func breath(t, period, in float64) int {
	if math.Mod(t, period) >= period-in {
		return 1
	}
	return 0
}

func between(t, from, to float64) bool { return t >= from && t < to }

// Chris's loop, which his monitor shares: the code on it moves only while he types.
const (
	chrisLoop = 24.0
	typeStep  = 0.2
)

type armPose int

const (
	armRest armPose = iota
	armReach
	armSip
	armWave
)

type chrisPose struct {
	breath int
	typing bool
	glance bool // his head turned a little towards the coffee
	arm    armPose
	wave   int // which way his waving hand has gone
	steam  int // how far the steam has risen
}

// chrisAt is what Chris is doing t seconds into his loop: he types, stops to look at his coffee
// and drinks some, types on, and stops to think.
func chrisAt(t float64) chrisPose {
	p := chrisPose{breath: breath(t, 4, 1.6), steam: int(t / 0.6)}
	switch {
	case between(t, 7, 8.2):
		p.glance = true
	case between(t, 8.2, 8.8), between(t, 10.4, 11):
		p.glance, p.arm = true, armReach
	case between(t, 8.8, 10.4):
		p.glance, p.arm = true, armSip
	case between(t, 11, 11.6), between(t, 19, 20.6):
	default:
		p.typing = true
	}
	return p
}

func chrisIdle(t float64) *Canvas { return drawChris(chrisAt(t)) }

// chrisWave is Chris raising a hand to wave, without looking away from his screen, when he's
// tapped.
func chrisWave(t float64) *Canvas {
	p := chrisPose{steam: int(t / 0.6)}
	if between(t, 0.2, 2.2) {
		p.arm, p.wave = armWave, int(t/0.2)%2
	}
	return drawChris(p)
}

// drawChris draws Chris at his desk with his back to us, facing the monitor, his mug beside him.
func drawChris(p chrisPose) *Canvas {
	c := NewCanvas(32, 52)
	chair := lit(hex("#6b7685"), hex("#566070"), hex("#8592a3"), hex("#3a414d"))
	metal := lined(hex("#4a525f"), hex("#3a414d"))
	c.Draw(Capsule(4, 48, 24, 48, 1), metal)
	c.Draw(Box(13, 40, 15, 46), metal)
	for _, x := range []float64{4, 14, 24} {
		c.Draw(Ellipse(x+0.5, 50.5, 1.4, 1.4), flat(hex("#2d3342")))
	}
	c.Draw(Capsule(5, 38, 23, 38, 2), chair)

	// The mug on the desk, steaming, unless it's at his lips.
	if p.arm != armSip {
		steam(c, 25, 10, p.steam)
		c.Draw(Box(29, 20, 29, 21), lined(hex("#fbf7ef"), hex("#8c7f6e")))
		c.Draw(Box(25, 19, 28, 23), Paint{Fill: hex("#fbf7ef"), Shade: hex("#ddd5c6"), Line: hex("#8c7f6e"), ShadeAt: [2]int{-2, 0}})
		c.Draw(Box(25, 19, 28, 19), flat(hex("#6b4226")))
	}

	// Everything above the chair rises a pixel as he breathes in.
	b := NewCanvas(32, 52)
	sweater := lit(hex("#e3b25a"), hex("#c4914a"), hex("#f2cd7f"), hex("#8f6634"))
	b.Draw(Capsule(6.5, 20, 5.5, 30, 2.4), sweater)
	switch p.arm {
	case armRest:
		b.Draw(Capsule(21.5, 20, 22.5, 29, 2.4), sweater)
	case armReach:
		b.Draw(Capsule(21.5, 20, 23.5, 21, 2.2), sweater)
	case armSip:
		b.Draw(Capsule(21.5, 20, 19.5, 13, 2.2), sweater)
	case armWave:
		b.Draw(Capsule(21.5, 20, 24+float64(p.wave), 13, 2.2), sweater)
	}
	b.Draw(Union(Ellipse(14, 21, 8, 4.5), Box(7, 21, 21, 34)), sweater)
	switch p.arm {
	case armReach:
		b.Draw(Ellipse(24.6, 21.4, 1.3, 1.3), skin)
	case armWave:
		b.Draw(Ellipse(25+2*float64(p.wave), 9.5, 1.6, 1.9), skin)
	}

	// Neck, ears and the back of his head.
	hx := 0.0
	if p.glance {
		hx = 1
	}
	b.Draw(Box(12, 13, 16, 17), skin)
	b.Draw(Ellipse(hx+7.6, 10, 1.3, 1.8), skin)
	head := Union(Ellipse(hx+14, 8.6, 6.2, 6.2), Ellipse(hx+14, 13.5, 4.6, 2.2))
	hair := lit(hex("#6b4a32"), hex("#5c3f2a"), hex("#8c6646"), hex("#3e2a1d"))
	b.Draw(Ellipse(hx+20.4, 10, 1.3, 1.8), skin)
	b.Draw(head, hair)
	strand := hex("#8c6646")
	b.Set(int(hx)+12, 5, strand)
	b.Set(int(hx)+13, 6, strand)
	b.Set(int(hx)+16, 7, strand)
	b.Set(int(hx)+17, 8, strand)
	b.Set(int(hx)+11, 10, hex("#5c3f2a"))
	c.Over(b, 0, -p.breath)

	// The chair back covers his lower back.
	c.Draw(Union(Ellipse(14, 26, 8.5, 3.5), Box(6, 26, 22, 35)), chair)
	c.Draw(Box(10, 28, 18, 28), flat(hex("#8592a3")))
	return c
}

// steam rises from a mug: a wisp pattern that scrolls up a row each step.
func steam(c *Canvas, x, y, f int) {
	wisp := []string{".s.", "..s", "..t", ".t.", "s..", "t..", ".s.", "..."}
	pal := map[rune]color.RGBA{'s': hex("#fffdf8"), 't': hex("#f9f1e2")}
	for r := range 8 {
		row := wisp[(r+f)%len(wisp)]
		if r == 0 {
			row = "..."
		}
		c.Stamp(x, y+r, []string{row}, pal)
	}
}

type gracePose struct {
	breath      int
	look, smile bool // looking up from her book, smiling
	page        int  // how far a page has turned; -1 for none
	wave        int  // which way her waving hand has gone; -1 when she isn't waving
}

// graceIdle is Grace reading t seconds into her loop: she looks up now and then, blinking, and
// turns a page.
func graceIdle(t float64) *Canvas {
	p := gracePose{breath: breath(t, 5, 2), page: -1, wave: -1}
	switch {
	case between(t, 4, 5.6):
		p.look = !between(t, 4.8, 5.0)
	case between(t, 10, 10.8):
		p.page = int((t - 10) / 0.2)
	case between(t, 14.4, 16.8):
		p.look = !between(t, 15.6, 15.8)
		p.smile = between(t, 15, 16.4)
	}
	return drawGrace(p)
}

// graceWave is Grace looking up to wave when she's tapped.
func graceWave(t float64) *Canvas {
	p := gracePose{look: true, smile: true, page: -1, wave: -1}
	if between(t, 0.2, 2.2) {
		p.wave = int(t/0.2) % 2
	}
	return drawGrace(p)
}

// drawGrace draws Grace reading on the couch under a blanket.
func drawGrace(p gracePose) *Canvas {
	c := NewCanvas(28, 34)
	hair := lit(hex("#2b2628"), hex("#211d1f"), hex("#4a4246"), hex("#151214"))
	cardigan := lit(hex("#d98f8f"), hex("#bf7474"), hex("#ecabab"), hex("#94545a"))

	// Her back and shoulders, behind the blanket, rise as she breathes in; so does all of her in
	// front of it.
	back := NewCanvas(28, 34)
	back.Draw(Union(Ellipse(14, 10, 7.5, 7), Capsule(8, 11, 7.5, 23, 2.6), Capsule(20, 11, 20.5, 23, 2.6), Box(8, 11, 20, 20)), hair)
	back.Draw(Inter(Capsule(14, 22.5, 14, 30, 6.5), Box(0, 0, 27, 31)), cardigan)
	back.Draw(Box(13, 15, 15, 17), skin)
	back.Draw(Box(12, 17, 16, 19), lined(hex("#fbf3e4"), hex("#c9b89c")))
	c.Over(back, 0, -p.breath)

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

	f := NewCanvas(28, 34)
	f.Draw(Capsule(8.5, 18, 9, 24, 2.2), cardigan)
	if p.wave < 0 {
		f.Draw(Capsule(19.5, 18, 19, 24, 2.2), cardigan)
	}
	// A page lifts off the right, stands up and falls to the left.
	pages := lined(hex("#fdf8ec"), hex("#b8a98f"))
	switch p.page {
	case 0:
		f.Draw(Box(16, 18, 18, 19), pages)
	case 1:
		f.Draw(Box(15, 15, 17, 19), pages)
	case 2:
		f.Draw(Box(13, 14, 15, 19), pages)
	case 3:
		f.Draw(Box(10, 16, 12, 19), pages)
	}
	f.Draw(Box(9, 20, 19, 26), lit(hex("#4f8f8d"), hex("#3f7472"), hex("#6aa9a6"), hex("#2f5654")))
	f.Draw(Box(14, 20, 14, 26), flat(hex("#3f7472")))
	f.Draw(Box(11, 22, 12, 22), flat(hex("#e8c36a")))
	f.Draw(Ellipse(9.5, 24.5, 1.6, 1.6), skin)
	if p.wave < 0 {
		f.Draw(Ellipse(18.5, 24.5, 1.6, 1.6), skin)
	}

	f.Draw(Ellipse(14, 10.5, 5, 4.8), skin)
	f.Draw(Minus(Ellipse(14, 8.4, 6.4, 5.2), Box(9, 9, 19, 20)), hair)
	eyes := map[rune]color.RGBA{'o': eye}
	if p.look {
		f.Stamp(12, 10, []string{"o...o", "o...o"}, eyes)
	} else {
		f.Stamp(12, 11, []string{"oo.oo"}, eyes)
	}
	f.Set(11, 12, blush)
	f.Set(17, 12, blush)
	if p.smile {
		// A curved smile, its corners turned up.
		f.Stamp(12, 13, []string{"m...m", ".mmm."}, map[rune]color.RGBA{'m': mouth})
	} else {
		f.Set(14, 13, mouth)
	}
	if p.wave >= 0 {
		f.Draw(Capsule(19.5, 18, 22+float64(p.wave), 11, 2.2), cardigan)
		f.Draw(Ellipse(22.5+2*float64(p.wave), 8.6, 1.7, 1.9), skin)
	}
	c.Over(f, 0, -p.breath)
	return c
}

type milkPose struct {
	breath, wag int
	tilt, lift  int // her head turned towards the window, and raised to the clouds
	hop         int
	twitch      bool // an ear up
}

// milkIdle is Milk watching the window t seconds into her loop: she wags in bursts, tilts her
// head, twitches an ear and looks up at the clouds.
func milkIdle(t float64) *Canvas {
	p := milkPose{breath: breath(t, 3, 1.2)}
	if between(t, 0, 1.8) || between(t, 13.2, 15) {
		p.wag = []int{-1, 0, 1, 0}[int(t/0.15)%4]
	}
	switch {
	case between(t, 4.5, 6.3):
		p.tilt = 1
	case between(t, 9.6, 12):
		p.tilt, p.lift = 1, 1
	}
	p.twitch = between(t, 8.1, 8.4) || between(t, 11.1, 11.4)
	return drawMilk(p)
}

// milkHappy is Milk hopping and wagging hard when she's tapped.
func milkHappy(t float64) *Canvas {
	p := milkPose{twitch: true, wag: []int{-1, 1}[int(t/0.15)%2]}
	if between(t, 0.15, 0.6) {
		p.hop = []int{1, 2, 1}[int((t-0.15)/0.15)]
	}
	return drawMilk(p)
}

// drawMilk draws Milk sitting on her bed with her back to us, watching the window. The top two
// rows are room for her to hop.
func drawMilk(p milkPose) *Canvas {
	fur := Paint{
		Fill: hex("#fbf8f3"), Shade: hex("#e3ddd5"), Light: hex("#ffffff"), Line: hex("#8d8580"),
		ShadeAt: [2]int{0, 2}, LightAt: [2]int{0, -1},
	}
	black := Paint{Fill: hex("#2e2a2c"), Shade: hex("#221f20"), Light: hex("#575053"), Line: hex("#1a1718"), ShadeAt: [2]int{0, 2}, LightAt: [2]int{0, -1}}
	tail := Paint{
		Fill: hex("#f4f0ea"), Shade: hex("#ddd6cc"), Light: hex("#ffffff"), Line: hex("#8d8580"),
		ShadeAt: [2]int{0, 2}, LightAt: [2]int{0, -1},
	}

	// A round, fluffy body sitting on its haunches.
	dog := NewCanvas(26, 22)
	dog.Draw(Union(
		Ellipse(13, 15, 7, 5), Ellipse(7, 17.5, 2.8, 2.6), Ellipse(19, 17.5, 2.8, 2.6),
		Ellipse(13, 19, 7, 2.2), Ellipse(12.5, 10.8, 3.8, 2.4),
	), fur)
	dog.Draw(Inter(Ellipse(10, 13.6, 3, 2.2), Ellipse(13, 15, 6.5, 4.6)), flat(black.Fill))

	// Her tail and head rise as she breathes in.
	up := NewCanvas(26, 22)
	wag := float64(p.wag)
	up.Draw(Union(Ellipse(19.5+wag, 12, 2, 2.6), Ellipse(20.4+wag, 9.8, 1.4, 1.4)), tail)
	hx, hy := float64(p.tilt), -float64(p.lift)
	up.Draw(Ellipse(hx+9.5, hy+6.5, 1.5, 2.6), black)
	up.Draw(Union(Ellipse(hx+12.5, hy+6.4, 4.4, 4), Ellipse(hx+13, hy+2.4, 1.8, 1.2)), fur)
	up.Draw(Inter(Ellipse(hx+14.5, hy+4.5, 3.4, 2.8), Ellipse(hx+12.5, hy+6.4, 3.6, 3.2)), flat(black.Fill))
	up.Draw(Ellipse(hx+8, hy+7.6, 2.2, 1.5), fur)
	if p.twitch {
		up.Draw(Ellipse(hx+16.6, hy+4.6, 1.7, 2.3), black)
	} else {
		up.Draw(Ellipse(hx+16.4, hy+7.4, 1.7, 3), black)
	}
	up.Set(p.tilt+6, 7-p.lift, eye)
	up.Set(p.tilt+9, 5-p.lift, eye)
	dog.Over(up, 0, -p.breath)

	c := NewCanvas(26, 24)
	c.Over(dog, 0, 2-p.hop)
	return c
}
