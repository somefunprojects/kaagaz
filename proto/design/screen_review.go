package main

import "fmt"

const diffCall = `
 	drop := func() {
 		c.mu.Lock()
 		delete(c.pending, id)
 		delete(c.subs, id)
 		c.mu.Unlock()
 	}
-	if err := c.l.write(KindReq, id, body); err != nil {
-		drop()
-		if errorsIsTooLarge(err) {
-			return 0, &Error{Code: CodeBadRequest, Msg: err.Error()}
-		}
-		c.fail(linkError(err))
-		return 0, c.Err()
-	}
+	select {
+	case c.out <- frame{KindReq, id, body}:
+	case <-ctx.Done():
+		drop()
+		return id, ctx.Err()
+	}
 	select {
 	case a := <-ch:
`

const diffCall2 = `
 	case <-ctx.Done():
 		drop()
-		«_ = c.l.write(KindCancel, id, nil)»
+		«c.cancel(id)»
 		return id, ctx.Err()
 	}
`

const diffHub = `
 	for _, s := range h.subs[topic] {
-		s.q.push(ev)
+		if !s.q.push(ev) {
+			h.lag(s)
+		}
 	}
`

type lane struct {
	name        string
	done, total int
	weight      float32
	lapsed      int
	proved      bool
}

// The first review item; variables so attack.go can swap in hostile content.
var (
	revDir, revName, revSym = "wire/", "client.go", "func (c *Client) call"
	revReasons              = []string{"!an error path was removed", "9 callers", "!no test touches these lines"}
	revSays                 = "Requests now go through one writer goroutine, so a stalled stream cannot hold a caller past its deadline."
	revComment              = "The too-large check is gone. Where does a 2 MB body fail now?"
)

var lanes = []lane{
	{"Decisions", 1, 3, 3, 1, false},
	{"Logic", 2, 9, 5, 0, false},
	{"Tests", 0, 14, 6, 0, false},
	{"Mechanical", 41, 212, 5, 0, true},
	{"Opaque", 0, 2, 2, 0, false},
}

// laneStrip: five equal segments, one per lane, in the order the page shows
// them. Equal widths on purpose: a lane of 3 and a lane of 5,000 must both be
// readable, so the count is text and the bar is that lane's own progress.
func laneStrip(g *G, t *Theme, x0, x1, y float32, cur int) {
	narrow := x1-x0 < 640
	gap := float32(8)
	sw := (x1 - x0 - gap*float32(len(lanes)-1)) / float32(len(lanes))
	x := x0
	for i, l := range lanes {
		f, c := t.ui(szSmall, 400), t.Text2
		if i == cur {
			f, c = t.ui(szSmall, wBold), t.Text
		}
		count := fmt.Sprintf("%d of %d", l.done, l.total)
		if l.proved {
			count = fmt.Sprintf("%d proved", l.total)
		}
		if narrow {
			// no room for names: the current lane's name, the others' counts
			if i == cur {
				g.T(x, y+12, g.Trunc(l.name, f, sw), f, c)
			} else {
				g.T(x, y+12, g.Trunc(fmt.Sprintf("%d", l.total-l.done), t.ui(szSmall, 400), sw), t.ui(szSmall, 400), t.Text3)
			}
		} else {
			ex := g.T(x, y+12, l.name, f, c)
			g.T(ex+8, y+12, g.Trunc(count, t.ui(szSmall, 400), x+sw-ex-8), t.ui(szSmall, 400), t.Text3)
		}
		by := y + 22
		frac := float32(0)
		if l.total > 0 {
			frac = float32(l.done) / float32(l.total)
		}
		if l.proved {
			// proved and not yet acknowledged: a dotted run
			for dx := x + sw*frac; dx < x+sw-3; dx += 7 {
				g.RR(dx, by, dx+4, by+4, 2, t.Text3)
			}
		} else {
			g.RR(x, by, x+sw, by+4, 2, t.HairStrong)
		}
		if frac > 0 {
			g.RR(x, by, x+sw*frac, by+4, 2, t.Text2)
		}
		if l.lapsed > 0 {
			a := x + sw*frac
			g.RR(a+2, by, a+2+sw*float32(l.lapsed)/float32(l.total), by+4, 2, t.Needs)
		}
		x += sw + gap
	}
}

// reviewHeader: what this is, how much, against what; from the right: help,
// the claim WITH its limits in one phrase, and what the agent changed since
// this list was built (held until he asks: note 12's strip).
func reviewHeader(g *G, t *Theme, changed bool) {
	phone := g.W < 600
	xr := HelpCap(g, t, g.W-pad)
	claim := "complete, within 2 limits"
	if phone {
		claim = "2 limits"
	}
	xr = Counter(g, t, xr, 25, claim, t.Needs, true)
	if changed && g.W >= 900 {
		x := g.TR(xr, 25, "claude changed 2 since  ·  u shows them", t.ui(szSmall, 400), t.Text2)
		AgentMark(g, t, x-9, 21)
		xr = x - 36
	}
	x := g.T(pad, 25, "Review", t.ui(szUI, wBold), t.Text)
	if !phone {
		what := "240 changes since the session began"
		if x+12+g.Tw(what, t.ui(szUI, 400))+70 > xr {
			what = "240 changes"
		}
		x = g.T(x+12, 25, what, t.ui(szUI, 400), t.Text2)
		if x+8+60 < xr {
			g.T(x+8, 25, "b200222", t.mono(szSmall, 400), t.Text3)
		}
	}
}

// itemHead draws one review item's header row (32 high); returns the y after it.
func itemHead(g *G, t *Theme, x0, x1, y float32, st boxState, dir, name, sym, add, del string, focus, dim bool) float32 {
	Checkbox(g, t, x0+pad, y+8, st, focus, false)
	nc, w := t.Text, wBold
	if dim {
		nc, w = t.Text2, 400
	}
	// the counts are laid out first; the path gets what is left; the symbol goes first
	xr := x1 - pad
	if del != "" {
		xr = g.TR(xr, y+21, "−"+del, t.ui(szSmall, 400), t.Del) - 8
	}
	if add != "" {
		xr = g.TR(xr, y+21, "+"+add, t.ui(szSmall, 400), t.Add) - 16
	}
	avail := xr - (x0 + pad + 28)
	symW := g.Tw(sym, t.ui(szUI, 400)) + 24
	full := g.Tw(dir, t.ui(szUI, 400)) + g.Tw(name, t.ui(szUI, w))
	if sym == "" || full+symW > avail || x1-x0 <= 520 {
		sym, symW = "", 0
	}
	x := pathFit(g, t, x0+pad+28, y+21, avail-symW, dir, name, w, nc)
	if sym != "" {
		Chevron(g, t, x+12, y+17, false, t.Text3)
		g.T(x+24, y+21, sym, t.ui(szUI, 400), t.Text2)
	}
	return y + 32
}

// reasons draws the "why here" facts. Each has a mark: a suspicion the
// needs-you dot and primary text, a proof a check, a plain fact a grey dot.
// They share one row only if all of them fit; otherwise one row each (18 px).
func reasons(g *G, t *Theme, x, y, w float32, rs []string) float32 {
	f := t.prose(szSmall, 400)
	total := float32(0)
	for _, r := range rs {
		total += g.Tw(r, f) + 28
	}
	oneRow := total <= w
	cx := x
	for _, r := range rs {
		sus, proof := r[0] == '!', r[0] == '='
		if sus || proof {
			r = r[1:]
		}
		c := t.Text2
		switch {
		case sus:
			Dot(g, cx+3, y+9, t.Needs)
			c = t.Text
		case proof:
			g.Line(1.5, t.Text3, P(cx, y+9), P(cx+2.5, y+12), P(cx+7, y+6))
		default:
			g.Disc(cx+3, y+9, 2, t.Text3)
		}
		g.T(cx+12, y+13, g.Trunc(r, f, w-12), f, c)
		if oneRow {
			cx += g.Tw(r, f) + 28
		} else {
			y += 18
		}
	}
	if oneRow {
		y += 18
	}
	return y + 6
}

func foldRow(g *G, t *Theme, x0, x1, y float32, label string) float32 {
	g.Fill(x0, y, x1, y+22, t.Panel)
	Chevron(g, t, x0+gutCode+12, y+11, false, t.Text3)
	g.T(x0+gutCode+26, y+15, label, t.ui(szSmall, 400), t.Text3)
	return y + 22
}

func laneHead(g *G, t *Theme, x, y float32, name, sub string) float32 {
	ex := g.T(x+pad, y+22, name, t.ui(szHead, wBold), t.Text)
	g.T(ex+12, y+22, sub, t.ui(szSmall, 400), t.Text3)
	return y + 36
}

func reviewScreen(t *Theme) func(g *G) {
	return func(g *G) {
		g.Fill(0, 0, g.W, g.H, t.Bg)
		wide := g.W >= 1100
		phone := g.W < 600
		reviewHeader(g, t, true)
		laneStrip(g, t, pad, g.W-pad, 44, 0)
		g.Fill(0, 84, g.W, 85, t.Hair)

		x1 := g.W
		if wide {
			x1 = g.W - noteColW - 2*pad
		}
		nx := x1 + pad
		g.Clip(0, 85, g.W, g.H)
		y := float32(92)
		sub := "3 changes others depend on  ·  read each one"
		if phone {
			sub = "read each one"
		}
		y = laneHead(g, t, 0, y, "Decisions", sub)

		// item 1: focused, open
		top := y
		y = itemHead(g, t, 0, x1, y, boxOpen, revDir, revName, revSym, "7", "9", false, false)
		y = reasons(g, t, pad+28, y-4, x1-pad-48, revReasons)
		if wide {
			g.T(nx, top+21, "claude", t.ui(szSmall, wMedium), t.Agent)
			g.Para(nx, top+39, revSays, t.prose(szSmall, 400), t.Text2, noteColW, 16)
		}
		d1 := diffLines(165, 165, diffCall)
		cy := y
		// the comment's wash sits on the removed rows it is anchored to
		y = drawCode(g, t, 0, y, x1, d1, nil, true)
		// the comment's rows: the wash goes over the diff tint (order: tint, emphasis, wash, selection)
		g.Fill(gutCode+4, cy+8*lhCode, x1, cy+11*lhCode, A(t.You, 0.035))
		g.Fill(gutCode+4, cy+8*lhCode, gutCode+6, cy+11*lhCode, A(t.You, 0.5))
		c := comment{"client.go", 173, 174, revComment, cDraft, ""}
		if wide {
			note(g, t, nx, cy+8*lhCode, noteColW, c, true)
		} else {
			g.Fill(0, y, x1, y+52, t.Bg)
			h := note(g, t, gutCode+8, y+6, x1-gutCode-8-pad, c, true)
			y += h + 14
		}
		y = foldRow(g, t, 0, x1, y, "12 unchanged lines")
		y = drawCode(g, t, 0, y, x1, diffLines(189, 191, diffCall2), nil, true)
		g.Fill(0, top, 3, y, t.You) // focus bar: the item the keys act on
		y += 12

		// item 2: reviewed: one quiet row, still present
		y = itemHead(g, t, 0, x1, y, boxDone, "wire/", "conn.go", "func (l *link) write", "4", "2", false, true)
		y += 4

		// item 3: lapsed: only what changed since the mark
		top = y
		y = itemHead(g, t, 0, x1, y, boxLapsed, "wire/", "hub.go", "func (h *Hub) publish", "3", "1", false, false)
		g.T(pad+28, y+9, "Changed after you reviewed it. Showing only what is new.", t.prose(szSmall, 400), t.Needs)
		y += 20
		y = drawCode(g, t, 0, y, x1, diffLines(88, 88, diffHub), nil, true)
		y += 16

		y = laneHead(g, t, 0, y, "Logic", "9 changes")
		y = itemHead(g, t, 0, x1, y, boxOpen, "wire/", "queue.go", "func (q *evq) push", "11", "3", false, false)
		y = reasons(g, t, pad+28, y-4, x1-pad-48, []string{"return type changed", "3 callers, all in this change"})
		drawCode(g, t, 0, y, x1, diffLines(41, 41, " func (q *evq) push(ev Event) «bool» {\n \tq.mu.Lock()\n \tdefer q.mu.Unlock()\n+\tif len(q.buf) == q.max {\n+\t\tq.dropped++\n+\t\treturn false\n+\t}"), nil, true)
		g.Pop()
		Scrollbar(g, t, g.W, 85, g.H, 0.0, 0.07, map[float32]Color{0.012: t.You, 0.03: t.Needs}, true)
	}
}

// classRow is one proved class in the Mechanical lane: 40 high closed.
func classRow(g *G, t *Theme, x1, y float32, st boxState, name, count, proof string, focus, open bool) float32 {
	if focus {
		g.Fill(0, y, 3, y+40, t.You)
	}
	Checkbox(g, t, pad, y+12, st, false, false)
	Chevron(g, t, pad+34, y+20, open, t.Text3)
	x := g.T(pad+48, y+25, name, t.ui(szUI, wMedium), t.Text)
	x = g.T(x+12, y+25, count, t.ui(szSmall, 400), t.Text2)
	if x1 > 900 {
		g.Line(1.5, t.Text3, P(x+20, y+20), P(x+22.5, y+23), P(x+27, y+17))
		g.T(x+34, y+25, g.Trunc(proof, t.prose(szSmall, 400), x1-pad-150-(x+34)), t.prose(szSmall, 400), t.Text2)
	}
	if focus {
		w := g.Tw("Acknowledge 31", t.ui(szUI, wMedium)) + 24 + g.Tw("a", t.ui(szMicro, 400)) + 8
		Button(g, t, x1-pad-w, y+7, "Acknowledge 31", "a", btnQuiet, stRest)
	}
	return y + 40
}

func reviewTail(t *Theme) func(g *G) {
	return func(g *G) {
		g.Fill(0, 0, g.W, g.H, t.Bg)
		reviewHeader(g, t, false)
		laneStrip(g, t, pad, g.W-pad, 44, 3)
		g.Fill(0, 84, g.W, 85, t.Hair)
		x1 := g.W - noteColW - 2*pad
		y := float32(92)
		y = laneHead(g, t, 0, y, "Mechanical", "212 changes the editor proved cannot change behaviour  ·  acknowledge by kind")
		y = classRow(g, t, x1, y, boxOpen, "Renamed w to width", "31 places in 12 files", "same tokens once the name is mapped; no other width in scope", true, true)
		g.T(pad+48, y+12, "2 of the 31, picked at random", t.ui(szSmall, 400), t.Text3)
		y += 22
		g.T(pad+48, y+13, "view/geometry.go", t.ui(szSmall, 400), t.Text2)
		y = drawCode(g, t, 0, y+20, x1, diffLines(22, 22, "-\t«w» := r.Dx()\n+\t«width» := r.Dx()"), nil, true)
		g.T(pad+48, y+17, "ui/frame.go", t.ui(szSmall, 400), t.Text2)
		y = drawCode(g, t, 0, y+24, x1, diffLines(310, 310, "-\treturn «w» * h\n+\treturn «width» * h"), nil, true)
		g.Fill(0, 128, 3, y, t.You)
		y += 10
		y = classRow(g, t, x1, y, boxOpen, "Formatting only", "96 lines in 22 files", "same tokens when whitespace is ignored", false, false)
		y = classRow(g, t, x1, y, boxDone, "Comments only", "41 lines in 9 files", "same tokens when comments are dropped", false, false)
		y = classRow(g, t, x1, y, boxOpen, "Moved, not edited", "3 blocks, 44 lines", "the bytes are equal at both ends", false, false)
		y += 16
		y = laneHead(g, t, 0, y, "Opaque", "2 files the editor cannot show as text  ·  acknowledge each")
		for _, r := range [][3]string{{"assets/", "logo.png", "binary  ·  14 kB became 15 kB"}, {"testdata/", "big.json", "24 MB  ·  too large for a line diff  ·  1,204 lines differ"}} {
			Checkbox(g, t, pad, y+8, boxOpen, false, false)
			ex := g.T(pad+28, y+21, r[0], t.ui(szUI, 400), t.Text3)
			ex = g.T(ex, y+21, r[1], t.ui(szUI, wBold), t.Text)
			g.T(ex+12, y+21, r[2], t.ui(szSmall, 400), t.Text2)
			y += 32
		}
		y += 20
		g.Fill(pad, y, x1-pad, y+1, t.Hair)
		y += 16
		g.T(pad, y+18, "All 240 changes are on this page.", t.ui(szUI, wMedium), t.Text)
		g.T(pad, y+38, "3 marked  ·  1 changed after you marked it  ·  41 acknowledged in 1 kind  ·  195 left", t.ui(szSmall, 400), t.Text2)
		w := g.Tw("Finish", t.ui(szUI, wMedium)) + 24
		Button(g, t, x1-pad-w, y+10, "Finish", "", btnPrimary, stDisabled)
		Scrollbar(g, t, g.W, 85, g.H, 0.8, 1.0, map[float32]Color{0.012: t.You, 0.03: t.Needs}, true)
	}
}
