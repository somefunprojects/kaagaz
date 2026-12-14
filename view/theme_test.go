package view

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Note 14's themes pass every check, and the numbers are the note's (and
// proto/design -contrast's).
func TestDefaultThemesPassNote14(t *testing.T) {
	for _, dark := range []bool{true, false} {
		l := DefaultTheme(dark)
		if issues := l.Check(); len(issues) != 0 {
			t.Errorf("dark=%v: %v", dark, issues)
		}
		if l.Resolve() != l {
			t.Errorf("dark=%v: the default theme is not resolved", dark)
		}
	}
	d, lt := DefaultTheme(true), DefaultTheme(false)
	for _, c := range []struct {
		name      string
		got, want float64
	}{
		{"text on canvas, dark", Contrast(d.Text, d.Canvas), 13.93},
		{"text on canvas, light", Contrast(lt.Text, lt.Canvas), 16.06},
		{"tertiary on canvas, dark", Contrast(d.Tertiary, d.Canvas), 5.59},
		{"line number on canvas, light", Contrast(lt.LineNumber, lt.Canvas), 3.12},
	} {
		if math.Abs(c.got-c.want) > 0.01 {
			t.Errorf("%s: %.2f, the note says %.2f", c.name, c.got, c.want)
		}
	}
	// a tint is the share of its role over the canvas: 14 % of added, dark
	if want := Over(WithAlpha(d.Added, 0.14), d.Canvas); d.Tints.AddedTint != want || want&0xff != 0xff {
		t.Errorf("added tint %08x, want %08x (opaque)", d.Tints.AddedTint, want)
	}
}

// R32: pastel syntax is the default (note 14 §3, option A), in both
// variants: the five tones of the note, low in chroma, and punctuation in
// the text's colour.
func TestPastelSyntaxIsTheDefault(t *testing.T) {
	want := map[bool]Syntax{
		true:  {Keyword: 0x9FB2DAFF, String: 0xA9C79CFF, Comment: 0x989C9AFF, Number: 0xD6B88FFF, Type: 0x8FC7C1FF, Punct: 0xE4E4E1FF},
		false: {Keyword: 0x3D5CA6FF, String: 0x38743AFF, Comment: 0x65686BFF, Number: 0x8A5B00FF, Type: 0x1B7472FF, Punct: 0x1E1F21FF},
	}
	for dark, w := range want {
		th := DefaultTheme(dark)
		w.Func, w.Field = th.names() // not note 14's tones: derived from them
		if th.Syntax != w {
			t.Errorf("dark=%v: syntax %+v, want note 14's %+v", dark, th.Syntax, w)
		}
		// pastel: no tone is as saturated as a meaning colour (saturation
		// belongs to state)
		for _, c := range []port.Color{th.Syntax.Keyword, th.Syntax.String, th.Syntax.Number, th.Syntax.Type} {
			if chroma(c) >= chroma(th.Removed) {
				t.Errorf("dark=%v: syntax tone %08x is as saturated as the removed role", dark, c)
			}
		}
	}
	// a new editor and a new list paint with it, and every class of the
	// stand-in lexer has its role
	e := NewEditor(NewDocument("x", buffer.Options{}), port.FontSpec{Family: "Mono", Size: 14})
	defer e.Close()
	th, def := &e.Theme, DefaultTheme(true)
	for st, c := range map[Style]port.Color{StyleText: th.Text, StyleKeyword: th.Syntax.Keyword, StyleString: th.Syntax.String,
		StyleComment: th.Syntax.Comment, StyleNumber: th.Syntax.Number, StylePunct: th.Syntax.Punct} {
		if th.Style(st) != c || c != def.Style(st) {
			t.Errorf("style %d is %08x, want %08x", st, th.Style(st), c)
		}
	}
}

func chroma(c port.Color) float64 {
	r, g, b := channels(c)
	return max(r, g, b) - min(r, g, b)
}

// The zero theme is the dark default; a role set alone moves the tints
// derived from it, a tint set alone is kept, and a bad choice is reported,
// not repaired.
func TestThemeResolveAndCheck(t *testing.T) {
	if (Theme{}).Resolve() != DefaultTheme(true) || (Theme{Light: true}).Resolve() != DefaultTheme(false) {
		t.Fatal("an empty theme does not resolve to the defaults")
	}
	l := Theme{You: 0xFF0000FF, Tints: Tints{Hover: 0x123456FF}, Code: port.FontSpec{Size: 15}, Density: DensityCompact}.Resolve()
	def := DefaultTheme(true)
	if l.Tints.Selection != Over(WithAlpha(0xFF0000FF, 0.30), def.Canvas) || l.Tints.Hover != 0x123456FF {
		t.Errorf("tints %+v", l.Tints)
	}
	if l.Code != (port.FontSpec{Family: "Go Mono", Weight: 400, Size: 15}) || l.Text != def.Text || l.Density != DensityCompact {
		t.Errorf("resolved %+v", l)
	}
	if l.Resolve() != l {
		t.Error("resolving a resolved theme changed it")
	}
	bad := Theme{Tertiary: 0x404040FF, Syntax: Syntax{Comment: 0x2A3A2FFF}}
	issues := bad.Check()
	var names []string
	for _, i := range issues {
		names = append(names, i.Pair)
		if i.Ratio >= i.Need {
			t.Errorf("%v is not below its threshold", i)
		}
	}
	got := strings.Join(names, ", ")
	for _, want := range []string{"tertiary on canvas", "tertiary on floating", "comment (code) on canvas", "comment (code) on added tint",
		"comment (code) on draft range"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q not reported; got %s", want, got)
		}
	}
	if bad.Tertiary != 0x404040FF {
		t.Error("Check changed the theme")
	}
	if r := bad.Resolve(); r.Tertiary != 0x404040FF || r.Syntax.Comment != 0x2A3A2FFF {
		t.Error("Resolve repaired a colour the check reports")
	}
}

// Every colour of a resolved theme is set and opaque, whatever was left
// unset; and every tint is its own colour in the defaults, so that a frame
// can name what it sees (ui.ColorNames) and a reader can tell two states
// apart.
func TestEveryRoleIsSet(t *testing.T) {
	for _, th := range []Theme{DefaultTheme(true), DefaultTheme(false), Theme{Canvas: 0x000000FF}.Resolve()} {
		eachColour(reflect.ValueOf(th), "", func(name string, c port.Color) {
			if mayBeUnset[name] && c == 0 {
				return // read through its method (literals_test.go)
			}
			if c == 0 || c&0xff != 0xff {
				t.Errorf("light=%v: %s is %08x: not set, or not opaque", th.Light, name, uint32(c))
			}
		})
		seen := map[port.Color]string{}
		eachColour(reflect.ValueOf(th.Tints), "Tints", func(name string, c port.Color) {
			if mayBeUnset[name] && c == 0 {
				return // as above
			}
			if was, ok := seen[c]; ok {
				t.Errorf("light=%v: %s and %s are the same colour %08x", th.Light, was, name, uint32(c))
			}
			seen[c] = name
		})
	}
}

// mayBeUnset are the colours a host sets apart (theme.go), by path: never
// filled, 0 in a resolved theme when unset.
var mayBeUnset = map[string]bool{".Caret": true, ".Tints.ListRow": true, ".Tints.FindTick": true, ".Tints.Thumb": true, "Tints.ListRow": true, "Tints.FindTick": true, "Tints.Thumb": true}

func eachColour(v reflect.Value, name string, f func(string, port.Color)) {
	switch {
	case v.Type() == reflect.TypeOf(port.Color(0)):
		f(name, port.Color(v.Uint()))
	case v.Kind() == reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			eachColour(v.Field(i), name+"."+v.Type().Field(i).Name, f)
		}
	}
}

// R33's quiet highlight is three roles, not a mix made while painting: a
// quiet range is half the share of the range looked at, follows its role
// when the role is set, and can be set by itself.
func TestQuietRangesAreRoles(t *testing.T) {
	d := DefaultTheme(true)
	for _, c := range []struct {
		name        string
		full, quiet port.Color
		role        port.Color
		share       float64
	}{
		{"draft", d.Tints.Draft, d.Tints.DraftQuiet, d.NeedsYou, 0.26},
		{"sent", d.Tints.Sent, d.Tints.SentQuiet, d.You, 0.24},
		{"done", d.Tints.Done, d.Tints.DoneQuiet, d.Tertiary, 0.24}, // grey, never green (note 14 §3)
	} {
		if c.full != Over(WithAlpha(c.role, c.share), d.Canvas) || c.quiet != Over(WithAlpha(c.role, c.share/2), d.Canvas) {
			t.Errorf("%s: %08x and quiet %08x are not %.0f %% and half of it of %08x", c.name, c.full, c.quiet, c.share*100, c.role)
		}
		if Contrast(c.quiet, d.Canvas) >= Contrast(c.full, d.Canvas) {
			t.Errorf("%s: the quiet range stands out more than the one looked at", c.name)
		}
	}
	th := Theme{NeedsYou: 0xFFFF00FF, Tints: Tints{SentQuiet: 0x102030FF}}.Resolve()
	if th.Tints.DraftQuiet != Over(WithAlpha(0xFFFF00FF, 0.13), d.Canvas) || th.Tints.DraftQuiet == d.Tints.DraftQuiet {
		t.Errorf("the quiet draft range %08x did not follow needs-you", th.Tints.DraftQuiet)
	}
	if th.Tints.SentQuiet != 0x102030FF || th.Tints.Sent != d.Tints.Sent {
		t.Errorf("a quiet range set alone: %08x, and the full one %08x", th.Tints.SentQuiet, th.Tints.Sent)
	}
}

// Lengths and faces are roles too: the defaults are the window's, a
// length set alone is kept, compact density takes less of each, and the
// interface face comes in note 14's steps at whatever size it has.
func TestSpaceDensityAndFaces(t *testing.T) {
	d := DefaultTheme(true)
	if d.Space.PaneHeader != 32 || d.Space.StatusStrip != 24 || d.Space.Bar != 3 || d.Space.Leading != 1.5 {
		t.Errorf("default space %+v", d.Space)
	}
	if h := d.RowHeight(port.FontSpec{Size: 14}); h != 21 {
		t.Errorf("a 14 px code face has %v px rows, want 21", h)
	}
	c := Theme{Density: DensityCompact, Space: Space{TrayRow: 30}}.Resolve()
	if c.Space.TrayRow != 30 || c.Space.PaneHeader != 27 || c.Space.Divider != 1 || c.Space.Leading != 1.35 {
		t.Errorf("compact space %+v", c.Space)
	}
	if h := c.RowHeight(port.FontSpec{Size: 14}); h != 19 {
		t.Errorf("compact rows of a 14 px face are %v px, want 19", h)
	}
	if ls, cs := d.ListStyle(), c.ListStyle(); cs.ItemH >= ls.ItemH || cs.PadX >= ls.PadX {
		t.Errorf("the list is no tighter in compact density: item %v/%v, pad %v/%v", cs.ItemH, ls.ItemH, cs.PadX, ls.PadX)
	}
	if f := d.UI(StepSmall, 600); f != (port.FontSpec{Family: "Go", Weight: 600, Size: 12}) {
		t.Errorf("small step %+v", f)
	}
	big := Theme{Interface: port.FontSpec{Family: "Inter", Size: 26}}.Resolve()
	if f := big.UI(StepMicro, 400); f != (port.FontSpec{Family: "Inter", Weight: 400, Size: 22}) {
		t.Errorf("micro step of a 26 px face %+v", f)
	}
	if f := big.UI(StepHead, 600); f.Size != 30 || f.Family != "Inter" {
		t.Errorf("head step of a 26 px face %+v", f)
	}
}

// The list's tokens are made of the theme: no colour of its own, so
// another theme is another list.
func TestListStyleIsMadeOfRoles(t *testing.T) {
	th := Theme{Light: true, You: 0x112233FF, Removed: 0x990000FF, Interface: port.FontSpec{Family: "Inter"}}.Resolve()
	st := th.ListStyle()
	roles := map[port.Color]bool{}
	eachColour(reflect.ValueOf(th), "", func(_ string, c port.Color) { roles[c] = true })
	// an item head's band is the one colour made of two roles: a file
	// head's surface halfway over the canvas (DECISIONS, heading-face)
	if want := Over(WithAlpha(Over(th.Tints.Heading, th.Canvas), itemHeadSurface), th.Canvas); st.ItemBg != want {
		t.Errorf("ListStyle.ItemBg is %08x, want Tints.Heading over Canvas at %v: %08x", uint32(st.ItemBg), itemHeadSurface, uint32(want))
	}
	eachColour(reflect.ValueOf(st), "ListStyle", func(name string, c port.Color) {
		if c != 0 && !roles[c] && name != "ListStyle.ItemBg" {
			t.Errorf("%s is %08x, which is no role of the theme", name, uint32(c))
		}
	})
	if st.ButtonBg != 0x112233FF || st.Removed != 0x990000FF || st.Blocks.Sign != 0x990000FF || st.Bg != th.Canvas {
		t.Errorf("list style %+v", st)
	}
	if st.LaneFont.Family != "Inter" || st.ReasonFont.Family != "Inter" || st.LaneFont.Size <= st.NoteFont.Size {
		t.Errorf("list faces %+v %+v %+v", st.LaneFont, st.NoteFont, st.ReasonFont)
	}
}

// Prose is the theme of sentences on a surface: that surface as canvas,
// and no syntax tone.
func TestProse(t *testing.T) {
	d := DefaultTheme(true)
	p := d.Prose(d.Floating)
	if p.Canvas != d.Floating || p.Text != d.Text {
		t.Errorf("prose canvas %08x text %08x", p.Canvas, p.Text)
	}
	for st := StyleText; st < numStyles; st++ {
		if p.Style(st) != d.Text {
			t.Errorf("style %d of prose is %08x, want the text's colour", st, p.Style(st))
		}
	}
}

// SetTheme at run time: the next frame is painted in the new colours and
// none of the old, and a new code face or density lays the text out again
// (rows of the new height, the caret where it was).
func TestEditorSetTheme(t *testing.T) {
	x := newHarness(t, "one\ntwo\nthree\n")
	x.do("cursor.lineDown")
	old := x.ed.Theme
	colours := func(c *recCanvas) map[port.Color]bool {
		m := map[port.Color]bool{}
		for _, f := range c.fills {
			m[f.c] = true
		}
		return m
	}
	if m := colours(x.frame()); !m[old.Canvas] || !m[old.You] || !m[old.Tints.SelectedRow] {
		t.Fatalf("the first frame is not in the default theme: %v", m)
	}
	lt := Theme{Light: true, Code: x.ed.Font}
	x.ed.SetTheme(lt)
	lt = lt.Resolve()
	m := colours(x.frame())
	if !m[lt.Canvas] || !m[lt.You] || !m[lt.Tints.SelectedRow] || !m[lt.Panel] {
		t.Errorf("the frame after SetTheme lacks the light theme's colours: %v", m)
	}
	for c := range m {
		if c == old.Canvas || c == old.You || c == old.Tints.SelectedRow || c == old.Panel {
			t.Errorf("the frame after SetTheme still holds %08x of the dark theme", uint32(c))
		}
	}
	if x.ed.Theme != lt {
		t.Error("the editor's theme is not the resolved one it was given")
	}
	if x.ed.LineHeight() != 21 {
		t.Fatalf("rows are %v px before the face changes", x.ed.LineHeight())
	}

	// a bigger face: rows grow, and the caret's line (line 2) stays where
	// it was on screen (R47(4), keepCaret): the view scrolls by the growth
	// of the line above it
	lt.Code.Size = 20
	x.ed.SetTheme(lt)
	x.frame()
	if x.ed.LineHeight() != 30 || x.ed.Font.Size != 20 {
		t.Errorf("after a 20 px face: rows of %v px in a %v px face, want 30 and 20", x.ed.LineHeight(), x.ed.Font.Size)
	}
	if got := x.ed.lineTop(1); got != 21 {
		t.Errorf("the caret's line 2 starts at %v px, want 21 as before", got)
	}
	if a, b := x.ed.Selection(); a != 4 || b != 4 {
		t.Errorf("the caret moved to %d,%d", a, b)
	}
	// compact: the same face on tighter rows, and a shorter status strip
	// (0.85 of 24 px, at 20/13 of it: R78)
	lt.Density, lt.Space = DensityCompact, Space{}
	x.ed.SetTheme(lt)
	x.frame()
	if x.ed.LineHeight() != 27 || x.ed.statusHeight() != 31 {
		t.Errorf("compact: rows of %v px and a strip of %v px, want 27 and 31", x.ed.LineHeight(), x.ed.statusHeight())
	}
}

// A flow (the text of a comment box) follows its owner's theme.
func TestFlowSetTheme(t *testing.T) {
	d := DefaultTheme(true)
	f := NewFlow(port.FontSpec{Family: "Mono", Size: 14}, d.Prose(d.Floating))
	defer f.Close()
	f.SetText("func main() // not code here")
	s := fakeShaper{W: testCW}
	if h := f.Height(s, 1, 400); h != 21 {
		t.Fatalf("one row of a 14 px face is %v px", h)
	}
	lt := DefaultTheme(false)
	f.SetTheme(port.FontSpec{Family: "Mono", Size: 20}, lt.Prose(lt.Floating))
	if h := f.Height(s, 1, 400); h != 30 {
		t.Errorf("after a 20 px face the flow is %v px high, want 30", h)
	}
	c := &recCanvas{}
	f.Paint(&nopHost{}, time.Now(), c, s, port.R(0, 0, 400, 30), 0, 30)
	for _, fl := range c.fills {
		if fl.c == d.Floating || fl.c == d.Canvas {
			t.Errorf("the flow still paints %08x of the dark theme", uint32(fl.c))
		}
	}
}

// One theme type (R32): the palette that was view.Theme and the roles that
// were view.Look are one type, Theme, and the old names are gone from the
// package (a host that still says view.Look does not build).
func TestOneThemeType(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	decl := map[string]int{}
	for _, p := range pkgs {
		for _, f := range p.Files {
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.GenDecl:
					for _, s := range d.Specs {
						switch s := s.(type) {
						case *ast.TypeSpec:
							decl[s.Name.Name]++
						case *ast.ValueSpec:
							for _, n := range s.Names {
								decl[n.Name]++
							}
						}
					}
				case *ast.FuncDecl:
					if d.Recv == nil {
						decl[d.Name.Name]++
					}
				}
			}
		}
	}
	if decl["Theme"] != 1 || decl["DefaultTheme"] != 1 {
		t.Errorf("want one type Theme and one DefaultTheme, found %d and %d", decl["Theme"], decl["DefaultTheme"])
	}
	for _, gone := range []string{"Look", "DefaultLook", "DarkTheme", "LightTheme", "DefaultListStyle", "UIFamily"} {
		if decl[gone] != 0 {
			t.Errorf("%s is still declared: there is one theme, view.Theme", gone)
		}
	}
	// and the editor, the list and the flow hold that one type
	var e Editor
	var l List
	var th Theme
	if reflect.TypeOf(e.Theme) != reflect.TypeOf(th) || reflect.TypeOf(l.Theme) != reflect.TypeOf(th) {
		t.Error("an editor or a list holds another theme type")
	}
}

// Lengths scale with the code face (view/DECISIONS.md, "Lengths scale with
// the code face"): a host's bigger face moves padding, headers and rows
// with it, also when the host changes the size on a theme already
// resolved; a length the host set stays as set; density and size can
// change back and forth.
func TestSpaceScalesWithTheCodeFace(t *testing.T) {
	d := DefaultTheme(true)
	if d.Space.Pad != 10 || d.Space.Side != 20 || d.Space.ItemHead != 23 || d.Space.Unit != 4 {
		t.Fatalf("note 14 §2 at 13 px: %+v", d.Space)
	}
	big := d
	big.Code.Size = 26
	big = big.Resolve()
	if big.Space.Side != 40 || big.Space.PaneHeader != 64 || big.Space.Gap != 16 || big.Space.Leading != 1.5 {
		t.Errorf("a 26 px code face on a resolved theme: %+v", big.Space)
	}
	if big.Resolve() != big {
		t.Error("resolving twice changes the lengths")
	}
	if ls := big.ListStyle(); ls.LaneH != 52 || ls.PadX != 40 || ls.MarkR != 16 {
		t.Errorf("the list at 26 px: lane %v, pad %v, mark %v", ls.LaneH, ls.PadX, ls.MarkR)
	}
	back := big
	back.Code.Size = 13
	if back = back.Resolve(); back.Space != d.Space {
		t.Errorf("back to 13 px: %+v, want %+v", back.Space, d.Space)
	}
	host := Theme{Code: port.FontSpec{Size: 26}, Space: Space{Side: 9}}.Resolve()
	if host.Space.Side != 9 || host.Space.Gap != 16 {
		t.Errorf("a host's side of 9 at 26 px: side %v, gap %v", host.Space.Side, host.Space.Gap)
	}
	host.Code.Size, host.Density = 13, DensityCompact
	if host = host.Resolve(); host.Space.Side != 9 || host.Space.Gap != 7 || host.Space.Leading != 1.35 {
		t.Errorf("then 13 px, compact: side %v, gap %v, leading %v", host.Space.Side, host.Space.Gap, host.Space.Leading)
	}
	small := d
	small.Code.Size = 6
	if s := small.Resolve().Space; s.Divider != 1 || s.Unit != 2 {
		t.Errorf("a 6 px face: hairline %v, unit %v (never under 1)", s.Divider, s.Unit)
	}
}
