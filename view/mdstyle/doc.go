package mdstyle

import (
	"strings"
	"unsafe"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

const (
	maxInlineUnitBytes  = 16 << 10  // cap multi-line inline unit bytes (fallback to line-local)
	maxInlineUnitLines  = 64        // cap multi-line inline unit lines (fallback to line-local)
	maxInlineCacheBytes = 512 << 10 // byte bound for content-keyed inline LRU cache
)

// Span is a run of a line's bytes [From, To) drawn alike.
type Span struct {
	From, To int
	Style    Style
	Face     Face
}

// lineBuf is a gap buffer of Line structs for O(1) amortized local splices
// without O(N) flat-slice memmoves on edits in large documents.
type lineBuf struct {
	buf  []Line
	gapS int // start of gap [gapS, gapE)
	gapE int // end of gap
}

func (g *lineBuf) len() int { return len(g.buf) - (g.gapE - g.gapS) }

func (g *lineBuf) reset(n int) {
	if cap(g.buf) < n {
		g.buf = make([]Line, n)
	} else {
		g.buf = g.buf[:n]
	}
	g.gapS, g.gapE = 0, 0
}

func (g *lineBuf) at(i int) Line {
	if i < g.gapS {
		return g.buf[i]
	}
	return g.buf[i+(g.gapE-g.gapS)]
}

func (g *lineBuf) ptr(i int) *Line {
	if i < g.gapS {
		return &g.buf[i]
	}
	return &g.buf[i+(g.gapE-g.gapS)]
}

func (g *lineBuf) set(i int, l Line) {
	*g.ptr(i) = l
}

func (g *lineBuf) moveGap(pos int) {
	if pos == g.gapS {
		return
	}
	if pos < g.gapS {
		n := g.gapS - pos
		copy(g.buf[g.gapE-n:g.gapE], g.buf[pos:g.gapS])
		g.gapS = pos
		g.gapE -= n
	} else {
		n := pos - g.gapS
		copy(g.buf[g.gapS:g.gapS+n], g.buf[g.gapE:g.gapE+n])
		g.gapS += n
		g.gapE += n
	}
}

func (g *lineBuf) ensureGap(need int) {
	if g.gapE-g.gapS >= need {
		return
	}
	cur := g.len()
	newCap := max(len(g.buf)*2, cur+need+64)
	nb := make([]Line, newCap)
	copy(nb[:g.gapS], g.buf[:g.gapS])
	after := len(g.buf) - g.gapE
	copy(nb[newCap-after:], g.buf[g.gapE:])
	g.buf, g.gapE = nb, newCap-after
}

func (g *lineBuf) splice(at, del, ins int) {
	if del == 0 && ins == 0 {
		return
	}
	g.moveGap(at)
	g.gapE += del
	if ins > 0 {
		g.ensureGap(ins)
		clear(g.buf[g.gapS : g.gapS+ins])
		g.gapS += ins
	}
	if len(g.buf) > 4096 && g.len()*4 < len(g.buf) {
		cur := g.len()
		newCap := max(cur*2, 64)
		nb := make([]Line, newCap)
		copy(nb[:g.gapS], g.buf[:g.gapS])
		after := len(g.buf) - g.gapE
		copy(nb[newCap-after:], g.buf[g.gapE:])
		g.buf, g.gapE = nb, newCap-after
	}
}

// inlineEntry is one cached inline parse keyed by paragraph content string.
type inlineEntry struct {
	key        string
	st         []Style
	fc         []Face
	size       int
	prev, next *inlineEntry
}

// inlineCache is a content-keyed LRU bounded by maxInlineCacheBytes.
type inlineCache struct {
	m          map[string]*inlineEntry
	head, tail *inlineEntry
	used       int
}

func (c *inlineCache) moveFront(e *inlineEntry) {
	if c.head == e {
		return
	}
	if e.prev != nil {
		e.prev.next = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else if c.tail == e {
		c.tail = e.prev
	}
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
}

func (c *inlineCache) get(key string) ([]Style, []Face, bool) {
	if c.m == nil {
		return nil, nil, false
	}
	e, ok := c.m[key]
	if !ok {
		return nil, nil, false
	}
	c.moveFront(e)
	return e.st, e.fc, true
}

func (c *inlineCache) put(key string, st []Style, fc []Face) {
	sz := len(key) + len(st) + len(fc) + 64
	if sz > maxInlineCacheBytes {
		return
	}
	if c.m == nil {
		c.m = map[string]*inlineEntry{}
	}
	if e, ok := c.m[key]; ok {
		c.used -= e.size
		e.st, e.fc, e.size = st, fc, sz
		c.used += sz
		c.moveFront(e)
	} else {
		e = &inlineEntry{key: key, st: st, fc: fc, size: sz}
		c.m[key] = e
		c.used += sz
		e.next = c.head
		if c.head != nil {
			c.head.prev = e
		} else {
			c.tail = e
		}
		c.head = e
	}
	for c.used > maxInlineCacheBytes && c.tail != nil {
		ev := c.tail
		c.tail = ev.prev
		if c.tail != nil {
			c.tail.next = nil
		} else {
			c.head = nil
		}
		ev.prev, ev.next = nil, nil
		delete(c.m, ev.key)
		c.used -= ev.size
	}
}

const maxRevUnits = 64

type unitKey struct {
	a, b int
}

// revUnit caches a multi-line inline unit's per-line offsets and parsed styles
// for one docState revision so consecutive Spans(i) calls across lines of the
// same paragraph do not rebuild the paragraph string per line.
type revUnit struct {
	offs []int
	ust  []Style
	ufc  []Face
}

type docState struct {
	rev   buffer.Rev
	snap  *buffer.Snapshot
	r     rope.Rope
	ok    bool
	lines lineBuf
	units map[unitKey]revUnit
}

// Doc is the block structure of one buffer's text, updated incrementally and
// monotonically across revisions. One goroutine at a time.
//
// slots[0] is always the highest revision seen on this buffer (monotonic head);
// slots[1] caches an older snapshot when a split tab or excerpt asks for one so
// alternating snapshots never trigger backward full-file reparse ping-pong.
type Doc struct {
	slots         [2]docState
	active        int
	ic            inlineCache
	lastRescanned int
	st            []Style // reusable per-line scratch in Spans
	fc            []Face  // reusable per-line scratch in Spans
}

func (d *Doc) cur() *docState { return &d.slots[d.active] }

// LastRescanned returns the number of lines scanned by the most recent Update.
func (d *Doc) LastRescanned() int { return d.lastRescanned }

// InlineCacheBytes returns the current byte footprint of the inline LRU cache.
func (d *Doc) InlineCacheBytes() int { return d.ic.used }

func sameEntry(a, b *buffer.Snapshot, rev buffer.Rev) bool {
	if rev == 0 {
		return true
	}
	ea, oka := a.Entry(rev)
	eb, okb := b.Entry(rev)
	if !oka || !okb {
		return false
	}
	return ea.Rev == eb.Rev && ea.Actor == eb.Actor && ea.Turn == eb.Turn &&
		ea.Changes.LenBefore() == eb.Changes.LenBefore() &&
		ea.Changes.LenAfter() == eb.Changes.LenAfter() &&
		len(ea.Changes.Edits()) == len(eb.Changes.Edits())
}

func sameSnap(st *docState, snap *buffer.Snapshot) bool {
	if !st.ok {
		return false
	}
	if st.snap == snap {
		return true
	}
	if st.rev != snap.Rev() {
		return false
	}
	t := snap.Text()
	if st.r.Len() != t.Len() || st.r.LineCount() != t.LineCount() {
		return false
	}
	if st.rev > 0 {
		return sameEntry(st.snap, snap, st.rev)
	}
	return sameRopeEnds(st.r, t)
}

func sameRopeEnds(a, b rope.Rope) bool {
	n := a.Len()
	if n != b.Len() {
		return false
	}
	if n == 0 {
		return true
	}
	k := min(n, 64)
	if !equalChunkRange(a, 0, k, b, 0, k) {
		return false
	}
	if n > k {
		return equalChunkRange(a, n-k, n, b, n-k, n)
	}
	return true
}

func equalChunkRange(a rope.Rope, a0, a1 int, b rope.Rope, b0, b1 int) bool {
	var ba, bb [64]byte
	na, nb := 0, 0
	for ch := range a.Chunks(a0, a1) {
		na += copy(ba[na:], ch)
	}
	for ch := range b.Chunks(b0, b1) {
		nb += copy(bb[nb:], ch)
	}
	return na == nb && string(ba[:na]) == string(bb[:nb])
}

// Update brings d to snap's revision incrementally when possible, or parses from
// scratch if snap is unrelated. Monotonic head state in slots[0] is never moved
// backward by an older snapshot from another split view.
func (d *Doc) Update(snap *buffer.Snapshot) {
	if sameSnap(&d.slots[0], snap) {
		d.active = 0
		d.lastRescanned = 0
		return
	}
	if sameSnap(&d.slots[1], snap) {
		d.active = 1
		d.lastRescanned = 0
		return
	}
	// If snap is an older revision of the same buffer as slots[0], serve it
	// from slots[1] so slots[0] stays monotonic and never ping-pongs.
	if d.slots[0].ok && snap.Rev() < d.slots[0].rev && sameEntry(snap, d.slots[0].snap, snap.Rev()) {
		if d.slots[1].ok && snap.Rev() > d.slots[1].rev {
			if n, ok := updateIncremental(&d.slots[1], snap); ok {
				d.active = 1
				d.lastRescanned = n
				return
			}
		}
		d.active = 1
		d.lastRescanned = parseFull(&d.slots[1], snap)
		return
	}
	// Normal monotonic forward path on slots[0].
	if d.slots[0].ok && snap.Rev() > d.slots[0].rev {
		if n, ok := updateIncremental(&d.slots[0], snap); ok {
			d.active = 0
			d.lastRescanned = n
			return
		}
	}
	// First parse or unrelated buffer: reset both slots.
	d.slots[1] = docState{}
	d.active = 0
	d.lastRescanned = parseFull(&d.slots[0], snap)
}

// streamLines streams lines starting at startLine directly from r.Chunks
// without allocating whole-file strings or calling r.Line(i).String().
// Lines longer than longLineBytes are capped at longLineBytes bytes.
func streamLines(r rope.Rope, startLine int, fn func(line int, s string) bool) {
	total := r.LineCount()
	if startLine >= total {
		return
	}
	startOff := r.LineStart(startLine)
	var scratch []byte
	straddling := false
	curLine := startLine
	for chunk := range r.Chunks(startOff, r.Len()) {
		for len(chunk) > 0 {
			nl := strings.IndexByte(chunk, '\n')
			if nl < 0 {
				if !straddling {
					n := min(len(chunk), longLineBytes)
					scratch = append(scratch[:0], chunk[:n]...)
					straddling = true
				} else if len(scratch) < longLineBytes {
					need := longLineBytes - len(scratch)
					scratch = append(scratch, chunk[:min(len(chunk), need)]...)
				}
				break
			}
			// Chunks never split "\r\n", so a CRLF '\r' is always at chunk[nl-1].
			end := nl
			if end > 0 && chunk[end-1] == '\r' {
				end--
			}
			var line string
			if !straddling {
				if end > longLineBytes {
					end = longLineBytes
				}
				line = chunk[:end]
			} else {
				if len(scratch) < longLineBytes {
					need := longLineBytes - len(scratch)
					scratch = append(scratch, chunk[:min(end, need)]...)
				}
				if len(scratch) > 0 {
					line = unsafe.String(unsafe.SliceData(scratch), len(scratch))
				}
				straddling = false
				scratch = scratch[:0]
			}
			if !fn(curLine, line) {
				return
			}
			curLine++
			chunk = chunk[nl+1:]
		}
	}
	if curLine < total {
		var line string
		if straddling && len(scratch) > 0 {
			line = unsafe.String(unsafe.SliceData(scratch), len(scratch))
		}
		fn(curLine, line)
	}
}

func parseFull(dst *docState, snap *buffer.Snapshot) int {
	t := snap.Text()
	n := t.LineCount()
	dst.rev = snap.Rev()
	dst.snap = snap
	dst.r = t
	dst.ok = true
	clear(dst.units)
	dst.lines.reset(n)
	var st state
	scanned := 0
	streamLines(t, 0, func(k int, s string) bool {
		l, out, setext, thead := scan(st, s)
		l.end = out
		dst.lines.set(k, l)
		applyRetroactive(&dst.lines, k, setext, thead)
		st = out
		scanned++
		return true
	})
	return scanned
}

func applyRetroactive(lines *lineBuf, k int, setext uint8, thead bool) {
	if setext > 0 { // the paragraph above is a heading
		for q := k - 1; q >= 0; q-- {
			p := lines.ptr(q)
			if p.Kind != Para {
				break
			}
			p.Kind, p.Level = Heading, setext
			if p.end.para <= 1 {
				break
			}
		}
	}
	if thead && k > 0 {
		lines.ptr(k - 1).Kind = THead
	}
}

type lineSpan struct {
	start, end int
}

func updateIncremental(dst *docState, snap *buffer.Snapshot) (int, bool) {
	cs, err := snap.ChangesSince(dst.rev)
	if err != nil {
		return 0, false
	}
	t := snap.Text()
	if cs.LenBefore() != dst.r.Len() || cs.LenAfter() != t.Len() {
		return 0, false
	}
	if dst.rev > 0 && !sameEntry(dst.snap, snap, dst.rev) {
		return 0, false
	}
	eds := cs.Edits()
	if len(eds) == 0 {
		dst.rev, dst.snap, dst.r = snap.Rev(), snap, t
		return 0, true
	}

	oldR := dst.r
	// Collect dirty ranges in new-rope line coordinates while splicing lineBuf
	// back-to-front so earlier old line indices stay valid.
	type spliceOp struct {
		at, del, ins int
	}
	ops := make([]spliceOp, len(eds))
	spans := make([]lineSpan, 0, len(eds))
	delta := 0
	for i, ed := range eds {
		oldL0 := oldR.OffsetToPoint(ed.Start).Line
		oldL1 := oldR.OffsetToPoint(ed.End).Line
		del := oldL1 - oldL0
		ins := strings.Count(ed.Text, "\n")
		ops[i] = spliceOp{at: oldL0 + 1, del: del, ins: ins}

		newS := ed.Start + delta
		newE := newS + len(ed.Text)
		dStart := t.OffsetToPoint(newS).Line
		dEnd := t.OffsetToPoint(newE).Line
		spans = append(spans, lineSpan{start: dStart, end: dEnd})
		delta += len(ed.Text) - (ed.End - ed.Start)
	}
	for i := len(ops) - 1; i >= 0; i-- {
		dst.lines.splice(ops[i].at, ops[i].del, ops[i].ins)
	}
	if dst.lines.len() != t.LineCount() {
		return 0, false
	}

	// Expand each dirty range's restart point backward:
	// - at least max(0, dStart-1) so a deleted/changed Underline or TDelim
	//   resets the preceding Heading/THead line;
	// - if that preceding line is part of an open setext Heading (Kind == Heading
	//   && end.para > 0), walk back to the first line of that setext heading.
	nLines := dst.lines.len()
	for i := range spans {
		s := max(0, spans[i].start-1)
		if s > 0 {
			l := dst.lines.at(s)
			if l.Kind == Heading && l.end.para > 0 {
				for s > 0 && dst.lines.at(s).end.para > 1 {
					s--
				}
			}
		}
		spans[i].start = s
		spans[i].end = min(spans[i].end, nLines-1)
	}

	// Merge overlapping or adjacent spans.
	merged := spans[:0]
	for _, sp := range spans {
		if k := len(merged) - 1; k >= 0 && sp.start <= merged[k].end+1 {
			merged[k].end = max(merged[k].end, sp.end)
		} else {
			merged = append(merged, sp)
		}
	}

	scanned := 0
	reached := -1 // highest line already rescanned by a previous span
	for idx := 0; idx < len(merged); idx++ {
		sp := merged[idx]
		if sp.end <= reached {
			continue
		}
		start := sp.start
		if start <= reached {
			start = reached + 1
		}
		activeEnd := sp.end
		var st state
		if start > 0 {
			st = dst.lines.at(start - 1).end
		}
		streamLines(t, start, func(k int, s string) bool {
			// Absorb any subsequent dirty span we run into.
			for idx+1 < len(merged) && k >= merged[idx+1].start {
				idx++
				activeEnd = max(activeEnd, merged[idx].end)
			}
			old := dst.lines.at(k)
			l, out, setext, thead := scan(st, s)
			l.end = out
			dst.lines.set(k, l)
			applyRetroactive(&dst.lines, k, setext, thead)
			st = out
			scanned++
			reached = k
			// Sound stop rule: strictly past all edited/inserted lines in this
			// hunk, and the line's full state (Kind, Level, Pre, end) matches
			// the previous parse. If k was previously retroactively promoted
			// (setext Heading or THead), old.Kind != Para == l.Kind so l != old
			// and scanning continues until the Underline/TDelim re-triggers.
			if k > activeEnd && l == old {
				return false
			}
			return true
		})
	}

	dst.rev = snap.Rev()
	dst.snap = snap
	dst.r = t
	clear(dst.units)
	return scanned, true
}

// readLine returns line k's bytes without calling r.Line(k).String().
// In the common case (single rope chunk) it allocates nothing.
func readLine(r rope.Rope, k int) string {
	ls, le := r.LineStart(k), r.LineEnd(k)
	if ls == le {
		return ""
	}
	var b strings.Builder
	var single string
	first := true
	for ch := range r.Chunks(ls, le) {
		if first {
			single = ch
			first = false
			continue
		}
		if b.Len() == 0 {
			b.Grow(le - ls)
			b.WriteString(single)
		}
		b.WriteString(ch)
	}
	if b.Len() == 0 {
		return single
	}
	return b.String()
}

// Lines is the number of lines d holds.
func (d *Doc) Lines() int { return d.cur().lines.len() }

// Line is line i's block.
func (d *Doc) Line(i int) Line { return d.cur().lines.at(i) }

// joined reports whether line k goes on the inline unit of line k-1.
func (d *Doc) joined(k int) bool {
	c := d.cur()
	p, l := c.lines.at(k-1), c.lines.at(k)
	return l.end.para > 1 && p.Kind == l.Kind && (l.Kind == Para || l.Kind == Heading && l.Level == p.Level)
}

// Spans is how to draw line i of the text d was last updated to: runs that
// cover the line, and hang, the byte where its content starts (rows it
// wraps onto start under it).
func (d *Doc) Spans(i int) (spans []Span, hang int) {
	c := d.cur()
	l := c.lines.at(i)
	ls, le := c.r.LineStart(i), c.r.LineEnd(i)
	lineLen := le - ls
	// Very long lines (> maxInlineUnitBytes) return block-level spans in O(1)
	// without materializing a multi-megabyte line string or style buffers.
	if lineLen > maxInlineUnitBytes {
		pre := min(int(l.Pre), lineLen)
		return blockSpans(l, pre, lineLen), pre
	}
	s := readLine(c.r, i)
	n := len(strings.TrimSuffix(s, "\r"))
	pre := min(int(l.Pre), n)
	hang = pre
	if cap(d.st) < len(s) {
		d.st = make([]Style, len(s))
		d.fc = make([]Face, len(s))
	}
	st, fc := d.st[:len(s)], d.fc[:len(s)]
	clear(st)
	clear(fc)
	mark := func(a, b int, v Style) {
		for k := a; k < b; k++ {
			st[k] = v
		}
	}
	mark(0, pre, Marker)
	switch l.Kind {
	case Underline, Rule, Fence, TDelim:
		mark(pre, n, Marker)
	case FenceBody, ICode:
		mark(pre, n, Code)
	case THead, TRow:
		// One rule for a cell pipe: the ones Cells splits at, and the outer
		// pipes cellBounds strips.
		if CellsInline(lineLen, s[pre:n]) {
			cells := Cells(s[pre:n])
			for j, cell := range cells {
				if j == 0 && cell[0] > 0 && s[pre+cell[0]-1] == '|' {
					st[pre+cell[0]-1] = Marker
				}
				if pre+cell[1] < n && s[pre+cell[1]] == '|' {
					st[pre+cell[1]] = Marker
				}
			}
			// Wrapped rows of a table line hang under its first cell's text.
			if h := pre + cells[0][0]; h < n {
				for h < n && (s[h] == ' ' || s[h] == '\t') {
					h++
				}
				hang = h
			}
			for _, cell := range cells {
				a, b := pre+cell[0], pre+cell[1]
				inline(s[a:b], st[a:b], fc[a:b])
				if l.Kind == THead {
					for k := a; k < b; k++ {
						fc[k] |= Bold
					}
				}
			}
		} else if l.Kind == THead {
			for k := pre; k < n; k++ {
				fc[k] |= Bold
			}
		}
	case Heading, Para:
		e := n
		if l.Kind == Heading && l.end.para == 0 && (i == 0 || !d.joined(i)) && l.Level > 0 && isATX(s, pre) {
			t := strings.TrimRight(s[:n], " \t")
			if trimmed := strings.TrimRight(t, "#"); len(trimmed) < len(t) && (len(trimmed) <= pre || trimmed[len(trimmed)-1] == ' ' || trimmed[len(trimmed)-1] == '\t') {
				mark(max(pre, len(trimmed)), n, Marker)
				e = max(pre, len(trimmed))
			}
			d.unit(i, i, i, pre, e, s, st, fc)
		} else {
			a, b, tooBig := d.unitBounds(i)
			if tooBig {
				if e-pre <= longLineBytes {
					d.unit(i, i, i, pre, e, s, st, fc)
				}
			} else {
				d.unit(a, b, i, pre, e, s, st, fc)
			}
		}
		if l.Kind == Heading {
			for k := pre; k < e; k++ {
				fc[k] |= Bold
			}
		}
	}
	return appendSpans(spans, st, fc), hang
}

// appendSpans appends the runs of bytes styled st and fc.
func appendSpans(spans []Span, st []Style, fc []Face) []Span {
	for j := 0; j < len(st); {
		k := j + 1
		f := fc[j]
		if st[j] == Code || st[j] == Marker {
			f = 0 // note 14: code is never bold or italic
		}
		for k < len(st) && st[k] == st[j] && (fc[k] == fc[j] || st[k] == Code || st[k] == Marker) {
			k++
		}
		v := st[j]
		if v == html {
			v = Plain
		}
		spans = append(spans, Span{From: j, To: k, Style: v, Face: f})
		j = k
	}
	return spans
}

// CellsInline reports whether Spans styles the cells of table line s (n
// bytes long, s without any container prefix) inline: not a line over
// maxInlineUnitBytes, nor one of maxTablePipes cells or more.
func CellsInline(n int, s string) bool {
	const maxTablePipes = 128
	return n <= maxInlineUnitBytes && countCells(s) < maxTablePipes
}

// CellSpans styles s as the content of one table cell on its own (a cell of
// a line Spans does not style inline, CellsInline), bold in a header.
func CellSpans(s string, head bool) []Span {
	st, fc := make([]Style, len(s)), make([]Face, len(s))
	inline(s, st, fc)
	if head {
		for k := range fc {
			fc[k] |= Bold
		}
	}
	return appendSpans(nil, st, fc)
}

func blockSpans(l Line, pre, n int) []Span {
	var out []Span
	if pre > 0 {
		out = append(out, Span{From: 0, To: pre, Style: Marker})
	}
	if pre >= n {
		return out
	}
	v := Plain
	var f Face
	switch l.Kind {
	case Underline, Rule, Fence, TDelim:
		v = Marker
	case FenceBody, ICode:
		v = Code
	case Heading, THead:
		f = Bold
	}
	if len(out) > 0 && out[0].Style == v && f == 0 {
		out[0].To = n
		return out
	}
	return append(out, Span{From: pre, To: n, Style: v, Face: f})
}

// unitBounds walks joined(k) outward from line i to find its inline unit [a, b],
// stopping early and reporting tooBig if the unit exceeds maxInlineUnitLines or
// maxInlineUnitBytes.
func (d *Doc) unitBounds(i int) (a, b int, tooBig bool) {
	c := d.cur()
	nLines := c.lines.len()
	a = i
	for a > 0 && i-a+1 < maxInlineUnitLines && d.joined(a) {
		a--
	}
	if a > 0 && d.joined(a) {
		return i, i, true
	}
	b = i
	for b+1 < nLines && b-a+1 < maxInlineUnitLines && d.joined(b+1) {
		b++
	}
	if b+1 < nLines && d.joined(b+1) {
		return i, i, true
	}
	if c.r.LineEnd(b)-c.r.LineStart(a) > maxInlineUnitBytes {
		return i, i, true
	}
	return a, b, false
}

func isATX(s string, pre int) bool {
	t := strings.TrimLeft(s[:pre], " \t>")
	return strings.Contains(t, "#")
}

// unit styles line i's bytes [pre, e) as part of the inline unit of lines
// a..b (a paragraph or a setext heading), cached per revision in c.units and
// by paragraph content in d.ic.
func (d *Doc) unit(a, b, i, pre, e int, lineS string, st []Style, fc []Face) {
	if e <= pre {
		return
	}
	c := d.cur()
	if a == b {
		p := min(int(c.lines.at(a).Pre), len(lineS))
		text := lineS[p:]
		if len(text) == 0 {
			return
		}
		at := pre - p
		ust, ufc, ok := d.ic.get(text)
		if !ok {
			ust, ufc = make([]Style, len(text)), make([]Face, len(text))
			inline(text, ust, ufc)
			d.ic.put(text, ust, ufc)
		}
		copy(st[pre:e], ust[at:at+e-pre])
		copy(fc[pre:e], ufc[at:at+e-pre])
		return
	}
	key := unitKey{a: a, b: b}
	u, ok := c.units[key]
	if !ok {
		var w strings.Builder
		if est := c.r.LineEnd(b) - c.r.LineStart(a); est > 0 {
			w.Grow(est)
		}
		offs := make([]int, b-a+1)
		for k := a; k <= b; k++ {
			t := lineS
			if k != i {
				t = readLine(c.r, k)
			}
			if k > a {
				w.WriteByte('\n')
			}
			p := min(int(c.lines.at(k).Pre), len(t))
			offs[k-a] = w.Len()
			w.WriteString(t[p:])
		}
		text := w.String()
		var ust []Style
		var ufc []Face
		if len(text) > 0 {
			var hit bool
			ust, ufc, hit = d.ic.get(text)
			if !hit {
				ust, ufc = make([]Style, len(text)), make([]Face, len(text))
				inline(text, ust, ufc)
				d.ic.put(text, ust, ufc)
			}
		}
		u = revUnit{offs: offs, ust: ust, ufc: ufc}
		if c.units == nil {
			c.units = make(map[unitKey]revUnit, 8)
		} else if len(c.units) >= maxRevUnits {
			clear(c.units)
		}
		c.units[key] = u
	}
	if len(u.ust) == 0 {
		return
	}
	p := min(int(c.lines.at(i).Pre), len(lineS))
	at := u.offs[i-a] + pre - p
	copy(st[pre:e], u.ust[at:at+e-pre])
	copy(fc[pre:e], u.ufc[at:at+e-pre])
}
