package testrig

// RIG REVIEW SELF-CHECKS (2026-11-20, adversarial review of the rig).
//
// These run inside every scenario, whatever the scenario asserts. Each one
// closes a hole that was proved with a mutation of the product that left
// every scenario green:
//
//   - legibility: view.DarkTheme's plain text colour set to the background
//     colour (all plain text invisible in a window) changed no frame: the
//     legend lists text colours only for a few named roles, so a frame says
//     nothing about whether text can be seen.
//   - panics: the loop runs without Strict, so a panic in the workspace is
//     caught, counted and painted as a message; a scenario that does not
//     end with "expect panics == 0" (gutter-marks) stayed green with a
//     panic on every pointer hover.

import (
	"fmt"
	"math"

	"github.com/somefunprojects/kaagaz/port"
)

// minContrast is the least contrast ratio (WCAG 2 definition, 1 to 21)
// between a character and the opaque background it stands on. The dimmest
// text of the themes today is above 3; text nobody can read is near 1.
const minContrast = 1.5

func luminance(c port.Color) float64 {
	lin := func(v uint32) float64 {
		x := float64(v&0xff) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	u := uint32(c)
	return 0.2126*lin(u>>24) + 0.7152*lin(u>>16) + 0.0722*lin(u>>8)
}

func contrast(a, b port.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// illegible returns the first character of the last frame that cannot be
// told from its background, or "".
func (r *run) illegible() string {
	g := r.sf.Grid()
	for row := 0; row < g.Rows; row++ {
		for col := 0; col < g.Cols; col++ {
			c := g.At(row, col)
			if c.Text == "" || c.Text == " " || c.FG == 0 || c.BG&0xff != 0xff {
				continue
			}
			if k := contrast(c.FG, c.BG); k < minContrast {
				return fmt.Sprintf("row %d col %d: %q is drawn in #%08x on #%08x (contrast %.2f, under %.1f): nobody can read it",
					row, col, c.Text, uint32(c.FG), uint32(c.BG), k, minContrast)
			}
		}
	}
	return ""
}

// selfCheckFrame runs after every frame a scenario builds.
func (r *run) selfCheckFrame() {
	if r.rigSaid {
		return
	}
	if s := r.illegible(); s != "" {
		r.rigSaid = true
		r.t.Errorf("%s: rig self-check: text that cannot be seen\n%s\nframe:\n%s", r.sc.Path, s, r.dump())
	}
}

// selfCheckClose runs when a scenario ends, before the loop closes.
func (r *run) selfCheckClose() {
	if r.loop == nil {
		return
	}
	if k, last := r.loop.W.Panics(); k > 0 {
		r.t.Errorf("%s: rig self-check: the workspace caught %d panic(s) during the scenario (last: %v); a scenario is not green with an internal error",
			r.sc.Path, k, last)
	}
}
