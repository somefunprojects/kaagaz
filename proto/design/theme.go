package main

import "fmt"

// Theme holds every colour and face of note 14. Screens take nothing else.
type Theme struct {
	Name string
	Dark bool

	// Surfaces, back to front.
	Bg, Panel, Float, Hair, HairStrong Color
	// Text: primary, secondary (labels), tertiary (hints, never the only carrier of a fact).
	Text, Text2, Text3, LineNo Color
	// Meaning. You (focus, selection, your comments); the agent's hand; needs you; added; removed/failed.
	You, Agent, Needs, Add, Del Color
	// Tints (already composited: opaque).
	AddBg, DelBg, AddEm, DelEm, SelBg, RowSel, RowHover, YouWash, AgentWash, NeedsWash Color
	// Code foregrounds: pastel on purpose; saturation belongs to state.
	Kw, Str, Com, Num, Typ Color
	OnYou                  Color // text on a You-filled button
	Shadow                 Color

	UI, Mono, Prose string // families
}

func (t *Theme) ui(size float32, weight int) Font {
	return Font{Family: t.UI, Size: size, Weight: weight}
}
func (t *Theme) mono(size float32, weight int) Font {
	return Font{Family: t.Mono, Size: size, Weight: weight}
}
func (t *Theme) prose(size float32, weight int) Font {
	return Font{Family: t.Prose, Size: size, Weight: weight}
}

// Type scale (logical px). Line heights live beside them.
const (
	szCode   = 13 // on 20
	szUI     = 13 // on 18; rows are 28 high
	szSmall  = 12 // on 16
	szMicro  = 11 // on 14: counts, key caps, line numbers
	szProse  = 15 // on 24
	szHead   = 15 // lane and stop headings, semibold
	szTitle  = 22 // on 28, one per document
	lhCode   = 20
	lhUI     = 18
	lhProse  = 24
	rowH     = 28
	headerH  = 40
	pad      = 20
	wMedium  = 500
	wBold    = 600
	noteColW = 300
)

func darkTheme() *Theme {
	t := &Theme{Name: "dark", Dark: true,
		Bg: 0x17181BFF, Panel: 0x1D1E22FF, Float: 0x25262BFF, Hair: 0x2B2D32FF, HairStrong: 0x44464DFF,
		Text: 0xE4E4E1FF, Text2: 0xA6A7A4FF, Text3: 0x8F918FFF, LineNo: 0x64666AFF,
		You: 0x6AA6FFFF, Agent: 0xAE93F2FF, Needs: 0xE2AA4CFF, Add: 0x62BD7EFF, Del: 0xEB7068FF,
		Kw: 0x9FB2DAFF, Str: 0xA9C79CFF, Com: 0x989C9AFF, Num: 0xD6B88FFF, Typ: 0x8FC7C1FF,
		OnYou: 0x0E1420FF, Shadow: 0x00000018,
		UI: "Go", Mono: "Go Mono", Prose: "Go",
	}
	t.derive(0.14, 0.32, 0.30, 0.07, 0.04, 0.10)
	return t
}

func lightTheme() *Theme {
	t := &Theme{Name: "light",
		Bg: 0xFCFCFAFF, Panel: 0xF4F4F1FF, Float: 0xFFFFFFFF, Hair: 0xE5E5E0FF, HairStrong: 0xC4C4BEFF,
		Text: 0x1E1F21FF, Text2: 0x55575AFF, Text3: 0x6E7073FF, LineNo: 0x8E9093FF,
		You: 0x1D62D6FF, Agent: 0x6B43C7FF, Needs: 0x9A5A00FF, Add: 0x1E7B3DFF, Del: 0xC0362DFF,
		Kw: 0x3D5CA6FF, Str: 0x38743AFF, Com: 0x65686BFF, Num: 0x8A5B00FF, Typ: 0x1B7472FF,
		OnYou: 0xFFFFFFFF, Shadow: 0x0000000C,
		UI: "Go", Mono: "Go Mono", Prose: "Go",
	}
	t.derive(0.10, 0.26, 0.20, 0.06, 0.035, 0.08)
	return t
}

func (t *Theme) derive(diff, em, sel, rowSel, hover, wash float64) {
	t.AddBg, t.DelBg = Over(A(t.Add, diff), t.Bg), Over(A(t.Del, diff), t.Bg)
	t.AddEm, t.DelEm = Over(A(t.Add, em), t.Bg), Over(A(t.Del, em), t.Bg)
	t.SelBg = Over(A(t.You, sel), t.Bg)
	t.RowSel, t.RowHover = Over(A(t.Text, rowSel), t.Bg), Over(A(t.Text, hover), t.Bg)
	t.YouWash, t.AgentWash, t.NeedsWash = Over(A(t.You, wash), t.Bg), Over(A(t.Agent, wash), t.Bg), Over(A(t.Needs, wash), t.Bg)
}

func printContrast() {
	for _, t := range []*Theme{darkTheme(), lightTheme()} {
		fmt.Printf("\n%s (WCAG 2 contrast ratio; body text needs 4.5, large or decorative 3.0)\n", t.Name)
		row := func(name string, fg, bg Color, need float64) {
			c := Contrast(fg, bg)
			ok := "ok"
			if c < need {
				ok = "FAILS"
			}
			fmt.Printf("  %-34s #%06X on #%06X  %5.2f  (needs %.1f) %s\n", name, fg>>8, bg>>8, c, need, ok)
		}
		for _, bg := range []struct {
			n string
			c Color
		}{{"canvas", t.Bg}, {"panel", t.Panel}, {"floating", t.Float}} {
			row("text on "+bg.n, t.Text, bg.c, 4.5)
			row("secondary on "+bg.n, t.Text2, bg.c, 4.5)
			row("tertiary on "+bg.n, t.Text3, bg.c, 4.5)
		}
		row("line number on canvas", t.LineNo, t.Bg, 3)
		row("you on canvas", t.You, t.Bg, 4.5)
		row("agent on canvas", t.Agent, t.Bg, 4.5)
		row("needs-you on canvas", t.Needs, t.Bg, 4.5)
		row("added sign on added tint", t.Add, t.AddBg, 3)
		row("removed sign on removed tint", t.Del, t.DelBg, 3)
		row("text on added tint", t.Text, t.AddBg, 4.5)
		row("text on removed tint", t.Text, t.DelBg, 4.5)
		row("text on added emphasis", t.Text, t.AddEm, 4.5)
		row("text on removed emphasis", t.Text, t.DelEm, 4.5)
		row("text on selection", t.Text, t.SelBg, 4.5)
		row("comment (code) on canvas", t.Com, t.Bg, 4.5)
		row("comment (code) on added tint", t.Com, t.AddBg, 4.5)
		row("keyword on canvas", t.Kw, t.Bg, 4.5)
		row("string on canvas", t.Str, t.Bg, 4.5)
		row("number on canvas", t.Num, t.Bg, 4.5)
		row("type on canvas", t.Typ, t.Bg, 4.5)
		row("button label on you", t.OnYou, t.You, 4.5)
		row("control border on canvas", t.HairStrong, t.Bg, 1.5)
	}
}

// Variants for the pictures Piyush chooses between (note 14 §9).
func (t *Theme) with(f func(*Theme)) *Theme { c := *t; f(&c); return &c }

// vividSyntax is today's palette (cmd/dt), for comparison.
func vividSyntax(t *Theme) {
	t.Kw, t.Str, t.Com, t.Num, t.Typ = 0xC678DDFF, 0x98C379FF, 0x7F848EFF, 0xD19A66FF, 0x61AFEFFF
}
