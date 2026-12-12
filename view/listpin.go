package view

import "github.com/somefunprojects/kaagaz/port"

// The pinned headers (DECISIONS "Pinned header"): while the top row of the
// view is in a group of items whose header row has scrolled off the top (a
// review's file), that header is painted a second time at the top, over the
// rows there; under it, the head of the card the row below it is in (a
// review item's heading), when that head has scrolled up past it. Paint
// only: no row is added, hidden or moved, and the heights and the scroll
// are the List's as they are. The next card's first row pushes the card's
// pin up and out as it arrives; the next group's first row pushes both.
//
// What they cover is the pins', as the file tab's sticky band is
// (sticky.go): an item's editor under them is told how much of its top is
// covered (Editor.cover), so its rows there are not painted, not whole and
// no point of its text; a header row under them has no target there. A
// press on them is their own (headPress); reveals keep their target below
// them (pinRes).

// Pinning is a snapshot whose items are grouped under header rows that pin.
// PinHead is the index of the header row heading item i's group (a header
// heads itself); ok false for an item of no group (a section's row, a
// banner). PinCard is the index of the head of the card item i is in, in
// its group (a head heads itself); ok false for none. The List asks them of
// the rows at the top of a frame and of a reveal's target only: they must
// not walk the items.
type Pinning interface {
	PinHead(i int) (head int, ok bool)
	PinCard(i int) (head int, ok bool)
}

// listPin is a header the latest frame painted pinned: item id, in r (view
// coordinates: the part of it not under another pin), its cells' targets
// l.hits[from:to]. ok false: none.
type listPin struct {
	ok       bool
	id       ItemID
	r        port.Rect
	y        float32 // the header's top as painted (above r when pushed)
	from, to int
}

// pinning is the frame's pins while it paints. The group's: the head (index
// hi) of the group the top row is in, hh its height, bot where it ends: hh,
// or the top of the first row of another group above that (the push). The
// card's, under it: the head ci (ID cid) of the card of the row at hh, ch
// its height, cbot where it ends: hh+ch, or the top of the first row of
// another card above that.
type pinning struct {
	pn       Pinning
	hi       int
	hh, bot  float32
	open     bool // rows of the group are still being met (bot may yet shrink)
	card     int8 // the card's pin: 0 not yet asked, 1 open, 2 closed, -1 none
	ci       int
	cid      ItemID
	ch, cbot float32
	maxH     float32 // the most both may take (pinMax)
	l        *List
}

// pinFor is the pin of a frame whose top item is ai (first, scrolled in by
// in): none when the snapshot does not pin, the item is in no group, its
// head is the top row and whole, or the head is taller than pinMax.
func (l *List) pinFor(ai int, first Item) (p pinning, ok bool) {
	pn, is := l.snap.(Pinning)
	if !is || first.Folded {
		return p, false
	}
	hi, has := pn.PinHead(ai)
	if !has || hi > ai || hi == ai && l.inner(first) <= 0 {
		return p, false
	}
	hh, ok := l.headH(hi)
	maxH := l.pinMax()
	if !ok || hh > maxH {
		return p, false
	}
	return pinning{pn: pn, hi: hi, hh: hh, bot: hh, open: true, maxH: maxH, l: l}, true
}

// pinMax is the most of the view the pins may take: a third of it, as the
// file tab's one-row band takes at most a third of its shortest pane
// (minRows). A head wrapped taller at a narrow width does not pin.
func (l *List) pinMax() float32 { return l.size.Y / minRows }

// headH is the painted height of header item i, laid out; false for one
// that is not a header shown.
func (l *List) headH(i int) (float32, bool) {
	head := l.snap.Item(i)
	if head.Kind != Header || head.Head == nil || head.Folded || head.Head.Folded { // folded: no body to head
		return 0, false
	}
	l.layHead(head)
	hh := float32(l.height(head).Px())
	return hh, hh > 0
}

// meet tells the pins of item i (it, painted from y, h high): a row of
// another card ends the card's pin where it begins, of another group both.
// It reports how far from the view's top the pins cover i's rows (0: none
// of them), a bound that holds whatever rows come after.
func (p *pinning) meet(i int, it Item, y, h float32) (cover float32) {
	if p.open {
		switch hd, ok := p.pn.PinHead(i); {
		case y >= p.hh:
			p.open = false
		case ok && hd == p.hi:
			cover = p.hh
		default: // another group's row: both end where it begins
			p.bot, p.open = max(0, min(p.bot, y)), false
			if p.card == 1 {
				p.cbot, p.card = max(0, min(p.cbot, y)), 2
			}
			if p.card == 0 {
				p.card = -1
			}
			return 0
		}
	}
	if p.card == 0 && y+h > p.hh { // the row at the group pin's foot: its card's head pins if it is above
		p.card = -1
		if hd, ok := p.pn.PinHead(i); ok && hd == p.hi && p.bot == p.hh {
			if ci, ok := p.pn.PinCard(i); ok && ci > p.hi && (ci < i || y < p.hh) {
				if ch, ok := p.l.headH(ci); ok && p.hh+ch <= p.maxH {
					p.card, p.ci, p.cid, p.ch, p.cbot = 1, ci, p.l.snap.Item(ci).ID, ch, p.hh+ch
				}
			}
		}
	}
	if p.card == 1 {
		switch {
		case y >= p.hh+p.ch:
			p.card = 2
		case it.ID == p.cid || it.Card == p.cid:
			cover = max(cover, p.hh+p.ch)
		default: // another card's row
			p.cbot, p.card = max(0, min(p.cbot, y)), 2
		}
	}
	return cover
}

// bottom is where the rows not under a pin begin.
func (p *pinning) bottom() float32 {
	if p.card > 0 {
		return max(p.bot, p.cbot)
	}
	return p.bot
}

// paintPin paints the pins over the rows (after them, before the lane),
// the card's first and the group's over it, and keeps them for the
// presses; a header's target under them is cut to below them.
func (l *List) paintPin(c port.Canvas, s port.Shaper, p *pinning, W float32) {
	l.pin, l.cardPin = listPin{}, listPin{}
	bot := p.bottom()
	if bot <= 0 {
		return
	}
	keep := l.hits[:0]
	for _, hit := range l.hits { // what is under the pins is not pressed through them
		hit.r.Min.Y = max(hit.r.Min.Y, bot)
		if hit.r.Min.Y < hit.r.Max.Y {
			keep = append(keep, hit)
		}
	}
	l.hits = keep
	if p.card > 0 && p.cbot > p.bot {
		l.cardPin = l.paintPinned(c, s, p.ci, p.bot, p.cbot-p.ch, p.cbot, W)
	}
	if p.bot > 0 {
		l.pin = l.paintPinned(c, s, p.hi, 0, p.bot-p.hh, p.bot, W)
	}
}

// paintPinned paints header item i at y, clipped to [top, bot), with a
// hairline at its foot as the file tab's band has, and returns its record.
func (l *List) paintPinned(c port.Canvas, s port.Shaper, i int, top, y, bot, W float32) listPin {
	head := l.snap.Item(i)
	from := len(l.hits)
	c.PushClip(port.R(0, top, W, bot))
	c.Fill(port.R(0, top, W, bot), l.Style.Bg)
	l.paintHead(c, s, head, y, W)
	c.Fill(port.R(0, bot-l.Theme.Space.Divider, W, bot), l.Theme.Hairline)
	c.Pop()
	keep := l.hits[:from]
	for _, hit := range l.hits[from:] {
		hit.r.Min.Y, hit.r.Max.Y = max(hit.r.Min.Y, top), min(hit.r.Max.Y, bot)
		if hit.r.Min.Y < hit.r.Max.Y {
			hit.pinned = true
			keep = append(keep, hit)
		}
	}
	l.hits = keep
	return listPin{ok: true, id: head.ID, r: port.R(0, top, W, bot), y: y, from: from, to: len(l.hits)}
}

// onPin is the pin p (list coordinates) is on in the latest frame, or nil.
func (l *List) onPin(p port.Point) *listPin {
	for _, pn := range []*listPin{&l.pin, &l.cardPin} {
		if r := pn.r; pn.ok && p.X >= r.Min.X && p.X < r.Max.X && p.Y >= r.Min.Y && p.Y < r.Max.Y {
			return pn
		}
	}
	return nil
}

// pinBottom is where the rows the latest frame painted uncovered begin.
func (l *List) pinBottom() float32 {
	b := float32(0)
	if l.pin.ok {
		b = l.pin.r.Max.Y
	}
	if l.cardPin.ok {
		b = max(b, l.cardPin.r.Max.Y)
	}
	return b
}

// NearPin returns the item of the pinned group nearest to the pinned file
// header's foot in the latest frame (the pinned card head if one is painted
// and accepted, else the first accepted item of the group extending below
// the pin, else the last accepted item painted under the pin during push-up,
// else the pin's own ID). accept may be nil to accept any item in the group.
func (l *List) NearPin(accept func(ItemID) bool) (ItemID, bool) {
	if !l.pin.ok || l.snap == nil {
		return 0, false
	}
	okID := func(id ItemID) bool { return accept == nil || accept(id) }
	if l.cardPin.ok && okID(l.cardPin.id) {
		return l.cardPin.id, true
	}
	pn, ok := l.snap.(Pinning)
	if !ok {
		return l.pin.id, true
	}
	pi, ok := l.at(l.pin.id)
	if !ok {
		return l.pin.id, true
	}
	y := l.pin.r.Max.Y
	var last ItemID
	for _, v := range l.vis {
		if v.id == l.pin.id || !okID(v.id) {
			continue
		}
		if hi, has := pn.PinHead(v.idx); has && hi == pi {
			if v.top+v.h > y {
				return v.id, true
			}
			last = v.id
		}
	}
	if last != 0 {
		return last, true
	}
	return l.pin.id, true
}

// pinRes is the part of the view's top the pins may cover over item idx
// when it is at the top: the height of the head of its group, and of the
// head of its card under it; none for a group's head or an item of no
// group. A reveal fits its target below them, whether or not a pin is
// painted there now (the place it scrolls to is laid out after), as the
// file tab's reveals do (usableView).
func (l *List) pinRes(idx int) Units {
	pn, ok := l.snap.(Pinning)
	if !ok {
		return 0
	}
	hi, has := pn.PinHead(idx)
	if !has || hi >= idx {
		return 0
	}
	maxH := l.pinMax()
	hh, ok := l.headH(hi)
	if !ok || hh > maxH {
		return 0
	}
	if ci, ok := pn.PinCard(idx); ok && ci > hi && ci < idx {
		if ch, ok := l.headH(ci); ok && hh+ch <= maxH {
			hh += ch
		}
	}
	return ToUnits(float64(hh))
}

// PinnedHead is the group's header the latest frame painted pinned and
// where (list coordinates).
func (l *List) PinnedHead() (ItemID, port.Rect, bool) {
	return l.pin.id, l.pin.r, l.pin.ok
}

// PinnedCard is the card's head the latest frame painted pinned under the
// group's, and the part of it not under that (list coordinates).
func (l *List) PinnedCard() (ItemID, port.Rect, bool) {
	return l.cardPin.id, l.cardPin.r, l.cardPin.ok
}

// pinRowHold makes the first whole row below the pins the anchor's, when
// they cut a wrapped line of the anchor's own item: its byte is held there
// over a size (SetTheme, liftHold), as the anchor's row is held at the top
// when nothing is pinned. False when no pin is painted or no such row is
// there; then nothing is changed.
func (l *List) pinRowHold() bool {
	y := l.pinBottom()
	le := l.eds[l.anchorID]
	if y <= 0 || le == nil {
		return false
	}
	for i := range l.vis {
		v := &l.vis[i]
		if v.id != l.anchorID || !v.text || v.top > y || v.top+v.h <= y {
			continue
		}
		ed := le.ed
		if ed.snap == nil || ed.tree.Err() != nil {
			return false
		}
		hs := ed.heights()
		if hs.Count() == 0 {
			return false
		}
		wt, _ := ed.winSpan()
		line, row := hs.RowAt(wt + ToUnits(float64(y-v.top)))
		lr := ed.ln(line)
		if top := v.top + float32((hs.RowTop(line, row) - wt).Px()); top < y {
			row++
		}
		if !lr.wrapped() || row >= lr.rows() {
			return false
		}
		ed.placeAnchor(lr.ls+lr.row(row).c0(), 0)
		return true
	}
	return false
}

// liftHold scrolls the view up by the pins over the anchor's item, from its
// anchor's row (pinRowHold): the rows above it are laid out first, so it
// lands at the pins' foot exactly.
func (l *List) liftHold(hd *listHold) {
	ai, ok := l.at(hd.id)
	le := l.eds[hd.id]
	if !ok || hd.id != l.anchorID || le == nil {
		return
	}
	res := l.pinRes(ai)
	if res <= 0 {
		return
	}
	le.ed.measureUp(le.ed.anchorOff, res+le.ed.rowU())
	l.scrollTo(ai, l.inner(l.snap.Item(ai))-res)
}

// pinHeaderSkipped reports whether visible header l.vis[i] (whole, at or
// below top) is a pinnable group or card header whose own item has a whole
// row visible in [top, size.Y). ReaderRow skips it so the reader row is the
// item's row below the pins, not a header row the pins reserve space for
// (ScrollToItem on a file's first item lands the file head whole at y=0,
// and on any item lands its card head whole at the file pin's foot).
func (l *List) pinHeaderSkipped(pn Pinning, i int, top float32) bool {
	vi, ok := l.at(l.vis[i].id)
	if !ok {
		return false
	}
	maxH := l.pinMax()
	var same func(int) bool
	if hi, has := pn.PinHead(vi); has && hi == vi {
		if hh, ok := l.headH(hi); !ok || hh > maxH {
			return false
		}
		same = func(ni int) bool { hi2, ok := pn.PinHead(ni); return ok && hi2 == hi }
	} else if ci, has := pn.PinCard(vi); has && ci == vi {
		hi, hasH := pn.PinHead(ci)
		if !hasH || ci <= hi {
			return false
		}
		hh, okH := l.headH(hi)
		ch, okC := l.headH(ci)
		if !okH || !okC || hh+ch > maxH {
			return false
		}
		same = func(ni int) bool { ci2, ok := pn.PinCard(ni); return ok && ci2 == ci }
	} else {
		return false
	}
	for j := i + 1; j < len(l.vis); j++ {
		nv := &l.vis[j]
		if nv.top >= l.size.Y {
			return false
		}
		ni, ok := l.at(nv.id)
		if !ok || !same(ni) {
			return false
		}
		if nv.top+nv.h > top {
			if hd, bot := l.rowOfSpan(nv, max(nv.top, top), true); hd != nil && hd.y >= top && bot <= l.size.Y {
				return true
			}
		}
	}
	return false
}

// pinHoldFor resolves keep-place in changeHold when holdRow picked a
// non-text row hd on a Pinning snapshot. It walks the skipped-header chain
// below hd (HeadFile -> HeadItem -> body, bypassing any pointer on hd so a
// pointer resting on a gone header still falls back cleanly) and finds the
// deepest descendant surviving in now. If hd left now, or that descendant
// moved before hd or left hd's group/card in now (e.g. a ghost emitted
// before a surviving file head or left behind when its file moved section),
// that descendant is held; otherwise hd stays held (preserving top-aligned
// file heads over inserts at the top of the file and folds).
func (l *List) pinHoldFor(now SourceSnapshot, hd *listHold) *listHold {
	pn, isPin := l.snap.(Pinning)
	if !isPin {
		return hd
	}
	start := -1
	for i := range l.vis {
		if l.vis[i].id == hd.id {
			start = i
			break
		}
	}
	if start < 0 {
		return hd
	}
	top := l.pinBottom()
	if !l.pinHeaderSkipped(pn, start, top) {
		return hd
	}
	vi, ok := l.at(hd.id)
	if !ok {
		return hd
	}
	var chain []*listHold
	for i := start + 1; i < len(l.vis); i++ {
		v := &l.vis[i]
		if v.top+v.h <= top || v.top >= l.size.Y {
			continue
		}
		row := l.rowOf(v, max(v.top, top), true)
		if row == nil {
			continue
		}
		chain = append(chain, row)
		if v.text || !l.pinHeaderSkipped(pn, i, top) {
			break
		}
	}
	var best *listHold
	bestIdx := -1
	for k := len(chain) - 1; k >= 0; k-- {
		if idx, has := itemIndex(now, chain[k].id); has {
			best, bestIdx = chain[k], idx
			break
		}
	}
	if best == nil {
		return hd
	}
	hdIdx, hdOK := itemIndex(now, hd.id)
	if !hdOK || bestIdx < hdIdx {
		return best
	}
	if nowPn, ok := now.(Pinning); ok {
		if hi, has := pn.PinHead(vi); has && hi == vi {
			if hi2, has2 := nowPn.PinHead(bestIdx); !has2 || hi2 != hdIdx {
				return best
			}
		} else if ci, has := pn.PinCard(vi); has && ci == vi {
			if ci2, has2 := nowPn.PinCard(bestIdx); !has2 || ci2 != hdIdx {
				return best
			}
		}
	}
	return hd
}
