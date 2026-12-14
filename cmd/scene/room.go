package main

import "math"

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

// Room draws the background; frame moves the clouds one pixel along.
func Room(frame int) *Canvas {
	c := NewCanvas(roomW, roomH)
	wall(c)
	window(c, frame)
	floor(c)
	desk(c)
	couch(c)
	dogBed(c)
	plants(c)
	return c
}

func wall(c *Canvas) {
	c.Draw(Box(0, 0, roomW-1, 80), flat(hex("#efdcb9")))
	// A warm glow on the wall around the window.
	c.Draw(Ellipse(148, 36, 62, 40), flat(hex("#f4e4c4")))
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

func window(c *Canvas, frame int) {
	sky := []struct {
		y   int
		col string
	}{{glassY0, "#86bde3"}, {22, "#97c9e9"}, {29, "#a9d3ee"}, {36, "#bfdff2"}, {43, "#d4eaf4"}}
	for i, band := range sky {
		end := glassY1
		if i+1 < len(sky) {
			end = sky[i+1].y - 1
		}
		c.Draw(Box(glassX0, band.y, glassX1, end), flat(hex(band.col)))
	}

	// Clouds live on a strip glassW wide that wraps, shifted one pixel a frame.
	cloud := Union(
		Ellipse(9, 22, 6.5, 2.6), Ellipse(11, 19.8, 3.8, 2.8), Ellipse(5.5, 21, 3, 2.2),
		Ellipse(30, 30, 5, 2), Ellipse(32, 28.2, 3, 2.2), Ellipse(27, 29.5, 2.2, 1.6),
		Ellipse(20, 40, 3.5, 1.3), Ellipse(21, 39, 1.8, 1.2),
	)
	strip := func(x, y float64) bool {
		u := math.Mod(x-glassX0-float64(frame), glassW)
		if u < 0 {
			u += glassW
		}
		return cloud(u, y) || cloud(u+glassW, y) || cloud(u-glassW, y)
	}
	glass := Box(glassX0, glassY0, glassX1, glassY1)
	clouds := Inter(glass, strip)
	c.Draw(clouds, Paint{Fill: hex("#ffffff"), Shade: hex("#dce9f2"), ShadeAt: [2]int{0, 1}})

	// Hills, trees and a little red-roofed house.
	c.Draw(Inter(glass, Ellipse(138, 60, 34, 12)), flat(hex("#a9cf93")))
	c.Draw(Inter(glass, Union(Ellipse(131, 48, 3, 3.5), Ellipse(135, 47.5, 2.5, 3))), flat(hex("#76ad66")))
	c.Draw(Inter(glass, Box(151, 46, 156, 49)), flat(hex("#fbf3e4")))
	c.Draw(Inter(glass, Poly(149.5, 46, 153.5, 42.5, 157.5, 46)), flat(hex("#c8553d")))
	c.Draw(Inter(glass, Box(153, 48, 153, 49)), flat(hex("#8a5a3a")))
	c.Draw(Inter(glass, Ellipse(163, 63, 26, 13)), flat(hex("#7fb36a")))
	c.Draw(Inter(glass, Union(Ellipse(163, 48, 3, 4), Ellipse(166.5, 49.5, 2.5, 3))), flat(hex("#5a9a58")))

	// Glints on the glass.
	glint := hex("#eaf5fb")
	for i := range 4 {
		c.Set(130+i, 27-i, glint)
		c.Set(151+i, 51-i, glint)
	}
	c.Set(132, 27, glint)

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

func floor(c *Canvas) {
	sun := Poly(124, 81, 174, 81, 199, 106, 199, 111, 150, 111)
	for y := 81; y < roomH; y++ {
		row := (y - 81) / 5
		for x := range roomW {
			seam := (y-81)%5 == 4 || (x+row*23)%41 == 0
			in := hit(sun, x, y)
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
	c.Draw(Box(10, 41, 36, 57), flat(hex("#23384a")))
	code := []string{"#8fd1c1", "#f2c879", "#e49a8c", "#a7b8e8", "#8fd1c1", "#f2c879", "#a7b8e8", "#e49a8c"}
	indent := []int{0, 2, 4, 4, 2, 4, 0, 2}
	length := []int{12, 16, 9, 14, 18, 7, 11, 15}
	for i, col := range code {
		x := 12 + indent[i]
		c.Draw(Box(x, 42+2*i, x+length[i]-1, 42+2*i), flat(hex(col)))
	}
	c.Draw(Box(17, 62, 35, 63), Paint{Fill: hex("#e8e2d6"), Shade: hex("#c9c1b1"), ShadeAt: [2]int{0, 1}})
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

func plants(c *Canvas) {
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
	vine := flat(hex("#4f8c4a"))
	c.Draw(Capsule(61, 13, 59, 30, 0.5), vine)
	c.Draw(Capsule(64, 14, 65, 24, 0.5), vine)
	c.Draw(Capsule(67, 13, 69, 34, 0.5), vine)
	for _, l := range [][2]float64{{59, 18}, {60, 24}, {58.5, 29}, {65, 19}, {65.5, 23}, {68, 18}, {68.5, 25}, {69.5, 31}} {
		c.Draw(Ellipse(l[0], l[1], 1.4, 1.1), flat(hex("#68a85c")))
	}
	c.Draw(Ellipse(64, 12.5, 4.5, 3), lit(hex("#efe6d6"), hex("#d9cdb8"), hex("#fbf6ec"), hex("#a38469")))
}
