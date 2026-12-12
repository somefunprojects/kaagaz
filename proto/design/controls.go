package main

import "github.com/somefunprojects/kaagaz/view"

// Every control of note 14 §4, each with its states. Sizes are logical px.
// The controls the editor draws are view/controls.go's own functions (the
// spec and the product are one); the wrappers here keep the prototype's
// coordinates. Buttons, key caps, fields and the rest are the prototype's
// until the editor has them.

// vt is the editor's theme for a prototype theme: the same roles, resolved
// (tints and lengths at the code size note 14 draws at).
func (t *Theme) vt() *view.Theme {
	if v, ok := viewThemes[t]; ok {
		return v
	}
	v := view.Theme{
		Light: !t.Dark, Canvas: t.Bg, Panel: t.Panel, Floating: t.Float, Hairline: t.Hair, ControlBorder: t.HairStrong,
		Text: t.Text, Secondary: t.Text2, Tertiary: t.Text3, LineNumber: t.LineNo,
		You: t.You, Agent: t.Agent, NeedsYou: t.Needs, Added: t.Add, Removed: t.Del,
	}.Resolve()
	viewThemes[t] = &v
	return &v
}

var viewThemes = map[*Theme]*view.Theme{}

type boxState = view.BoxState

const (
	boxOpen     = view.BoxOpen     // not reviewed
	boxDone     = view.BoxDone     // reviewed
	boxLapsed   = view.BoxLapsed   // reviewed, then the lines changed
	boxPartial  = view.BoxPartial  // some parts reviewed (a group)
	boxDisabled = view.BoxDisabled // cannot be marked (the reason is beside it)
)

// Checkbox is 16x16 with a 4 px radius; (x, y) is its top-left.
// Done is deliberately neutral, not green: finished things go quiet.
func Checkbox(g *G, t *Theme, x, y float32, s boxState, focus, hover bool) {
	view.Checkbox(g.c, t.vt(), P(x+8, y+8), s, focus, hover)
}

type btnKind int

const (
	btnPrimary btnKind = iota // filled; at most one per view
	btnQuiet                  // hairline
	btnBare                   // text only
)

type btnState int

const (
	stRest btnState = iota
	stHover
	stPressed
	stFocus
	stDisabled
)

// Button is 26 high (h), 6 px radius, 12 px side padding, label in UI 13 medium,
// optional key cap after the label. Returns its width. (x, y) is top-left.
func Button(g *G, t *Theme, x, y float32, label, key string, k btnKind, s btnState) float32 {
	const h = 26
	f := t.ui(szUI, wMedium)
	kf := t.ui(szMicro, 400)
	w := g.Tw(label, f) + 24
	if key != "" {
		w += g.Tw(key, kf) + 8
	}
	fg := t.Text
	switch k {
	case btnPrimary:
		bg := t.You
		switch s {
		case stHover:
			bg = Over(A(t.Text, 0.12), t.You)
		case stPressed:
			bg = Over(A(t.Bg, 0.18), t.You)
		case stDisabled:
			bg = t.Hair
		}
		g.RR(x, y, x+w, y+h, 6, bg)
		fg = t.OnYou
		if s == stDisabled {
			fg = t.Text3
		}
	case btnQuiet:
		switch s {
		case stHover:
			g.RR(x, y, x+w, y+h, 6, t.RowHover)
		case stPressed:
			g.RR(x, y, x+w, y+h, 6, t.RowSel)
		}
		g.Ring(x, y, x+w, y+h, 6, 1, t.HairStrong)
		if s == stDisabled {
			fg = t.Text3
		}
	case btnBare:
		fg = t.Text2
		if s == stHover || s == stPressed {
			g.RR(x, y, x+w, y+h, 6, t.RowHover)
			fg = t.Text
		}
	}
	if s == stFocus {
		g.Ring(x-3, y-3, x+w+3, y+h+3, 9, 2, A(t.You, 0.55))
	}
	ex := g.T(x+12, y+17.5, label, f, fg)
	if key != "" {
		g.T(ex+8, y+17, key, kf, A(fg, 0.62))
	}
	return w
}

// KeyCap draws a key hint: UI 11 in a 1 px rounded box, 18 high. Returns its width.
func KeyCap(g *G, t *Theme, x, y float32, key string) float32 {
	f := t.ui(szMicro, 400)
	w := g.Tw(key, f) + 10
	if w < 18 {
		w = 18
	}
	g.Ring(x, y, x+w, y+18, 4, 1, t.HairStrong)
	g.TC(x+w/2, y+13, key, f, t.Text2)
	return w
}

// Chevron is the disclosure mark, 8 px, pointing right (closed) or down (open).
func Chevron(g *G, t *Theme, cx, cy float32, open bool, c Color) {
	view.Chevron(g.c, t.vt(), P(cx, cy), open, c)
}

// Cross is the close/dismiss mark, 8 px.
func Cross(g *G, cx, cy float32, c Color) {
	g.Line(1.3, c, P(cx-3.5, cy-3.5), P(cx+3.5, cy+3.5))
	g.Line(1.3, c, P(cx+3.5, cy-3.5), P(cx-3.5, cy+3.5))
}

// Field is a text field: 1 px border (1.5 px You when focused), 6 px radius,
// 10 px side padding, placeholder in tertiary. Caret is 2 px, You.
func Field(g *G, t *Theme, x, y, w, h float32, text, placeholder string, f Font, focus bool) {
	g.RR(x, y, x+w, y+h, 6, t.Bg)
	if focus {
		g.Ring(x, y, x+w, y+h, 6, 1.5, t.You)
	} else {
		g.Ring(x, y, x+w, y+h, 6, 1, t.HairStrong)
	}
	base := y + h/2 + f.Size*0.36
	if text == "" {
		g.T(x+10, base, placeholder, f, t.Text3)
		if focus {
			g.Fill(x+10, base-f.Size, x+12, base+f.Size*0.3, t.You)
		}
		return
	}
	ex := g.T(x+10, base, text, f, t.Text)
	if focus {
		g.Fill(ex+1, base-f.Size, ex+3, base+f.Size*0.3, t.You)
	}
}

// Scrollbar: a 6 px thumb in a 12 px lane at the pane's right edge: faint at
// rest (text at 12 %), stronger while scrolling or under the pointer (22 %).
// Ticks sit at the lane's right and are always shown: yours 3 x 3, the agent's
// 6 x 2 (shape, not only hue), needs-you 3 x 3.
func Scrollbar(g *G, t *Theme, x1, y0, y1, from, to float32, ticks map[float32]Color, active bool) {
	view.ScrollThumb(g.c, t.vt(), x1, y0, y1, from, to, active)
	for at, c := range ticks {
		view.ScrollTick(g.c, t.vt(), x1, y0+at*(y1-y0), c, c == t.Agent, "")
	}
}

// Dot is the 6 px round state dot (needs you, failed, and your own marks).
func Dot(g *G, cx, cy float32, c Color) { view.Dot(g.c, dotTheme, P(cx, cy), c) }

var dotTheme = &view.Theme{Space: view.Theme{}.Resolve().Space}

// AgentMark is the agent's mark: a 7 px square. Yours are round.
func AgentMark(g *G, t *Theme, cx, cy float32) { view.AgentMark(g.c, t.vt(), P(cx, cy)) }

// Counter draws "● label" in a pane header, laid out from the right; returns
// the right edge for the next thing to its left.
func Counter(g *G, t *Theme, xr, base float32, label string, c Color, dot bool) float32 {
	f := t.ui(szSmall, 400)
	x := g.TR(xr, base, label, f, t.Text2)
	if dot {
		Dot(g, x-9, base-4, c)
		x -= 16
	}
	return x - 20
}

// CounterPlain is a state he cannot act on (an agent working): words only, tertiary.
func CounterPlain(g *G, t *Theme, xr, base float32, label string) float32 {
	return g.TR(xr, base, label, t.ui(szSmall, 400), t.Text3) - 20
}

// HelpCap is the one hint at rest: a "?" key cap at the header's right end.
// It is the pointer's way to the keys, and the summon box's "?" for the keyboard.
func HelpCap(g *G, t *Theme, xr float32) float32 {
	KeyCap(g, t, xr-18, 11, "?")
	return xr - 18 - 16
}

// TruncMid cuts s in the middle (file names: both ends matter).
func TruncMid(g *G, s string, f Font, w float32) string {
	if g.Tw(s, f) <= w {
		return s
	}
	r := []rune(s)
	for n := len(r) - 1; n > 2; n-- {
		a := (n + 1) / 2
		if t := string(r[:a]) + "…" + string(r[len(r)-(n-a):]); g.Tw(t, f) <= w {
			return t
		}
	}
	return "…"
}

// pathFit draws dim directory + strong name inside w. Order of giving way:
// the directory is cut from its head, then dropped; then the name is cut in the middle.
// Returns the x after the name.
func pathFit(g *G, t *Theme, x, base, w float32, dir, name string, nameW int, nc Color) float32 {
	df, nf := t.ui(szUI, 400), t.ui(szUI, nameW)
	nw := g.Tw(name, nf)
	if nw > w {
		return g.T(x, base, TruncMid(g, name, nf, w), nf, nc)
	}
	if d := g.TruncHead(dir, df, w-nw); d != "…" {
		x = g.T(x, base, d, df, t.Text3)
	}
	return g.T(x, base, name, nf, nc)
}

// Header draws a pane header's left side between x0 and xr (the counters'
// left edge, laid out first). The symbol is the first thing to go.
func Header(g *G, t *Theme, x0, xr float32, dir, name, sym string) {
	avail := xr - (x0 + pad)
	symW := float32(0)
	if sym != "" {
		symW = g.Tw(sym, t.ui(szUI, 400)) + 24
	}
	full := g.Tw(dir, t.ui(szUI, 400)) + g.Tw(name, t.ui(szUI, wBold))
	if full+symW > avail {
		sym, symW = "", 0
	}
	x := pathFit(g, t, x0+pad, 25, avail-symW, dir, name, wBold, t.Text)
	if sym != "" {
		Chevron(g, t, x+12, 21, false, t.Text3)
		g.T(x+24, 25, sym, t.ui(szUI, 400), t.Text2)
	}
}
