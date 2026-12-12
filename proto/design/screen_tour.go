package main

const srcWrite = `
func (l *link) write(k Kind, id uint64, body []byte) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	return WriteFrame(l.rw, l.max, k, id, body)
}
`

const diffWriter = `
+// writer is the only goroutine that writes requests to the stream.
+func (c *Client) writer() {
+	for f := range c.out {
+		if err := c.l.write(f.k, f.id, f.body); err != nil {
+			c.fail(linkError(err))
+			return
+		}
+	}
+}
`

// Tour text; variables so attack.go can swap in hostile content.
var (
	tourTitle  = "Calls honour their deadline on a stalled stream"
	tourAnswer = "A call with a 200 ms deadline could wait for ever when the other side stopped reading. Requests now leave through one writer goroutine; a caller waits only on a channel."
	tourPara1  = "`write` holds the link’s lock across a blocking write. The deadline was only looked at after it returned."
	tourPath1  = "wire/conn.go"
	tourNote   = "Who closes c.out?"
)

var stops = []struct{ title, at string }{
	{"The cause", "conn.go:71"},
	{"The fix", "client.go:171"},
	{"What it costs", "client.go:96"},
	{"What I did not do", "hub.go:88"},
	{"Your call", ""},
}

// excerpt draws a code block of a tour: a header line, then the real code on
// the panel colour. Its state is named only when it is not "live and as written".
func excerpt(g *G, t *Theme, x, y, w float32, path, rng, state string, ls []CodeLine, diff bool) float32 {
	h := float32(len(ls))*lhCode + 16
	ex := g.T(x, y+14, path, t.ui(szSmall, wMedium), t.Text2)
	g.T(ex+2, y+14, rng, t.ui(szSmall, 400), t.Text3)
	if state != "" {
		xr := g.TR(x+w, y+14, state, t.ui(szSmall, 400), t.Needs)
		Dot(g, xr-9, y+10, t.Needs)
	}
	y += 24
	g.RR(x, y, x+w, y+h, 8, t.Panel)
	g.Clip(x, y, x+w, y+h)
	sv := *t
	sv.Bg = t.Panel
	sv.derive(0.14, 0.32, 0.3, 0.07, 0.04, 0.1)
	if !t.Dark {
		sv.derive(0.10, 0.26, 0.2, 0.06, 0.035, 0.08)
	}
	drawCode(g, &sv, x-4, y+8, x+w, ls, nil, diff)
	g.Pop()
	return y + h
}

func stopHead(g *G, t *Theme, x, y float32, n int, title string) float32 {
	g.TR(x-12, y+20, itoa(n), t.ui(szHead, 400), t.Text3)
	g.T(x, y+20, title, t.ui(szHead, wBold), t.Text)
	return y + 32
}

func tourScreen(t *Theme, end bool, proseFam string) func(g *G) {
	return func(g *G) {
		tt := *t
		if proseFam != "" {
			tt.Prose = proseFam
		}
		t := &tt
		g.Fill(0, 0, g.W, g.H, t.Bg)
		phone := g.W < 600
		wide := g.W >= 1280
		x := g.T(pad, 25, "Tour", t.ui(szUI, wBold), t.Text)
		g.T(x+12, 25, "claude  ·  wire deadline", t.ui(szUI, 400), t.Text2)
		xr := HelpCap(g, t, g.W-pad)
		if !phone {
			g.TR(xr, 25, "5 stops  ·  2 seen", t.ui(szSmall, 400), t.Text2)
		}
		colW := float32(760)
		cx := (g.W - colW) / 2
		if !wide {
			cx = 56
			if g.W-cx-pad < colW {
				colW = g.W - cx - pad
			}
		}
		if phone {
			cx, colW = pad, g.W-2*pad
		}
		pf := t.prose(szProse, 400)
		g.Clip(0, headerH, g.W, g.H)
		y := float32(headerH + 28)
		if wide {
			// outline: the stops, in the left margin, always in view
			oy := float32(headerH + 44)
			for i, s := range stops {
				f, c := t.ui(szSmall, 400), t.Text2
				cur := i == 0
				if end {
					cur = i == 4
				}
				if cur {
					f, c = t.ui(szSmall, wBold), t.Text
				}
				g.T(pad+14, oy, itoa(i+1), t.ui(szSmall, 400), t.Text3)
				g.T(pad+32, oy, s.title, f, c)
				if (i < 2 && !end) || (end && i < 4) {
					// seen: a quiet check after the title
					xx := pad + 32 + g.Tw(s.title, f) + 8
					g.Line(1.3, t.Text3, P(xx, oy-4), P(xx+2.5, oy-1.5), P(xx+7, oy-7))
				}
				oy += 26
			}
		}
		if !end {
			for _, l := range g.Wrap(tourTitle, t.prose(szTitle, wBold), colW) {
				g.T(cx, y+22, l, t.prose(szTitle, wBold), t.Text)
				y += 30
			}
			y += 10
			y = g.Para(cx, y+16, tourAnswer, pf, t.Text, colW, lhProse)
			y += 4
			if !wide {
				// no margin for the outline: the stops are listed once, here
				for i, s := range stops {
					g.T(cx, y+18, itoa(i+1), t.ui(szUI, 400), t.Text3)
					g.T(cx+20, y+18, s.title, t.ui(szUI, wMedium), t.Text)
					g.TR(cx+colW, y+18, s.at, t.ui(szSmall, 400), t.Text3)
					y += rowH
				}
				y += 8
			}
			y += 12
			sx := cx
			if phone {
				sx = cx + 18
			}
			y = stopHead(g, t, sx, y, 1, "The cause")
			y = g.ParaRich(cx, y+16, tourPara1, pf, t.mono(13.5, 400), t.Text, t.Text, colW, lhProse)
			y = excerpt(g, t, cx, y, colW, tourPath1, ":71–75", "", lines(71, srcWrite), false)
			y += 28
			y = stopHead(g, t, sx, y, 2, "The fix")
			y = g.ParaRich(cx, y+16, "One goroutine owns the stream. `call` hands it a frame and gives up when its context does.", pf, t.mono(13.5, 400), t.Text, t.Text, colW, lhProse)
			y = excerpt(g, t, cx, y, colW, "wire/client.go", ":118–126", "edited since the tour was written", diffLines(118, 118, diffWriter), true)
			if g.W >= 1440 {
				c := comment{"client.go", 120, 120, tourNote, cDraft, ""}
				note(g, t, cx+colW+pad, y-150, noteColW, c, true)
			}
		} else {
			y = stopHead(g, t, cx, y, 4, "What I did not do")
			y = g.Para(cx, y+16, "Subscriptions still push under the hub’s lock. A slow subscriber now loses events and is told so; it no longer blocks the others.", pf, t.Text, colW, lhProse)
			// a claim: what the agent said, beside what the editor counted
			y += 4
			g.RR(cx, y, cx+colW, y+64, 8, t.Panel)
			g.T(cx+16, y+25, "claude says", t.ui(szSmall, wMedium), t.Agent)
			g.T(cx+16+g.Tw("claude says", t.ui(szSmall, wMedium))+8, y+25, "call has 9 callers and none passes a nil context.", t.prose(szUI, 400), t.Text)
			g.Line(1.6, t.Text2, P(cx+16, y+44), P(cx+19, y+47), P(cx+25, y+40))
			ex := g.T(cx+32, y+48, "9 callers found by name", t.ui(szSmall, 400), t.Text2)
			Dot(g, ex+20, y+44, t.Needs)
			ex = g.T(ex+29, y+48, "“nil context” cannot be checked without a language server", t.ui(szSmall, 400), t.Text2)
			Chevron(g, t, cx+colW-20, y+32, false, t.Text3)
			y += 64 + 32
			y = stopHead(g, t, cx, y, 5, "Your call")
			// a question: the one filled button on the page
			qh := float32(150)
			g.RR(cx, y+6, cx+colW, y+6+qh, 8, t.NeedsWash)
			g.Fill(cx, y+14, cx+2, y+qh-2, t.Needs)
			qy := g.ParaRich(cx+18, y+34, "`write` is now used only by the handshake and by `writer`. Keep it for those two, or remove it and change 20 call sites in the tests?", pf, t.mono(13.5, 400), t.Text, t.Text, colW-36, lhProse)
			bx := cx + 18
			bx += Button(g, t, bx, qy, "Keep for the handshake", "1", btnPrimary, stRest) + 8
			bx += Button(g, t, bx, qy, "Remove it", "2", btnQuiet, stRest) + 8
			Button(g, t, bx, qy, "Say something else", "c", btnBare, stRest)
			g.T(cx+18, qy+50, "claude is stopped on this  ·  an answer is sent after 5 s, alone  ·  your 3 drafts stay", t.ui(szSmall, 400), t.Text2)
			y += qh + 36
			// the tail: what the tour did not show, counted, never dropped
			g.Fill(cx, y, cx+colW, y+1, t.Hair)
			y += 14
			g.T(cx, y+16, "Not on this tour", t.ui(szUI, wMedium), t.Text)
			g.T(cx+g.Tw("Not on this tour", t.ui(szUI, wMedium))+10, y+16, "235 of 240 changes  ·  28 to read  ·  212 proved", t.ui(szSmall, 400), t.Text2)
			Button(g, t, cx+colW-g.Tw("Open the review", t.ui(szUI, wMedium))-24-26, y-2, "Open the review", "⌘2", btnQuiet, stRest)
		}
		g.Pop()
	}
}
