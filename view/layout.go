package view

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
)

// ---------------------------------------------------------------- caret x and hit testing
//
// These work only on port.Cluster slices (logical order), so they are pure
// and testable with a fake shaper.

// CaretX returns the x of a caret before display byte b. b at or past the
// end gives the line's trailing edge.
func CaretX(cl []port.Cluster, width float32, b int) float32 {
	// Clusters are in logical order, so the one holding byte b, or the first
	// after it, is found by bisection whatever the direction of the text: a
	// piece of a long line has a few thousand.
	i := sort.Search(len(cl), func(i int) bool { return int(cl[i].Byte+cl[i].Len) > b })
	if i < len(cl) {
		if c := cl[i]; c.RTL {
			return c.X + c.Adv // leading edge of an RTL cluster is its right side
		} else {
			return c.X // inside a cluster: its start
		}
	}
	if n := len(cl); n > 0 && cl[n-1].RTL {
		return cl[n-1].X
	}
	return width
}

// HitTest returns the caret byte offset nearest to x: for each cluster, a
// hit in its leading half lands before it, in its trailing half after it.
// Linear in clusters (bidi forbids a binary search over logical order);
// lines are short and the result is per click, so this is fine.
func HitTest(cl []port.Cluster, x float32, textLen int) int {
	if len(cl) == 0 {
		return 0
	}
	best, bestD := textLen, float32(math.MaxFloat32)
	for _, c := range cl {
		if x >= c.X && x < c.X+c.Adv {
			mid := c.X + c.Adv/2
			after := x >= mid
			if c.RTL {
				after = !after
			}
			if after {
				return int(c.Byte + c.Len)
			}
			return int(c.Byte)
		}
		// outside every cluster: the nearest edge wins. Leading edge = before
		// the cluster (left for LTR, right for RTL); trailing edge = after it.
		lead, trail := c.X, c.X+c.Adv
		if c.RTL {
			lead, trail = trail, lead
		}
		for _, e := range [2]struct {
			x float32
			b int
		}{{lead, int(c.Byte)}, {trail, int(c.Byte + c.Len)}} {
			d := x - e.x
			if d < 0 {
				d = -d
			}
			if d < bestD {
				best, bestD = e.b, d
			}
		}
	}
	return best
}

// ---------------------------------------------------------------- line layout and cache

// A line is laid out as a sequence of segments. Each text segment is shaped
// on its own and cached by its text; a tab is not shaped at all, it is a
// cluster the view sizes to reach the next tab stop. Cutting long lines into
// segments keeps a keystroke on a 100,000-character line from reshaping the
// whole line (only the segment under the caret changes) and lets the painter
// skip segments that are scrolled out horizontally.

const (
	segSoft = 96   // cut at the first word start at or after this many bytes
	segMid  = 128  // no space in sight: cut between two ASCII bytes the text itself picks
	segHard = 512  // it picked none: cut between any two ASCII bytes
	segMax  = 1024 // no ASCII either: cut between any two characters that cannot share a cluster
)

type segment struct {
	from, to int
	tab      bool
}

// hasRTL reports whether s contains right-to-left script. Such lines are
// shaped whole: bidi reordering works across the line, so neither segment
// cuts nor per-segment tab stops are meaningful.
func hasRTL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0xd6 { // below U+0590 in UTF-8
			continue
		}
		if r, _ := utf8.DecodeRuneInString(s[i:]); isRTL(r) {
			return true
		}
	}
	return false
}

// isRTL reports whether r is of right-to-left script or a bidi control
// that makes a line need the whole-line rule.
func isRTL(r rune) bool {
	switch {
	case r >= 0x0590 && r <= 0x08ff, r >= 0xfb1d && r <= 0xfdff, r >= 0xfe70 && r <= 0xfeff,
		r >= 0x10800 && r <= 0x10fff, r >= 0x1e800 && r <= 0x1efff, r == 0x200f, r >= 0x202a && r <= 0x202e,
		r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// splitSegments cuts s at tabs and, for long stretches, at word starts. The
// cut points depend on the text since the previous cut, so an edit inside
// one segment leaves the text of the later segments unchanged in all but
// rare cases, and they stay cached.
//
// Every cut is a place where shaping the two sides apart changes nothing
// that is promised (see cuts.go): after a blank, or between two characters
// that never share a grapheme cluster. Where there are no blanks, the place
// is picked by the bytes just before it (between wide characters, and
// between ASCII characters), so that after an edit the cuts fall back into
// the places they had and the segments after the edit are not shaped again.
func splitSegments(s string, out []segment) []segment {
	out = out[:0]
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\t' {
			if i > start {
				out = append(out, segment{from: start, to: i})
			}
			out = append(out, segment{from: i, to: i + 1, tab: true})
			start = i + 1
			continue
		}
		n := i - start
		if n < segSoft || !utf8.RuneStart(c) {
			continue
		}
		cut := false
		switch {
		case c == ' ':
		case s[i-1] == ' ':
			cut = c < 0x80 || !glueRune(runeAt(s, i))
		case c < 0x80 && s[i-1] < 0x80:
			cut = n >= segHard || (n >= segMid && pick(s, i)&63 == 0)
		case c >= 0x80 && pick(s, i)&15 == 0:
			p, r := runeBefore(s, i), runeAt(s, i)
			cut = (wideBreak(p) || wideBreak(r)) && breakBefore(p, r) && !glueRune(p) && !glueRune(r)
		}
		if !cut && n >= segMax {
			cut = !glueRune(runeBefore(s, i)) && !glueRune(runeAt(s, i))
		}
		if cut {
			out = append(out, segment{from: start, to: i})
			start = i
		}
	}
	if len(s) > start {
		out = append(out, segment{from: start, to: len(s)})
	}
	return out
}

func runeAt(s string, i int) rune     { r, _ := utf8.DecodeRuneInString(s[i:]); return r }
func runeBefore(s string, i int) rune { r, _ := utf8.DecodeLastRuneInString(s[:i]); return r }

// pick is a number made of the four bytes before column i of s and the one
// at it: the same text gives the same number wherever it stands.
func pick(s string, i int) uint32 {
	h := uint32(s[i])
	for k := 1; k <= 4 && i-k >= 0; k++ {
		h = h*0x9E3779B1 + uint32(s[i-k])
	}
	return (h * 0x85EBCA6B) >> 16
}

// Run is one paint call: bytes [From, To) of Shaped, in one style, with the
// segment's origin X px right of the line origin. Base is the column of the
// line at which Shaped's text starts, so the run covers columns
// [Base+From, Base+To): a wrapped row paints the part of each run that
// falls inside it.
type Run struct {
	Shaped   *port.ShapedLine
	X        float32
	From, To int
	Base     int
	Style    Style
}

// LineLayout is everything the painter and the caret need for one line.
// Cluster byte offsets are buffer columns: no stage changes the text yet
// (inlays and fold placeholders will, with a column map beside Clusters).
type LineLayout struct {
	Clusters []port.Cluster // whole line, logical order, tab stops applied
	Width    float32
	Len      int          // bytes of line text
	Metrics  port.Metrics // max ascent and descent across shaped chunks
	Runs     []Run
	Tabs     []int32 // the columns of the line's tabs, in order (no run draws them)
	chunks   []*port.ShapedLine
	chunkF   []port.FontSpec // the font of each chunk, when they differ (markdown)
	hang     int             // markdown: the column its wrapped rows hang under
	wrap     *wrapInfo       // its rows at the width last asked for (wrap.go)
}

func (l *LineLayout) CaretX(col int) float32 { return CaretX(l.Clusters, l.Width, col) }
func (l *LineLayout) Hit(x float32) int      { return HitTest(l.Clusters, x, l.Len) }

// SelSpans appends the x extents covering columns [a, b): one span for
// left-to-right text, several where bidi runs make the selection visually
// discontiguous. Adjacent clusters merge so spans share no seams.
func (l *LineLayout) SelSpans(a, b int, out [][2]float32) [][2]float32 {
	for _, c := range l.Clusters {
		if int(c.Byte) < a || int(c.Byte) >= b || c.Adv <= 0 {
			continue
		}
		x0, x1 := c.X, c.X+c.Adv
		if n := len(out); n > 0 && x0 >= out[n-1][0] && x0-out[n-1][1] < 0.01 && x0-out[n-1][1] > -0.01 {
			out[n-1][1] = x1
		} else if n > 0 && x1-out[n-1][0] < 0.01 && x1-out[n-1][0] > -0.01 { // RTL: growing leftwards
			out[n-1][0] = x0
		} else {
			out = append(out, [2]float32{x0, x1})
		}
	}
	return out
}

// TabStop returns the tab stop after x for stops every tabAdv px. A tab
// that starts on a stop (within rounding) goes to the next one.
func TabStop(x, tabAdv float32) float32 {
	if tabAdv <= 0 {
		return x
	}
	return (float32(math.Floor(float64(x/tabAdv+0.01))) + 1) * tabAdv
}

// tabsAreBlanks, as the distance between tab stops, asks for the layout a
// line with right-to-left script gets, whatever the text holds: shaped
// whole, a tab one blank wide. The rows of such a line are laid out with it.
const tabsAreBlanks = -1

type shapeKey struct {
	text string
	font port.FontSpec
}

type layoutKey struct {
	text   string
	font   port.FontSpec
	tabAdv float32
	plain  bool
	md     string  // markdown runs (mdLine.sig)
	x0     float32 // where the text starts, for its tab stops
}

// ShapeCache is a two-generation frame cache (the GPUI LineLayoutCache idea):
// entries used this frame survive, entries unused for a whole frame are
// dropped at EndFrame. It holds shaped segments keyed by text+font and line
// layouts keyed by line text, so colour changes and edits elsewhere never
// reshape or re-lay-out a line.
type ShapeCache struct {
	cur, prev    map[shapeKey]*port.ShapedLine
	lcur, lprev  map[layoutKey]*LineLayout
	Hits, Misses int
	segs         []segment
	// frame counts EndFrame calls: a layout fetched in this frame need not
	// be looked up again in it.
	frame uint64
	// gridShaped: cells and lines laid out for Markdown grids this frame,
	// every editor of the cache together (mdtable.go, R102)
	gridShaped int
}

func NewShapeCache() *ShapeCache {
	return &ShapeCache{
		cur: map[shapeKey]*port.ShapedLine{}, prev: map[shapeKey]*port.ShapedLine{},
		lcur: map[layoutKey]*LineLayout{}, lprev: map[layoutKey]*LineLayout{},
	}
}

func (c *ShapeCache) Get(s port.Shaper, text string, f port.FontSpec) *port.ShapedLine {
	work.Add(work.Shaped, 1)
	k := shapeKey{text, f}
	if l, ok := c.cur[k]; ok {
		c.Hits++
		return l
	}
	if l, ok := c.prev[k]; ok {
		c.Hits++
		c.cur[k] = l
		return l
	}
	c.Misses++
	l := s.ShapeLine(text, []port.FontRun{{Len: len(text), Font: f}})
	c.cur[k] = l
	return l
}

// EndFrame rotates generations. Lines touched by Event handling between
// frames (caret moves) count toward the next frame.
func (c *ShapeCache) EndFrame() {
	c.prev, c.cur = c.cur, c.prev
	clear(c.cur)
	c.lprev, c.lcur = c.lcur, c.lprev
	clear(c.lcur)
	c.Hits, c.Misses, c.gridShaped = 0, 0, 0
	c.frame++
}

// Layout returns the layout of one buffer line. tabAdv is the distance
// between tab stops in px.
func (c *ShapeCache) Layout(s port.Shaper, text string, f port.FontSpec, tabAdv float32) *LineLayout {
	return c.layout(s, text, f, tabAdv, false, 0, nil)
}

// LayoutPlain is Layout without syntax colours: for a piece of a very long
// line, which cannot be lexed on its own (it may start inside a string or a
// comment), one colour is honest where guessed colours would flicker.
func (c *ShapeCache) LayoutPlain(s port.Shaper, text string, f port.FontSpec, tabAdv float32) *LineLayout {
	return c.layout(s, text, f, tabAdv, true, 0, nil)
}

// LayoutPlainAt is LayoutPlain for text that starts x0 px after a tab stop
// of its line (a piece of a long line): its tabs go to the line's stops,
// not to stops counted from the piece's start. Positions in the layout are
// still from the text's own start.
func (c *ShapeCache) LayoutPlainAt(s port.Shaper, text string, f port.FontSpec, tabAdv, x0 float32) *LineLayout {
	return c.layout(s, text, f, tabAdv, true, x0, nil)
}

func (c *ShapeCache) layout(s port.Shaper, text string, f port.FontSpec, tabAdv float32, plain bool, x0 float32, md *mdLine) *LineLayout {
	work.Add(work.Shaped, 1)
	k := layoutKey{text: text, font: f, tabAdv: tabAdv, plain: plain, x0: x0}
	if md != nil {
		k.md = md.sig
	}
	if l, ok := c.lcur[k]; ok {
		return l
	}
	if l, ok := c.lprev[k]; ok {
		c.lcur[k] = l
		// keep its segments warm: the next edit of this line reuses all
		// but the segment it touches
		for i, sl := range l.chunks {
			cf := f
			if len(l.chunkF) > 0 {
				cf = l.chunkF[i]
			}
			c.cur[shapeKey{sl.Text, cf}] = sl
		}
		return l
	}
	l := c.build(s, text, f, tabAdv, plain, x0, md)
	c.lcur[k] = l
	return l
}

func (c *ShapeCache) build(s port.Shaper, text string, f port.FontSpec, tabAdv float32, plain bool, x0 float32, md *mdLine) *LineLayout {
	l := &LineLayout{Len: len(text)}
	if text == "" {
		if s != nil {
			l.Metrics = s.FontMetrics(f)
		}
		return l
	}
	spans := []Span{{0, len(text), StyleText}}
	if md != nil {
		l.hang, spans = md.hang, spans[:0]
		if len(md.codeSpans) > 0 {
			spans = append(spans, md.codeSpans...)
		} else {
			for _, sp := range md.spans {
				spans = append(spans, Span{sp.From, sp.To, mdStyle[sp.Style]})
			}
		}
	} else if !plain {
		spans = HighlightLine(text)
	}
	if tabAdv == tabsAreBlanks || hasRTL(text) {
		if md != nil && md.prose {
			spans = capSpans(spans, maxProseRuns, StyleText)
		}
		shapeText := text
		if strings.IndexByte(text, '\t') >= 0 {
			shapeText = strings.ReplaceAll(text, "\t", " ")
			for i := 0; i < len(text); i++ {
				if text[i] == '\t' {
					l.Tabs = append(l.Tabs, int32(i))
				}
			}
		}
		sl := c.Get(s, shapeText, f)
		l.Clusters, l.Width, l.Metrics, l.chunks = sl.Clusters, sl.Width, sl.Metrics, []*port.ShapedLine{sl}
		for _, sp := range spans {
			l.Runs = append(l.Runs, Run{Shaped: sl, From: sp.From, To: sp.To, Style: sp.Style})
		}
		return l
	}
	c.segs = splitSegments(text, c.segs)
	var fonts []port.FontSpec
	if md != nil {
		monoCode := md.prose && md.slot != proseCode
		maxCuts := 0
		if md.prose {
			maxCuts = maxProseRuns / 2
		}
		c.segs, fonts = cutFaces(text, c.segs, md.spans, f, monoCode, md.monoFam, maxCuts)
	}
	if md != nil && md.prose {
		// Budget spans so splitting across segments keeps len(l.Runs) <= maxProseRuns.
		textSegs := 0
		for _, sg := range c.segs {
			if !sg.tab {
				textSegs++
			}
		}
		spans = capSpans(spans, max(1, maxProseRuns-max(0, textSegs-1)), StyleText)
	}
	if len(c.segs) == 1 && !c.segs[0].tab { // the common case: share the shaper's clusters
		if fonts != nil {
			f, l.chunkF = fonts[0], fonts
		}
		sl := c.Get(s, text, f)
		l.Clusters, l.Width, l.Metrics, l.chunks = sl.Clusters, sl.Width, sl.Metrics, []*port.ShapedLine{sl}
		l.Runs = make([]Run, len(spans))
		for i, sp := range spans {
			l.Runs[i] = Run{Shaped: sl, From: sp.From, To: sp.To, Style: sp.Style}
		}
		return l
	}
	var x float32
	si := 0
	for n, sg := range c.segs {
		if sg.tab {
			next := TabStop(x0+x, tabAdv) - x0
			l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(sg.from), Len: 1, X: x, Adv: next - x})
			l.Tabs = append(l.Tabs, int32(sg.from))
			x = next
			continue
		}
		sf := f
		if fonts != nil {
			sf = fonts[n]
			l.chunkF = append(l.chunkF, sf)
		}
		sl := c.Get(s, text[sg.from:sg.to], sf)
		l.chunks = append(l.chunks, sl)
		l.Metrics.Ascent = max(l.Metrics.Ascent, sl.Metrics.Ascent)
		l.Metrics.Descent = max(l.Metrics.Descent, sl.Metrics.Descent)
		for _, cl := range sl.Clusters {
			cl.Byte += int32(sg.from)
			cl.X += x
			l.Clusters = append(l.Clusters, cl)
		}
		for si < len(spans) && spans[si].To <= sg.from {
			si++
		}
		for j := si; j < len(spans) && spans[j].From < sg.to; j++ {
			l.Runs = append(l.Runs, Run{
				Shaped: sl, X: x, Style: spans[j].Style, Base: sg.from,
				From: max(spans[j].From, sg.from) - sg.from, To: min(spans[j].To, sg.to) - sg.from,
			})
		}
		x += sl.Width
	}
	if l.Metrics == (port.Metrics{}) && s != nil {
		l.Metrics = s.FontMetrics(f)
	}
	l.Width = x
	return l
}
