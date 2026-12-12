package main

import (
	"fmt"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Real code: wire/client.go at the time of writing.
const srcCall = `
// call sends one request and waits for its answer.
func (c *Client) call(ctx context.Context, op string, args, out any, sub *evq) (uint64, error) {
	a, err := json.Marshal(args)
	if err != nil {
		return 0, err
	}
	body, err := json.Marshal(envelope{Op: op, Args: a})
	if err != nil {
		return 0, err
	}
	ch := make(chan answer, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return 0, err
	}
	c.next++
	id := c.next
	c.pending[id] = ch
	if sub != nil {
		c.subs[id] = sub
	}
	c.mu.Unlock()
	drop := func() {
		c.mu.Lock()
		delete(c.pending, id)
		delete(c.subs, id)
		c.mu.Unlock()
	}
	select {
	case c.out <- frame{KindReq, id, body}:
	case <-ctx.Done():
		drop()
		return id, ctx.Err()
	}
	select {
	case a := <-ch:
		if a.Err != nil {
			drop()
			return id, a.Err
		}
		if out != nil {
			if err := json.Unmarshal(a.OK, out); err != nil {
				drop()
				return id, &Error{Code: CodeProtocol, Msg: "malformed answer from the editor: " + err.Error()}
			}
		}
		return id, nil
	case <-ctx.Done():
		drop()
		c.cancel(id)
		return id, ctx.Err()
	}
}
`

type cstate int

const (
	cDraft cstate = iota
	cSent
	cAnswered
	cOrphan
)

type comment struct {
	file     string
	from, to int
	text     string
	st       cstate
	reply    string
}

var fileComments = []comment{
	{"client.go", 152, 152, "Why a buffer of 1? Say it in a comment.", cAnswered, "Added: the reader must never block on a caller that already gave up."},
	{"client.go", 172, 177, "A stalled stream used to hang here. Is the writer goroutine the only sender now?", cSent, ""},
	{"client.go", 192, 192, "Cancel can block too. Same treatment?", cDraft, ""},
	{"conn.go", 71, 75, "Keep write for the handshake only and rename it.", cDraft, ""},
	{"wire_test.go", 0, 0, "Test with a reader that never reads.", cDraft, ""},
}

// Marks have a shape per actor, so hue is never the only carrier: yours are
// round (ring while a draft, disc once sent), the agent's are square.
func stateMark(g *G, t *Theme, cx, cy float32, s cstate) {
	at, sz := P(cx, cy), t.vt().Space.Mark
	switch s {
	case cDraft:
		view.DrawMark(g.c, decor.MarkRing, at, sz, t.You, false)
	case cSent:
		view.DrawMark(g.c, decor.MarkDot, at, sz, t.You, false)
	case cAnswered:
		AgentMark(g, t, cx, cy)
	case cOrphan:
		view.DrawMark(g.c, decor.MarkRing, at, sz, t.Needs, false)
	}
}

func stateWord(s cstate) string {
	return [...]string{"draft", "sent · claude is working", "answered", "lost its place"}[s]
}

// note draws a comment beside (or under) its lines; returns its height.
// Closed, it is ONE row: mark and first line. Only the note whose lines hold
// the caret (or the pointer) is open, on the panel colour so it may cover
// closed neighbours below it.
func note(g *G, t *Theme, x, y, w float32, c comment, open bool) float32 {
	f := t.prose(szUI, 400)
	if !open {
		stateMark(g, t, x+5, y+10, c.st)
		g.T(x+18, y+14, g.Trunc(c.text, f, w-18), f, t.Text2)
		return lhCode
	}
	// measure, then paint the card, then the text
	ls := g.Wrap(c.text, f, w-30)
	h := float32(len(ls))*lhUI + 12
	var rl []string
	sf := t.prose(szSmall, 400)
	if c.reply != "" {
		rl = g.Wrap(c.reply, sf, w-30)
		h += float32(len(rl))*16 + 22
	} else {
		h += 16
	}
	g.RR(x-6, y-4, x+w, y-4+h, 6, t.Panel)
	stateMark(g, t, x+5, y+10, c.st)
	ty := y + 14
	for _, l := range ls {
		g.T(x+18, ty, l, f, t.Text)
		ty += lhUI
	}
	if c.reply != "" {
		ty += 6
		AgentMark(g, t, x+5, ty-4)
		g.T(x+18, ty, "claude", t.ui(szSmall, wMedium), t.Agent)
		ty += 16
		for _, l := range rl {
			g.T(x+18, ty, l, sf, t.Text2)
			ty += 16
		}
	} else {
		c3 := t.Text3
		if c.st == cOrphan {
			c3 = t.Needs
		}
		g.T(x+18, ty, stateWord(c.st), t.ui(szMicro, 400), c3)
	}
	return h - 4
}

var traySent, trayAnswered int

// tray is the batch: closed it is one 40 px row (count, Send). Open it lists
// the drafts, four rows at most, then scrolls. No drafts: no tray. Returns its top.
func tray(g *G, t *Theme, x0, x1, bottom float32, cs []comment, open bool) float32 {
	if len(cs) == 0 {
		return bottom
	}
	rows := 0
	if open {
		rows = len(cs)
		if rows > 4 {
			rows = 4
		}
	}
	h := float32(40 + rows*rowH)
	if open {
		h += 8
	}
	top := bottom - h
	g.Fill(x0, top, x1, bottom, t.Panel)
	g.Fill(x0, top, x1, top+1, t.Hair)
	Chevron(g, t, x0+pad+4, top+20, open, t.Text3)
	label := fmt.Sprintf("%d drafts", len(cs))
	x := g.T(x0+pad+18, top+25, label, t.ui(szUI, wMedium), t.Text)
	files := map[string]bool{}
	for _, c := range cs {
		files[c.file] = true
	}
	bl := fmt.Sprintf("Send %d", len(cs))
	bw := g.Tw(bl, t.ui(szUI, wMedium)) + 24 + g.Tw("⌘↩", t.ui(szMicro, 400)) + 8
	if x1-x0 >= 520 {
		g.T(x+12, top+25, fmt.Sprintf("in %d files, not sent", len(files)), t.ui(szSmall, 400), t.Text3)
	}
	Button(g, t, x1-pad-bw, top+7, bl, "⌘↩", btnPrimary, stRest)
	y := top + 40
	narrow := x1-x0 < 520
	for i := 0; i < rows; i++ {
		c := cs[i]
		stateMark(g, t, x0+pad+5, y+14, c.st)
		loc := c.file
		if c.from > 0 {
			loc = fmt.Sprintf("%s:%d", c.file, c.from)
		}
		locW := float32(150)
		if narrow {
			locW = 104
		}
		g.T(x0+pad+20, y+18.5, TruncMid(g, loc, t.ui(szSmall, 400), locW-8), t.ui(szSmall, 400), t.Text2)
		tx := x0 + pad + 20 + locW
		g.T(tx, y+18.5, g.Trunc(c.text, t.prose(szUI, 400), x1-pad-tx), t.prose(szUI, 400), t.Text)
		y += rowH
	}
	if open && len(cs) > rows {
		// the fifth and later are reached by scrolling; the count is in the header
	}
	return top
}

type fileOpt struct{ inline, hints, trayOpen bool }

func fileScreen(t *Theme, compose bool) func(g *G) {
	return fileScreenOpt(t, compose, fileOpt{trayOpen: compose})
}

func fileScreenOpt(t *Theme, compose bool, opt fileOpt) func(g *G) {
	return func(g *G) {
		g.Fill(0, 0, g.W, g.H, t.Bg)
		const first = 147
		const caretLine = 175
		wide := g.W >= 1100 && !opt.inline
		phone := g.W < 600
		// counters are laid out first; the path gets what is left
		xr := g.W - pad
		xr = HelpCap(g, t, xr)
		if !phone {
			xr = Counter(g, t, xr, 25, "4 to review", t.Needs, true)
			xr = CounterPlain(g, t, xr, 25, "claude · working")
		} else {
			xr = Counter(g, t, xr, 25, "4", t.Needs, true)
		}
		Header(g, t, 0, xr, fileDir, fileName, fileSym)

		ls := lines(141, fileSrc)[first-141:]
		codeX1 := g.W - 14
		noteX := g.W - noteColW - pad
		var here, drafts []comment
		for _, c := range fileComments {
			if c.file == "client.go" || c.file == fileName {
				here = append(here, c)
			}
			if c.st == cDraft {
				drafts = append(drafts, c)
			}
		}
		trayBottom := g.H
		if opt.hints {
			trayBottom = g.H - 28
			g.Fill(0, trayBottom, g.W, g.H, t.Panel)
			g.Fill(0, trayBottom, g.W, trayBottom+1, t.Hair)
			hx := float32(pad)
			for _, h := range [][2]string{{"⌘K", "comment"}, {"⌘J", "next that needs you"}, {"⌘2", "review"}, {"⌘P", "go to"}} {
				hx = g.T(hx, trayBottom+18, h[0], t.ui(szMicro, wMedium), t.Text2) + 6
				hx = g.T(hx, trayBottom+18, h[1], t.ui(szMicro, 400), t.Text3) + 20
			}
		}
		bottom := tray(g, t, 0, g.W, trayBottom, drafts, opt.trayOpen)
		top := float32(headerH + 4)
		g.Clip(0, top, g.W, bottom)
		bars := map[int]Color{}
		for n := 172; n <= 177; n++ {
			bars[n] = t.Agent
		}
		bars[192] = t.Agent
		bars[152] = t.Text3
		gx := float32(0)
		if phone {
			gx = -8 // narrow gutter
		}
		// which note is open: the one whose lines hold the caret
		isOpen := func(c comment) bool { return !compose && caretLine >= c.from && caretLine <= c.to }
		// pass 1 (wide): place the margin notes, one row each, pushed down only by each other
		type placed struct {
			c comment
			y float32
		}
		var margin []placed
		taken := map[int]bool{} // rows (by index) whose right side holds a note
		if wide {
			ny := float32(0)
			for _, c := range here {
				if c.from < first {
					continue
				}
				yy := top + float32(c.from-first)*lhCode
				if yy < ny {
					yy = ny
				}
				margin = append(margin, placed{c, yy})
				ny = yy + lhCode
				taken[int((yy-top)/lhCode)] = true
				if isOpen(c) {
					for k := 0; k < 6; k++ {
						taken[int((yy-top)/lhCode)+k] = true
					}
				}
			}
		}
		y := top
		for i := 0; i < len(ls); i++ {
			l := ls[i]
			rowX1 := codeX1
			if wide && taken[int((y-top)/lhCode)] {
				rowX1 = noteX - pad // code gives way only on rows that hold a note
			}
			for _, c := range here {
				if isOpen(c) && l.No >= c.from && l.No <= c.to {
					g.Fill(gx+gutCode-4, y, rowX1, y+lhCode, t.YouWash)
				}
			}
			if compose && l.No >= 160 && l.No <= 164 {
				tw := g.Tw(untab(l.Text), t.mono(szCode, 400))
				g.Fill(gutCode, y, gutCode+tw+6, y+lhCode, t.SelBg)
			}
			if l.No == caretLine && !compose {
				cx := gx + gutCode + g.Tw(untab(l.Text), t.mono(szCode, 400))
				g.Fill(cx, y+2, cx+2, y+lhCode-2, t.You)
			}
			drawCode(g, t, gx, y, rowX1, ls[i:i+1], bars, false)
			if !wide {
				for _, c := range here {
					if l.No == c.to {
						// no margin: the note sits under the last line of its range
						ix := gx + gutCode + 20
						h := note(g, t, ix, y+lhCode+2, minf(g.W-ix-pad, 560), c, isOpen(c))
						y += h + 4
					}
				}
			}
			y += lhCode
		}
		for _, m := range margin { // closed first, the open one on top
			if !isOpen(m.c) {
				note(g, t, noteX, m.y, noteColW, m.c, false)
			}
		}
		for _, m := range margin {
			if isOpen(m.c) {
				note(g, t, noteX, m.y, noteColW, m.c, true)
			}
		}
		g.Pop()
		if compose {
			// the comment box: anchored under the last selected line
			by := top + float32(165-first)*lhCode + 4
			bx := float32(gutCode + 28)
			bw := minf(460, g.W-bx-16)
			g.Shadow(bx, by, bx+bw, by+112, 10, t.Shadow)
			g.RR(bx, by, bx+bw, by+112, 10, t.Float)
			g.Ring(bx, by, bx+bw, by+112, 10, 1, t.HairStrong)
			g.T(bx+14, by+22, "Comment on lines 160–164", t.ui(szSmall, 400), t.Text2)
			Field(g, t, bx+12, by+32, bw-24, 36, "why delete on every path? one defer would", "", t.prose(szUI, 400), true)
			x := bx + 14
			x += KeyCap(g, t, x, by+80, "↩") + 6
			x = g.T(x, by+93, "add", t.ui(szSmall, 400), t.Text2) + 16
			x += KeyCap(g, t, x, by+80, "⌘↩") + 6
			x = g.T(x, by+93, "add and send", t.ui(szSmall, 400), t.Text2) + 16
			x += KeyCap(g, t, x, by+80, "esc") + 6
			g.T(x, by+93, "cancel", t.ui(szSmall, 400), t.Text2)
		}
		Scrollbar(g, t, g.W, top, bottom, 0.52, 0.71, map[float32]Color{0.55: t.You, 0.62: t.Agent, 0.66: t.You, 0.2: t.Agent, 0.86: t.Needs}, false)
	}
}

func minf(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

// What the file screen shows; variables so attack.go can swap in hostile content.
var (
	fileDir, fileName, fileSym = "wire/", "client.go", "func (c *Client) call"
	fileSrc                    = srcCall
)
