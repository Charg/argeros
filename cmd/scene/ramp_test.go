package main

import (
	"image/color"
	"math"
	"testing"
)

// luma is how light c looks, from 0 to 1.
func luma(c color.RGBA) float64 {
	return (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255
}

// hueGap is how far apart two hues are, the shortest way round, in degrees.
func hueGap(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	return math.Min(d, 360-d)
}

func TestRamp(t *testing.T) {
	for _, tc := range []struct {
		name string
		base color.RGBA
	}{
		{"wood", hex("#a86e45")},
		{"green", hex("#68a85c")},
		{"blue", hex("#7d9bc0")},
		{"yellow", hex("#e8c36a")},
		{"cream", hex("#f3e3c3")},
	} {
		p := ramp(tc.base)
		if p.Fill != tc.base {
			t.Errorf("%s: Fill = %v, want the base %v", tc.name, p.Fill, tc.base)
		}
		if want := lit(p.Fill, p.Shade, p.Light, p.Line); p != want {
			t.Errorf("%s: ramp lights differently from lit: %+v", tc.name, p)
		}
		fh, fs, _ := toHSV(p.Fill)
		sh, ss, _ := toHSV(p.Shade)
		lh, ls, _ := toHSV(p.Light)
		nh, _, _ := toHSV(p.Line)
		fl, sl, ll, nl := luma(p.Fill), luma(p.Shade), luma(p.Light), luma(p.Line)
		if !(nl < sl && sl < fl && fl < ll) {
			t.Errorf("%s: lightness line %.2f, shade %.2f, fill %.2f, light %.2f: want them rising", tc.name, nl, sl, fl, ll)
		}
		if hueGap(sh, coolHue) >= hueGap(fh, coolHue) || hueGap(nh, coolHue) >= hueGap(sh, coolHue) {
			t.Errorf("%s: hues fill %.0f, shade %.0f, line %.0f don't move toward %v", tc.name, fh, sh, nh, coolHue)
		}
		if hueGap(lh, warmHue) >= hueGap(fh, warmHue) {
			t.Errorf("%s: light's hue %.0f doesn't move from %.0f toward %v", tc.name, lh, fh, warmHue)
		}
		if ss < fs || ls > fs {
			t.Errorf("%s: saturation shade %.2f, fill %.2f, light %.2f: want shade up and light down", tc.name, ss, fs, ls)
		}
		// Each step is a real step in colour, not a rounding.
		for _, c := range []color.RGBA{p.Shade, p.Light, p.Line} {
			if c == p.Fill || c.A != 255 {
				t.Errorf("%s: a step %v is the fill or not opaque", tc.name, c)
			}
		}
	}
}

// A hue already at the target stays there rather than going past it.
func TestRampNoOvershoot(t *testing.T) {
	_, s, v := toHSV(hex("#7d9bc0"))
	p := ramp(fromHSV(coolHue, s, v))
	for _, c := range []color.RGBA{p.Shade, p.Line} {
		if h, _, _ := toHSV(c); hueGap(h, coolHue) > 2 {
			t.Errorf("a shade of a hue at %v moved to %.0f", coolHue, h)
		}
	}
	_, s, v = toHSV(hex("#e8c36a"))
	p = ramp(fromHSV(warmHue, s, v))
	if h, _, _ := toHSV(p.Light); hueGap(h, warmHue) > 2 {
		t.Errorf("the light of a hue at %v moved to %.0f", warmHue, h)
	}
}

// A grey stays grey: only its lightness changes.
func TestRampGrey(t *testing.T) {
	p := ramp(hex("#8a8a8a"))
	for _, c := range []color.RGBA{p.Shade, p.Light, p.Line} {
		if c.R != c.G || c.G != c.B {
			t.Errorf("a step of grey is %v", c)
		}
	}
	if p.Line.R >= p.Shade.R || p.Shade.R >= p.Fill.R || p.Fill.R >= p.Light.R {
		t.Errorf("grey ramp %v %v %v %v isn't ordered line, shade, fill, light", p.Line, p.Shade, p.Fill, p.Light)
	}
}

func TestHSVRoundTrip(t *testing.T) {
	for _, s := range []string{"#a86e45", "#68a85c", "#7d9bc0", "#000000", "#ffffff", "#8a8a8a", "#d0433a"} {
		c := hex(s)
		if got := fromHSV(toHSV(c)); got != c {
			t.Errorf("%s round-trips to %v", s, got)
		}
	}
}
