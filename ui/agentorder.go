package ui

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/wire"
)

// An agent's order of the review (kgz review order; wire/order.go): an
// ordered list of stops, each a range of lines on one side of the change
// (the files as they are, or the base for removed lines) with an optional
// note. While one is set, the call-order walk (alt-F6, alt-shift-F6;
// callStep) follows it: stop by stop, then through the changed lines no
// stop covers, in the call order ("not ordered"). Held with the open
// review, in memory only, never stored.
//
// What is kept: the list as set (agentOrder, immutable) and the place the
// walk last landed (rv.agentAt). What is derived: the walk over one load's
// document (orderWalk, immutable, made off the UI goroutine with each call
// order let in, as nextCallOrder is: R102), which says which stops still
// name changed lines and what no stop covers.
//
// A stop on no changed line of the files' side is a context stop (owner,
// 2026-12-02: "big checkpoints ... to color in context"): accepted when its
// file and lines exist, walked in its place by opening the file in the file
// pane at its lines (as an agent's Open shows a file: showLines), never
// covering anything. Its kind is fixed when the order is set: a reload
// that brings changed lines into its range leaves it a context stop.
//
// The place the walk is on is highlighted (rv.here): its lines get the find
// match's tint (Tints.Find), in a file tab and in the review's excerpts
// alike (fileDecor), and no selection, so a key typed cannot replace it. A
// base-side place highlights every overlapping removed block via
// BlockHighlight (waiting for the file's diff if not yet known, or landing
// on its mapped anchor line with the status saying so when no removed rows
// overlap). It goes when the walk moves on or the person presses a key or
// the pointer (stopHere).
//
// Covering: a stop covers the changed lines of its side in its range, and
// shows them. The removed rows of a hunk that also adds lines are drawn
// directly above its first new line: a stop on the files' side whose range
// holds that line shows them, and covers them; base: stops cover removed
// lines line by line. A place of the walk's rest and of kgz review places
// has one shape: a hunk's removed lines as base:PATH:LINES, then its new
// lines as PATH:LINES (a replacement is both), so a place printed can be
// pasted back as a stop.

// agentOrder is an order as set: its title ("" for none) and stops.
type agentOrder struct {
	title string
	stops []orderStop
}

// orderStop is one stop: its side, the workspace name of its file, its
// lines (1-based, inclusive), its note, and its line in the file the agent
// wrote (0 when not known).
type orderStop struct {
	base     bool
	context  bool   // on no changed line: shown in its file (set when the order is)
	path     string // the path as sent, for opening a context stop
	name     string
	from, to int
	note     string
	line     int
}

func (s orderStop) cite() string { return cite(s.base, s.name, s.from, s.to) }

// cite is a place as an order file writes it (wire.OrderStop).
func cite(base bool, name string, from, to int) string {
	s := name + ":" + strconv.Itoa(from)
	if to != from {
		s += "-" + strconv.Itoa(to)
	}
	if base {
		s = wire.SideBase + ":" + s
	}
	return s
}

// orderHunk is one line hunk of the document: its item (index in
// callOrder.items, the rank), the names of its files, and its changed lines (1-based,
// inclusive; to < from for none) on each side; at is the new line the
// removed rows are drawn above.
type orderHunk struct {
	item              int
	newName, baseName string
	nf, nt, bf, bt    int
	at                int
}

// orderIndex is a document's hunks, by item and by file name and side.
type orderIndex struct {
	co     *callOrder
	hunks  []orderHunk
	byItem [][]int
	newOf  map[string][]int
	baseOf map[string][]int
	// whole says, per item, what it changes that no line names ("whole
	// file", "no lines"), "" when every change is in line hunks
	whole []string
	// baseLines is the number of lines of each base file, by name;
	// newLines of each file as the review read it (its new side): the one
	// line coordinate of an order's stops in the review's files, as places
	// prints them (the pane maps it to the buffer: reviewcomp LiveLine)
	baseLines, newLines map[string]int
}

// nameOf is the workspace name of review path p (names, as itemsByName).
func nameOf(names map[string]reviewName, p string) string {
	if r, ok := names[p]; ok && r.err == nil {
		return r.name
	}
	return p
}

// newOrderIndex indexes the hunks of co's document. Off the UI goroutine.
func newOrderIndex(co *callOrder, names map[string]reviewName) *orderIndex {
	items := co.items() // the rank's order in every layout (layout.go)
	x := &orderIndex{co: co, byItem: make([][]int, len(items)), newOf: map[string][]int{}, baseOf: map[string][]int{}, whole: make([]string, len(items)), baseLines: map[string]int{}, newLines: map[string]int{}}
	for i, it := range items {
		if p, text, ok := it.BaseFile(); ok {
			if n := nameOf(names, p); x.baseLines[n] == 0 {
				x.baseLines[n] = bytetext.New(text).Lines()
			}
		}
		if p, text, ok := it.NewFile(); ok {
			if n := nameOf(names, p); x.newLines[n] == 0 {
				x.newLines[n] = bytetext.New(text).Lines()
			}
		}
		nn, bn := "", ""
		if it.NewPath != "" {
			nn = nameOf(names, it.NewPath)
		}
		if it.OldPath != "" {
			bn = nameOf(names, it.OldPath)
		}
		lines := false
		for _, e := range it.Excerpts {
			for _, pt := range e.Parts {
				if !pt.Lines {
					x.whole[i] = reviewdoc.PartPlace(pt)
					if slices.Contains(it.Tags, reviewdoc.TagBinary) {
						x.whole[i] = reviewdoc.TagBinary
					}
					continue
				}
				lines = true
				oldN, newN := bytetext.New(pt.Old).Lines(), bytetext.New(pt.New).Lines()
				hk := orderHunk{item: i, newName: nn, baseName: bn,
					nf: pt.TargetLine + 1, nt: pt.TargetLine + newN,
					bf: pt.BaseLine + 1, bt: pt.BaseLine + oldN,
					at: pt.TargetLine + 1}
				if nn == "" {
					hk.nf, hk.nt = 1, 0
				}
				if bn == "" {
					hk.bf, hk.bt = 1, 0
				}
				k := len(x.hunks)
				x.hunks = append(x.hunks, hk)
				x.byItem[i] = append(x.byItem[i], k)
				if hk.nt >= hk.nf {
					x.newOf[nn] = append(x.newOf[nn], k)
				}
				if hk.bt >= hk.bf {
					x.baseOf[bn] = append(x.baseOf[bn], k)
				}
			}
		}
		if !lines && x.whole[i] == "" {
			x.whole[i] = "no lines"
			if len(it.Excerpts) > 0 {
				x.whole[i] = it.Excerpts[0].Kind.String() // "delete", "mode", "rename"...
			}
		}
	}
	return x
}

// hits is the hunks a stop names a changed line of.
func (x *orderIndex) hits(s orderStop) []int {
	var out []int
	if s.context {
		return nil
	}
	if s.base {
		for _, k := range x.baseOf[s.name] {
			if h := x.hunks[k]; h.bf <= s.to && s.from <= h.bt {
				out = append(out, k)
			}
		}
		return out
	}
	for _, k := range x.newOf[s.name] {
		if h := x.hunks[k]; h.nf <= s.to && s.from <= h.nt {
			out = append(out, k)
		}
	}
	return out
}

// refusal is why base-side stop s (number n, from 1) names no removed
// line: what its file does change, so that the agent can fix it. (A stop
// on the files' side with no changed line is a context stop.)
func (x *orderIndex) refusal(n int, s orderStop) string {
	what := fmt.Sprintf("stop %d (%s)", n, display.SafeLine(s.cite()))
	if s.line > 0 {
		what = fmt.Sprintf("line %d: %s", s.line, what)
	}
	spans := func(ks []int, base bool) string {
		var rs []string
		for i, k := range ks {
			if i == 8 {
				rs = append(rs, fmt.Sprintf("and %d more", len(ks)-i))
				break
			}
			h := x.hunks[k]
			f, t := h.nf, h.nt
			if base {
				f, t = h.bf, h.bt
			}
			r := strconv.Itoa(f)
			if t != f {
				r += "-" + strconv.Itoa(t)
			}
			rs = append(rs, r)
		}
		return strings.Join(rs, ", ")
	}
	name := display.SafeLine(s.name)
	nw, bs := x.newOf[s.name], x.baseOf[s.name]
	switch {
	case len(bs) > 0:
		return fmt.Sprintf("%s: no removed line there; base:%s removes %s", what, name, spans(bs, true))
	case len(nw) > 0:
		return fmt.Sprintf("%s: %s removes no lines; it changes %s (cite those without base:)", what, name, spans(nw, false))
	}
	return fmt.Sprintf("%s: %s is not in the review, or has no removed lines (kgz review places lists what is)", what, name)
}

// orderPlace is one place of the walk: a stop (stop, its index in the
// list) or, after them, changed lines no stop covers (stop -1). from is 0
// for an item with no lines to name (what says why). items are the review
// items the place is in, in the document's order. id names the place
// across loads.
type orderPlace struct {
	id       string
	stop     int
	context  bool
	path     string // a context stop's path as sent
	base     bool
	name     string
	from, to int
	anchor   int // 1-based new line removed rows are drawn above (orderHunk.at)
	what     string
	note     string
	items    []reviewdoc.ContentID
}

func (p *orderPlace) cite() string {
	if p.from == 0 {
		return p.name + " (" + p.what + ")"
	}
	return cite(p.base, p.name, p.from, p.to)
}

// orderWalk is the walk over one load's document: its stops still on
// changed lines (places[:nstops]), then what no stop covers, in the call
// order. Immutable once made.
type orderWalk struct {
	spec     *agentOrder
	co       *callOrder
	places   []orderPlace
	nstops   int
	contexts int // context stops among the stops
	dropped  int // stops of the list no longer on changed lines
	at       map[string]int
}

// deriveWalk is spec's walk over x's document. Off the UI goroutine.
func deriveWalk(spec *agentOrder, x *orderIndex) *orderWalk {
	wk := &orderWalk{spec: spec, co: x.co, at: map[string]int{}}
	items := x.co.items()
	// what the stops cover, per name and side
	newCov, baseCov := map[string][][2]int{}, map[string][][2]int{}
	for k, s := range spec.stops {
		if s.context {
			p := orderPlace{id: "s" + strconv.Itoa(k), stop: k, context: true, path: s.path, name: s.name, from: s.from, to: s.to, note: s.note}
			for _, h := range x.newOf[s.name] { // a file of the review: its lines are the review's (reviewLines)
				if c := items[x.hunks[h].item].Content; !slices.Contains(p.items, c) {
					p.items = append(p.items, c)
				}
			}
			wk.places = append(wk.places, p)
			wk.contexts++
			continue
		}
		hs := x.hits(s)
		if len(hs) == 0 {
			wk.dropped++
			continue
		}
		p := orderPlace{id: "s" + strconv.Itoa(k), stop: k, base: s.base, name: s.name, from: s.from, to: s.to, note: s.note}
		bestBF := 0
		for _, h := range hs {
			hk := x.hunks[h]
			if s.base && hk.newName != "" && (p.anchor == 0 || hk.bf < bestBF) {
				p.anchor, bestBF = hk.at, hk.bf
			}
			if c := items[hk.item].Content; !slices.Contains(p.items, c) {
				p.items = append(p.items, c)
			}
		}
		wk.places = append(wk.places, p)
		if s.base {
			baseCov[s.name] = append(baseCov[s.name], [2]int{s.from, s.to})
		} else {
			newCov[s.name] = append(newCov[s.name], [2]int{s.from, s.to})
		}
	}
	wk.nstops = len(wk.places)
	// the rest, item by item in the call order
	idx := make(map[reviewdoc.ContentID]int, len(items))
	for i, it := range items {
		idx[it.Content] = i
	}
	for j, c := range x.co.seq {
		i, ok := idx[c]
		if !ok {
			continue
		}
		it := items[i]
		key := x.co.key[j]
		add := func(base bool, name string, f, t, anchor int, what string) {
			p := orderPlace{stop: -1, base: base, name: name, from: f, to: t, anchor: anchor, what: what, items: []reviewdoc.ContentID{it.Content}}
			side := "n"
			if base {
				side = "b"
			}
			p.id = "t" + key + "\x00" + side + strconv.Itoa(f)
			wk.places = append(wk.places, p)
		}
		for _, k := range x.byItem[i] {
			h := x.hunks[k]
			if h.bt >= h.bf && !rowsShown(newCov[h.newName], h) {
				anchor := 0
				if h.newName != "" {
					anchor = h.at
				}
				for _, r := range uncovered(h.bf, h.bt, baseCov[h.baseName]) {
					add(true, h.baseName, r[0], r[1], anchor, "")
				}
			}
			if h.nt >= h.nf {
				for _, r := range uncovered(h.nf, h.nt, newCov[h.newName]) {
					add(false, h.newName, r[0], r[1], 0, "")
				}
			}
		}
		if w := x.whole[i]; w != "" {
			add(false, itemName(x, i), 0, 0, 0, w)
		}
	}
	for i := range wk.places {
		wk.at[wk.places[i].id] = i
	}
	return wk
}

// itemName is the workspace name of item i's file (its new side, else its
// base).
func itemName(x *orderIndex, i int) string {
	for _, k := range x.byItem[i] {
		if h := x.hunks[k]; h.newName != "" {
			return h.newName
		} else if h.baseName != "" {
			return h.baseName
		}
	}
	it := x.co.items()[i]
	if it.NewPath != "" {
		return it.NewPath
	}
	return it.OldPath
}

// rowsShown says whether a stop on the files' side shows hunk h's removed
// rows: h adds lines (its rows are drawn directly above its first new line)
// and the stop's range holds that first new line.
func rowsShown(cov [][2]int, h orderHunk) bool {
	if h.newName == "" || h.nt < h.nf {
		return false
	}
	for _, r := range cov {
		if r[0] <= h.nf && h.nf <= r[1] {
			return true
		}
	}
	return false
}

// uncovered is the runs of lines f..t that no range of cov covers.
func uncovered(f, t int, cov [][2]int) [][2]int {
	out := [][2]int{{f, t}}
	for _, c := range cov {
		var next [][2]int
		for _, r := range out {
			if c[1] < r[0] || r[1] < c[0] {
				next = append(next, r)
				continue
			}
			if r[0] < c[0] {
				next = append(next, [2]int{r[0], c[0] - 1})
			}
			if c[1] < r[1] {
				next = append(next, [2]int{c[1] + 1, r[1]})
			}
		}
		out = next
	}
	return out
}

// maxUncovered is how many places the answer to kgz review order lists of
// those no stop covers, unless every one is asked for (ShowRequest.All):
// the count and the first few are the answer; places lists the rest.
const maxUncovered = 20

// maxOrderAnswer bounds the answer's bytes even when every place is asked
// for: it is one frame.
const maxOrderAnswer = wire.MaxFrame - 64<<10

// setText is the answer to kgz review order: what was set and what no
// stop covers.
func (wk *orderWalk) setText(all bool) string {
	return fmt.Sprintf("order set: %d stops, %d context\n", len(wk.spec.stops), wk.contexts) + wk.uncoveredText(all)
}

// uncoveredText says what no stop covers: the count and the places, the
// first maxUncovered of them unless all. What is left out is said in the
// count's line, so that the places under it paste back as stops as they
// are (the lines above the first become its note).
func (wk *orderWalk) uncoveredText(all bool) string {
	rest := wk.places[wk.nstops:]
	if len(rest) == 0 {
		return "every changed line is covered\n"
	}
	var b strings.Builder
	n := 0
	for ; n < len(rest); n++ {
		line := "  " + display.SafeLine(rest[n].cite()) + "\n"
		if !all && n == maxUncovered || b.Len()+len(line) > maxOrderAnswer {
			break
		}
		b.WriteString(line)
	}
	head := fmt.Sprintf("not covered (%d):\n", len(rest))
	switch {
	case n < len(rest) && !all:
		head = fmt.Sprintf("not covered (%d; first %d here, --all lists every one):\n", len(rest), n)
	case n < len(rest):
		head = fmt.Sprintf("not covered (%d; first %d here, one answer's worth; kgz review places lists every place):\n", len(rest), n)
	}
	return head + b.String()
}

// placesText is kgz review places: one line per side of each hunk of x's
// document, in the call order (a replacement is two: its removed lines,
// then its new lines): the place to cite, the item's declarations, the
// lines it adds and removes, and the section when it is not code. An item
// with no lines to name says so instead.
func placesText(x *orderIndex) string {
	items := x.co.items()
	idx := make(map[reviewdoc.ContentID]int, len(items))
	for i, it := range items {
		idx[it.Content] = i
	}
	// the call order, then what is out of it (the binary section, which
	// no walk visits) in rank order
	seq := slices.Clone(x.co.seq)
	for _, it := range items {
		if _, ok := x.co.at[it.Content]; !ok {
			seq = append(seq, it.Content)
		}
	}
	var b strings.Builder
	for _, c := range seq {
		i, ok := idx[c]
		if !ok {
			continue
		}
		it := items[i]
		decl := "-"
		if len(it.Decls) > 0 {
			decl = gounits.Place(it.Decls) // the item head's short name: a grouped const is its first name and a count
		}
		sec := ""
		if s := it.Section(); s != reviewdoc.SectionCode {
			sec = "\t" + strings.ToLower(s.String())
		}
		for _, k := range x.byItem[i] {
			h := x.hunks[k]
			if h.bt >= h.bf {
				fmt.Fprintf(&b, "%s\t%s\t+0 -%d%s\n", display.SafeLine(cite(true, h.baseName, h.bf, h.bt)), display.SafeLine(decl), h.bt-h.bf+1, sec)
			}
			if h.nt >= h.nf {
				fmt.Fprintf(&b, "%s\t%s\t+%d -0%s\n", display.SafeLine(cite(false, h.newName, h.nf, h.nt)), display.SafeLine(decl), h.nt-h.nf+1, sec)
			}
		}
		if w := x.whole[i]; w != "" {
			fmt.Fprintf(&b, "%s\t%s\t%s: not a stop%s\n", display.SafeLine(itemName(x, i)), display.SafeLine(decl), w, sec)
		}
	}
	return b.String()
}

// ---------------------------------------------------------------- the control's side

// orderIn is what an order is checked against, taken on the UI goroutine:
// the call order let in (its document) and the names of its paths; or why
// there is none.
func (w *Workspace) orderIn() (*callOrder, map[string]reviewName, error) {
	rv := &w.rv
	switch {
	case rv.off != "":
		return nil, nil, wire.Errorf(wire.CodeNotFound, "Review unavailable: %s", rv.off)
	case rv.order == nil || rv.order.doc == nil:
		return nil, nil, wire.Errorf(wire.CodeBusy, "the review is still being built: show it (kgz review) and ask again")
	}
	return rv.order, rv.names[rv.order.doc.Ledger], nil
}

// showPlaces answers kgz review places.
func (c *Control) showPlaces(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	info := wire.ViewInfo{ID: r.ID, Kind: wire.ShowReviewPlaces}
	var co *callOrder
	var names map[string]reviewName
	var why error
	if err := c.do(ctx, func(port.Host) error { co, names, why = c.w.orderIn(); return nil }); err != nil {
		return info, err
	}
	if why != nil {
		return info, why
	}
	text := placesText(newOrderIndex(co, names))
	err := wire.PageText(wire.ShowFrameMax(ctx, r), &info, text, wire.TextVersion(text), r.Page, r.Version)
	return info, err
}

// orderName is the workspace name of a stop's path. Off the UI goroutine:
// it may ask the disk; a file the change removed is named by its text.
func (w *Workspace) orderName(p string) (string, error) {
	n, err := w.rel(p)
	if err != nil && w.ids != nil {
		if t, ok := w.ids.Text(p); ok {
			return t, nil
		}
	}
	return n, err
}

// setOrder answers kgz review order: the order checked against the review
// let in and set, or refused whole; no parts clears it.
func (c *Control) setOrder(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	info := wire.ViewInfo{ID: r.ID, Kind: wire.ShowReviewOrder}
	if ps := wire.CheckOrder(r.Title, r.Tour); len(ps) > 0 {
		return info, wire.Errorf(wire.CodeBadRequest, "%s", ps.Error())
	}
	if len(r.Tour) == 0 {
		var co *callOrder
		var names map[string]reviewName
		var why error
		err := c.do(ctx, func(h port.Host) error {
			c.w.setAgentOrder(h, nil, nil)
			if r.All {
				co, names, why = c.w.orderIn()
			}
			return nil
		})
		info.Text = "order cleared\n"
		if err == nil && r.All && why == nil { // with no order, every place: what the walk now goes through
			info.Text += deriveWalk(&agentOrder{}, newOrderIndex(co, names)).uncoveredText(true)
		}
		return info, err
	}
	spec := &agentOrder{title: r.Title}
	var ps wire.OrderProblems
	for k, p := range r.Tour {
		n, err := c.w.orderName(p.Stop.Path)
		s := orderStop{base: p.Side == wire.SideBase, path: p.Stop.Path, name: n, from: p.Stop.Lines.From, to: p.Stop.Lines.To, note: p.Text, line: p.Line}
		if err != nil {
			what := fmt.Sprintf("stop %d (%s)", k+1, display.SafeLine(wire.OrderStop(p)))
			if p.Line > 0 {
				what = fmt.Sprintf("line %d: %s", p.Line, what)
			}
			ps = append(ps, what+": "+display.SafeLine(err.Error()))
		}
		spec.stops = append(spec.stops, s)
	}
	if len(ps) > 0 {
		return info, wire.Errorf(wire.CodeBadRequest, "%s", ps.Error())
	}
	// checked against the review let in; set only if it is still the one
	// let in (a load landing meanwhile: checked again)
	for range 3 {
		var co *callOrder
		var names map[string]reviewName
		var why error
		if err := c.do(ctx, func(port.Host) error { co, names, why = c.w.orderIn(); return nil }); err != nil {
			return info, err
		}
		if why != nil {
			return info, why
		}
		x := newOrderIndex(co, names)
		spec := &agentOrder{title: spec.title, stops: slices.Clone(spec.stops)}
		chk := c.checks()
		for k := range spec.stops {
			s := &spec.stops[k]
			s.context = false
			what := fmt.Sprintf("stop %d (%s)", k+1, display.SafeLine(s.cite()))
			if s.line > 0 {
				what = fmt.Sprintf("line %d: %s", s.line, what)
			}
			hit := len(x.hits(*s)) > 0
			if s.base {
				switch n, ok := x.baseLines[s.name]; {
				case !hit:
					ps = append(ps, x.refusal(k+1, *s)) // the base is not a file to show
				case ok && s.to > n:
					ps = append(ps, fmt.Sprintf("%s: the base file has %d lines", what, n))
				}
				continue
			}
			if n, ok := x.newLines[s.name]; ok {
				// a file of the review: its lines as the review read it,
				// whatever the buffer holds unsaved
				if s.to > n {
					ps = append(ps, fmt.Sprintf("%s: the file has %d line(s)", what, n))
					continue
				}
			} else if why := c.stopLines(ctx, chk, *s); why != "" {
				ps = append(ps, what+": "+display.SafeLine(why))
				continue
			}
			s.context = !hit
		}
		if len(ps) > 0 {
			return info, wire.Errorf(wire.CodeBadRequest, "%s", ps.Error())
		}
		wk := deriveWalk(spec, x)
		set := false
		if err := c.do(ctx, func(h port.Host) error {
			if c.w.rv.order == co {
				c.w.setAgentOrder(h, spec, wk)
				set = true
			}
			return nil
		}); err != nil {
			return info, err
		}
		if set {
			info.Text = wk.setText(r.All)
			return info, nil
		}
	}
	return info, wire.Errorf(wire.CodeBusy, "the review kept changing while the order was checked: ask again")
}

// stopLines says why stop s's file or lines are not there now, "" when
// they are, for a file the review has no text of (a context stop's): every
// line of the range in the file as it is (the buffer's text when it has
// unsaved edits, as kgz open counts and a context stop lands), none past
// its end. Off the UI goroutine: it may read the disk.
func (c *Control) stopLines(ctx context.Context, chk checks, s orderStop) string {
	res := chk.resolve(ctx, wire.Ref{Path: s.path, Lines: &wire.LineRange{From: s.from, To: s.to}})
	n := res.Total
	if res.Path != "" && (res.State == wire.Found || res.State == wire.OutOfRange || res.State == wire.Missing) {
		if _, docs := c.w.openDocs(); docs[res.Path] != nil && docs[res.Path].Modified() {
			t := docs[res.Path].Buf.Snapshot().Text()
			n = t.LineCount()
			if t.LineCount() > 1 && t.LineStart(t.LineCount()-1) == t.Len() {
				n-- // no line after the last line break
			}
			res.State = wire.Found
		} else if res.State == wire.Found && n > 0 && endsInBreak(c.w.cfg.Root, s.path) {
			n-- // resolve counts the empty line after a final break (countLines)
		}
	}
	switch {
	case res.State != wire.Found:
		return res.Detail
	case s.to > n:
		return fmt.Sprintf("the file has %d line(s)", n)
	}
	return ""
}

// endsInBreak says whether file p (relative to root, or absolute) is empty
// or ends in a line break: then it has no line after the last break.
// Reads the disk.
func endsInBreak(root, p string) bool {
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	f, err := diskguard.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	if fi.Size() == 0 {
		return true
	}
	var b [1]byte
	_, err = f.ReadAt(b[:], fi.Size()-1)
	return err == nil && b[0] == '\n'
}

// setAgentOrder sets the order (nil clears it) and its walk over the call
// order let in; the walk starts over. UI goroutine.
func (w *Workspace) setAgentOrder(h port.Host, spec *agentOrder, wk *orderWalk) {
	w.rv.agent, w.rv.agentWalk, w.rv.agentAt = spec, wk, ""
	w.cancelLandWait()
	w.clearHere()
	w.syncOrderList()
	if spec == nil {
		w.say("Agent order cleared")
	} else {
		w.say("Agent order: %s — %s walks it", plural(len(spec.stops), "stop"), w.keyName(CmdCallNext))
	}
	h.Invalidate()
}

// orderAgain makes the order's walk over the call order let in now, off
// the UI goroutine, when it is over another; the stops no longer on
// changed lines are said once, when their count changes. UI goroutine.
func (w *Workspace) orderAgain() {
	spec, co := w.rv.agent, w.rv.order
	if spec == nil || co == nil || co.doc == nil || w.rv.agentWalk != nil && w.rv.agentWalk.co == co {
		return
	}
	names := w.rv.names[co.doc.Ledger]
	w.spawn("agent order", func() {
		wk := deriveWalk(spec, newOrderIndex(co, names))
		w.post(func(h port.Host) {
			if w.rv.agent != spec || w.rv.order != co {
				return // set again, or another load let in (which asks again)
			}
			prev := w.rv.agentWalk
			w.rv.agentWalk = wk
			w.syncOrderList()
			if wk.dropped > 0 && (prev == nil || prev.dropped != wk.dropped) {
				w.say("Agent order: %d of %s no longer on changed lines (now not ordered)", wk.dropped, plural(len(spec.stops), "stop"))
			}
			h.Invalidate()
		})
	})
}

// ---------------------------------------------------------------- the walk

type landOutcome uint8

const (
	landNone landOutcome = iota
	landHidden
	landWait
	landOK
)

func (w *Workspace) cancelLandWait() {
	if w.rv.code.landAfter == nil {
		return
	}
	w.rv.code.landAfter = nil
	if strings.HasSuffix(w.msg, " · loading…") {
		w.msg = ""
	}
}

// agentStep is callStep while an order is set: the next (or previous)
// place of the walk from the one it last landed on. A place the pane does
// not show (hidden section or not shown) is skipped, and the status says
// how many and why. At either end it stops and says so.
func (w *Workspace) agentStep(h port.Host, wk *orderWalk, fwd bool) {
	n := len(wk.places)
	k, ok := wk.at[w.rv.agentAt]
	if !ok {
		k = wk.resume(w.rv.agentAt, fwd)
	}
	step := 1
	if !fwd {
		step = -1
	}
	hidden, other := 0, 0
	for k += step; k >= 0 && k < n; k += step {
		p := &wk.places[k]
		out, msg := w.landPlace(h, p, placeMsg(wk, k)+skippedNote(hidden, other))
		switch out {
		case landHidden:
			hidden++
			continue
		case landNone:
			other++
			continue
		}
		old := w.rv.agentAt
		w.rv.agentAt = p.id
		w.syncOrderMark(old, p.id)
		w.say("%s", msg)
		return
	}
	w.say("No more stops in the agent order%s", skippedNote(hidden, other))
}

func placeMsg(wk *orderWalk, k int) string {
	p := &wk.places[k]
	if p.stop >= 0 {
		kind := ""
		if p.context {
			kind = "context "
		}
		msg := fmt.Sprintf("%d/%d %s%s", k+1, wk.nstops, kind, display.SafeLine(p.cite()))
		if p.note != "" {
			msg += " " + display.SafeLine(p.note)
		}
		return msg
	}
	return fmt.Sprintf("not ordered %d/%d %s", k-wk.nstops+1, len(wk.places)-wk.nstops, display.SafeLine(p.cite()))
}

func skippedNote(hidden, other int) string {
	switch {
	case hidden > 0 && other > 0:
		return fmt.Sprintf(" · %d skipped (%d hidden section, %d not shown)", hidden+other, hidden, other)
	case hidden > 0:
		return fmt.Sprintf(" · %d skipped (hidden section)", hidden)
	case other > 0:
		return fmt.Sprintf(" · %d skipped (not shown)", other)
	default:
		return ""
	}
}

// resume is the place before which (forward) or after which (back) a walk
// goes on from id, which it does not have: a stop dropped since (from the
// stops after it in the list), a place of the rest gone (the rest from its
// start), or nothing landed yet (from either end).
func (wk *orderWalk) resume(id string, fwd bool) int {
	n := len(wk.places)
	switch {
	case id == "":
		if fwd {
			return -1
		}
		return n
	case strings.HasPrefix(id, "s"):
		j, _ := strconv.Atoi(id[1:])
		k := sort.Search(wk.nstops, func(i int) bool { return wk.places[i].stop > j })
		if fwd {
			return k - 1
		}
		return k
	}
	if fwd {
		return wk.nstops - 1
	}
	return wk.nstops
}

// landPlace puts the caret on the first line of p the pane shows, by the
// one reveal rule of a jump (Editor.Jump): on the files' side the line
// itself, on the base side the line its removed rows are drawn above
// (waiting for the file's diff if not yet known, or landing on the mapped
// anchor line when no removed rows overlap). Folded items land on their
// heading. Returns the outcome and formatted status message.
func (w *Workspace) landPlace(h port.Host, p *orderPlace, msg string) (landOutcome, string) {
	if p.context {
		w.landContext(h, p)
		return landOK, msg
	}
	if w.rv.code.src == nil || w.rv.shown == nil {
		return landNone, ""
	}
	w.cancelLandWait() // this landing is the latest
	// its items of sections shown (hidesections.go), before any opens
	unsaved := w.unsavedHidden()
	var in []reviewdoc.ContentID
	anyHidden := false
	for _, c := range p.items {
		it, ok := w.rv.shown.Item(c)
		if !ok {
			continue
		}
		if w.rv.hide != 0 && w.hidden(it, unsaved) {
			anyHidden = true
			continue
		}
		in = append(in, c)
	}
	if len(in) == 0 {
		if anyHidden {
			return landHidden, ""
		}
		return landNone, ""
	}
	if !w.focusIs(kindReview) || !w.reviewShown() {
		w.toReview(h) // back from a context stop's file, the Order list, or a tab over the review: the review, with the keys
	}
	opening := false
	for _, c := range in { // a folded file of its items opens first (piece 10)
		if !w.openFileOf(c) {
			opening = true
		}
	}
	wait := func(wake bool) (landOutcome, string) {
		w.clearHere()
		fn := func(h port.Host) { w.landPlaceDeferred(h, p, msg) }
		if wake {
			w.landLater(fn)
		} else {
			w.rv.code.landAfter = fn
		}
		return landWait, msg + " · loading…"
	}
	if opening || w.codeBuilding() { // landed on once the list shows it
		return wait(true)
	}
	if reading, dirty := w.placeWaiting(in); reading || dirty {
		return wait(dirty) // dirty waits for next frame's patchLanded; in-flight read wakes when it lands
	}
	snap := w.rv.code.src.Current()
	var shown []reviewdoc.ContentID
	for _, c := range in {
		if _, ok := snap.Head(c); ok {
			shown = append(shown, c)
		}
	}
	if len(shown) == 0 {
		return landNone, ""
	}
	l := w.reviewCode()
	if l == nil {
		return landNone, ""
	}
	best, bestLine := view.ItemID(0), -1
	bestKey, bestFrom, bestTo := 0, 0, 0
	var bestDoc *view.Document
	var bestBlock uint64
	var lit, copySpans [][2]int
	anchorID, anchorLine, anchorFar, anchorWhy := view.ItemID(0), -1, -1, ""
	copyID, copyRow := view.ItemID(0), -1
	diffWaiting, anyFolded, anyUnfolded := false, false, false
	recordAnchor := func(id view.ItemID, bs *buffer.Snapshot, win view.Window, reviewLine int) {
		if a, far, ok := snap.LiveLine(id, bs, reviewLine); ok {
			clamped := max(win.First, min(a, win.Last))
			if anchorLine < 0 || far < anchorFar {
				anchorID, anchorLine, anchorFar = id, clamped, far
			}
		}
	}
	for _, c := range shown {
		for _, id := range snap.Texts(c) {
			i, ok := snap.Index(id)
			if !ok {
				continue
			}
			x := snap.Item(i)
			if x.Kind != view.TextWindow || x.Text == nil {
				continue
			}
			if x.Folded {
				anyFolded = true
				continue
			}
			anyUnfolded = true
			if p.from == 0 {
				continue
			}
			if x.Text.Doc == nil && x.Text.EnsureDoc != nil {
				x.Text.EnsureDoc()
			}
			if x.Text.Doc == nil || x.Text.Window == nil {
				if known, _ := w.rv.code.src.DiffKnown(x.ID, nil); !known {
					diffWaiting = true
					continue
				}
				if x.Text.Doc != nil {
					if row, spans, ok := snap.CopyStopRow(x.ID, p.base, p.from, p.to); ok {
						if copyID == 0 {
							copyID, copyRow = x.ID, row
						}
						copySpans = append(copySpans, spans...)
					}
				}
				continue
			}
			bs := x.Text.Doc.Buf.Snapshot()
			hasBase := false
			if p.base {
				var known bool
				known, hasBase = w.rv.code.src.DiffKnown(x.ID, bs)
				if !known {
					diffWaiting = true
					continue
				}
				if hasBase && w.rv.code.src.OpenRemovedBase(x.ID, bs, p.from, p.to) {
					l.Rewindow()
				}
			}
			win, ok := x.Text.Window(bs)
			if !ok || win.Hide {
				continue
			}
			if p.base {
				for _, b := range win.Blocks {
					if b.Note || b.BaseLine < 0 {
						continue
					}
					lo, hi := b.BaseLine+1, b.BaseLine+len(b.Lines)
					if lo <= p.to && p.from <= hi {
						if !hasBase {
							anchorWhy = "removed lines not lit"
							continue
						}
						key, end := max(lo, p.from), min(hi, p.to)
						if bestDoc == nil || x.Text.Doc == bestDoc {
							lit = append(lit, [2]int{key, end})
						}
						if bestLine < 0 || key < bestKey {
							best, bestLine, bestKey, bestFrom, bestDoc, bestBlock = x.ID, b.Line, key, key-b.BaseLine-1, x.Text.Doc, b.Key
						}
					}
				}
				if p.anchor > 0 {
					recordAnchor(x.ID, bs, win, p.anchor-1)
					if anchorWhy == "" {
						anchorWhy = "removed lines not shown"
					}
				}
			} else if unsavedTouchesRange(x.Text.Doc, bs, p.from, p.to) {
				recordAnchor(x.ID, bs, win, p.from-1)
				anchorWhy = "unsaved edits"
			} else if a, _, ok := snap.LiveLine(x.ID, bs, p.from-1); ok {
				// the stop's lines are the review's: where they are in the
				// buffer now, with any unsaved edits outside the stop
				b, _, _ := snap.LiveLine(x.ID, bs, p.to-1)
				if lo, hi := max(a, win.First), min(b, win.Last); lo <= hi {
					rlo := min(p.to, p.from+(lo-a))
					rhi := max(rlo, p.to-(b-hi))
					if bestDoc == nil || x.Text.Doc == bestDoc {
						lit = append(lit, [2]int{rlo, rhi})
					}
					if bestLine < 0 || lo < bestKey {
						best, bestLine, bestKey, bestFrom, bestTo, bestDoc, bestBlock = x.ID, lo, lo, a+1, b+1, x.Text.Doc, 0
					}
				}
			}
		}
	}
	if diffWaiting {
		return wait(len(w.rv.code.tinted) > 0 || w.rv.code.dirty)
	}
	jumpLine := func(id view.ItemID, line int) int {
		i, _ := snap.Index(id)
		bs := snap.Item(i).Text.Doc.Buf.Snapshot()
		t := bs.Text()
		line = min(line, t.LineCount()-1)
		at := t.LineStart(line)
		l.FocusItem(paneHost{h}, id)
		if ed := l.EditorOf(id); ed != nil {
			ed.Jump(paneHost{h}, at, at)
		}
		return line
	}
	rewriteCite := func(spans [][2]int) {
		if msg == "" {
			return
		}
		if c := formatCite(p.base, p.name, spans); c != "" && c != p.cite() {
			msg = strings.Replace(msg, display.SafeLine(p.cite()), display.SafeLine(c), 1)
		}
	}
	if bestLine < 0 {
		w.clearHere()
		if copyID != 0 {
			rewriteCite(copySpans)
			jumpLine(copyID, copyRow)
			w.wakeUp()
			return landOK, msg + " · read-only copy (not lit)"
		}
		if anchorLine >= 0 {
			line := jumpLine(anchorID, anchorLine)
			w.wakeUp()
			return landOK, fmt.Sprintf("%s · at anchor line %d (%s)", msg, line+1, anchorWhy)
		}
		if !w.landItem(h, shown[0]) {
			return landNone, ""
		}
		if anyFolded && !anyUnfolded {
			return landOK, msg + " · folded"
		}
		if p.from == 0 {
			return landOK, msg
		}
		return landOK, msg + " · lines not shown"
	}
	jumpLine(best, bestLine)
	if p.base && bestBlock != 0 {
		l.RevealBlockRow(best, bestBlock, bestFrom)
	}
	rewriteCite(lit)
	w.stopHere(p, bestDoc, bestBlock, bestFrom, bestTo)
	w.wakeUp()
	if anyFolded {
		return landOK, msg + " · part folded"
	}
	return landOK, msg
}

// unsavedTouchesRange reports whether unsaved edits since doc.SavedRev()
// touch review lines [from, to] (1-based).
func unsavedTouchesRange(doc *view.Document, bs *buffer.Snapshot, from, to int) bool {
	savedRev := doc.SavedRev()
	if bs.Rev() == savedRev {
		return false
	}
	cs, err1 := bs.ChangesSince(savedRev)
	savedSnap, err2 := doc.Buf.SnapshotAt(savedRev)
	if err1 != nil || err2 != nil {
		return true // edits we cannot place: the anchor, never a guessed tint
	}
	st := savedSnap.Text()
	if from > st.LineCount() {
		return true
	}
	sFrom := st.LineStart(from - 1)
	sTo := st.Len()
	if to < st.LineCount() {
		sTo = st.LineStart(to)
	}
	for _, r := range cs.Edits() {
		// A deletion ending exactly at from's start joins from into the line above: it touches.
		if (r.End > sFrom || (r.End == sFrom && r.Start < r.End)) && r.Start < sTo {
			return true
		}
	}
	return false
}

func formatCite(base bool, name string, spans [][2]int) string {
	if len(spans) == 0 {
		return ""
	}
	slices.SortFunc(spans, func(a, b [2]int) int {
		return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]))
	})
	var b strings.Builder
	if base {
		b.WriteString(wire.SideBase + ":")
	}
	b.WriteString(name)
	b.WriteByte(':')
	cur, wrote := spans[0], false
	for i := 1; i <= len(spans); i++ {
		if i < len(spans) && spans[i][0] <= cur[1]+1 {
			cur[1] = max(cur[1], spans[i][1])
			continue
		}
		if wrote {
			b.WriteByte(',')
		}
		wrote = true
		fmt.Fprintf(&b, "%d", cur[0])
		if cur[1] != cur[0] {
			fmt.Fprintf(&b, "-%d", cur[1])
		}
		if i < len(spans) {
			cur = spans[i]
		}
	}
	return b.String()
}

// placeWaiting reports whether any file of items in currently has a buffer read
// in flight (reading) or a landed read waiting for patchLanded (dirty).
func (w *Workspace) placeWaiting(in []reviewdoc.ContentID) (reading, dirty bool) {
	cv := &w.rv.code
	if cv.bufs == nil || w.rv.shown == nil {
		return false, false
	}
	for _, c := range in {
		it, ok := w.rv.shown.Item(c)
		if !ok {
			continue
		}
		name := it.Header.Title
		if cv.bufs.waiting[name] {
			reading = true
		}
		if cv.dirty && (cv.bufs.unnamed || slices.Contains(cv.bufs.sweepAfter, name)) {
			dirty = true
		}
	}
	return reading, dirty
}

// landPlaceDeferred runs a deferred landPlace from landPending, saying so if
// the place became hidden or left the review while the build or read ran.
func (w *Workspace) landPlaceDeferred(h port.Host, p *orderPlace, msg string) {
	if w.rv.shown == nil {
		return
	}
	out, outMsg := w.landPlace(h, p, msg)
	switch out {
	case landNone, landHidden:
		w.say("Stop hidden or gone")
	case landWait:
	default:
		if msg != "" {
			w.say("%s", outMsg)
		}
	}
}

// landContext shows a context stop: its file in the file pane with the
// keys, the caret on its first line (an agent's Open, showLines, with no
// selection), its lines highlighted. The file is read off the UI goroutine
// if it is not open (openThen); a file gone since says so.
func (w *Workspace) landContext(h port.Host, p *orderPlace) {
	w.cancelLandWait()
	w.clearHere()
	w.openThen(h, p.name, func(h port.Host, t *tab, err error) {
		if err != nil {
			w.say("Context stop %s: %v", display.SafeLine(p.cite()), err)
			return
		}
		w.showLines(h, t, nil)
		from, to := w.reviewLines(p)
		a, _ := lineSpan(t, wire.LineRange{From: from, To: from})
		t.ed.Jump(paneHost{h}, a, a)
		w.stopHere(p, nil, 0, from, to)
		h.Invalidate()
	})
}

// reviewLines is where context place p's lines are in its file's buffer
// now (1-based, inclusive): in a file of the review its lines are the
// review's, mapped as the pane maps them (reviewcomp LiveLine) through the
// live excerpt of it with a part nearest; elsewhere, or with none live,
// they are the file's as it is.
func (w *Workspace) reviewLines(p *orderPlace) (from, to int) {
	from, to = p.from, p.to
	if w.rv.code.src == nil || len(p.items) == 0 {
		return from, to
	}
	snap := w.rv.code.src.Current()
	near := -1
	for _, c := range p.items {
		for _, id := range snap.Texts(c) {
			i, ok := snap.Index(id)
			if !ok {
				continue
			}
			x := snap.Item(i)
			if x.Text == nil || x.Text.Doc == nil {
				continue
			}
			bs := x.Text.Doc.Buf.Snapshot()
			if a, far, ok := snap.LiveLine(id, bs, p.from-1); ok && (near < 0 || far < near) {
				b, _, _ := snap.LiveLine(id, bs, p.to-1)
				from, to, near = a+1, b+1, far
			}
		}
	}
	return from, to
}

// stopMark is the place the walk is on, highlighted while the person does
// nothing else: its file's workspace name, its 1-based inclusive buffer lines
// (or 0-based half-open base lines [from, to) when doc != nil), and the key
// count (w.keys) when it was set.
type stopMark struct {
	name     string
	doc      *view.Document // non-nil for a base-side stop on removed rows
	block    uint64         // RowBlock.Key for a base-side stop
	from, to int
	keys     uint64
	tab      *vtab // the tab with the keys when it was set
}

func (w *Workspace) clearHere() {
	hadBlock := w.rv.here != nil && w.rv.here.doc != nil
	w.rv.here = nil
	if hadBlock {
		if l := w.reviewCode(); l != nil {
			l.Rewindow()
		}
	}
}

// stopHere highlights p, the place the walk just landed on, at buffer lines
// from..to (1-based) or base lines [p.from-1, p.to) (0-based) on removed
// blocks of doc, while the tab that has the keys now keeps them.
func (w *Workspace) stopHere(p *orderPlace, doc *view.Document, block uint64, from, to int) {
	w.clearHere()
	if p.base {
		if doc != nil && block != 0 && p.from > 0 && p.to >= p.from {
			w.rv.here = &stopMark{name: p.name, doc: doc, block: block, from: p.from - 1, to: p.to, keys: w.keys, tab: w.focusedTab()}
			if l := w.reviewCode(); l != nil {
				l.Rewindow()
			}
		}
		return
	}
	if from > 0 {
		w.rv.here = &stopMark{name: p.name, from: from, to: to, keys: w.keys, tab: w.focusedTab()}
	}
}

// hereBlockHighlight returns the 0-based row range [from, to) to highlight in
// a removed block starting at 0-based baseLine with rows lines on doc for an
// active base-side stop.
func (w *Workspace) hereBlockHighlight(doc *view.Document, baseLine, rows int) [2]int {
	m := w.rv.here
	if m == nil || m.doc == nil || m.doc != doc || m.keys != w.keys || baseLine < 0 || rows <= 0 {
		return [2]int{}
	}
	lo, hi := max(baseLine, m.from), min(baseLine+rows, m.to)
	if lo >= hi {
		return [2]int{}
	}
	return [2]int{lo - baseLine, hi - baseLine}
}

// hereLapsed ends the walk's highlight once the person did something else:
// a key (w.keys), or another tab took the keys (a Show, a command, a
// click). Asked at every event and frame (poll); a press ends it in Event.
func (w *Workspace) hereLapsed() {
	if m := w.rv.here; m != nil && (m.keys != w.keys || m.tab != w.focusedTab()) {
		w.clearHere()
	}
}

// hereSpan is the highlight of the walk's place in t's text snap, if it is
// there and the person has pressed no key since (fileDecor).
func (w *Workspace) hereSpan(t *tab, snap *buffer.Snapshot, from, to int) (decor.Span, bool) {
	m := w.rv.here
	if m == nil || m.doc != nil || m.name != t.path || m.keys != w.keys {
		return decor.Span{}, false
	}
	txt := snap.Text()
	n := txt.LineCount()
	if m.from > n {
		return decor.Span{}, false
	}
	a := txt.LineStart(m.from - 1)
	b := txt.Len()
	if m.to < n {
		b = txt.LineStart(m.to)
	}
	if b < from || a > to {
		return decor.Span{}, false
	}
	return decor.Span{From: a, To: b, Bg: w.th.Tints.Find}, true
}
