package main

import "image/color"

// glyphs is a tiny pixel font, five rows tall: just the letters the names need.
var glyphs = map[rune][]string{
	'A': {".#.", "#.#", "###", "#.#", "#.#"},
	'C': {".##", "#..", "#..", "#..", ".##"},
	'E': {"###", "#..", "##.", "#..", "###"},
	'G': {".##", "#..", "#.#", "#.#", ".##"},
	'H': {"#.#", "#.#", "###", "#.#", "#.#"},
	'I': {"###", ".#.", ".#.", ".#.", "###"},
	'K': {"#.#", "#.#", "##.", "#.#", "#.#"},
	'L': {"#..", "#..", "#..", "#..", "###"},
	'M': {"#...#", "##.##", "#.#.#", "#...#", "#...#"},
	'R': {"##.", "#.#", "##.", "#.#", "#.#"},
	'S': {".##", "#..", ".#.", "..#", "##."},
}

var (
	plateFill   = hex("#3b3346")
	plateBorder = hex("#f6eddc")
	plateText   = hex("#fdf6e3")
	plateShadow = hex("#2a2431")
)

const plateH = 10 // border, padding, five rows of text, padding, border, and a shadow row

func textWidth(s string) int {
	w := 0
	for i, r := range s {
		if i > 0 {
			w++
		}
		w += len(glyphs[r][0])
	}
	return w
}

// Nameplate draws a game-style name tag whose top edge is centred on (cx, y).
func (c *Canvas) Nameplate(text string, cx, y int) {
	w := textWidth(text) + 6
	x0 := cx - w/2
	x1 := x0 + w - 1
	y1 := y + plateH - 2
	for py := y; py <= y1+1; py++ {
		for px := x0; px <= x1; px++ {
			corner := (px == x0 || px == x1) && (py == y || py == y1)
			switch {
			case py == y1+1:
				if px > x0 && px < x1 {
					c.Set(px, py, plateShadow)
				}
			case corner:
			case px == x0 || px == x1 || py == y || py == y1:
				c.Set(px, py, plateBorder)
			default:
				c.Set(px, py, plateFill)
			}
		}
	}
	x := x0 + 3
	for _, r := range text {
		c.Stamp(x, y+2, glyphs[r], map[rune]color.RGBA{'#': plateText})
		x += len(glyphs[r][0]) + 1
	}
}
