package main

import (
	"fmt"
	"io"
	"math"
)

// A Stray is a pixel that stands out from the art around it: lone (nothing opaque around it) or an
// orphan (no neighbour shares its colour). Some art is single pixels on purpose (the motes, eyes),
// so strays are reported, never fixed.
type Stray struct {
	X, Y int
	Kind string
}

const (
	strayLone   = "lone"
	strayOrphan = "orphan"
)

// lint returns the stray pixels on c, row by row.
func lint(c *Canvas) []Stray {
	var out []Stray
	for y := range c.H {
		for x := range c.W {
			p := c.At(x, y)
			if p.A == 0 {
				continue
			}
			opaque, same := false, false
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					q := c.At(x+dx, y+dy)
					opaque = opaque || q.A > 0
					same = same || (q.A > 0 && q == p)
				}
			}
			switch {
			case !opaque:
				out = append(out, Stray{x, y, strayLone})
			case !same:
				out = append(out, Stray{x, y, strayOrphan})
			}
		}
	}
	return out
}

// frameAt is the clip's frame at moment at, by day or by night.
func (cl Clip) frameAt(at float64, night bool) *Canvas {
	t := at
	if cl.Loop > 0 {
		t = math.Mod(at, cl.Loop)
	}
	return cl.Frame(t+eps, night)
}

// lintReport writes the stray pixels of every layer at moment at and of every prop, by day and by
// night, as "<name> <day|night> <x>,<y> <kind>" lines in canvas coordinates, then their count.
func lintReport(w io.Writer, at float64) error {
	n := 0
	report := func(name string, night bool, c *Canvas) error {
		when := "day"
		if night {
			when = "night"
		}
		for _, s := range lint(c) {
			n++
			if _, err := fmt.Fprintf(w, "%s %s %d,%d %s\n", name, when, s.X, s.Y, s.Kind); err != nil {
				return err
			}
		}
		return nil
	}
	for _, l := range layers {
		for _, night := range []bool{false, true} {
			if err := report(l.Name, night, l.Idle.frameAt(at, night)); err != nil {
				return err
			}
		}
	}
	for _, p := range props {
		if err := report(p.Name, false, p.Draw()); err != nil {
			return err
		}
		if err := report(p.Name, true, p.night()); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "%d stray pixels\n", n)
	return err
}
