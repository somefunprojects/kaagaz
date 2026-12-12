package view

import (
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

// Markdown where it is edited (R83): the text of a markdown file is drawn
// as it is, every byte in its place, with markers dimmed, headings and
// strong text bold, emphasis italic, code and links in their tones. The
// styles come from the buffer's mdstyle.Doc, one per Document, brought to
// the editor's revision when a line is laid out.

// IsMarkdown reports whether a file of this path is shown as markdown.
func IsMarkdown(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// proseSlot names one of the 5 per-line typography metric slots in Prose Mode
// (body, H1-H3, code). H4-H6 use proseBody (bold) to stay below Gio's 32-face
// HarfBuzz cache.
type proseSlot uint8

const (
	proseBody proseSlot = iota
	proseH1
	proseH2
	proseH3
	proseCode
	proseSlots
)

// lineMetric is the vertical geometry and font for one prose slot.
type lineMetric struct {
	font    port.FontSpec
	rowH    float32
	ascent  float32
	descent float32
	baseOff float32
	textTop float32
	textBot float32
}

// caretPin records the main caret row's screen Y at the end of a painted frame
// while focused in Prose Mode so layout-height shifts above the caret (e.g. an
// agent opening/closing a fence or changing a heading) pin scroll to the
// caret's row with 0 px vertical jump.
type caretPin struct {
	ok    bool
	armed bool
	y     float32
}

// proseCodeScale scales "Go Mono" inside Prose Mode so its visual x-height
// matches proportional "Go" body prose.
const proseCodeScale = 0.92

// maxProseRuns caps per-line styled runs in Prose Mode (fence highlighting,
// wide tables) so a single wide line never blows Gio's 1,000-entry pathCache.
const maxProseRuns = 128

// mdLine is how to draw one line: its runs, where its wrapped rows hang, and
// its Prose Mode block metadata.
type mdLine struct {
	spans      []mdstyle.Span
	codeSpans  []Span // FenceBody heuristic HighlightLine spans in Prose Mode
	hang       int
	sig        string // the runs as a layout cache key
	kind       mdstyle.Kind
	level      uint8
	pre        int
	quoteDepth int
	slot       proseSlot
	topATX     bool
	fenceOpen  bool
	fenceLang  string
	prose      bool
	monoFam    string
}

var mdStyle = [...]Style{mdstyle.Plain: StyleText, mdstyle.Marker: StyleMarkup, mdstyle.Code: StyleCode,
	mdstyle.Link: StyleLink, mdstyle.Strike: StyleStrike}

// mdActive reports whether markdown styling is active on this editor.
func (e *Editor) mdActive() bool {
	return (e.Markdown || e.Prose) && e.Doc != nil && IsMarkdown(e.Doc.Path)
}

// proseOn reports whether variable-height Prose Mode is active on this editor.
func (e *Editor) proseOn() bool {
	return e.Prose && e.Doc != nil && IsMarkdown(e.Doc.Path)
}

// proseBodyFamily returns the proportional sans family used for prose text.
func (e *Editor) proseBodyFamily() string {
	if e.Theme.Interface.Family != "" {
		return e.Theme.Interface.Family
	}
	return "Go"
}

// initProseMetrics computes all 5 metric slots (body, H1-H3, code) derived
// from e.Font and e.Theme. Called by ensureMetrics whenever font/zoom changes.
func (e *Editor) initProseMetrics(s port.Shaper) {
	scales := [proseSlots]float32{
		proseBody: 1.00,
		proseH1:   1.60,
		proseH2:   1.35,
		proseH3:   1.15,
		proseCode: proseCodeScale,
	}
	bodyFam := e.proseBodyFamily()
	for i := range proseSlots {
		f := e.Font
		if i != proseCode {
			f.Family = bodyFam
		}
		f.Size = e.Font.Size * scales[i]
		if i == proseH1 || i == proseH2 || i == proseH3 {
			f.Weight = 700
		}
		m := s.FontMetrics(f)
		rh := e.lineH
		if i == proseH1 || i == proseH2 || i == proseH3 {
			rh = e.Theme.RowHeight(f)
		}
		base := e.snapPx((rh-(m.Ascent+m.Descent))/2 + m.Ascent)
		e.proseMet[i] = lineMetric{
			font:    f,
			rowH:    rh,
			ascent:  m.Ascent,
			descent: m.Descent,
			baseOff: base,
			textTop: max(0, base-m.Ascent),
			textBot: min(rh, base+m.Descent),
		}
	}
}

// lineSlot returns the prose metric slot for line i.
func (e *Editor) lineSlot(i int) proseSlot {
	if !e.proseOn() || e.snap == nil || e.snap.Rev() != e.rev {
		return proseBody
	}
	d := &e.Doc.md
	d.Update(e.snap)
	if i < 0 || i >= d.Lines() {
		return proseBody
	}
	l := d.Line(i)
	switch l.Kind {
	case mdstyle.Heading:
		switch l.Level {
		case 1:
			return proseH1
		case 2:
			return proseH2
		case 3:
			return proseH3
		}
	case mdstyle.Fence, mdstyle.FenceBody, mdstyle.ICode, mdstyle.THead, mdstyle.TDelim, mdstyle.TRow:
		return proseCode
	}
	return proseBody
}

// lineMetrics returns the per-line typography metrics for line i.
// When Prose Mode is off, returns the global editor metrics unchanged.
func (e *Editor) lineMetrics(i int) lineMetric {
	if !e.proseOn() {
		base := e.baseOff()
		return lineMetric{
			font:    e.Font,
			rowH:    e.lineH,
			ascent:  e.met.Ascent,
			descent: e.met.Descent,
			baseOff: base,
			textTop: max(0, base-e.met.Ascent),
			textBot: min(e.lineH, base+e.met.Descent),
		}
	}
	return e.proseMet[e.lineSlot(i)]
}

// isATXHeadingPrefix reports whether s[:pre] contains an ATX '#' marker.
func isATXHeadingPrefix(s string, pre int) bool {
	if pre <= 0 || pre > len(s) {
		return false
	}
	t := strings.TrimLeft(s[:pre], " \t")
	return len(t) > 0 && t[0] == '#'
}

// extractFenceLang returns the info-string language token of an opening fence
// line s (e.g. "```go" -> "go"), or "" if none.
func extractFenceLang(s string, pre int) string {
	if pre > len(s) {
		pre = len(s)
	}
	t := strings.TrimSpace(strings.TrimSuffix(s[pre:], "\r"))
	if len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return ""
	}
	ch := t[0]
	i := 0
	for i < len(t) && t[i] == ch {
		i++
	}
	rest := strings.TrimSpace(t[i:])
	if rest == "" {
		return ""
	}
	if j := strings.IndexAny(rest, " \t{,"); j >= 0 {
		rest = rest[:j]
	}
	if len(rest) > 24 {
		rest = rest[:24]
	}
	return rest
}

// capSpans caps spans to at most maxN entries by merging any tail beyond
// maxN-1 into one plain span, preserving every byte 1:1.
func capSpans(spans []Span, maxN int, fallback Style) []Span {
	if maxN < 1 {
		maxN = 1
	}
	if len(spans) <= maxN {
		return spans
	}
	out := make([]Span, maxN)
	copy(out[:maxN-1], spans[:maxN-1])
	out[maxN-1] = Span{
		From:  spans[maxN-1].From,
		To:    spans[len(spans)-1].To,
		Style: fallback,
	}
	return out
}

// mdOf is the style of line i of the text the editor paints, nil for text
// that is not markdown.
func (e *Editor) mdOf(i int) *mdLine {
	if !e.mdActive() || e.snap == nil || e.snap.Rev() != e.rev {
		return nil
	}
	if e.mdMemo == nil {
		e.mdRev, e.mdMemo = e.rev, map[int]*mdLine{}
	} else if e.mdRev != e.rev {
		e.mdRev = e.rev
		clear(e.mdMemo)
	}
	if m := e.mdMemo[i]; m != nil {
		return m
	}
	d := &e.Doc.md
	d.Update(e.snap)
	if i < 0 || i >= d.Lines() {
		return nil
	}
	l := d.Line(i)
	spans, hang := d.Spans(i)
	prose := e.proseOn()
	slot := e.lineSlot(i)
	m := &mdLine{
		spans:      spans,
		hang:       hang,
		kind:       l.Kind,
		level:      l.Level,
		pre:        min(int(l.Pre), hang), // the container prefix; a table's hang reaches past it
		quoteDepth: l.QuoteDepth(),
		slot:       slot,
		fenceOpen:  l.FenceOpen(),
		prose:      prose,
		monoFam:    e.Font.Family,
	}
	if prose {
		ls, le := e.text.LineStart(i), e.text.LineEnd(i)
		lineLen := le - ls
		if lineLen <= longLineBytes {
			switch l.Kind {
			case mdstyle.Heading:
				if l.TopLevel() && l.Level > 0 && hang > 0 {
					m.topATX = isATXHeadingPrefix(e.line(i), hang)
				}
			case mdstyle.Fence:
				if l.FenceOpen() {
					m.fenceLang = extractFenceLang(e.line(i), hang)
				}
			case mdstyle.FenceBody:
				s := e.line(i)
				pre := min(hang, len(s))
				var cs []Span
				if pre > 0 {
					cs = append(cs, Span{From: 0, To: pre, Style: StyleMarkup})
				}
				if pre < len(s) {
					hl := HighlightLine(s[pre:])
					for _, sp := range hl {
						cs = append(cs, Span{From: pre + sp.From, To: pre + sp.To, Style: sp.Style})
					}
				}
				m.codeSpans = capSpans(cs, maxProseRuns, StyleText)
			}
		}
	}
	sig := make([]byte, 0, 6*len(spans)+6*len(m.codeSpans)+6)
	mode := byte('R')
	if prose {
		mode = 'P'
	}
	sig = append(sig, mode, byte(slot))
	if len(m.codeSpans) > 0 {
		sig = append(sig, 'H')
		for _, s := range m.codeSpans {
			sig = append(sig, byte(s.To), byte(s.To>>8), byte(s.To>>16), byte(s.Style))
		}
	} else {
		for _, s := range spans {
			sig = append(sig, byte(s.To), byte(s.To>>8), byte(s.To>>16), byte(s.Style), byte(s.Face))
		}
	}
	m.sig = string(append(sig, byte(hang), byte(hang>>8)))
	e.mdMemo[i] = m
	return m
}

// proseMargins returns the horizontal breathing margins (left, right) in px
// for Prose Mode at view width viewW. Shrinks gracefully on narrow panes and
// never hard-clamps prose to a fixed narrow column when the view is wider.
func (e *Editor) proseMargins(viewW float32) (left, right float32) {
	if !e.proseOn() || e.charW <= 0 || viewW <= 0 {
		return 0, 0
	}
	u := max(1, e.Theme.Space.Unit)
	avail := viewW - e.gutterW()
	if e.hasLane() {
		avail -= laneZone(&e.Theme)
	}
	minAvail := 40 * u
	if avail <= minAvail {
		return 0, 0
	}
	m := min(max(avail*0.06, 0), 12*u)
	if avail < 80*u {
		m = min(m, (avail-minAvail)*0.12)
	}
	m = e.snapPx(m)
	return m, m
}

// lineOutdent returns the leftward outdent in px for a top-level ATX heading's
// "# " prefix when proseMarginL has room for prefixW + pad. All other lines
// (including nested lists, blockquotes, and narrow splits) return 0 so all
// cluster X coordinates stay non-negative.
func (e *Editor) lineOutdent(i int, ll *LineLayout) float32 {
	if !e.proseOn() || e.shaper == nil || e.NoGutter || i < 0 || i >= e.text.LineCount() {
		return 0
	}
	md := e.mdOf(i)
	if md == nil || !md.topATX || md.pre <= 0 {
		return 0
	}
	ml, _ := e.proseMargins(e.size.X)
	pad := max(1, e.Theme.Space.Unit)
	if ml <= pad {
		return 0
	}
	if ll == nil {
		if e.text.LineEnd(i)-e.text.LineStart(i) > longLineBytes {
			return 0
		}
		ll = e.layout(i)
	}
	if ll == nil {
		return 0
	}
	preW := ll.CaretX(md.pre)
	if preW <= 0 || ml < preW+pad {
		return 0
	}
	return e.snapPx(preW)
}

// proseTextColor returns the glyph color for a run on line md, applying muted
// tint to blockquotes and H5-H6 headings, and the LineNumber tone to table
// markup, in Prose Mode.
func (e *Editor) proseTextColor(md *mdLine, st Style) port.Color {
	if md != nil && md.prose && st == StyleMarkup && (md.kind == mdstyle.THead || md.kind == mdstyle.TDelim || md.kind == mdstyle.TRow) {
		return e.Theme.LineNumber // table pipes and the delimiter row: the quietest text tone, quieter than other markers
	}
	if md != nil && md.prose && st == StyleText {
		if md.quoteDepth > 0 || (md.kind == mdstyle.Heading && md.level >= 5) {
			return e.Theme.Secondary
		}
	}
	return e.Theme.Style(st)
}

// proseCardBounds returns the horizontal bounds [cardL, cardR] for block-level
// prose surfaces (code cards, thematic breaks, table rules).
func (e *Editor) proseCardBounds(gw, W float32) (cardL, cardR float32) {
	pad := max(1, e.Theme.Space.Pad)
	lane := float32(0)
	if e.hasLane() {
		lane = laneZone(&e.Theme)
	}
	cl := e.contentLeft()
	cardL = max(gw+pad/2, cl-pad)
	_, mr := e.proseMargins(W)
	if e.wrapW > 0 {
		cardR = min(W-lane-pad/2, cl+e.wrapW+pad)
	} else {
		cardR = W - lane - max(pad/2, mr-pad)
	}
	return e.snapPx(cardL), e.snapPx(cardR)
}

// paintProseBlockBg draws block background cards (fenced/indented code) behind
// text and selections.
func (e *Editor) paintProseBlockBg(c port.Canvas, i int, md *mdLine, gw, W, top, rowH float32, isFirstRow, isLastRow bool) {
	if md == nil || !md.prose {
		return
	}
	switch md.kind {
	case mdstyle.Fence, mdstyle.FenceBody, mdstyle.ICode:
		cardL, cardR := e.proseCardBounds(gw, W)
		if cardR <= cardL {
			return
		}
		c.Fill(port.R(cardL, top, cardR, top+rowH), e.Theme.Panel)
		div := max(1, e.Theme.Space.Divider)
		c.Fill(port.R(cardL, top, cardL+div, top+rowH), e.Theme.Hairline)
		c.Fill(port.R(cardR-div, top, cardR, top+rowH), e.Theme.Hairline)
		topEdge := isFirstRow && (md.fenceOpen || (md.kind == mdstyle.ICode && (i == 0 || e.mdKind(i-1) != mdstyle.ICode)))
		botEdge := isLastRow && ((md.kind == mdstyle.Fence && !md.fenceOpen) || (md.kind == mdstyle.ICode && (i+1 >= e.text.LineCount() || e.mdKind(i+1) != mdstyle.ICode)))
		if topEdge {
			c.Fill(port.R(cardL, top, cardR, top+div), e.Theme.Hairline)
		}
		if botEdge {
			c.Fill(port.R(cardL, top+rowH-div, cardR, top+rowH), e.Theme.Hairline)
		}
	}
}

func (e *Editor) mdKind(i int) mdstyle.Kind {
	if i < 0 || i >= e.text.LineCount() {
		return mdstyle.Blank
	}
	if m := e.mdOf(i); m != nil {
		return m.kind
	}
	return mdstyle.Blank
}

// paintProseBlockDecor draws foreground prose block visuals: blockquote accent
// bars, thematic break hairline rules, opening fence language badges, and GFM
// table header bottom rules.
func (e *Editor) paintProseBlockDecor(c port.Canvas, s port.Shaper, md *mdLine, ll *LineLayout, ox, gw, W, top, rowH float32, isFirstRow, isLastRow bool) {
	if md == nil || !md.prose {
		return
	}
	div := max(1, e.Theme.Space.Divider)
	u := max(1, e.Theme.Space.Unit)
	pad := max(1, e.Theme.Space.Pad)
	cl := e.contentLeft()
	cardL, cardR := e.proseCardBounds(gw, W)
	if md.quoteDepth > 0 {
		barW := max(2, e.Theme.Space.Bar)
		step := max(e.charW*1.6, barW+1.5*u)
		baseX := cl - barW - u
		if baseX < gw+1 {
			baseX = gw + 1
		}
		for d := range md.quoteDepth {
			bx := e.snapPx(baseX + float32(d)*step)
			if bx+barW > W {
				break
			}
			c.Fill(port.R(bx, top, bx+barW, top+rowH), e.Theme.ControlBorder)
		}
	}
	switch md.kind {
	case mdstyle.Rule:
		if isFirstRow && cardR > cl {
			y := e.snapPx(top + rowH/2)
			x0 := cl
			if ll != nil && ox+ll.Width+pad+4*u < cardR {
				x0 = e.snapPx(ox + ll.Width + pad)
			} else {
				y = e.snapPx(top + rowH - div)
			}
			c.Fill(port.R(x0, y, cardR, y+div), e.Theme.ControlBorder)
		}
	case mdstyle.THead:
		if isLastRow && cardR > cl {
			y := e.snapPx(top + rowH - div)
			c.Fill(port.R(cl, y, cardR, y+div), e.Theme.ControlBorder)
		}
	case mdstyle.Fence:
		if isFirstRow && md.fenceOpen && md.fenceLang != "" && s != nil {
			badge := md.fenceLang
			if strings.EqualFold(badge, "mermaid") {
				badge = "mermaid: not drawn" // its text is shown as is, never drawn as a diagram
			}
			sl := e.cache.Get(s, badge, e.UIFont)
			hpad := u
			bw := sl.Width + 2*hpad
			bx := e.snapPx(cardR - pad - bw)
			textEnd := ox
			if ll != nil {
				textEnd = ox + ll.Width
			}
			if bx > textEnd+pad && bx >= max(cardL, gw)+pad && bx+bw <= cardR { // whole inside the card, or skipped (scrolled right, unwrapped)
				um := s.FontMetrics(e.UIFont)
				bh := min(rowH-2, um.Ascent+um.Descent+u)
				by := e.snapPx(top + (rowH-bh)/2)
				c.Fill(port.R(bx, by, bx+bw, by+bh), e.Theme.Tints.Pill)
				bbase := e.snapPx(by + (bh-(um.Ascent+um.Descent))/2 + um.Ascent)
				c.Glyphs(sl, 0, len(badge), port.Point{X: e.snapPx(bx + hpad), Y: bbase}, e.Theme.Secondary)
			}
		}
	}
}

// font is f in face.
func mdFont(f port.FontSpec, face mdstyle.Face) port.FontSpec {
	if face&mdstyle.Bold != 0 {
		f.Weight = 700
	}
	f.Italic = f.Italic || face&mdstyle.Italic != 0
	return f
}

// cutFaces cuts segments where the face (or inline code font in Prose Mode)
// changes (at caret stops only, so a cluster is never shaped in two pieces)
// and gives each its font. maxCuts > 0 caps extra face-split segments so wide
// tables or densely formatted lines stay within maxProseRuns.
func cutFaces(text string, segs []segment, spans []mdstyle.Span, f port.FontSpec, monoCode bool, monoFam string, maxCuts int) ([]segment, []port.FontSpec) {
	var out []segment
	var fonts []port.FontSpec
	k, cuts := 0, 0
	for _, sg := range segs {
		for at := sg.from; at < sg.to; {
			for k < len(spans)-1 && spans[k].To <= at {
				k++
			}
			face, isCode, end := spans[k].Face, monoCode && spans[k].Style == mdstyle.Code, sg.to
			if !sg.tab && (maxCuts <= 0 || cuts < maxCuts) {
				for q := k + 1; q < len(spans) && spans[q].From < sg.to; q++ {
					qCode := monoCode && spans[q].Style == mdstyle.Code
					if (spans[q].Face != face || qCode != isCode) && spans[q].From > at && IsStop(text, spans[q].From) {
						end = spans[q].From
						cuts++
						break
					}
				}
			}
			sf := mdFont(f, face)
			if isCode {
				sf = port.FontSpec{Family: monoFam, Size: f.Size * proseCodeScale, Weight: 400}
			}
			out = append(out, segment{from: at, to: end, tab: sg.tab})
			fonts = append(fonts, sf)
			at = end
		}
	}
	return out, fonts
}

// paintStrike draws a line through the markdown ~~struck~~ text of a part
// of line l painted from layout ll (columns [from, to), column 0 at line
// column pbase, origin at view x ox): over the clusters it covers, in as
// many pieces as they are drawn in (right-to-left text, mixed directions).
// Which text is struck is the line's styling (its whole layout's runs): a
// wrapped right-to-left row is laid out on its own, unstyled (rowPart).
func (e *Editor) paintStrike(c port.Canvas, l lineRef, ll *LineLayout, ox, base, ascent float32, pbase, from, to int) {
	src, sbase := ll, pbase
	if l.long == nil {
		src, sbase = l.lay(), 0
	}
	y := float32(0)
	for _, r := range src.Runs {
		if r.Style != StyleStrike {
			continue
		}
		a, b := max(sbase+r.Base+r.From, pbase+from), min(sbase+r.Base+r.To, pbase+to)
		if a >= b {
			continue
		}
		if y == 0 {
			y = e.snapPx(base - ascent*0.3)
		}
		e.spans = ll.SelSpans(a-pbase, b-pbase, e.spans[:0])
		for _, sp := range e.spans {
			c.Fill(port.R(ox+sp[0], y, ox+sp[1], y+e.Theme.Space.Divider), e.Theme.Text)
		}
	}
}
