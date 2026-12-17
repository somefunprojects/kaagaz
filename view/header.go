package view

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// A pane's header (note 14 §4): one row, laid out from the right first.
// The "?" key cap is at the right end, then the counters from right to
// left, Space.HeaderGap apart; what is on the left (a pane's name, then
// the path) gets what is left. The path gives way in order: the directory
// is cut from its head, the directory goes, the name is cut in the
// middle. With Crumbs the directory is crumbs between two arrows (R71):
// they go before the name is cut under MinName. (The symbol at the caret,
// the first to go in note 14, waits for something that knows it.)

// Counter is one counter of a header. Dot set: something he can act on, a
// dot of that colour before the words. Dot zero: a state he cannot act on
// ("claude · working"), tertiary words. Alts are shorter forms, tried in
// order when Text does not fit. An empty Text is no counter (gone at zero).
// Counters are in priority order; Quiet is dropped first when it does not
// fit, without a "+N" (a passing message, Ln and Col). Warn: the name gives
// way, to "…" and then wholly, before its words go.
type Counter struct {
	Text  string
	Alts  []string
	Dot   port.Color
	Quiet bool
	Warn  bool // its words are kept before the name is (a conflict, a failed save)
	Yield bool // folds before the name's nearest crumb goes (R71a)
	// Name, on the key line only: whose it is (a file not on the screen), said before Text while there is room
	Name string
}

// HeaderSpec is what one header says.
type HeaderSpec struct {
	Title      string  // the pane's name, first on the left ("Review"); kept whole
	Reserve    float32 // room kept after Title (a button), if it fits
	Dir, Name  string  // the path: the directory dim, the name strong
	Counters   []Counter
	Help       bool   // the "?" key cap
	Button     string // a pressable cap left of "?" ("Review"); it goes first when room is short
	Button2    string // a second cap, left of Button: it goes first, before Button and before any counter not Quiet changes its words
	KeepButton bool   // the Buttons are the only way to what they open: they go after the counters, as "?" does

	// The path as crumbs (R71), in Dir's place: the directories above Name
	// from the root. Back 0 shows the name and up to two of them; more, the
	// Back'th above the name and what fits right of it.
	Crumbs []string
	Back   int
	// Decl is the crumb after the name, when the name shows (the
	// declaration at the caret, "func Width"): it gets only the room the
	// rest leaves, so it gives way first, and is cut at its end to no
	// fewer than MinName runes before it goes.
	Decl string
}

// Measure is the width of text in the header's face: strong for the name
// and the pane's name, counter for a counter's words.
type Measure func(text string, strong, counter bool) float32

// Piece is a piece of a header: its words, from X, W wide.
type Piece struct {
	X, W float32
	Text string
}

// Placed is a counter where the header put it: Of is its index in the
// spec, -1 for the "+N" of those with no room; Piece is its words, after its dot when it has one.
type Placed struct {
	Piece
	Of   int
	DotX float32 // the dot's centre, when the counter has a dot
}

// Arrow is an arrow at an end of the crumbs; On while it has a step to take.
type Arrow struct {
	Piece
	On bool
}

// HeaderLayout is where LayoutHeader put each piece; a piece with no
// room has W 0, a counter with no room is left out.
type HeaderLayout struct {
	Help             Piece // the key cap's box; Text "?"
	Button           Piece // the spec's Button's box; W 0 when it gave way
	Button2          Piece // the spec's Button2's box; W 0 when it gave way
	Counters         []Placed
	Title, Dir, Name Piece
	Reserve          float32 // X of the room kept after Title; 0 when it did not fit

	Prev, Next Arrow
	Crumbs     []Placed  // Of is the index in the spec's Crumbs
	Seps       []float32 // the centres of the chevrons between the crumbs
	Decl       Piece     // the spec's Decl after the name; W 0 with no room
}

// MaxCounters is the most counters a header shows (note 14 §4).
const MaxCounters = 3

// MinName is the fewest runes of the file's name a header keeps, cut in
// the middle: never just "n…". A pane's name keeps its first word.
const MinName = 10

// UnsavedMark follows an unsaved file's name; it is none of the name's MinName.
const UnsavedMark = "  ●"

// LayoutHeader lays out a header of width w by note 14 §4, from the right,
// in priority: the file's name at MinName runes (a pane's name at its first
// word), then the counters in order. Lower counters collapse to a "+N" (Of
// -1) before a higher one goes (and all go when not even the "+N" fits
// beside the name); a Quiet one with no room is dropped,
// uncounted. A pane's name gives way to its first counter only: whole with
// its button, cut with it, whole, cut. The path gets what is left. A Warn
// counter whose words find no room gets the name's: cut to "…", else all
// of it.
//
// A Button is laid out only when the header shows all it shows without it:
// it never pushes a counter, a crumb or the name's runes out. Button2 is
// laid out only beside Button, in the room both take with a gap between;
// a Button2 without a Button takes Button's place. Either way it is laid
// out only when every counter that is not Quiet keeps its words (front:
// the coverage is the last to shrink); a Quiet one gives way to it.
func LayoutHeader(th *Theme, w float32, h HeaderSpec, m Measure) HeaderLayout {
	moved := h.Button == "" && h.Button2 != ""
	if moved {
		h.Button, h.Button2 = h.Button2, ""
	}
	if h.Button == "" {
		return layoutHeader(th, w, h, m, 0)
	}
	bare := h
	bare.Button, bare.Button2 = "", ""
	l0 := layoutHeader(th, w, bare, m, 0)
	bw := m(h.Button, false, true) + th.Space.Pad
	if h.Button2 != "" { // both as one cap, then split: Button on the right
		bw2 := m(h.Button2, false, true) + th.Space.Pad
		if l, ok := withButton(th, w, h, m, l0, bw2+th.Space.HeaderGap+bw); ok && loudKept(h.Counters, l0, l) {
			x := l.Button.X
			l.Button2 = Piece{X: x, W: bw2, Text: h.Button2}
			l.Button = Piece{X: x + bw2 + th.Space.HeaderGap, W: bw, Text: h.Button}
			return l
		}
	}
	if l, ok := withButton(th, w, h, m, l0, bw); ok && (!moved || loudKept(h.Counters, l0, l)) {
		return l
	}
	return l0
}

// loudKept reports whether b shows every counter of all that is not Quiet
// with the words a shows it with.
func loudKept(all []Counter, a, b HeaderLayout) bool {
	for _, p := range a.Counters {
		if p.Of >= 0 && !all[p.Of].Quiet && !slices.ContainsFunc(b.Counters, func(q Placed) bool { return q.Of == p.Of && q.Text == p.Text }) {
			return false
		}
	}
	return true
}

// withButton lays out h with a Button bw wide, when it shows what l0
// (the header without it) shows.
func withButton(th *Theme, w float32, h HeaderSpec, m Measure, l0 HeaderLayout, bw float32) (HeaderLayout, bool) {
	if l1 := layoutHeader(th, w, h, m, bw); l1.Button.W > 0 && sameShown(l0, l1, !h.KeepButton) &&
		(!h.KeepButton || !warnsShown(h.Counters, l0.Counters) || warnsShown(h.Counters, l1.Counters)) {
		return l1, true
	}
	if h.KeepButton && (h.Title == "" || len(l0.Counters) == 0) { // the counters give way to it, never the name, a crumb, or a pane's first counter (R61)
		nc := h
		nc.Counters = nil
		if l2 := layoutHeader(th, w, nc, m, bw); l2.Button.W > 0 && sameShown(l0, l2, false) {
			return l2, true
		}
	}
	return HeaderLayout{}, false
}

// sameShown reports whether a and b show the same words, wherever (the
// counters only when counters).
func sameShown(a, b HeaderLayout, counters bool) bool {
	if a.Help.W != b.Help.W || a.Title.Text != b.Title.Text || a.Name.Text != b.Name.Text || a.Dir.Text != b.Dir.Text || a.Decl.Text != b.Decl.Text ||
		len(a.Crumbs) != len(b.Crumbs) || (a.Reserve > 0) != (b.Reserve > 0) ||
		(a.Prev.W > 0) != (b.Prev.W > 0) || a.Prev.On != b.Prev.On || a.Next.On != b.Next.On {
		return false
	}
	if counters && len(a.Counters) != len(b.Counters) {
		return false
	}
	for i := range a.Counters {
		if counters && (a.Counters[i].Text != b.Counters[i].Text || a.Counters[i].Of != b.Counters[i].Of) {
			return false
		}
	}
	for i := range a.Crumbs {
		if a.Crumbs[i].Text != b.Crumbs[i].Text || a.Crumbs[i].Of != b.Crumbs[i].Of {
			return false
		}
	}
	return true
}

func layoutHeader(th *Theme, w float32, h HeaderSpec, m Measure, bw float32) HeaderLayout {
	sp := &th.Space
	var l HeaderLayout
	left, x := sp.Side, w-sp.Side
	if h.Help {
		cw := max(sp.KeyCap, m("?", false, true)+sp.Pad)
		if x-cw >= left {
			l.Help = Piece{X: x - cw, W: cw, Text: "?"}
			x -= cw + sp.HeaderGap
		}
	}
	if bw > 0 && x-bw >= left {
		l.Button = Piece{X: x - bw, W: bw, Text: h.Button}
		x -= bw + sp.HeaderGap
	}
	var cs []int // the counters not at zero
	for i, c := range h.Counters {
		if c.Text != "" {
			cs = append(cs, i)
		}
	}
	// what the left keeps, in the order it gives way: the title whole with
	// its button, cut with its button, whole, cut
	type keep struct {
		w       float32
		reserve bool
	}
	name := h.Name
	if r := []rune(name); len(r) > MinName {
		name = cutMiddle(r, MinName)
	}
	keeps := []keep{{m(name, true, false) + sp.HeaderGap, false}}
	if h.Title != "" {
		first := h.Title
		if i := strings.IndexByte(first, ' '); i > 0 {
			first = first[:i] + "…"
		}
		whole, cut, r := m(h.Title, true, false)+sp.HeaderGap, m(first, true, false)+sp.HeaderGap, h.Reserve+sp.HeaderGap
		keeps = []keep{{whole, false}, {cut, false}}
		if h.Reserve > 0 {
			keeps = append([]keep{{whole + r, true}, {cut + r, true}}, keeps...)
		} else if len(cs) > 0 && len(h.Counters[cs[0]].Alts) > 0 && x-left-cut-sp.Mark-sp.Gap >= m(h.Counters[cs[0]].Alts[0], false, true) {
			keeps = keeps[1:] // cut before the first counter gives up more than its first short form
		}
	}
	most := len(cs) // the counters not folded for a crumb
	try := func(keeps []keep, all []Counter) HeaderLayout {
		for ki, kp := range keeps {
			for k := min(most, MaxCounters); k >= 0; k-- {
				if k == 0 && ki < len(keeps)-1 && len(cs) > 0 {
					break // the title gives way before the first counter goes
				}
				// a Quiet counter gives way to the counters after it before
				// any of them folds: room it takes and then loses to a "+N"
				// would be room no counter shows (h6)
				for _, yield := range []bool{false, true} {
					if p, nx, ok := placeCounters(sp, x, left+kp.w, all, cs, k, m, yield); ok {
						l.Counters = p
						return leftSide(l, sp, left, nx, h, m, kp.reserve)
					}
				}
			}
		}
		return leftSide(l, sp, left, x, h, m, false)
	}
	got := try(keeps, h.Counters)
	if len(got.Counters) == 0 && h.Title != "" && len(cs) > 0 && !h.Counters[cs[0]].Quiet {
		l.Help, l.Button, x = Piece{}, Piece{}, w-sp.Side // never folded in silence: the cap gives way, and the name
		got = try([]keep{{0, false}}, h.Counters)
	}
	if warnsShown(h.Counters, got.Counters) {
		// the Yield counters fold, the fewest that do, for the
		// declaration's crumb and the nearest directory's, else for the
		// declaration's (with Back 0 it comes before the directory: file,
		// declaration, nearest directory), else for the directory's. For
		// the declaration alone they may go uncounted, no "+N" (R87's
		// order); never for a directory crumb (R71a: they fold to "+N").
		back, was, wasMost := h.Back, cs, most
		h.Back = 0 // what folds is the same at every step
		decl := func(l HeaderLayout) bool { return l.Decl.W > 0 }
		dir := func(l HeaderLayout) bool { return len(l.Crumbs) > 0 }
		for _, goal := range []struct {
			shows     func(HeaderLayout) bool
			uncounted bool
		}{
			{func(l HeaderLayout) bool { return decl(l) && dir(l) }, false},
			{decl, false}, {decl, true}, {dir, false},
		} {
			if goal.uncounted && (h.Decl == "" || back != 0) {
				continue
			}
			cs, most = slices.Clone(was), wasMost
			all := h.Counters
			for i := len(cs); len(h.Crumbs) > 0 && i >= 0; i-- {
				if i < len(cs) {
					c := cs[i]
					if !h.Counters[c].Yield {
						continue
					}
					cs, most = append(slices.Delete(cs, i, i+1), c), most-1
					if goal.uncounted {
						all = slices.Clone(all)
						all[c].Quiet = true
					}
				}
				if goal.shows(try(keeps, all)) {
					h.Back = back
					return try(keeps, all)
				}
			}
		}
		return got
	}
	// a warning's words before the name: the name gives way to "…", then
	// goes; at the last the other counters go uncounted, no "+N" (the
	// caller says them elsewhere: HeaderLayout.Counters shows which were
	// placed)
	only := slices.Clone(h.Counters)
	for i := range only {
		only[i].Quiet = only[i].Quiet || !only[i].Warn
	}
	for _, kw := range []float32{m("…", true, false) + sp.HeaderGap, 0} {
		for _, all := range [][]Counter{h.Counters, only} {
			if alt := try([]keep{{kw, false}}, all); warnsShown(all, alt.Counters) {
				return alt
			}
		}
	}
	return got
}

// warnsShown reports whether every Warn counter of all was placed with
// its words.
func warnsShown(all []Counter, placed []Placed) bool {
	for i, c := range all {
		if c.Warn && c.Text != "" && !slices.ContainsFunc(placed, func(p Placed) bool { return p.Of == i }) {
			return false
		}
	}
	return true
}

// placeCounters places the first k counters of cs from x leftwards, each
// in the first of its forms that fits right of limit, and a "+N" for the
// rest that are not Quiet; ok is false when one does not fit. With yield, a
// Quiet counter followed by one that is not (among the k) is not placed.
func placeCounters(sp *Space, x, limit float32, all []Counter, cs []int, k int, m Measure, yield bool) (l []Placed, nx float32, ok bool) {
	more := 0
	for _, i := range cs[k:] {
		if !all[i].Quiet {
			more++
		}
	}
	plus, base := "", limit
	if more > 0 {
		plus = fmt.Sprintf("+%d", more)
		limit += m(plus, false, true) + sp.HeaderGap
	}
	for j, i := range cs[:k] {
		c, dot, placed := all[i], float32(0), false
		if yield && c.Quiet && slices.ContainsFunc(cs[j+1:k], func(i int) bool { return !all[i].Quiet }) {
			continue
		}
		if c.Dot != 0 {
			dot = sp.Mark + sp.Gap
		}
		for _, t := range append([]string{c.Text}, c.Alts...) {
			if tw := m(t, false, true); x-tw-dot >= limit {
				p := Placed{Piece: Piece{X: x - tw, W: tw, Text: t}, Of: i}
				if c.Dot != 0 {
					p.DotX = x - tw - dot + sp.Mark/2
				}
				l, x, placed = append(l, p), x-tw-dot-sp.HeaderGap, true
				break
			}
		}
		if !placed && !c.Quiet {
			return nil, 0, false
		}
	}
	if plus != "" {
		tw := m(plus, false, true)
		if x-tw < base {
			return nil, 0, false // no room for the "+N" either: the name's room is not taken
		}
		l = append(l, Placed{Piece: Piece{X: x - tw, W: tw, Text: plus}, Of: -1})
		x -= tw + sp.HeaderGap
	}
	return l, x, true
}

// leftSide fits the title, with its button's room when reserve, or the
// path, into what is left of x.
func leftSide(l HeaderLayout, sp *Space, left, x float32, h HeaderSpec, m Measure, reserve bool) HeaderLayout {
	room := x - left
	if h.Title != "" {
		if reserve {
			room -= h.Reserve + sp.HeaderGap
		}
		l.Title = fit(left, room, h.Title, true, m, cutEnd)
		if r := left + l.Title.W + sp.HeaderGap; reserve && l.Title.W > 0 {
			l.Reserve = r
		}
		return l
	}
	if len(h.Crumbs) > 0 {
		if c, ok := placeCrumbs(l, sp, left, room, h, m); ok {
			return c
		}
	}
	nw := m(h.Name, true, false)
	if nw >= room {
		l.Name = fit(left, room, h.Name, true, m, cutMiddle)
		return l
	}
	if d := fit(left, room-nw, h.Dir, false, m, cutHead); d.Text != "…" {
		l.Dir = d
	}
	l.Name = Piece{X: left + l.Dir.W, W: nw, Text: h.Name}
	return l
}

// placeCrumbs fits the crumbs between their arrows into room; ok is false
// when the arrows would leave the name fewer than MinName runes.
func placeCrumbs(l HeaderLayout, sp *Space, left, room float32, h HeaderSpec, m Measure) (HeaderLayout, bool) {
	arrow, sep, least := sp.Check, sp.Mark+2*sp.Unit, h.Name
	keep := MinName
	if strings.HasSuffix(least, UnsavedMark) {
		keep += utf8.RuneCountInString(UnsavedMark) // a middle cut keeps the end: the mark
	}
	if r := []rune(least); len(r) > keep {
		least = cutMiddle(r, keep)
	}
	avail := room - 2*(arrow+sp.Unit)
	if avail < m(least, true, false) {
		return l, false
	}
	last := len(h.Crumbs) // the name's index
	word := func(i int) (string, bool) {
		if i == last {
			return h.Name, true
		}
		return h.Crumbs[i], false
	}
	wide := func(i int) float32 {
		s, strong := word(i)
		return sep + m(s, strong, false)
	}
	// the declaration's crumb (with Back 0): after the name at MinName
	// runes, it is kept at more than MinName of its own before any
	// directory; whole before the farther directories
	room, declMin, declMore := avail, float32(0), float32(0)
	if r := []rune(h.Decl); h.Back == 0 && len(r) > 0 {
		short := h.Decl
		if len(r) > MinName+1 {
			short = cutEnd(r, MinName)
		}
		if declMin = sp.Unit + m(short, false, false); m(least, true, false)+declMin <= avail {
			room, declMore = avail-declMin, m(h.Decl, false, false)-m(short, false, false)
		}
	}
	first, end := last, last
	if back := min(h.Back, last); back > 0 {
		first, end = last-back, last-back
		for used := wide(first) - sep; end < last && used+wide(end+1) <= avail; end++ {
			used += wide(end + 1)
		}
	} else {
		for used := wide(last) - sep; first > max(0, last-2); first-- {
			more := float32(0)
			if first < last {
				more = declMore // a farther directory: after the whole declaration
			}
			if used+wide(first-1)+more > room {
				break
			}
			used += wide(first - 1)
		}
	}
	if first >= last-1 && wide(last-1)+m(least, true, false) <= room {
		first, end = last-1, last // one crumb before the name's runes past MinName (R71a)
	}
	l.Prev = Arrow{Piece{X: left, W: arrow}, first > 0}
	start := left + arrow + sp.Unit
	x := start
	for i := first; i <= end; i++ {
		if i > first {
			l.Seps = append(l.Seps, x+sep/2)
			x += sep
		}
		s, strong := word(i)
		p := fit(x, start+room-x, s, strong, m, cutMiddle)
		if i == last {
			l.Name = p
		} else {
			l.Crumbs = append(l.Crumbs, Placed{Piece: p, Of: i})
		}
		x += p.W
	}
	l.Next = Arrow{Piece{X: x + sp.Unit, W: arrow}, end < last}
	// the declaration's crumb after the right arrow, which is its chevron
	// (off while the name shows): the arrows never move for it
	if end == last && h.Decl != "" && l.Name.W > 0 {
		r := []rune(h.Decl)
		dx := l.Next.X + arrow + sp.Unit
		if p := fit(dx, start+avail-x-sp.Unit, h.Decl, false, m, cutEnd); p.Text == h.Decl || len([]rune(p.Text)) > min(len(r), MinName) {
			l.Decl = p
		}
	}
	return l, true
}

// fit is s at x, cut by cut until it is at most room wide ("…" at the
// least; nothing when not even that fits).
func fit(x, room float32, s string, strong bool, m Measure, cut func([]rune, int) string) Piece {
	if s == "" {
		return Piece{X: x}
	}
	if w := m(s, strong, false); w <= room {
		return Piece{X: x, W: w, Text: s}
	}
	// the most runes that fit, by halving: a long path is not shaped once
	// per rune
	r := []rune(s)
	lo, hi := -1, len(r)-1
	for lo < hi {
		n := (lo + hi + 1) / 2
		if m(cut(r, n), strong, false) <= room {
			lo = n
		} else {
			hi = n - 1
		}
	}
	if lo < 0 {
		return Piece{X: x}
	}
	t := cut(r, lo)
	return Piece{X: x, W: m(t, strong, false), Text: t}
}

// Fit is s, cut at its end to whole characters and "…" when it is wider
// than room: a label never shows part of a glyph.
func Fit(s string, room float32, width func(string) float32) string {
	return fit(0, room+0.5, s, false, func(t string, _, _ bool) float32 { return width(t) }, cutEnd).Text
}

// The ways to cut rs to n of its runes and an ellipsis.
func cutEnd(rs []rune, n int) string  { return string(rs[:n]) + "…" }
func cutHead(rs []rune, n int) string { return "…" + string(rs[len(rs)-n:]) }
func cutMiddle(rs []rune, n int) string {
	a := (n + 1) / 2
	return string(rs[:a]) + "…" + string(rs[len(rs)-(n-a):])
}
