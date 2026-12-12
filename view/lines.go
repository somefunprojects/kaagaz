package view

import (
	"maps"
	"math"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Nothing here reads a whole line because it is asked about one place in
// it. A line of up to longLineBytes is handled as one string (cached, laid
// out whole); a longer one (minified code, a JSON dump, a log line of many
// megabytes) is only ever looked at in pieces:
//
//   - caret stops and words are found in a window of the rope around the
//     column (lineText);
//   - layout is by pieces of one to three thousand bytes, cut where the text
//     itself says (cuts.go), with running byte and x offsets (longLayout).
//     An edit moves the cuts within reach of it and renumbers what follows;
//     only pieces that are looked at are read, and only those are shaped.

const (
	longLineBytes = 4096
	winBytes      = 512

	// The per-line caches are bounded, so that what an edit costs (they are
	// renumbered when a line is added or removed) and what the editor holds
	// do not grow with the lines that were ever looked at.
	maxLineTexts = 1024 // Editor.lines
	maxLongLines = 64   // Editor.long
	// a long line this big is dropped from Editor.long last: scanning it
	// again is what a first look costs (1.3 ns a byte)
	bigLongLine = 1 << 20
)

// lineText answers questions about the text of a line near a column.
type lineText struct {
	r rope.Rope
	// whole returns the text of a short line from a cache; nil reads it
	// from the rope.
	whole func(line int) string
	// known returns a cluster of thousands of bytes [a, b) that holds or
	// ends at the offset off, as found before and still true (Editor.known);
	// learn records one. nil: none are kept.
	known func(off int) (a, b int, ok bool)
	learn func(a, b int)
}

// bigCluster is the length from which a cluster found in a long line is
// remembered (positions.big): finding its ends again costs its length.
const bigCluster = 2 * winBytes

// big returns the remembered cluster [a, b) of the long line at ls with
// a <= col <= b, in columns.
func (t lineText) big(ls, col int) (a, b int, ok bool) {
	if t.known == nil {
		return 0, 0, false
	}
	a, b, ok = t.known(ls + col)
	return a - ls, b - ls, ok
}

// windowFrom is windowAt for a column right after a known boundary base:
// the window starts there and reaches past the end of the cluster at col.
func (t lineText) windowFrom(ls, n, base, col int) (string, int) {
	fwd := winBytes
	for {
		b := t.r.ClipOffset(ls+min(n, col+fwd), rope.Right) - ls
		s := t.r.Slice(ls+base, ls+b).String()
		if b >= n || NextStop(s, col-base) < len(s) {
			return s, base
		}
		fwd *= 2
	}
}

func (t lineText) bounds(line int) (ls, n int) {
	ls = t.r.LineStart(line)
	return ls, t.r.LineEnd(line) - ls
}

// window returns text of the line around column col, and the column its
// first byte is at. For a short line it is the whole line. For a long one
// it is a stretch in which the stops next to col are stops of the line: it
// starts at the line's start or at a certain cluster boundary before col
// (certainBoundary: a place that is a boundary whatever stands around it),
// and it reaches past the end of the cluster col is in, or to the line's
// end. Both ends are searched for as far as it takes: in ordinary text a
// few bytes, in a run of characters that can all join (regional
// indicators, one base with thousands of marks) the length of that run.
// There is no size at which it gives up and takes a rune boundary.
func (t lineText) window(line, col int) (string, int) {
	ls, n := t.bounds(line)
	if n <= longLineBytes {
		if t.whole != nil {
			return t.whole(line), 0
		}
		return t.r.Slice(ls, ls+n).String(), 0
	}
	return t.windowAt(ls, n, col)
}

// windowAt is window for a long line of n bytes that starts at ls.
func (t lineText) windowAt(ls, n, col int) (string, int) {
	col = max(0, min(col, n))
	fwd := winBytes
	for back := winBytes; ; back *= 2 {
		a := max(0, col-back)
		if a > 0 {
			a = t.r.ClipOffset(ls+a, rope.Left) - ls
		}
		b := t.r.ClipOffset(ls+min(n, col+fwd), rope.Right) - ls
		s := t.r.Slice(ls+a, ls+b).String()
		base := a
		if a > 0 {
			// the nearest certain boundary before col
			i := col - a
			for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
				i--
			}
			found := false
			for i > 0 {
				_, sz := utf8.DecodeLastRuneInString(s[:i])
				if i -= sz; i <= 0 {
					break
				}
				if certainBoundary(runeBefore(s, i), runeAt(s, i)) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
			base, s = a+i, s[i:]
		}
		// the cluster col is in has to end inside the window
		for b < n && NextStop(s, col-base) >= len(s) {
			fwd *= 2
			b = t.r.ClipOffset(ls+min(n, col+fwd), rope.Right) - ls
			s = t.r.Slice(ls+base, ls+b).String()
		}
		if t.learn != nil && len(s) > 2*winBytes {
			// A run of characters that join was searched through: if it
			// holds a cluster of thousands of bytes next to col, remember
			// it, so the next question there costs nothing.
			for _, c := range [...]int{col - base - 1, col - base} {
				if c >= 0 && c < len(s) {
					if ca, cb := clusterAround(s, c); cb-ca >= bigCluster {
						t.learn(ls+base+ca, ls+base+cb)
					}
				}
			}
		}
		return s, base
	}
}

// clusterAt returns the boundaries a <= col < b of the cluster that holds
// column col of the long line of n bytes that starts at ls (a == col if col
// is a boundary).
func (t lineText) clusterAt(ls, n, col int) (a, b int) {
	if ka, kb, ok := t.big(ls, col); ok {
		if col < kb || kb >= n { // at the line's end: the last cluster, as clusterAround says
			return ka, kb
		}
		s, base := t.windowFrom(ls, n, kb, col)
		a, b = clusterAround(s, col-base)
		return base + a, base + b
	}
	s, base := t.windowAt(ls, n, col)
	a, b = clusterAround(s, max(0, min(col, base+len(s))-base))
	return base + a, base + b
}

// longKnown is big for line: a remembered cluster of a long line.
func (t lineText) longKnown(line, col int) (ls, n, a, b int, ok bool) {
	if t.known == nil {
		return 0, 0, 0, 0, false
	}
	ls, n = t.bounds(line)
	if n <= longLineBytes {
		return 0, 0, 0, 0, false
	}
	a, b, ok = t.big(ls, col)
	return ls, n, a, b, ok
}

func (t lineText) prevStop(line, col int) int {
	if col <= 0 {
		return 0
	}
	if _, _, a, b, ok := t.longKnown(line, col); ok && a < col && col <= b {
		return a
	}
	s, base := t.window(line, col)
	return base + PrevStop(s, col-base)
}

func (t lineText) nextStop(line, col int) int {
	if ls, n, _, b, ok := t.longKnown(line, col); ok {
		if col < b {
			return b
		}
		s, base := t.windowFrom(ls, n, b, col)
		return base + NextStop(s, col-base)
	}
	s, base := t.window(line, col)
	return base + NextStop(s, col-base)
}

// snap returns the stop at or before col, or with fwd at or after it.
func (t lineText) snap(line, col int, fwd bool) int {
	if _, _, a, b, ok := t.longKnown(line, col); ok {
		switch {
		case col == a || col == b:
			return col
		case fwd:
			return b
		}
		return a
	}
	s, base := t.window(line, col)
	col = max(base, min(col, base+len(s)))
	if fwd {
		return base + NextStopAtOrAfter(s, col-base)
	}
	return base + SnapStop(s, col-base)
}

// runeAt and runeBefore read one rune of the line at a column; ok is false
// at the line's end or start.
func (t lineText) runeAt(ls, n, col int) (rune, int, bool) {
	if col >= n {
		return 0, 0, false
	}
	r, sz := t.r.Cursor(ls + col).NextRune()
	return r, sz, sz > 0
}

func (t lineText) runeBefore(ls, col int) (rune, int, bool) {
	if col <= 0 {
		return 0, 0, false
	}
	r, sz := t.r.Cursor(ls + col).PrevRune()
	return r, sz, sz > 0
}

// wordRight is WordRight on the rope: spaces are skipped, then one run of
// word characters or of punctuation. It reads only the runes it passes.
func (t lineText) wordRight(line, col int) int {
	ls, n := t.bounds(line)
	cur := t.r.Cursor(ls + min(col, n))
	i := min(col, n)
	next := func() (rune, int, bool) {
		if i >= n {
			return 0, 0, false
		}
		r, sz := cur.NextRune()
		return r, sz, sz > 0
	}
	r, sz, ok := next()
	for ok && classOf(r) == classSpace {
		i += sz
		r, sz, ok = next()
	}
	if !ok {
		return n
	}
	c := classOf(r)
	for ok && classOf(r) == c {
		i += sz
		r, sz, ok = next()
	}
	return t.snap(line, i, true)
}

// wordLeft is WordLeft on the rope.
func (t lineText) wordLeft(line, col int) int {
	ls, n := t.bounds(line)
	i := min(col, n)
	cur := t.r.Cursor(ls + i)
	prev := func() (rune, int, bool) {
		if i <= 0 {
			return 0, 0, false
		}
		r, sz := cur.PrevRune()
		return r, sz, sz > 0
	}
	r, sz, ok := prev()
	for ok && classOf(r) == classSpace {
		i -= sz
		r, sz, ok = prev()
	}
	if !ok {
		return 0
	}
	c := classOf(r)
	for ok && classOf(r) == c {
		i -= sz
		r, sz, ok = prev()
	}
	return t.snap(line, i, false)
}

// wordAt is WordAt on the rope: the run of one character class around col.
func (t lineText) wordAt(line, col int) (a, b int) {
	ls, n := t.bounds(line)
	if n == 0 {
		return 0, 0
	}
	col = max(0, min(col, n))
	at := t.r.ClipOffset(ls+col, rope.Left) - ls
	r, _, ok := t.runeAt(ls, n, at)
	if !ok {
		var sz int
		r, sz, _ = t.runeBefore(ls, at)
		at -= sz
	}
	c := classOf(r)
	a, b = at, at
	for {
		r, sz, ok := t.runeBefore(ls, a)
		if !ok || classOf(r) != c {
			break
		}
		a -= sz
	}
	for {
		r, sz, ok := t.runeAt(ls, n, b)
		if !ok || classOf(r) != c {
			break
		}
		b += sz
	}
	return t.snap(line, a, false), t.snap(line, b, true)
}

// leadingWS is the length of the run of spaces and tabs the line starts
// with.
func (t lineText) leadingWS(line int) int {
	ls, n := t.bounds(line)
	cur := t.r.Cursor(ls)
	i := 0
	for i < n {
		if c, ok := cur.NextByte(); !ok || (c != ' ' && c != '\t') {
			break
		}
		i++
	}
	return i
}

// head returns up to max bytes from the start of the line.
func (t lineText) head(line, max int) string {
	ls, n := t.bounds(line)
	if n <= max {
		return t.r.Slice(ls, ls+n).String()
	}
	return t.r.Slice(ls, t.r.ClipOffset(ls+max, rope.Left)).String()
}

// ---------------------------------------------------------------- long lines

// lspan is the stretch of a long line between two content cuts (cuts.go).
// Short ones are one piece; one of cutL*3/2 bytes or more is pieces()
// pieces, cut by arithmetic from its start. What is kept for a span is
// what a scan of its text counted, from which the width and the rows of
// pieces nobody looked at are estimated, and the pieces somebody did look
// at.
type lspan struct {
	n    int     // bytes
	cols int     // printable ASCII characters
	odd  int     // other characters
	est  float64 // estimated advance of what cols does not count
	// approx: cols, odd and est are a share of a longer stretch's counts,
	// not a count of this span's own text (spliceLong). Such a span is
	// never taken for plain ASCII.
	approx bool
	adj    float64 // over laid-out pieces: width less its estimate
	radj   int     // over wrapped pieces: rows less their estimate
	subs   []*lsub // the pieces looked at, by m
	// big: grapheme clusters found to cover the nominal place of one or
	// more arithmetic cuts, as columns [start, end) of the span. Every such
	// cut is at the cluster's end, and the pieces between them are empty.
	big [][2]int
}

func (sp *lspan) pieces() int { return max(1, (sp.n+cutL/2)/cutL) }

// lsub is a piece that was looked at: columns [a, b) of its span.
type lsub struct {
	m    int
	a, b int
	s    string // its text, once asked for
	hasS bool
	w    float64 // its width as laid out
	wOK  bool
	rows int32 // the rows that start in it, as wrapped
	rOK  bool
	// tab: 1 the piece has no tab, 2 it has; 0 not looked yet. ph is how
	// far past a tab stop of the line the piece started when it was last
	// laid out (0 without a tab): its tabs go to the line's stops.
	tab uint8
	ph  float32

	// How it was wrapped (wrap.go, ensure): from what, whether its first
	// row is the last row of the piece before going on (contd), where its
	// own last row's text ends and with which character, and whether a row
	// can go on from it (open). seam: it starts a row whatever is before it,
	// because the pieces before it were not wrapped when it was. okAt: the
	// longLayout.epoch at which its place in the chain was last checked.
	// hasTail, pulled: see wrapInfo; pulled is set by the piece after.
	in      pieceIn
	contd   bool
	end     float32
	last    rune
	open    bool
	seam    bool
	top     bool // its chain reaches the line's start: no seam before it
	hasTail bool
	pulled  bool
	okAt    uint64
	wr      *wrapInfo
	// its layout, as the shape cache gave it in frame llAt of cache llIn:
	// within that frame it is not looked up again (the key is the text)
	ll   *LineLayout
	llAt uint64
	llIn *ShapeCache
}

// pid names a piece: piece m of span s.
type pid struct{ s, m int }

// longLayout lays a long line out as pieces. off[k], x[k] and row[k] are
// the column, the content x and the row of the line at which span k starts;
// each has one more entry, for the line's end. x is float64: a 50 MB line
// is 4e8 px wide.
//
// Widths. A piece that has been laid out has the width its layout has. One
// that has not is taken at an estimate (estTab), which for printable ASCII
// in a monospace font is exact. So the x of a place is exact when
// everything left of it is either such ASCII or was laid out, and otherwise
// off by the error of the estimates left of it; laying a piece out moves
// what is right of it by its error (setWidth).
//
// With soft wrap each piece is broken into rows from where the piece before
// it ended (wrap.go, "The rows of a long line"): a row may run across
// pieces, and a piece counts the rows that start in it. wrapW, ind and hang
// are what the rows were counted for; a piece not yet wrapped counts the
// rows its estimated width fills.
type longLayout struct {
	sp  []lspan
	off []int
	x   []float64
	row []int
	n   int // bytes of the line
	t   *estTab
	// rtl counts the line's characters of right-to-left script. What holds
	// for a line with such script holds for every piece of it, whatever the
	// piece's own text holds (a tab is one blank: layoutOf); it is kept
	// exact by adding what an edit put in and taking what it took out.
	rtl int

	wrapW, hang float32
	ind         int
	stale       bool // the text changed since hang was taken
	// epoch counts what can change how a piece is wrapped: an edit, a new
	// width, a piece wrapped (anew)
	epoch uint64
	// exactTo: every piece that ends at or before this column has an exact
	// width (see exactify)
	exactTo int
	// used is the frame of the shape cache in which the line was last
	// looked at: the layouts of the long lines looked at longest ago are
	// dropped first (pruneLong).
	used uint64
}

// base is the width of a span by its counts alone.
func (l *longLayout) base(sp *lspan) float64 {
	if l.t.mono {
		return float64(sp.cols)*float64(l.t.charW) + sp.est
	}
	return sp.est
}

// dens is the estimated width of one byte of a span.
func (l *longLayout) dens(sp *lspan) float64 {
	if sp.n == 0 {
		return 0
	}
	return l.base(sp) / float64(sp.n)
}

// simple reports that the span's estimate is exact: printable ASCII in a
// monospace font.
func (l *longLayout) simple(sp *lspan) bool { return l.t.mono && sp.odd == 0 }

// rowsEst is the number of rows text of width w takes if it breaks nowhere
// early: what a piece counts as until it is wrapped.
func (l *longLayout) rowsEst(w float64) int {
	if l.wrapW <= 0 {
		return 1
	}
	return int(max(1, min(math.Ceil(w/float64(max(l.wrapW-l.hang, 1))), math.MaxInt32)))
}

// estRows is the estimate for piece m of a span: every piece but the last
// counts as cutL bytes.
func (l *longLayout) estRows(sp *lspan, m int) int {
	if np := sp.pieces(); m >= np-1 {
		return l.rowsEst(float64(sp.n-(np-1)*cutL) * l.dens(sp))
	}
	return l.rowsEst(cutL * l.dens(sp))
}

func (l *longLayout) spanRows(sp *lspan) int {
	np := sp.pieces()
	r := l.estRows(sp, np-1) + sp.radj
	if np > 1 {
		r += (np - 1) * l.estRows(sp, 0)
	}
	return r
}

// recalc takes a span's corrections from its pieces again: after its
// counts or the wrap width changed.
func (l *longLayout) recalc(sp *lspan) {
	sp.adj, sp.radj = 0, 0
	d, simple := l.dens(sp), l.simple(sp)
	for _, v := range sp.subs {
		if v.wOK && !simple {
			sp.adj += v.w - float64(v.b-v.a)*d
		}
		if v.rOK {
			sp.radj += int(v.rows) - l.estRows(sp, v.m)
		}
	}
}

// reindex numbers the spans from span k on.
func (l *longLayout) reindex(k int) {
	n := len(l.sp)
	l.off = append(l.off[:min(k, len(l.off))], make([]int, n+1-k)...)
	l.x = append(l.x[:min(k, len(l.x))], make([]float64, n+1-k)...)
	l.row = append(l.row[:min(k, len(l.row))], make([]int, n+1-k)...)
	col, x, row := 0, 0.0, 0
	if k > 0 {
		p := &l.sp[k-1]
		col, x, row = l.off[k-1]+p.n, l.x[k-1]+l.base(p)+p.adj, l.row[k-1]+l.spanRows(p)
	}
	for ; k < n; k++ {
		l.off[k], l.x[k], l.row[k] = col, x, row
		p := &l.sp[k]
		col, x, row = col+p.n, x+l.base(p)+p.adj, row+l.spanRows(p)
	}
	l.off[n], l.x[n], l.row[n] = col, x, row
}

// rewrap forgets every piece's rows: the width or the hanging indent
// changed.
func (l *longLayout) rewrap(wrapW, hang float32, ind int) {
	l.wrapW, l.hang, l.ind = wrapW, hang, ind
	row := 0
	for k := range l.sp {
		p := &l.sp[k]
		for _, v := range p.subs {
			v.rOK, v.seam, v.top, v.pulled, v.wr = false, false, false, false, nil
		}
		p.radj = 0
		l.row[k] = row
		row += l.spanRows(p)
	}
	l.row[len(l.sp)] = row
}

func (l *longLayout) rows() int { return l.row[len(l.sp)] }

// est returns the editor's width estimates, measured with its shaper.
func (e *Editor) est() *estTab {
	return e.estFont(&e.estT, e.Font, e.mono, e.charW)
}

// proseEst returns width estimates for >4 KB proportional prose lines.
func (e *Editor) proseEst() *estTab {
	f := e.proseMet[proseBody].font
	if f.Family == "" {
		f = e.Font
	}
	return e.estFont(&e.proseEstT, f, false, e.charW)
}

// estFor returns the width estimate table for long line i.
func (e *Editor) estFor(i int) *estTab {
	if e.proseOn() && e.lineSlot(i) != proseCode {
		return e.proseEst()
	}
	return e.est()
}

func (e *Editor) estFont(t *estTab, f port.FontSpec, mono bool, charW float32) *estTab {
	if t.ok {
		return t
	}
	t.glue = &e.glueT
	if e.shaper == nil {
		return t
	}
	one := func(s string) float32 {
		return e.shaper.ShapeLine(s, []port.FontRun{{Len: len(s), Font: f}}).Width
	}
	ctrl := one("\x01")
	for b := range t.asc {
		switch {
		case b < ' ' || b == 0x7f:
			t.asc[b] = ctrl // an estimate, like the rest of this table
		case mono:
			t.asc[b] = charW
		default:
			t.asc[b] = one(string(rune(b)))
		}
	}
	t.asc['\t'] = float32(e.TabWidth) * charW / 2 // a tab reaches the next stop: half a stop on average
	t.wide, t.other = one("中"), one("é")
	t.mark = max(0, one("é")-one("e"))
	t.mono, t.charW, t.ok = mono, charW, true
	return t
}

// buildLong scans a long line once: its content cuts and what each span
// between them counts. It reads the line; it shapes nothing.
func (e *Editor) buildLong(ls, n int) *longLayout {
	return e.buildLongWith(e.est(), ls, n)
}

func (e *Editor) buildLongWith(t *estTab, ls, n int) *longLayout {
	l := &longLayout{n: n, t: t}
	cuts, end := scanLine(e.text, ls, n, l.t, runtime.GOMAXPROCS(0))
	e.scanned += n
	l.rtl = end.rtl
	prev := cutMark{}
	for _, c := range append(cuts, end) {
		d := c.sub(prev)
		l.sp = append(l.sp, lspan{n: d.pos, cols: d.cols, odd: d.odd, est: d.est})
		prev = c
	}
	l.reindex(0)
	return l
}

// scanStretch is the least a goroutine scans of a line that is scanned by
// several at once; a line under two of them is scanned by one.
const scanStretch = 1 << 20

// scanLine finds the content cuts of the line of n bytes that starts at ls
// in r, and the count at its end. A line of megabytes is scanned by up to
// workers goroutines, a stretch each, and the caller waits for them: the
// first look at a 500 MB line is one pass over it at 1.3 ns a byte, on the
// UI thread, and this divides the wait by the cores there are.
//
// It gives the cuts one scan from the line's start gives. A cut is decided
// by the text from 2*cutR+8 bytes before it to cutR bytes after it
// (cuts.go), so a scan that starts 2*cutR+32 bytes before a stretch and
// runs cutR+16 bytes past its end decides every place in the stretch as a
// scan of the whole line does: spliceLong rests on the same fact, with the
// same margins. What a stretch counts is taken between two marks of its
// own scan, and the stretches' counts add up.
func scanLine(r rope.Rope, ls, n int, t *estTab, workers int) (cuts []cutMark, end cutMark) {
	k := min(workers, n/scanStretch)
	if k < 2 {
		sc := newCutScan(t, n, 0)
		for ch := range r.Chunks(ls, ls+n) {
			sc.feed(ch)
		}
		sc.finish(true)
		return sc.cuts, sc.at()
	}
	type part struct {
		cuts   []cutMark // of the stretch, counted from the scan's start
		m0, m1 cutMark   // the scan's count at the stretch's ends
	}
	parts := make([]part, k)
	bound := func(i int) int { // rune boundaries; the first is 0 and the last n
		if i >= k {
			return n
		}
		return r.ClipOffset(ls+int(int64(n)*int64(i)/int64(k)), rope.Left) - ls
	}
	var wg safego.Group // a part's panic is re-raised here, on the caller's goroutine (R100)
	for i := range parts {
		s, en := bound(i), bound(i+1)
		// Each goroutine has its own tables: glueTab fills itself in as it
		// is asked and is not safe to share. What it learns is dropped.
		g := *t.glue
		g.hi = maps.Clone(g.hi)
		wt := *t
		wt.glue = &g
		p := &parts[i]
		wg.Go("view: a line-wrapping part", func() {
			from := r.ClipOffset(ls+max(0, s-(2*cutR+32)), rope.Left) - ls
			to := r.ClipOffset(ls+min(n, en+cutR+16), rope.Right) - ls
			sc := newCutScan(&wt, n, from)
			feed := func(a, b int) {
				if b > a {
					for ch := range r.Chunks(ls+a, ls+b) {
						sc.feed(ch)
					}
				}
			}
			feed(from, s)
			p.m0 = sc.at()
			feed(s, en)
			p.m1 = sc.at()
			feed(en, to)
			sc.finish(to == n)
			for _, c := range sc.cuts {
				if c.pos >= s && c.pos < en {
					p.cuts = append(p.cuts, c)
				}
			}
		})
	}
	wg.Wait()
	var sum cutMark // the count at the start of the stretch
	for i := range parts {
		p := &parts[i]
		for _, c := range p.cuts {
			d := c.sub(p.m0)
			cuts = append(cuts, cutMark{pos: c.pos, cols: sum.cols + d.cols, odd: sum.odd + d.odd, est: sum.est + d.est, rtl: sum.rtl + d.rtl})
		}
		d := p.m1.sub(p.m0)
		sum = cutMark{pos: p.m1.pos, cols: sum.cols + d.cols, odd: sum.odd + d.odd, est: sum.est + d.est, rtl: sum.rtl + d.rtl}
	}
	return cuts, sum
}

// textStats counts a stretch of the current text as a scan does.
func (e *Editor) textStats(from, to int) cutMark {
	return e.textStatsWith(e.est(), from, to)
}

func (e *Editor) textStatsWith(t *estTab, from, to int) cutMark {
	if t == nil {
		t = e.est()
	}
	sc := newCutScan(t, to-from, 0)
	for ch := range e.text.Chunks(from, to) {
		sc.feed(ch)
	}
	e.scanned += to - from
	return sc.at()
}

// longEdit is one edit inside a long line: del bytes at column c replaced
// by ins bytes; gone is the count of the text that went.
type longEdit struct {
	c, del, ins int
	gone        cutMark
}

// longPatch is the edits of one change to one long line, in order, to be
// followed once the editor's text has moved on.
type longPatch struct {
	l    *longLayout
	eds  []longEdit
	drop bool // too many edits to follow (longFollow): laid out again
}

// longFollow is the most edits of one change a long line's layout follows
// (spliceLong); past it, reading the line once to lay it out again is
// cheaper than ~5 KB and a seek per edit (a replace all on minified JSON).
const longFollow = 4096

// spliceLong brings l, the layout of the line that now starts at ls and is
// n bytes long, up to date after eds (ascending, in the columns of the text
// before them). A content cut is decided by the text from 2*cutR+8 bytes
// before it to cutR bytes after it (cuts.go), so only the cuts that near an
// edit can have changed: the text is read again from 3*cutR+32 bytes before
// each edit to as far after it, the cuts found from cutR before the edit to
// 2*cutR+16 after it replace the old ones there, and every other cut stays. What a span counts follows by adding and
// subtracting what the edits put in and took out. Cost: the bytes read
// (about 5 KB and the inserted text per edit; edits closer than that share
// a reading), plus one pass over the spans to renumber them. It reports
// false if the layout cannot be followed and has to be built again.
func (e *Editor) spliceLong(l *longLayout, ls, n int, eds []longEdit) bool {
	const reach = 3*cutR + 32
	const readWhole = 32 << 10
	type cluster struct {
		i0, i1    int // edits [i0, i1)
		sLo, sHi  int // the stretch read, columns of the new text
		dLo, dHi  int // where cuts are decided anew, new text
		oLo, oHi  int // the same stretch in columns of the old text
		before    int // bytes the edits before this cluster added
		g0, g1    int // old spans [g0, g1) it rewrites
		marks     map[int]cutMark
		cuts      []cutMark
		ins, gone cutMark
	}
	var cls []cluster
	cum := 0
	for i, ed := range eds {
		nc := ed.c + cum
		lo, hi := nc-reach, nc+ed.ins+reach
		if k := len(cls) - 1; k >= 0 && lo <= cls[k].sHi {
			c := &cls[k]
			c.i1, c.sHi = i+1, hi
			c.dHi, c.oHi = nc+ed.ins+2*cutR+16, ed.c+ed.del+2*cutR+16
		} else {
			cls = append(cls, cluster{i0: i, i1: i + 1, sLo: lo, sHi: hi, before: cum,
				dLo: nc - cutR, dHi: nc + ed.ins + 2*cutR + 16, oLo: ed.c - cutR, oHi: ed.c + ed.del + 2*cutR + 16})
		}
		cum += ed.ins - ed.del
	}
	if l.n+cum != n || len(cls) == 0 {
		return false
	}
	nOld := len(l.sp)
	for k := range cls {
		c := &cls[k]
		// the old spans between the nearest cuts that stay
		c.g0 = max(0, sort.Search(nOld, func(i int) bool { return l.off[i] >= c.oLo })-1)
		c.g1 = min(nOld, sort.Search(nOld+1, func(i int) bool { return l.off[i] > c.oHi }))
		c.sLo = e.text.ClipOffset(ls+max(0, c.sLo), rope.Left) - ls
		c.sHi = e.text.ClipOffset(ls+min(n, c.sHi), rope.Right) - ls
	}
	// Nothing of l changes until every group has been worked out: out holds
	// the new spans of all groups, repl says which old spans each run of
	// them replaces.
	type repl struct{ g0, g1, a, b int }
	var out []lspan
	var reps []repl
	drtl := 0 // what the edits do to l.rtl
	for k := 0; k < len(cls); {
		// a group: clusters whose old spans overlap are rewritten together
		j := k + 1
		g0, g1 := cls[k].g0, cls[k].g1
		for j < len(cls) && cls[j].g0 < g1 {
			g1 = max(g1, cls[j].g1)
			j++
		}
		gLo := l.off[g0] + cls[k].before // new columns of the group's ends
		gHi := l.off[g1] + cls[j-1].before
		for _, ed := range eds[cls[j-1].i0:cls[j-1].i1] {
			gHi += ed.ins - ed.del
		}
		// what the group's text now counts
		var total cutMark
		approx := false
		for i := g0; i < g1; i++ {
			sp := &l.sp[i]
			approx = approx || sp.approx
			total.pos, total.cols, total.odd, total.est = total.pos+sp.n, total.cols+sp.cols, total.odd+sp.odd, total.est+sp.est
		}
		// read each cluster's stretch; atoms are the stretches of the group
		// in order, read or not, with the cuts found between them
		type atom struct {
			n      int
			st     cutMark
			known  bool
			approx bool
			cut    bool // a cut follows
		}
		var atoms []atom
		at := gLo
		var readSum cutMark
		unread := 0
		grp := cls[k:j]
		if gHi-gLo <= readWhole {
			// a group of ordinary size is read whole: then every count is exact
			grp = []cluster{{i0: cls[k].i0, i1: cls[j-1].i1, sLo: min(cls[k].sLo, gLo), sHi: max(cls[j-1].sHi, gHi),
				dLo: cls[k].dLo, dHi: cls[j-1].dHi, before: cls[k].before}}
		}
		for q := range grp {
			c := &grp[q]
			lo, hi := max(c.sLo, gLo), min(c.sHi, gHi)
			sc := newCutScan(l.t, n, c.sLo)
			var stops []int // where the count is taken: the group's ends inside the stretch, the edits' ends
			stops = append(stops, lo)
			nc := c.before
			for _, ed := range eds[c.i0:c.i1] {
				stops = append(stops, ed.c+nc, ed.c+nc+ed.ins)
				nc += ed.ins - ed.del
			}
			stops = append(stops, hi, c.sHi)
			marks := map[int]cutMark{}
			pos := c.sLo
			for _, st := range stops {
				if st > pos {
					for ch := range e.text.Chunks(ls+pos, ls+st) {
						sc.feed(ch)
					}
					pos = st
				}
				marks[st] = sc.at()
			}
			sc.finish(c.sHi == n)
			e.scanned += c.sHi - c.sLo
			nc = c.before
			for _, ed := range eds[c.i0:c.i1] {
				d := marks[ed.c+nc+ed.ins].sub(marks[ed.c+nc])
				total.pos, total.cols, total.odd, total.est = total.pos+ed.ins-ed.del, total.cols+d.cols-ed.gone.cols, total.odd+d.odd-ed.gone.odd, total.est+d.est-ed.gone.est
				drtl += d.rtl - ed.gone.rtl
				nc += ed.ins - ed.del
			}
			if lo > at { // not read: between the group's start, or the stretch before, and this one
				atoms = append(atoms, atom{n: lo - at})
				unread += lo - at
			}
			prev := marks[lo]
			for _, cm := range sc.cuts {
				if cm.pos < c.dLo || cm.pos > c.dHi || cm.pos <= lo || cm.pos >= hi {
					continue
				}
				atoms = append(atoms, atom{n: cm.pos - prev.pos, st: cm.sub(prev), known: true, cut: true})
				prev = cm
			}
			atoms = append(atoms, atom{n: hi - prev.pos, st: marks[hi].sub(prev), known: true})
			d := marks[hi].sub(marks[lo])
			readSum.cols, readSum.odd, readSum.est = readSum.cols+d.cols, readSum.odd+d.odd, readSum.est+d.est
			at = hi
		}
		if gHi > at {
			atoms = append(atoms, atom{n: gHi - at})
			unread += gHi - at
		}
		if total.pos != gHi-gLo {
			return false
		}
		// What was not read is what is left of the total. If the old counts
		// were exact: one such stretch gets it exactly, and several (the
		// ends of a very long span, with new cuts between them) get exactly
		// their length if all of it is printable ASCII. Otherwise they
		// share it by length, and the spans they end up in are marked as
		// holding a share, not a count.
		rest := cutMark{cols: max(0, total.cols-readSum.cols), odd: max(0, total.odd-readSum.odd), est: max(0, total.est-readSum.est)}
		nUnread := 0
		for _, a := range atoms {
			if !a.known {
				nUnread++
			}
		}
		for i := range atoms {
			a := &atoms[i]
			switch {
			case a.known:
			case !approx && nUnread == 1:
				a.st = rest
			case !approx && rest.odd == 0:
				a.st = cutMark{cols: a.n, est: rest.est * float64(a.n) / float64(unread)}
			default:
				f := float64(a.n) / float64(unread)
				a.approx = true
				a.st.odd = max(1, int(float64(rest.odd)*f))
				a.st.cols = max(0, min(a.n-a.st.odd, int(float64(rest.cols)*f)))
				a.st.est = rest.est * f
			}
		}
		// the new spans
		start := len(out)
		cur := lspan{}
		for _, a := range atoms {
			cur.n, cur.cols, cur.odd, cur.est = cur.n+a.n, cur.cols+a.st.cols, cur.odd+a.st.odd, cur.est+a.st.est
			cur.approx = cur.approx || a.approx
			if a.cut {
				out = append(out, cur)
				cur = lspan{}
			}
		}
		out = append(out, cur)
		// The pieces of the group's first span that end before the first
		// edit can reach them are as they were.
		if old, sp := &l.sp[g0], &out[start]; len(old.subs) > 0 {
			limit := eds[cls[k].i0].c - l.off[g0] - cutSnap - 8
			np, npOld := sp.pieces(), old.pieces()
			for _, v := range old.subs {
				if (v.m+1)*cutL <= limit && v.b <= limit && v.m < np-1 && v.m < npOld-1 {
					sp.subs = append(sp.subs, v)
				}
			}
			l.recalc(sp)
		}
		l.exactTo = min(l.exactTo, gLo)
		reps = append(reps, repl{g0, g1, start, len(out)})
		k = j
	}
	same := true
	for _, r := range reps {
		same = same && r.b-r.a == r.g1-r.g0
	}
	if same {
		// The usual case, a keystroke that moves no cut: the spans are
		// replaced where they are, and what follows a group moves by what
		// the group grew, in bytes, px and rows. Nothing is copied, and the
		// spans after the edit are not looked at: three additions each.
		for i, r := range reps {
			col, x, row := l.off[r.g0], l.x[r.g0], l.row[r.g0] // moved by the groups before already
			for q := r.a; q < r.b; q++ {
				k := r.g0 + q - r.a
				l.sp[k] = out[q]
				l.off[k], l.x[k], l.row[k] = col, x, row
				p := &l.sp[k]
				col, x, row = col+p.n, x+l.base(p)+p.adj, row+l.spanRows(p)
			}
			dOff, dX, dRow := col-l.off[r.g1], x-l.x[r.g1], row-l.row[r.g1]
			end := nOld
			if i+1 < len(reps) {
				end = reps[i+1].g0
			}
			if dOff != 0 || dX != 0 || dRow != 0 {
				shiftSpans(l.off[r.g1:end+1], l.x[r.g1:end+1], l.row[r.g1:end+1], dOff, dX, dRow)
			}
		}
		l.n = n
	} else {
		// A cut appeared or went: the spans are copied into a new slice and
		// numbered again from the first group on.
		all := make([]lspan, 0, nOld+len(out))
		first, done := -1, 0
		for _, r := range reps {
			all = append(all, l.sp[done:r.g0]...)
			if first < 0 {
				first = len(all)
			}
			all = append(all, out[r.a:r.b]...)
			done = r.g1
		}
		all = append(all, l.sp[done:]...)
		l.sp, l.n = all, n
		l.reindex(first)
	}
	l.rtl += drtl
	l.stale = true
	return true
}

// shiftSpans moves the starts of the spans after an edit: one addition
// each, the one thing an edit does once for every later span of its line.
//
// (go:norace, like cutScan.feed: three loops of additions over slices the
// layout owns and only the UI goroutine has; instrumented they cost twenty
// times as much and the race build cannot hold the keystroke budget on a
// line of 190,000 spans.)
//
//go:norace
func shiftSpans(off []int, xs []float64, rows []int, dOff int, dX float64, dRow int) {
	for k := range off {
		off[k] += dOff
	}
	for k := range xs {
		xs[k] += dX
	}
	for k := range rows {
		rows[k] += dRow
	}
}

// ---------------------------------------------------------------- one line, short or long

// lineRef is one line of the current text as the editor's geometry sees it.
// It is made, used and dropped within one call: nothing keeps one.
type lineRef struct {
	e     *Editor
	i     int
	ls, n int
	long  *longLayout // nil for a short line
	w     *wrapInfo   // the rows of a short line when soft wrap is on
	ll    *LineLayout // the layout of a short line, if it was asked for
}

// ln returns line i. With soft wrap on it also lays the line out (a short
// line whole, a long one as far as counting its pieces) and puts the number
// of rows it takes into the row tree: looking at a line is what turns the
// tree's estimate for it into the real count.
func (e *Editor) ln(i int) lineRef {
	ls := e.text.LineStart(i)
	return e.lnAt(i, ls, e.text.LineEnd(i)-ls)
}

// lnAt is ln for a line whose bounds the caller has.
func (e *Editor) lnAt(i, ls, n int) lineRef {
	l := lineRef{e: e, i: i, ls: ls, n: n}
	if e.proseOn() && e.lineH > 0 {
		e.setRowHeight(i, e.lineMetrics(i).rowH)
	}
	if l.n > longLineBytes {
		if l.long = e.long[i]; l.long == nil || l.long.n != l.n || !l.long.t.ok {
			l.long = e.buildLongWith(e.estFor(i), ls, l.n)
			e.long[i] = l.long
			e.pruneLong(i)
		}
		l.long.used = e.cache.frame
		if e.wrapW > 0 {
			if L := l.long; L.stale || L.wrapW != e.wrapW || L.ind != e.wrapInd {
				if hang := e.longHang(i); L.wrapW != e.wrapW || L.ind != e.wrapInd || L.hang != hang {
					L.rewrap(e.wrapW, hang, e.wrapInd)
				}
				L.stale = false
				L.epoch++
			}
			e.setRows(i, l.long.rows())
		}
	} else if e.wrapW > 0 {
		l.ll = e.layout(i)
		l.w = e.wrapShortFor(l.ll, e.line(i), e.wrapW+e.lineOutdent(i, l.ll), e.lineMetrics(i).font)
		e.setRows(i, l.w.rows())
	}
	return l
}

// pruneLong keeps Editor.long at maxLongLines layouts when one was added
// for line keep: those looked at longest ago go, the ones under bigLongLine
// first (a layout is rebuilt by reading its line once, so the cheap ones go
// first). A layout looked at since the last frame ended stays whatever the
// count: a screen of more than maxLongLines long lines keeps them all, and
// none is built twice in a frame.
func (e *Editor) pruneLong(keep int) {
	if len(e.long) <= maxLongLines {
		return
	}
	type cand struct {
		line int
		l    *longLayout
	}
	var cs []cand
	for i, l := range e.long {
		if i != keep && l.used != e.cache.frame {
			cs = append(cs, cand{i, l})
		}
	}
	sort.Slice(cs, func(a, b int) bool {
		x, y := cs[a], cs[b]
		if bx, by := x.l.n >= bigLongLine, y.l.n >= bigLongLine; bx != by {
			return !bx
		}
		if x.l.used != y.l.used {
			return x.l.used < y.l.used
		}
		return x.line < y.line
	})
	for _, c := range cs[:min(len(cs), len(e.long)-maxLongLines)] {
		delete(e.long, c.line)
	}
}

// lay is the layout of a short line.
func (l lineRef) lay() *LineLayout {
	if l.ll != nil {
		return l.ll
	}
	return l.e.layout(l.i)
}

// longHang is the hanging indent of a long line's continuation rows: the
// width of its leading blanks (of the first 256 bytes of them).
func (e *Editor) longHang(i int) float32 {
	if e.wrapInd < 0 {
		return 0
	}
	s := e.lt().head(i, 256)
	s = s[:leadingWS(s)]
	f := e.Font
	if e.proseOn() {
		f = e.lineMetrics(i).font
	}
	return e.capHang(e.cache.LayoutPlain(e.shaper, s, f, float32(e.TabWidth)*e.charW).Width + float32(e.wrapInd)*e.charW)
}

// ---------------------------------------------------------------- the pieces of a long line

// cutAt is the column of span si at which its piece m starts: 0, then the
// arithmetic cuts, then the span's length.
func (l lineRef) cutAt(si, m int) int {
	L := l.long
	sp := &L.sp[si]
	switch np := sp.pieces(); {
	case m <= 0:
		return 0
	case m >= np:
		return sp.n
	}
	// what is known of the pieces looked at: m-1 ends where m starts
	i := sort.Search(len(sp.subs), func(i int) bool { return sp.subs[i].m >= m })
	if i < len(sp.subs) && sp.subs[i].m == m {
		return sp.subs[i].a
	}
	if i > 0 && sp.subs[i-1].m == m-1 {
		return sp.subs[i-1].b
	}
	e := l.e
	base := l.ls + L.off[si]
	at := m * cutL
	from := e.text.ClipOffset(base+at-1, rope.Left)
	to := e.text.ClipOffset(min(base+sp.n, base+at+cutSnap+4), rope.Right)
	e.scanned += to - from
	if c, ok := L.t.glue.snapCut(e.text.Slice(from, to).String(), base+at-from); ok {
		return min(sp.n, from-base+c)
	}
	// No place of any class within reach (a run of characters that pair or
	// attach: flags, conjoining jamo, a base with many marks): the first
	// cluster boundary from there on, as the caret stops have it. The span's
	// end is one, so this stays inside the span. An earlier cut that lies
	// past this one's nominal place was not snapped there (a snapped cut is
	// within cutSnap of its own place): it is the end of one cluster that
	// covers everything from its place on, this one too.
	if i > 0 && sp.subs[i-1].b > at {
		return sp.subs[i-1].b
	}
	for _, g := range sp.big {
		if g[0] < at && at < g[1] {
			return g[1]
		}
	}
	cs, ce := e.lt().clusterAt(l.ls, l.n, L.off[si]+at)
	cs, ce = max(0, cs-L.off[si]), min(sp.n, ce-L.off[si])
	if cs >= at {
		return cs // at is a boundary itself
	}
	if ce-at >= cutL-cutSnap { // it reaches the next nominal cut or near it: worth remembering
		sp.big = append(sp.big, [2]int{cs, ce})
	}
	return ce
}

// empty reports that piece m of span si holds no text: its cut and the
// next are the end of one cluster longer than a piece.
func (l lineRef) empty(si, m int) bool { return l.cutAt(si, m+1) <= l.cutAt(si, m) }

// fullBack is the last piece of span si at or before m that holds text
// (piece 0 always does).
func (l lineRef) fullBack(si, m int) int {
	for m > 0 && l.empty(si, m) {
		c := l.cutAt(si, m)
		q := m - 1
		for _, g := range l.long.sp[si].big {
			if g[1] == c { // every cut whose place is inside the cluster is c
				q = min(q, g[0]/cutL)
			}
		}
		m = max(0, q)
	}
	return m
}

// fullFwd is the first piece of span si at or after m that holds text.
func (l lineRef) fullFwd(si, m int) (int, bool) {
	np := l.long.sp[si].pieces()
	for m < np {
		if !l.empty(si, m) {
			return m, true
		}
		// a cut whose nominal place is cutSnap or more before this one is
		// here too: the pieces between are empty
		m = max(m+1, (l.cutAt(si, m)-cutSnap)/cutL-1)
	}
	return m, false
}

// sub returns piece p, with its bounds known.
func (l lineRef) sub(p pid) *lsub {
	sp := &l.long.sp[p.s]
	i := sort.Search(len(sp.subs), func(i int) bool { return sp.subs[i].m >= p.m })
	if i < len(sp.subs) && sp.subs[i].m == p.m {
		return sp.subs[i]
	}
	v := &lsub{m: p.m, a: l.cutAt(p.s, p.m), b: l.cutAt(p.s, p.m+1)}
	sp.subs = append(sp.subs, nil)
	copy(sp.subs[i+1:], sp.subs[i:])
	sp.subs[i] = v
	// A piece keeps what was measured of it for good, but its text and its
	// layout only while it is among the pieces last looked at.
	for _, j := range [...]int{i - 24, i - 23, i + 23, i + 24} {
		if j >= 0 && j < len(sp.subs) {
			far := sp.subs[j]
			far.s, far.hasS, far.ll = "", false, nil
			far.wr = nil
		}
	}
	return v
}

func (l lineRef) pOff(p pid) int { return l.long.off[p.s] + l.sub(p).a }
func (l lineRef) pEnd(p pid) int { return l.long.off[p.s] + l.sub(p).b }

// pText is the text of piece p.
func (l lineRef) pText(p pid) string {
	v := l.sub(p)
	if !v.hasS {
		base := l.ls + l.long.off[p.s]
		v.s, v.hasS = l.e.text.Slice(base+v.a, base+v.b).String(), true
		l.e.scanned += len(v.s)
		if v.tab = 1; strings.IndexByte(v.s, '\t') >= 0 {
			v.tab = 2
		}
	}
	return v.s
}

// pX is the content x at which piece p starts.
func (l lineRef) pX(p pid) float64 {
	L := l.long
	sp := &L.sp[p.s]
	d := L.dens(sp)
	x := L.x[p.s] + float64(l.sub(p).a)*d
	if !L.simple(sp) {
		for _, v := range sp.subs {
			if v.m >= p.m {
				break
			}
			if v.wOK {
				x += v.w - float64(v.b-v.a)*d
			}
		}
	}
	return x
}

// pRow is the row of the line at which piece p starts.
func (l lineRef) pRow(p pid) int {
	L := l.long
	sp := &L.sp[p.s]
	r := L.row[p.s]
	if p.m == 0 {
		return r
	}
	e0 := L.estRows(sp, 0)
	r += p.m * e0
	for _, v := range sp.subs {
		if v.m >= p.m {
			break
		}
		if v.rOK {
			r += int(v.rows) - e0
		}
	}
	return r
}

func (l lineRef) firstPiece() pid { return pid{} }
func (l lineRef) lastPiece() pid {
	s := len(l.long.sp) - 1
	return pid{s, l.fullBack(s, l.long.sp[s].pieces()-1)}
}

func (l lineRef) nextPiece(p pid) (pid, bool) {
	if p.m+1 < l.long.sp[p.s].pieces() {
		if m, ok := l.fullFwd(p.s, p.m+1); ok {
			return pid{p.s, m}, true
		}
	}
	if p.s+1 < len(l.long.sp) {
		return pid{p.s + 1, 0}, true
	}
	return p, false
}

func (l lineRef) prevPiece(p pid) (pid, bool) {
	switch {
	case p.m > 0:
		return pid{p.s, l.fullBack(p.s, p.m-1)}, true
	case p.s > 0:
		return pid{p.s - 1, l.fullBack(p.s-1, l.long.sp[p.s-1].pieces()-1)}, true
	}
	return p, false
}

// pieceAt returns the piece holding column col (the last piece for the end).
func (l lineRef) pieceAt(col int) pid {
	L := l.long
	si := min(sort.Search(len(L.sp), func(i int) bool { return L.off[i+1] > col }), len(L.sp)-1)
	return l.pieceIn(si, col-L.off[si])
}

// pieceIn returns the piece of span si holding its column c.
func (l lineRef) pieceIn(si, c int) pid {
	np := l.long.sp[si].pieces()
	if np == 1 {
		return pid{si, 0}
	}
	m := max(0, min(np-1, c/cutL))
	if m > 0 && c < l.cutAt(si, m) { // the cut went forward past c
		m--
		if m > 0 && c < l.cutAt(si, m) { // past more than one piece: one long cluster
			for _, g := range l.long.sp[si].big {
				if g[0] <= c && c < g[1] {
					m = g[0] / cutL
				}
			}
			for m > 0 && c < l.cutAt(si, m) {
				m--
			}
		}
	}
	if l.empty(si, m) { // c is where a long cluster ends: the piece that starts there, or at the line's end the last with text
		if q, ok := l.fullFwd(si, m); ok {
			m = q
		} else {
			m = l.fullBack(si, m)
		}
	}
	return pid{si, m}
}

// pieceAtX returns the piece under content x.
func (l lineRef) pieceAtX(x float64) pid {
	L := l.long
	si := min(sort.Search(len(L.sp), func(i int) bool { return L.x[i+1] > x }), len(L.sp)-1)
	sp := &L.sp[si]
	d := L.dens(sp)
	if sp.pieces() == 1 || d <= 0 {
		return pid{si, 0}
	}
	xr := x - L.x[si]
	corr := 0.0
	if !L.simple(sp) {
		for _, v := range sp.subs {
			if !v.wOK {
				continue
			}
			xs := float64(v.a)*d + corr
			if xr < xs {
				break
			}
			if xr < xs+v.w {
				return pid{si, v.m}
			}
			corr += v.w - float64(v.b-v.a)*d
		}
	}
	return l.pieceIn(si, int(max(0, (xr-corr)/d)))
}

// layoutOf returns the layout of piece p. A piece laid out for the first
// time has, from then on, the width its layout has.
func (l lineRef) layoutOf(p pid) *LineLayout {
	e := l.e
	v := l.sub(p)
	if v.tab == 0 {
		l.pText(p)
	}
	tabAdv := float32(e.TabWidth) * e.charW
	if l.long.rtl > 0 && v.tab == 2 {
		// The line has right-to-left script: in all of it a tab is one
		// blank, as in the same text as a short line (hasRTL of the line,
		// not of the piece).
		tabAdv = tabsAreBlanks
	}
	ph := float32(0)
	if v.tab == 2 && tabAdv > 0 && e.wrapW == 0 {
		// A tab goes to the next stop of the line, so a piece with a tab is
		// laid out for the x it starts at: exactly as in the whole line when
		// that x is exact (pX), and by the estimate otherwise, until the
		// text before it has been seen; then it is laid out again here.
		// (Not with soft wrap: there a piece is wrapped from a row start,
		// its rows may not depend on an estimate, and its tabs count from
		// the piece's start.)
		ph = float32(math.Mod(l.pX(p), float64(tabAdv)))
	}
	if v.ll != nil && v.llIn == e.cache && v.llAt == e.cache.frame && v.ph == ph {
		return v.ll
	}
	f := e.Font
	if e.proseOn() {
		f = e.lineMetrics(l.i).font
	}
	ll := e.cache.LayoutPlainAt(e.shaper, l.pText(p), f, tabAdv, ph)
	v.ll, v.llAt, v.llIn, v.ph = ll, e.cache.frame, e.cache, ph
	if !v.wOK || v.w != float64(ll.Width) {
		l.setWidth(p, v, float64(ll.Width))
	}
	return ll
}

// setWidth records the width piece p turned out to have. Everything right
// of the piece moves by the error of its estimate. If the piece starts
// left of the viewport on a line in view, the horizontal scroll moves by
// as much, so that what is on screen of this line stays where it is.
func (l lineRef) setWidth(p pid, v *lsub, w float64) {
	L, e := l.long, l.e
	sp := &L.sp[p.s]
	was := float64(v.b-v.a) * L.dens(sp) // what it counted as: its estimate, or the width it had
	if v.wOK {
		was = v.w
	}
	v.w, v.wOK = w, true
	if L.simple(sp) {
		return
	}
	d := w - was
	if d == 0 {
		return
	}
	x := l.pX(p)
	sp.adj += d
	for k := p.s + 1; k <= len(L.sp); k++ {
		L.x[k] += d
	}
	if e.wrapW == 0 && x < e.scrollX && e.lineH > 0 {
		if top := e.anchorLine(); l.i >= top && l.i <= top+int(e.viewH()/e.lineH)+1 {
			e.scrollX += d
		}
	}
	e.gen++
}

// exactAhead is how far past what is exact a caret may be for the pieces
// between to be laid out just to place it.
const exactAhead = 32 << 10

// exactify makes the x of piece p exact, if that is cheap: the pieces left
// of it that are neither plain ASCII nor laid out yet are laid out, as long
// as there are no more than exactAhead bytes of them to go. Then a caret in
// p is where shaping the whole line would put it; otherwise it is off by
// the error of the estimates left of it, until that text has been seen.
func (l lineRef) exactify(p pid) {
	L := l.long
	col := l.pOff(p)
	for L.exactTo < col {
		q := l.pieceAt(L.exactTo)
		if sp := &L.sp[q.s]; L.simple(sp) {
			L.exactTo = L.off[q.s+1]
			continue
		}
		if col-L.exactTo > exactAhead {
			return
		}
		l.layoutOf(q)
		L.exactTo = max(L.exactTo+1, l.pEnd(q))
	}
}

func (l lineRef) width() float64 {
	if l.long != nil {
		return l.long.x[len(l.long.sp)]
	}
	return float64(l.lay().Width)
}

// caretX is the content x of the caret before column col, in the row it is
// shown in.
func (l lineRef) caretX(col int) float64 {
	_, x := l.caretRX(col, false)
	return x
}

// flatX is the content x of the caret before column col of the unwrapped
// line.
func (l lineRef) flatX(col int) float64 {
	if l.long == nil {
		return float64(l.lay().CaretX(col))
	}
	p := l.pieceAt(col)
	l.exactify(p)
	ll := l.layoutOf(p)
	return l.pX(p) + float64(ll.CaretX(col-l.pOff(p)))
}

// hit is the column nearest to content x, as the shaper's clusters say.
func (l lineRef) hit(x float64) int {
	if l.long == nil {
		return l.lay().Hit(float32(x))
	}
	p := l.pieceAtX(x)
	ll := l.layoutOf(p)
	return l.pOff(p) + ll.Hit(float32(x-l.pX(p)))
}

// parts calls f for each laid-out part of the line that meets content x in
// [x0, x1]: the whole of a short line, the pieces in view of a long one.
// px and base are the content x and the column the part starts at.
func (l lineRef) parts(x0, x1 float64, f func(ll *LineLayout, px float64, base int)) {
	if l.long == nil {
		f(l.lay(), 0, 0)
		return
	}
	for p, ok := l.pieceAtX(x0), true; ok; {
		ll := l.layoutOf(p)
		f(ll, l.pX(p), l.pOff(p))
		if p, ok = l.nextPiece(p); ok && l.pX(p) > x1 {
			break
		}
	}
}
