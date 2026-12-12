package testrig

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The theme verb (R32): a scenario replaces the theme while the editor
// runs, as a host does, and its frames go on being read by role: the
// legend's palette follows the theme, so a frame of the light theme says
// "sel" and "accent" where the dark one did, and a frame differs between
// two themes only where a role is painted differently (or not at all).
// What a theme cannot hide from a frame: text too close to its background
// is listed as faint: by the surface whatever the palette, and the rig's
// self-check fails a scenario whose text nobody could read.

// themeRoles are the roles `theme` can set, by the names of note 14.
func themeRoles(t *view.Theme) map[string]*port.Color {
	return map[string]*port.Color{
		"canvas": &t.Canvas, "panel": &t.Panel, "floating": &t.Floating, "hairline": &t.Hairline,
		"text": &t.Text, "secondary": &t.Secondary, "tertiary": &t.Tertiary, "line-number": &t.LineNumber,
		"you": &t.You, "agent": &t.Agent, "needs-you": &t.NeedsYou, "added": &t.Added, "removed": &t.Removed,
		"keyword": &t.Syntax.Keyword, "string": &t.Syntax.String, "comment": &t.Syntax.Comment,
		"number": &t.Syntax.Number, "type": &t.Syntax.Type, "punct": &t.Syntax.Punct,
		"func": &t.Syntax.Func, "field": &t.Syntax.Field,
		"selection": &t.Tints.Selection, "draft": &t.Tints.Draft, "draft-quiet": &t.Tints.DraftQuiet,
		"sent": &t.Tints.Sent, "sent-quiet": &t.Tints.SentQuiet, "done": &t.Tints.Done, "done-quiet": &t.Tints.DoneQuiet,
		"indent-guide": &t.IndentGuide, "tab-mark": &t.TabMark,
		"caret": &t.Caret, "list-row": &t.Tints.ListRow, "find-tick": &t.Tints.FindTick, "thumb": &t.Tints.Thumb,
	}
}

// parseTheme reads the arguments of `theme dark|light [compact] [ROLE=RRGGBB ...]`.
func parseTheme(args []string) (view.Theme, error) {
	const usage = "usage: theme dark|light [compact] [ROLE=RRGGBB ...]"
	var t view.Theme
	if len(args) == 0 {
		return t, fmt.Errorf(usage)
	}
	switch args[0] {
	case "dark":
	case "light":
		t.Light = true
	default:
		return t, fmt.Errorf("%s (not %q)", usage, args[0])
	}
	roles := themeRoles(&t)
	for _, a := range args[1:] {
		if a == "compact" {
			t.Density = view.DensityCompact
			continue
		}
		name, hex, ok := strings.Cut(a, "=")
		p := roles[name]
		v, err := strconv.ParseUint(hex, 16, 32)
		if !ok || p == nil || err != nil || len(hex) != 6 {
			return t, fmt.Errorf("theme: %q is not ROLE=RRGGBB with a role this verb knows", a)
		}
		*p = port.Color(v)<<8 | 0xff
	}
	return t, nil
}

// setTheme applies r.theme to whatever is open and makes the legend's
// palette follow it.
func (r *run) setTheme() {
	t := r.theme
	if r.loop != nil {
		r.themeIssues = r.loop.W.SetTheme(t)
		t = r.loop.W.Theme()
	} else {
		if t.Code == (port.FontSpec{}) {
			t.Code = Font
		}
		r.themeIssues = t.Check()
		t.SolidCaret = true
		r.ed.SetTheme(t)
		r.sf.Invalidate()
	}
	p := PaletteFor(t)
	r.pal = &p
}

// dump is the last frame as text, read with the palette of the theme in
// use.
func (r *run) dump() string { return r.dumpRegion(r.sf.Grid().All()) }

func (r *run) dumpRegion(rg textsurface.Region) string {
	if r.pal == nil {
		return r.sf.DumpRegion(rg)
	}
	return r.sf.Grid().Dump(*r.pal, rg)
}

// issueNames are the pairs the theme's check reported when it was applied.
func (r *run) issueNames() string {
	var s []string
	for _, i := range r.themeIssues {
		s = append(s, i.Pair)
	}
	return strings.Join(s, " | ")
}

// themeInUse is the resolved theme the frames are painted with.
func (r *run) themeInUse() view.Theme {
	if r.loop != nil {
		return r.loop.W.Theme()
	}
	return r.ed.Theme
}

// roleColours are all the colours of a theme: every port.Color in it.
func roleColours(t view.Theme) map[port.Color]bool {
	set := map[port.Color]bool{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch {
		case v.Type() == reflect.TypeOf(port.Color(0)):
			set[port.Color(v.Uint())] = true
		case v.Kind() == reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				walk(v.Field(i))
			}
		}
	}
	walk(reflect.ValueOf(t))
	// and the list's tokens, made of them (view's TestListStyleIsMadeOfRoles:
	// roles, and an item head's band, a file head's surface halfway over
	// the canvas)
	walk(reflect.ValueOf(t.ListStyle()))
	return set
}

// checkRoles runs after every frame of every scenario: each colour in the
// frame (text, background, mark) is a role of the theme in use. A colour
// that is none was written down in drawing code, or was kept from a theme
// since replaced; either way a host's theme does not reach it (R32). The
// source test in view/ bans the literal; this catches what it cannot see
// (a colour computed while painting, a view that missed SetTheme).
func (r *run) checkRoles() {
	if r.roleSaid || r.sf == nil {
		return
	}
	set := roleColours(r.themeInUse())
	g := r.sf.Grid()
	bad := func(row, col int, what string, c port.Color) bool {
		if c == 0 || set[c] {
			return false
		}
		r.roleSaid = true
		r.t.Errorf("%s: rig self-check: row %d col %d: %s #%08x is not a role of the theme in use\nframe:\n%s",
			r.sc.Path, row, col, what, uint32(c), r.dump())
		return true
	}
	for row := 0; row < g.Rows; row++ {
		for col := 0; col < g.Cols; col++ {
			c := g.At(row, col)
			if c.Text != "" && c.Text != " " && bad(row, col, "text colour", c.FG) {
				return
			}
			if bad(row, col, "background", c.BG) {
				return
			}
			for _, m := range c.Marks {
				if bad(row, col, "mark colour", m.Color) {
					return
				}
			}
		}
	}
}

// cellColours is the colour probe: the text and background colours of the
// cell at rc ("R:C") in the last frame.
func (r *run) cellColours(rc string) (string, error) {
	a, b, ok := strings.Cut(rc, ":")
	row, err1 := strconv.Atoi(a)
	col, err2 := strconv.Atoi(b)
	g := r.sf.Grid()
	if !ok || err1 != nil || err2 != nil || row < 0 || row >= g.Rows || col < 0 || col >= g.Cols {
		return "", fmt.Errorf("no cell %s in a grid of %d rows and %d columns", rc, g.Rows, g.Cols)
	}
	hex := func(c port.Color, painted bool) string {
		if !painted || c == 0 {
			return "-"
		}
		return fmt.Sprintf("%06x", uint32(c)>>8)
	}
	c := g.At(row, col)
	return hex(c.FG, strings.TrimSpace(c.Text) != "") + " on " + hex(c.BG, true), nil
}
