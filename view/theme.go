package view

import (
	"cmp"
	"fmt"
	"math"

	"github.com/somefunprojects/kaagaz/port"
)

// Theme is the editor's look by role (note 14 §1-3, ruling R32): what a
// colour, face or length means, never where it is painted. It is the only
// place a colour, a font or a named size is written down: the drawing code
// of view/ and ui/ reads these roles and holds no literal of its own
// (literals_test.go). Every field is optional: the zero value of a field
// means "the default", and Resolve fills the defaults in (note 14's dark
// theme, or its light one when Light is set). A colour is 0xRRGGBBAA; 0
// (transparent black) is "unset".
//
// A view paints from a resolved theme and can be handed another at any
// time (Editor.SetTheme, List.SetTheme, ui.Workspace.SetTheme).
type Theme struct {
	// Light picks the light defaults; the zero value is dark.
	Light bool
	// SolidCaret draws carets that do not blink: a host's setting (a
	// person's who wants no blinking; the scenario rig's, whose frames
	// must not depend on how long the steps before them took).
	SolidCaret bool

	// Surfaces, back to front.
	Canvas        port.Color // where text lives
	Panel         port.Color // title bars, strips, tray, excerpt, fold row
	Floating      port.Color // summon box, queue, comment box
	Hairline      port.Color
	ControlBorder port.Color

	// Text. Tertiary never carries a fact alone.
	Text, Secondary, Tertiary port.Color
	LineNumber                port.Color

	// Meaning.
	You      port.Color // caret, selection, focus, your comments, the one filled button
	Caret    port.Color // every caret and the caret's scrollbar tick; unset: You (CaretColor)
	Agent    port.Color // the agent's name, its words, lines it changed
	NeedsYou port.Color // a question, a lapsed mark, a notice, a suspicion
	Added    port.Color // sign and tint of added rows only
	Removed  port.Color // sign and tint of removed rows; also a failed task or refused save

	// Whitespace (R123: a view that draws its tabs; view/tabs.go). IndentGuide
	// is the thin line at a tab in a line's indentation, TabMark the glyph
	// of any other tab: faint, and distinct from text. Unset, they are
	// derived from Text over Canvas: 16 % / 14 % and 50 %.
	IndentGuide, TabMark port.Color

	// Syntax foregrounds: pastel on purpose (saturation belongs to state).
	Syntax Syntax

	// Tints are derived from the roles over Canvas; set one to override it.
	Tints Tints

	// Faces and sizes come from the host like colours (R47(4)); these are
	// fallbacks. A zero Family, Weight or Size takes the default's.
	//
	// Code is the code face and size (the roles CodeFace and CodeSize):
	// every text view's text, its gutter, the comment boxes' flow.
	// Interface is the face and size of the interface and of sentences
	// (ProseFace and UISize; note 14 rule 1 makes them one sans): UI(step)
	// derives the steps of note 14 from its size. A size of 0, the default,
	// is the code's (one size scales all text, R78), so Resolve leaves it 0:
	// UI(StepUI) says what it comes to. A size given is kept.
	Code      port.FontSpec // Go Mono 13 (on a 20 px row)
	Interface port.FontSpec // Go, at the code's size (13 on 18)
	// CodeFont and InterfaceFont are a face handed over as bytes: the
	// whole of a TrueType or OpenType file (a string, so that a theme stays
	// comparable and the bytes cannot change under the backend). Set, the
	// role draws from it under its Family ("host code" or "host interface"
	// when unset). A file the backend refuses is reported
	// (Workspace.FontIssues, embed's EvFonts) and the role falls back to
	// the default face; nothing crashes. Unset, a Family is looked up by
	// name (the Go fonts; installed fonts with system fonts on).
	CodeFont, InterfaceFont string

	Density Density

	// Space is derived from Density; set a length to override it.
	Space Space
}

// Syntax is the code palette. Punct (brackets, operators) is not one of
// note 14's five tones: unset, it is Text. Func and Field are not either:
// unset, they come from the theme's own colours (Resolve), so that a host
// that sets only the five still gets names that match its palette.
type Syntax struct {
	Keyword, String, Comment, Number, Type port.Color
	Punct                                  port.Color
	Func                                   port.Color // function and method names; unset: Number
	Field                                  port.Color // fields and selectors; unset: Keyword, 70% over Text
}

// Tints are colours derived from the roles, already composited over the
// canvas (opaque). Percentages are of the role's colour, dark / light.
type Tints struct {
	Selection       port.Color // 30 % / 20 % of You
	AddedTint       port.Color // 14 % / 10 % of Added: an added row
	AddedEmphasis   port.Color // 32 % / 26 % of Added: changed words in it
	RemovedTint     port.Color // 14 % / 10 % of Removed
	RemovedEmphasis port.Color // 32 % / 26 % of Removed; a failure's banner row
	CommentWash     port.Color // 10 % / 8 % of You: rows a comment is anchored to
	SelectedRow     port.Color // 7 % / 6 % of Text: the caret's line, the focused pane's title
	Hover           port.Color // 4 % / 3.5 % of Text

	// Rows that head something inside a pane.
	Heading port.Color // 9 % / 7.5 % of Text: an item's or a file's title row
	Lane    port.Color // 8 % / 6 % of You: a lane's heading row
	Notice  port.Color // 20 % / 15 % of NeedsYou: a notice row, a warning pill
	Pill    port.Color // 12 % / 10 % of Text: a pill (a reason, in words)

	// The range a comment is on, by the comment's state. The plain one is
	// the range of the comment looked at; the quiet one (half the share) is
	// every other commented range, which always shows (R33).
	Draft, DraftQuiet port.Color // 26 % / 20 % of NeedsYou: not sent
	Sent, SentQuiet   port.Color // 24 % / 18 % of You: with the agent
	Done, DoneQuiet   port.Color // 24 % / 18 % of Tertiary: answered (done is grey, never green: note 14 §3)
	Composing         port.Color // 34 % / 26 % of NeedsYou: the range of the comment being written

	// Find's matches (ui find.go): every match, and the current one stronger.
	Find, FindCurrent port.Color // 18 % / 14 % and 40 % / 32 % of Tertiary

	// UndoTarget highlights what an undo or redo just changed (R110).
	UndoTarget port.Color // 26 % / 20 % of Removed

	// Drawn controls (view/controls.go).
	Focus       port.Color // 55 % of You: the ring 3 px outside a focused checkbox
	ThumbActive port.Color // 22 % of Text: the scrollbar's thumb while scrolling or under the pointer (at rest it is Thumb)

	// Never filled: unset (0), each is the tint it names, read at paint
	// (ListRowColor, FindTickColor, ThumbColor).
	ListRow  port.Color // the selected row of quick open, the symbol lists, the outline list: Selection
	FindTick port.Color // a find match's or search hit's scrollbar tick: FindCurrent
	Thumb    port.Color // the scrollbar's thumb at rest: Pill
}

// Density is how much room the window gives its rows.
type Density uint8

const (
	DensityNormal  Density = iota // note 14 §2
	DensityCompact                // tighter rows, for a narrow side pane
)

func (d Density) String() string {
	if d == DensityCompact {
		return "compact"
	}
	return "normal"
}

// Px is a length of the normal density at density d: whole px, and never 0
// for a length that was not.
func (d Density) Px(v float32) float32 {
	if d != DensityCompact || v <= 0 {
		return v
	}
	return max(1, float32(int(v*0.85+0.5)))
}

// Space is the named lengths of the window, in logical px. Their defaults
// are note 14 §2's at a 13 px face, scaled by the code face's size, or the
// interface's where a host gave that larger
// (a host's face, R47(4), and the person's size, R78, move every one of
// them with it; only the hairline, Divider, stays) and taken at the
// density (DensityCompact: 0.85 of each, Density.Px; rows
// 1.35 times the code size). A length a host sets is kept as given.
// Resolve rescales the defaults when the code size or the density changes
// (view/DECISIONS.md, "Lengths scale with the code face").
type Space struct {
	Leading     float32 // a code row's height over the code face's size: 1.5 (20 px at 13)
	PaneHeader  float32 // a pane's header (note 14 §4; tighter at the owner's ask): 32
	KeyStrip    float32 // the key strip at the bottom of the window: 26
	StatusStrip float32 // a text view's own status strip: 24
	TrayHeader  float32 // the comment tray's heading: 24
	TrayRow     float32 // one comment in the tray: 22
	Divider     float32 // a hairline: between the two panes, an underline: 1
	Bar         float32 // a state's bar beside a line, a box part or a tray row: 3
	Pad         float32 // from a strip's or a title bar's edge to its words: 10
	BoxInset    float32 // from the text area's edges to a comment box: 6
	BoxPad      float32 // inside a box, left and right: 6 (as ComposePad: a draft opened from its box keeps its text where it was)
	BoxHeader   float32 // the line of a box part saying who and in which state: 20, less where a row of code is (defaultSpace)
	BoxGap      float32 // between two parts of a box: 4
	ComposeHead float32 // the heading of the box a comment is written in: 22
	ComposePad  float32 // inside that box: 6
	MarkerCol   float32 // the gutter's marker column, right of the line numbers (breakpoints and the like; empty for now): 10
	Fade        float32 // a line cut by the text area's edge fades over this much of it (note 14 §7.1): 24

	Side      float32 // a list pane's side padding: 20
	Unit      float32 // the smallest gap, and the grip either side of the divider: 4
	Gap       float32 // between two cells of a row, a key and its words: 8
	LaneHead  float32 // a review lane's heading row: 26
	LaneGap   float32 // above a lane: 10 (with LaneHead, 36: a section's box target)
	ItemHead  float32 // a review item's header row (a file's, an item's): 23
	ItemGap   float32 // above a review item's header row: 10 (with ItemHead, at least the 32 a head's box target was, at every size)
	NoticeRow float32 // a notice row of a list: 22
	TabStrip  float32 // a side's file tab strip (R82): 32
	Banner    float32 // a row that must not be missed (in place of the lane strip): 40
	ReasonRow float32 // a reason (a mark and its words): 18
	LaneStrip float32 // the review's lane strip: 32
	Progress  float32 // a lane's progress bar in the strip: 4
	Fact      float32 // the dot of a plain fact (a reason that is neither suspicion nor proof): 4
	Phone     float32 // the width under which the lane strip names the current lane only: 640
	Check     float32 // a checkbox, a mark: 16
	Mark      float32 // a mark (yours round, the agent's square), a disclosure chevron: 8
	Lane      float32 // the scrollbar's lane at a pane's right edge: 12
	KeyCap    float32 // a key cap's height, and its narrowest: 18
	HeaderGap float32 // between two counters of a pane header: 20
	Button    float32 // a button's height: 26
	ButtonPad float32 // a button's side padding: 12
	Radius    float32 // a button's corners: 6

	at spaceAt // the code size and density the defaults were taken at (Resolve)
}

type spaceAt struct {
	size float32
	d    Density
}

// noteSize is the code size note 14's lengths are drawn at.
const noteSize = 13

func defaultSpace(d Density, size float32) Space {
	s := Space{Leading: 1.5, PaneHeader: 32, KeyStrip: 26, StatusStrip: 24, TrayHeader: 24, TrayRow: 22,
		Divider: 1, Bar: 3, Pad: 10, BoxInset: 6, BoxPad: 6, BoxHeader: 20, BoxGap: 4, ComposeHead: 22, ComposePad: 6, MarkerCol: 10, Fade: 24,
		Side: 20, Unit: 4, Gap: 8, LaneHead: 26, LaneGap: 10, ItemHead: 23, ItemGap: 10, NoticeRow: 22, TabStrip: 32, Banner: 40, ReasonRow: 18,
		LaneStrip: 32, Progress: 4, Fact: 4, Phone: 640,
		Check: 16, Mark: 8, Lane: 12, KeyCap: 18, HeaderGap: 20, Button: 26, ButtonPad: 12, Radius: 6, at: spaceAt{size, d}}
	if d == DensityCompact {
		s.Leading = 1.35
	}
	s.Divider = d.Px(s.Divider) // a hairline is one at any size
	k := size / noteSize
	for _, p := range s.scaled() {
		*p = max(1, float32(int(d.Px(*p)*k+0.5)))
	}
	// a box's head and a row of its text, with the px under them, are two
	// rows of code at every size: no rounding adds a blank one (ui wholeRows)
	s.BoxHeader = min(s.BoxHeader, max(1, float32(int(size*s.Leading+0.5))-1))
	return s
}

// lengths are the px fields of s (all but Leading).
func (s *Space) lengths() []*float32 { return append(s.scaled(), &s.Divider) }

// FoldTarget is a fold chevron's target width (ListStyle.FoldW): the head
// row's margin, and never under 20 px at any size (the front's ruling,
// job B): a floor, not a length that scales.
func (s Space) FoldTarget() float32 { return max(20, s.Side) }

// scaled are note 14 §2's lengths, scaled with the code face.
func (s *Space) scaled() []*float32 {
	return []*float32{&s.Side, &s.Unit, &s.Gap, &s.LaneHead, &s.LaneGap, &s.ItemHead, &s.ItemGap, &s.NoticeRow, &s.TabStrip, &s.Banner, &s.ReasonRow,
		&s.LaneStrip, &s.Progress, &s.Fact, &s.Phone, &s.PaneHeader, &s.KeyStrip, &s.Check, &s.Mark, &s.Lane, &s.KeyCap, &s.HeaderGap, &s.Button, &s.ButtonPad, &s.Radius, &s.MarkerCol, &s.Fade,
		&s.StatusStrip, &s.TrayHeader, &s.TrayRow, &s.Bar, &s.Pad, &s.BoxInset, &s.BoxPad, &s.BoxHeader, &s.BoxGap, &s.ComposeHead, &s.ComposePad}
}

// resolve fills the unset lengths of s, and those still at the defaults of
// the size and density s was last resolved at, with the defaults of size
// and d.
func (s Space) resolve(d Density, size float32) Space {
	def := defaultSpace(d, size)
	was := Space{}
	if s.at.size > 0 {
		was = defaultSpace(s.at.d, s.at.size)
	}
	if s.Leading <= 0 || s.Leading == was.Leading {
		s.Leading = def.Leading
	}
	old, nw := was.lengths(), def.lengths()
	for i, p := range s.lengths() {
		if *p <= 0 || *p == *old[i] {
			*p = *nw[i]
		}
	}
	s.at = def.at
	return s
}

// RowHeight is the height of a code row in the face code, in logical px.
func (l Theme) RowHeight(code port.FontSpec) float32 {
	lead := l.Space.Leading
	if lead <= 0 {
		lead = defaultSpace(l.Density, noteSize).Leading
	}
	return float32(int(code.Size*lead + 0.5))
}

// Step is a size of the interface face (note 14 §1's tokens).
type Step uint8

const (
	StepUI    Step = iota // the interface size itself: 13
	StepSmall             // counts, reasons, state words, the chrome's labels: 12
	StepMicro             // a status strip, a pill: 11
	StepHead              // a lane's name: 15
)

// UI is the interface face at a step and weight. Steps keep note 14's
// proportions to whatever size the interface face has.
func (l Theme) UI(s Step, weight int) port.FontSpec {
	f, d := l.Interface, defaultInterface
	if f.Family == "" {
		f.Family = d.Family
	}
	if f.Size <= 0 {
		f.Size = l.Code.Size // unset, it is the code's (R78)
		if f.Size <= 0 {
			f.Size = d.Size
		}
	}
	switch s {
	case StepSmall:
		f.Size = f.Size * 12 / d.Size
	case StepMicro:
		f.Size = f.Size * 11 / d.Size
	case StepHead:
		f.Size = f.Size * 15 / d.Size
	}
	f.Weight = weight
	return f
}

// Style is the colour of a highlight class.
func (l *Theme) Style(s Style) port.Color {
	switch s {
	case StyleKeyword:
		return l.Syntax.Keyword
	case StyleString:
		return l.Syntax.String
	case StyleComment:
		return l.Syntax.Comment
	case StyleNumber:
		return l.Syntax.Number
	case StylePunct:
		return l.Syntax.Punct
	case StyleMarkup:
		return l.Syntax.Comment
	case StyleCode:
		return l.Syntax.String
	case StyleLink:
		return l.Syntax.Keyword
	case StyleType:
		return l.Syntax.Type
	case StyleFunc:
		return l.Syntax.Func
	case StyleField:
		return l.Syntax.Field
	}
	return l.Text
}

// Prose is l for sentences on the surface bg, not code (the text of a
// comment box): bg is its canvas and every syntax tone is Text.
func (l Theme) Prose(bg port.Color) Theme {
	l.Canvas = bg
	l.Syntax = Syntax{Keyword: l.Text, String: l.Text, Comment: l.Text, Number: l.Text, Type: l.Text, Punct: l.Text, Func: l.Text, Field: l.Text}
	return l
}

var (
	defaultCode      = port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13}
	defaultInterface = port.FontSpec{Family: "Go", Weight: 400, Size: 13}
)

// DefaultTheme is note 14 §3's theme, dark or light, resolved: pastel
// syntax (R32), normal density.
func DefaultTheme(dark bool) Theme {
	l := Theme{Light: !dark, Code: defaultCode, Interface: defaultInterface}
	l.Interface.Size = 0 // the code's
	if dark {
		l.Canvas, l.Panel, l.Floating, l.Hairline, l.ControlBorder = 0x17181BFF, 0x1D1E22FF, 0x25262BFF, 0x2B2D32FF, 0x44464DFF
		l.Text, l.Secondary, l.Tertiary, l.LineNumber = 0xE4E4E1FF, 0xA6A7A4FF, 0x8F918FFF, 0x64666AFF
		l.You, l.Agent, l.NeedsYou, l.Added, l.Removed = 0x6AA6FFFF, 0xAE93F2FF, 0xE2AA4CFF, 0x62BD7EFF, 0xEB7068FF
		l.Syntax = Syntax{Keyword: 0x9FB2DAFF, String: 0xA9C79CFF, Comment: 0x989C9AFF, Number: 0xD6B88FFF, Type: 0x8FC7C1FF}
	} else {
		l.Canvas, l.Panel, l.Floating, l.Hairline, l.ControlBorder = 0xFCFCFAFF, 0xF4F4F1FF, 0xFFFFFFFF, 0xE5E5E0FF, 0xC4C4BEFF
		l.Text, l.Secondary, l.Tertiary, l.LineNumber = 0x1E1F21FF, 0x55575AFF, 0x6E7073FF, 0x8E9093FF
		l.You, l.Agent, l.NeedsYou, l.Added, l.Removed = 0x1D62D6FF, 0x6B43C7FF, 0x9A5A00FF, 0x1E7B3DFF, 0xC0362DFF
		l.Syntax = Syntax{Keyword: 0x3D5CA6FF, String: 0x38743AFF, Comment: 0x65686BFF, Number: 0x8A5B00FF, Type: 0x1B7472FF}
	}
	l.Syntax.Punct = l.Text
	l.Syntax.Func, l.Syntax.Field = l.names()
	l.IndentGuide, l.TabMark = l.whitespace()
	l.Tints = l.derived()
	l.Space = defaultSpace(l.Density, l.Code.Size)
	return l
}

// The four colours a host may set apart are read through these alone
// (literals_test.go): unset, each is its source as the theme holds it now,
// so a look built on DefaultTheme and then changed still moves them.
func (l *Theme) CaretColor() port.Color    { return cmp.Or(l.Caret, l.You) }
func (l *Theme) ListRowColor() port.Color  { return cmp.Or(l.Tints.ListRow, l.Tints.Selection) }
func (l *Theme) FindTickColor() port.Color { return cmp.Or(l.Tints.FindTick, l.Tints.FindCurrent) }
func (l *Theme) ThumbColor() port.Color    { return cmp.Or(l.Tints.Thumb, l.Tints.Pill) }

// whitespace derives IndentGuide and TabMark from Text over Canvas. The
// guide's share is the least that keeps it 1.1:1 from every band a row of
// code can stand on (selection, diff tints, comment ranges, the undo
// target), which Check holds a host's theme to as well (review rev-tabs).
func (l Theme) whitespace() (guide, tab port.Color) {
	g := 0.32
	if l.Light {
		g = 0.28
	}
	return Over(WithAlpha(l.Text, g), l.Canvas), Over(WithAlpha(l.Text, 0.50), l.Canvas)
}

// derived computes every tint from the roles of l (which must be set): the
// shares of note 14 §3, dark / light, and those of the Tints type's
// comments for the tints note 14 does not name.
func (l Theme) derived() Tints {
	sel, add, em, wash, row, hover := 0.30, 0.14, 0.32, 0.10, 0.07, 0.04
	head, lane, notice, draft, sent, done, composing := 0.09, 0.08, 0.20, 0.26, 0.24, 0.24, 0.34
	pill := 0.12
	undo, find, findCur := 0.26, 0.18, 0.40
	if l.Light {
		undo, find, findCur = 0.20, 0.14, 0.32
		sel, add, em, wash, row, hover = 0.20, 0.10, 0.26, 0.08, 0.06, 0.035
		head, lane, notice, draft, sent, done, composing = 0.075, 0.06, 0.15, 0.20, 0.18, 0.18, 0.26
		pill = 0.10
	}
	bg := l.Canvas
	return Tints{
		Selection:       Over(WithAlpha(l.You, sel), bg),
		AddedTint:       Over(WithAlpha(l.Added, add), bg),
		AddedEmphasis:   Over(WithAlpha(l.Added, em), bg),
		RemovedTint:     Over(WithAlpha(l.Removed, add), bg),
		RemovedEmphasis: Over(WithAlpha(l.Removed, em), bg),
		CommentWash:     Over(WithAlpha(l.You, wash), bg),
		SelectedRow:     Over(WithAlpha(l.Text, row), bg),
		Hover:           Over(WithAlpha(l.Text, hover), bg),
		Heading:         Over(WithAlpha(l.Text, head), bg),
		Lane:            Over(WithAlpha(l.You, lane), bg),
		Notice:          Over(WithAlpha(l.NeedsYou, notice), bg),
		Pill:            Over(WithAlpha(l.Text, pill), bg),
		Draft:           Over(WithAlpha(l.NeedsYou, draft), bg),
		DraftQuiet:      Over(WithAlpha(l.NeedsYou, draft/2), bg),
		Sent:            Over(WithAlpha(l.You, sent), bg),
		SentQuiet:       Over(WithAlpha(l.You, sent/2), bg),
		Done:            Over(WithAlpha(l.Tertiary, done), bg),
		DoneQuiet:       Over(WithAlpha(l.Tertiary, done/2), bg),
		Composing:       Over(WithAlpha(l.NeedsYou, composing), bg),
		Find:            Over(WithAlpha(l.Tertiary, find), bg),
		FindCurrent:     Over(WithAlpha(l.Tertiary, findCur), bg),
		UndoTarget:      Over(WithAlpha(l.Removed, undo), bg),
		Focus:           Over(WithAlpha(l.You, 0.55), bg),
		ThumbActive:     Over(WithAlpha(l.Text, 0.22), bg),
	}
}

// tintFields pairs every tint of a with the same tint of b.
func tintFields(a, b *Tints) [][2]*port.Color {
	return [][2]*port.Color{
		{&a.Selection, &b.Selection}, {&a.AddedTint, &b.AddedTint}, {&a.AddedEmphasis, &b.AddedEmphasis},
		{&a.RemovedTint, &b.RemovedTint}, {&a.RemovedEmphasis, &b.RemovedEmphasis},
		{&a.CommentWash, &b.CommentWash}, {&a.SelectedRow, &b.SelectedRow}, {&a.Hover, &b.Hover},
		{&a.Heading, &b.Heading}, {&a.Lane, &b.Lane}, {&a.Notice, &b.Notice}, {&a.Pill, &b.Pill},
		{&a.Draft, &b.Draft}, {&a.DraftQuiet, &b.DraftQuiet}, {&a.Sent, &b.Sent}, {&a.SentQuiet, &b.SentQuiet},
		{&a.Done, &b.Done}, {&a.DoneQuiet, &b.DoneQuiet}, {&a.Composing, &b.Composing},
		{&a.UndoTarget, &b.UndoTarget}, {&a.Find, &b.Find}, {&a.FindCurrent, &b.FindCurrent}, {&a.Focus, &b.Focus}, {&a.ThumbActive, &b.ThumbActive},
	}
}

// names are the defaults of Syntax.Func and Field, from l's resolved colours.
func (l Theme) names() (fn, field port.Color) {
	return l.Syntax.Number, Over(WithAlpha(l.Syntax.Keyword, 0.7), l.Text)
}

// Resolve returns l with every unset field filled: roles from the default
// theme of l's variant (Syntax.Punct from l's Text, Func and Field from l's
// own Number, Keyword and Text: names), then tints computed
// from the resolved roles (a tint set in l is kept), then faces field by
// field (but Interface.Size, whose 0 is the code's), then the lengths of
// l's density and code size (Space). Resolving twice changes nothing.
func (l Theme) Resolve() Theme {
	d := DefaultTheme(!l.Light)
	fill := func(c *port.Color, def port.Color) {
		if *c == 0 {
			*c = def
		}
	}
	for _, p := range []struct{ c, d *port.Color }{
		{&l.Canvas, &d.Canvas}, {&l.Panel, &d.Panel}, {&l.Floating, &d.Floating}, {&l.Hairline, &d.Hairline},
		{&l.ControlBorder, &d.ControlBorder}, {&l.Text, &d.Text}, {&l.Secondary, &d.Secondary},
		{&l.Tertiary, &d.Tertiary}, {&l.LineNumber, &d.LineNumber}, {&l.You, &d.You}, {&l.Agent, &d.Agent},
		{&l.NeedsYou, &d.NeedsYou}, {&l.Added, &d.Added}, {&l.Removed, &d.Removed},
		{&l.Syntax.Keyword, &d.Syntax.Keyword}, {&l.Syntax.String, &d.Syntax.String},
		{&l.Syntax.Comment, &d.Syntax.Comment}, {&l.Syntax.Number, &d.Syntax.Number}, {&l.Syntax.Type, &d.Syntax.Type},
	} {
		fill(p.c, *p.d)
	}
	fill(&l.Syntax.Punct, l.Text)
	fn, field := l.names()
	fill(&l.Syntax.Func, fn)
	fill(&l.Syntax.Field, field)
	guide, tab := l.whitespace()
	fill(&l.IndentGuide, guide)
	fill(&l.TabMark, tab)
	t := l.derived()
	for _, p := range tintFields(&l.Tints, &t) {
		fill(p[0], *p[1])
	}
	face := func(f *port.FontSpec, def port.FontSpec) {
		if f.Family == "" {
			f.Family = def.Family
		}
		if f.Weight == 0 {
			f.Weight = def.Weight
		}
		if f.Size <= 0 {
			f.Size = def.Size
		}
	}
	if l.CodeFont != "" && l.Code.Family == "" {
		l.Code.Family = HostCodeFamily
	}
	if l.InterfaceFont != "" && l.Interface.Family == "" {
		l.Interface.Family = HostInterfaceFamily
	}
	face(&l.Code, d.Code)
	face(&l.Interface, d.Interface)
	l.Space = l.Space.resolve(l.Density, max(l.Code.Size, l.Interface.Size)) // room for the larger face
	return l
}

// The families a face handed over as bytes is known by when its role names
// none (Resolve).
const (
	HostCodeFamily      = "host code"
	HostInterfaceFamily = "host interface"
)

// RoleFace says which face role a FontIssue is about.
type RoleFace uint8

const (
	RoleCode RoleFace = iota
	RoleInterface
)

func (r RoleFace) String() string {
	if r == RoleInterface {
		return "interface"
	}
	return "code"
}

// FontIssue is a face handed over as bytes (Theme.CodeFont,
// Theme.InterfaceFont) that the backend refused, and why.
type FontIssue struct {
	Role   RoleFace
	Family string
	Err    error
}

func (f FontIssue) String() string {
	return fmt.Sprintf("the %s font %q was refused: %v", f.Role, f.Family, f.Err)
}

// LoadFonts hands the font files of the resolved theme l to the shaper s
// and returns those it refused. A shaper that takes no files
// (port.FontLoader; the text surface) refuses none: its faces go by name
// alone. Two roles naming one family with different bytes is refused for
// the interface. Called once per theme and shaper, on the goroutine that
// owns s (the frame's).
func (l Theme) LoadFonts(s port.Shaper) []FontIssue {
	fl, ok := s.(port.FontLoader)
	if !ok {
		return nil
	}
	var out []FontIssue
	load := func(r RoleFace, fam, data string) {
		if data == "" {
			return
		}
		if r == RoleInterface && fam == l.Code.Family && l.CodeFont != "" && data != l.CodeFont {
			out = append(out, FontIssue{Role: r, Family: fam, Err: fmt.Errorf("the code face's family has other bytes")})
			return
		}
		if err := fl.LoadFont(port.FontFile{Family: fam, Data: data}); err != nil {
			out = append(out, FontIssue{Role: r, Family: fam, Err: err})
		}
	}
	load(RoleCode, l.Code.Family, l.CodeFont)
	load(RoleInterface, l.Interface.Family, l.InterfaceFont)
	return out
}

// FallBack is l with the faces refused (LoadFonts) set back to the default
// face of their role, Go Mono for code and Go for the interface, size and
// weight kept, and their bytes dropped.
func (l Theme) FallBack(refused []FontIssue) Theme {
	for _, f := range refused {
		switch f.Role {
		case RoleCode:
			l.Code.Family, l.CodeFont = defaultCode.Family, ""
		case RoleInterface:
			l.Interface.Family, l.InterfaceFont = defaultInterface.Family, ""
		}
	}
	return l
}

// The bounds the keys keep the size in (R78).
const (
	MinSize = 10
	MaxSize = 32
)

// ZoomKey is what the standalone size keys make of size cur: cmd-= one
// more and cmd-- one less, in MinSize..MaxSize, cmd-0 start. ok is false
// for any other key. A size outside the bounds (the start's) comes into
// them by the key towards them and is left by the other.
func ZoomKey(k port.Stroke, cur, start float32) (float32, bool) {
	if k.Key != port.KeyRune || k.Mods != port.ModCmd {
		return cur, false
	}
	switch k.Rune {
	case '=':
		return max(cur, min(max(cur+1, MinSize), MaxSize)), true
	case '-':
		return min(cur, max(min(cur-1, MaxSize), MinSize)), true
	case '0':
		return start, true
	}
	return cur, false
}

// ContrastIssue is one pair of colours below the contrast note 14 asks of
// it (WCAG 2 ratio).
type ContrastIssue struct {
	Pair   string // "tertiary on panel"
	Fg, Bg port.Color
	Ratio  float64
	Need   float64
}

func (c ContrastIssue) String() string {
	return fmt.Sprintf("%s: #%06X on #%06X is %.2f:1, needs %.1f:1", c.Pair, uint32(c.Fg)>>8, uint32(c.Bg)>>8, c.Ratio, c.Need)
}

// Check lists the pairs of the resolved theme that fall below note 14's
// thresholds: text, secondary and tertiary on every surface, the meaning
// colours, text on every tint, and syntax on the canvas and on the added
// tint, 4.5:1; line numbers (decorative: the caret and the header carry
// position), a diff sign on its own tint, a warning pill's words on the
// notice tint, and syntax on the other tints code stands on (the
// selection, the range of a comment), 3:1; a control
// border on the canvas, 1.5:1; a tab's indent guide and mark on every band
// a row of code stands on, 1.1:1. They are reported, never adjusted: what to
// change is the author's call. Translucent colours are judged over the
// canvas.
func (l Theme) Check() []ContrastIssue {
	r := l.Resolve()
	var out []ContrastIssue
	pair := func(name string, fg, bg port.Color, need float64) {
		bg = Over(bg, r.Canvas)
		fg = Over(fg, bg)
		if c := Contrast(fg, bg); c < need {
			out = append(out, ContrastIssue{Pair: name, Fg: fg, Bg: bg, Ratio: c, Need: need})
		}
	}
	type named struct {
		n string
		c port.Color
	}
	for _, s := range []named{{"canvas", r.Canvas}, {"panel", r.Panel}, {"floating", r.Floating}} {
		pair("text on "+s.n, r.Text, s.c, 4.5)
		pair("secondary on "+s.n, r.Secondary, s.c, 4.5)
		pair("tertiary on "+s.n, r.Tertiary, s.c, 4.5)
	}
	pair("line number on canvas", r.LineNumber, r.Canvas, 3)
	pair("you on canvas", r.You, r.Canvas, 4.5)
	if c := r.CaretColor(); c != r.You { // set apart: unset, "you on canvas" says it
		pair("caret on canvas", c, r.Canvas, 3)
	}
	pair("agent on canvas", r.Agent, r.Canvas, 4.5)
	pair("you on floating", r.You, r.Floating, 4.5) // both write in boxes
	pair("agent on floating", r.Agent, r.Floating, 4.5)
	pair("needs-you on canvas", r.NeedsYou, r.Canvas, 4.5)
	pair("added sign on added tint", r.Added, r.Tints.AddedTint, 3)
	pair("removed sign on removed tint", r.Removed, r.Tints.RemovedTint, 3)
	for _, s := range []named{{"added tint", r.Tints.AddedTint}, {"removed tint", r.Tints.RemovedTint}, {"added emphasis", r.Tints.AddedEmphasis},
		{"removed emphasis", r.Tints.RemovedEmphasis}, {"selection", r.Tints.Selection}, {"comment wash", r.Tints.CommentWash},
		{"selected row", r.Tints.SelectedRow}, {"hover", r.Tints.Hover}, {"heading", r.Tints.Heading}, {"lane", r.Tints.Lane},
		{"notice", r.Tints.Notice}, {"pill", r.Tints.Pill}, {"draft range", r.Tints.Draft}, {"quiet draft range", r.Tints.DraftQuiet},
		{"sent range", r.Tints.Sent}, {"quiet sent range", r.Tints.SentQuiet}, {"done range", r.Tints.Done},
		{"quiet done range", r.Tints.DoneQuiet}, {"composing range", r.Tints.Composing},
		{"undo target", r.Tints.UndoTarget}, {"find match", r.Tints.Find}, {"current find match", r.Tints.FindCurrent}} {
		pair("text on "+s.n, r.Text, s.c, 4.5)
	}
	for _, s := range []named{{"keyword", r.Syntax.Keyword}, {"string", r.Syntax.String}, {"comment", r.Syntax.Comment},
		{"number", r.Syntax.Number}, {"type", r.Syntax.Type}, {"punctuation", r.Syntax.Punct},
		{"function", r.Syntax.Func}, {"field", r.Syntax.Field}} {
		pair(s.n+" (code) on canvas", s.c, r.Canvas, 4.5)
		pair(s.n+" (code) on added tint", s.c, r.Tints.AddedTint, 4.5)
		for _, t := range []named{{"selection", r.Tints.Selection}, {"draft range", r.Tints.Draft}, {"sent range", r.Tints.Sent},
			{"done range", r.Tints.Done}, {"composing range", r.Tints.Composing},
			{"undo target", r.Tints.UndoTarget}, {"find match", r.Tints.Find}, {"current find match", r.Tints.FindCurrent}} {
			pair(s.n+" (code) on "+t.n, s.c, t.c, 3)
		}
	}
	pair("secondary on pill", r.Secondary, r.Tints.Pill, 4.5)
	if c := r.ListRowColor(); c != r.Tints.Selection { // as the caret's
		pair("text on list row", r.Text, c, 4.5)
	}
	pair("needs-you on notice", r.NeedsYou, r.Tints.Notice, 3)
	pair("control border on canvas", r.ControlBorder, r.Canvas, 1.5)
	// A tab's mark is drawn over whatever band its row has (R48(2)): it must
	// not vanish into any of them.
	for _, s := range []named{{"canvas", r.Canvas}, {"selection", r.Tints.Selection}, {"selected row", r.Tints.SelectedRow},
		{"added tint", r.Tints.AddedTint}, {"removed tint", r.Tints.RemovedTint}, {"added emphasis", r.Tints.AddedEmphasis},
		{"removed emphasis", r.Tints.RemovedEmphasis}, {"comment wash", r.Tints.CommentWash}, {"draft range", r.Tints.Draft},
		{"sent range", r.Tints.Sent}, {"done range", r.Tints.Done}, {"composing range", r.Tints.Composing},
		{"undo target", r.Tints.UndoTarget}} {
		pair("indent guide on "+s.n, r.IndentGuide, s.c, 1.1)
		pair("tab mark on "+s.n, r.TabMark, s.c, 1.1)
	}
	return out
}

// ---------------------------------------------------------------- colour maths
//
// The same maths as proto/design (kit.go), which is a main package and
// cannot be imported; it could import these instead.

func channels(c port.Color) (r, g, b float64) {
	return float64(c>>24&0xff) / 255, float64(c>>16&0xff) / 255, float64(c>>8&0xff) / 255
}

func linear(v float64) float64 {
	if v <= 0.03928 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// Luminance is the WCAG 2 relative luminance of an opaque colour.
func Luminance(c port.Color) float64 {
	r, g, b := channels(c)
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// Contrast is the WCAG 2 contrast ratio of two opaque colours (1 to 21).
func Contrast(a, b port.Color) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Over composites a translucent colour over an opaque one, in sRGB space as
// the renderer does. The result is opaque.
func Over(fg, bg port.Color) port.Color {
	a := float64(fg&0xff) / 255
	mix := func(sh uint) port.Color {
		f, b := float64(fg>>sh&0xff), float64(bg>>sh&0xff)
		return port.Color(math.Round(f*a+b*(1-a))) << sh
	}
	return mix(24) | mix(16) | mix(8) | 0xff
}

// WithAlpha is c with alpha a (0 to 1).
func WithAlpha(c port.Color, a float64) port.Color {
	return c&^0xff | port.Color(math.Round(max(0, min(1, a))*255))
}
