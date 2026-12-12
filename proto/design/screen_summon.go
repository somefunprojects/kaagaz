package main

import "strings"

type srow struct {
	name, dir, right string
	dot              Color
	keys             []string
	kind             string
}

// matchSpans emphasises the typed letters by weight alone (colour is taken).
func drawMatch(g *G, t *Theme, x, y float32, s, q string, f Font, c Color) float32 {
	if q == "" {
		return g.T(x, y, s, f, c)
	}
	i := strings.Index(strings.ToLower(s), strings.ToLower(q))
	if i < 0 {
		return g.T(x, y, s, f, c)
	}
	b := f
	b.Weight = wBold
	x = g.T(x, y, s[:i], f, c)
	x = g.T(x, y, s[i:i+len(q)], b, t.Text)
	return g.T(x, y, s[i+len(q):], f, c)
}

// summonPanel draws the one box: 48 px input, 32 px rows, 12 px radius.
func summonPanel(g *G, t *Theme, x, y, w float32, typed, placeholder, q string, rows []srow, sel int, hint bool, preview []CodeLine) float32 {
	h := float32(48 + len(rows)*32 + 8)
	if hint {
		h += 30
	}
	if preview != nil {
		h += float32(len(preview))*lhCode + 16
	}
	g.Shadow(x, y, x+w, y+h, 12, t.Shadow)
	g.RR(x, y, x+w, y+h, 12, t.Float)
	g.Ring(x, y, x+w, y+h, 12, 1, t.HairStrong)
	f := t.ui(szProse, 400)
	if typed == "" {
		g.T(x+18, y+30, placeholder, f, t.Text3)
		g.Fill(x+18, y+15, x+20, y+35, t.You)
	} else {
		ex := g.T(x+18, y+30, typed, f, t.Text)
		g.Fill(ex+1, y+15, ex+3, y+35, t.You)
	}
	g.Fill(x+1, y+48, x+w-1, y+49, t.Hair)
	ry := y + 52
	for i, r := range rows {
		if i == sel {
			g.RR(x+6, ry, x+w-6, ry+32, 6, t.RowSel)
		}
		tx := x + 18
		if r.kind != "" {
			g.Ring(tx, ry+8, tx+16, ry+24, 4, 1, t.HairStrong)
			g.TC(tx+8, ry+20, r.kind, t.ui(szMicro, 400), t.Text2)
			tx += 26
		}
		nf := t.ui(szUI, 400)
		if r.kind != "" {
			nf = t.mono(szCode, 400)
		}
		// right side first, so the path knows how much room is left
		xr := x + w - 18
		for k := len(r.keys) - 1; k >= 0; k-- {
			kw := g.Tw(r.keys[k], t.ui(szMicro, 400)) + 10
			if kw < 18 {
				kw = 18
			}
			KeyCap(g, t, xr-kw, ry+7, r.keys[k])
			xr -= kw + 4
		}
		if r.right != "" {
			xr = g.TR(xr, ry+21, r.right, t.ui(szSmall, 400), t.Text3)
			if r.dot == 1 {
				AgentMark(g, t, xr-9, ry+17)
				xr -= 16
			} else if r.dot != 0 {
				Dot(g, xr-9, ry+17, r.dot)
				xr -= 16
			}
		}
		ex := drawMatch(g, t, tx, ry+21, r.name, q, nf, t.Text)
		if r.dir != "" {
			avail := xr - 16 - (ex + 10)
			if avail > 30 {
				g.T(ex+10, ry+21, g.TruncHead(r.dir, t.ui(szSmall, 400), avail), t.ui(szSmall, 400), t.Text3)
			}
		}
		ry += 32
	}
	if preview != nil {
		g.Fill(x+1, ry+4, x+w-1, ry+5, t.Hair)
		g.Clip(x+1, ry+8, x+w-1, ry+8+float32(len(preview))*lhCode)
		g.Fill(x+1, ry+8+lhCode, x+w-1, ry+8+2*lhCode, t.RowSel)
		drawCodeOn(g, t, x+1, ry+8, x+w-1, preview)
		g.Pop()
		ry += float32(len(preview))*lhCode + 16
	}
	if hint {
		g.Fill(x+1, ry+2, x+w-1, ry+3, t.Hair)
		hx := x + 18
		for _, p := range [][2]string{{">", "commands"}, {"@", "symbols"}, {":", "line"}, {"#", "text"}, {"?", "keys"}} {
			hx += KeyCap(g, t, hx, ry+10, p[0]) + 6
			hx = g.T(hx, ry+23, p[1], t.ui(szSmall, 400), t.Text3) + 16
		}
	}
	return y + h
}

// drawCodeOn is drawCode on the current surface colour (no clip of its own bg).
func drawCodeOn(g *G, t *Theme, x0, y, x1 float32, ls []CodeLine) {
	drawCode(g, t, x0, y, x1, ls, nil, false)
}

var fileRows = []srow{
	{name: "client.go", dir: "wire/", right: "4 to review", dot: 1},
	{name: "client.go", dir: "cmd/dt/", right: "open"},
	{name: "client_test.go", dir: "cmd/dt/"},
	{name: "09-client-server.md", dir: "notes/design/"},
	{name: "clients_generated_stub.go", dir: "review/reviewdoc/internal/fixtures/testdata/long/enough/to/need/cutting/"},
	{name: "cliptext.go", dir: "view/"},
}

func summonScreen(t *Theme) func(g *G) {
	under := fileScreen(t, false)
	return func(g *G) {
		under(g)
		w := float32(640)
		if g.W < 680 {
			w = g.W - 16
		}
		rows := append([]srow{}, fileRows...)
		rows[0].dot = t.Needs
		summonPanel(g, t, (g.W-w)/2, 88, w, "cli", "", "cli", rows, 0, false, nil)
	}
}

func summonModes(t *Theme) func(g *G) {
	return func(g *G) {
		g.Fill(0, 0, g.W, g.H, t.Bg)
		w := (g.W - 4*pad) / 3
		x := float32(pad)
		lab := func(s string) { g.T(x+4, 34, s, t.ui(szSmall, 400), t.Text3) }
		lab("Empty: what needs you first, then recent")
		summonPanel(g, t, x, 48, w, "", "Go to file, or type > @ : #", "", []srow{
			{name: "client.go", dir: "wire/", right: "4 to review", dot: t.Needs},
			{name: "hub.go", dir: "wire/", right: "changed after review", dot: t.Needs},
			{name: "queue.go", dir: "wire/", right: "changed by claude", dot: 1},
			{name: "14-visual-design.md", dir: "notes/design/", right: "recent"},
			{name: "control.go", dir: "ui/", right: "recent"},
		}, 0, true, nil)
		x += w + pad
		lab("> commands, with their keys")
		summonPanel(g, t, x, 48, w, "> rev", "", "rev", []srow{
			{name: "Review: open", keys: []string{"⌘", "2"}},
			{name: "Review: next unreviewed", keys: []string{"n"}},
			{name: "Review: mark reviewed and go on", keys: []string{"space"}},
			{name: "Review: show in file order", keys: []string{"F"}},
			{name: "Revert this change", keys: []string{"x"}},
		}, 1, false, nil)
		x += w + pad
		lab("@ symbols in this file")
		summonPanel(g, t, x, 48, w, "@ ca", "", "ca", []srow{
			{name: "call", kind: "ƒ", dir: "(c *Client)", right: "142"},
			{name: "cancel", kind: "ƒ", dir: "(c *Client)", right: "203"},
			{name: "cancelSub", kind: "ƒ", dir: "(c *Client)", right: "211"},
			{name: "Call", kind: "T", dir: "struct", right: "38"},
		}, 0, false, nil)
		x = pad
		g.T(x+4, 330, ": a line, with the place shown before you go", t.ui(szSmall, 400), t.Text3)
		summonPanel(g, t, x, 344, w, ":176", "", "", []srow{{name: "Line 176 of 248", dir: "wire/client.go"}}, 0, false, lines(175, "\tcase <-ctx.Done():\n\t\tdrop()\n\t\treturn id, ctx.Err()"))
		x += w + pad
		g.T(x+4, 330, "? keys for where you are (replaces the strip of key hints)", t.ui(szSmall, 400), t.Text3)
		summonPanel(g, t, x, 344, w, "?", "", "", []srow{
			{name: "Comment on the selection", keys: []string{"⌘", "K"}},
			{name: "Send the batch", keys: []string{"⌘", "↩"}},
			{name: "Next thing that needs you", keys: []string{"⌘", "J"}},
			{name: "Back", keys: []string{"ctrl", "-"}},
			{name: "Waiting for you", keys: []string{"⌘", "1"}},
		}, -1, false, nil)
		x += w + pad
		g.T(x+4, 330, "Nothing found: one line, no picture", t.ui(szSmall, 400), t.Text3)
		summonPanel(g, t, x, 344, w, "qzx", "", "", []srow{{name: "No file matches. # searches text."}}, -1, false, nil)
	}
}

// ---------------------------------------------------------------- waiting for you

// The queue's question; variables so attack.go can swap in hostile content.
var (
	queueQuestion = "Keep write for the handshake only, or remove it? Removing it touches 20 call sites."
	queueOpt1     = "Keep for the handshake"
)

func queueScreen(t *Theme, empty bool) func(g *G) {
	under := fileScreen(t, false)
	return func(g *G) {
		under(g)
		w := float32(720)
		if g.W < 760 {
			w = g.W - 16
		}
		x, y := (g.W-w)/2, float32(88)
		phone := g.W < 600
		if phone {
			y = 56
		}
		h := float32(436)
		if phone {
			h = 560
		}
		if empty {
			h = 104
		}
		g.Shadow(x, y, x+w, y+h, 12, t.Shadow)
		g.RR(x, y, x+w, y+h, 12, t.Float)
		g.Ring(x, y, x+w, y+h, 12, 1, t.HairStrong)
		ex := g.T(x+20, y+30, "Waiting for you", t.ui(szProse, wBold), t.Text)
		if empty {
			g.T(x+20, y+68, "Nothing. Two agents are working; neither needs you.", t.prose(szUI, 400), t.Text2)
			return
		}
		g.T(ex+10, y+30, "5", t.ui(szProse, 400), t.Text3)
		g.TR(x+w-20, y+30, "oldest blocked agent first", t.ui(szSmall, 400), t.Text3)
		g.Fill(x+1, y+48, x+w-1, y+49, t.Hair)
		ry := y + 56
		// 1. a question: answerable here; the agent is stopped on it
		g.RR(x+6, ry, x+w-6, ry+104, 8, t.RowSel)
		if phone {
			g.RR(x+6, ry, x+w-6, ry+176, 8, t.RowSel)
		}
		Dot(g, x+26, ry+20, t.Needs)
		g.T(x+40, ry+24, "claude asks", t.ui(szSmall, wMedium), t.Agent)
		g.T(x+40+g.Tw("claude asks", t.ui(szSmall, wMedium))+8, ry+24, "wire deadline", t.ui(szSmall, 400), t.Text3)
		g.TR(x+w-20, ry+24, "stopped 4 min", t.ui(szSmall, 400), t.Needs)
		py := g.Para(x+40, ry+46, queueQuestion, t.prose(szProse, 400), t.Text, w-80, 22)
		bx := x + 40
		bx += Button(g, t, bx, py-8, queueOpt1, "1", btnQuiet, stFocus) + 8
		if phone {
			bx = x + 40
			py += 34
		}
		bx += Button(g, t, bx, py-8, "Remove it", "2", btnQuiet, stRest) + 8
		if !phone {
			Button(g, t, bx, py-8, "Look first", "↩", btnBare, stRest)
		}
		ry += 112
		if phone {
			ry += 56
		}
		type q struct {
			dot        Color
			title, sub string
			who, right string
		}
		for _, r := range []q{
			{t.Needs, "Review: calls honour their deadline", "240 changes in 40 files  ·  28 to read  ·  212 proved", "claude", "12 min"},
			{t.Needs, "1 change after you reviewed it", "wire/hub.go", "claude", "9 min"},
			{1, "2 answers to your comments", "wire/client.go", "claude", "6 min"},
			{t.Del, "go test ./wire/... failed", "TestImportRules  ·  spikes/embed imports a toolkit", "task", "2 min"},
		} {
			if r.dot == 1 {
				AgentMark(g, t, x+26, ry+18)
			} else {
				Dot(g, x+26, ry+18, r.dot)
			}
			g.T(x+40, ry+22, g.Trunc(r.title, t.ui(szUI, wMedium), w-150), t.ui(szUI, wMedium), t.Text)
			g.T(x+40, ry+40, g.Trunc(r.sub, t.ui(szSmall, 400), w-150), t.ui(szSmall, 400), t.Text2)
			g.TR(x+w-20, ry+22, r.right, t.ui(szSmall, 400), t.Text3)
			g.TR(x+w-20, ry+40, r.who, t.ui(szSmall, 400), t.Text3)
			ry += 56
		}
		g.Fill(x+1, ry+4, x+w-1, ry+5, t.Hair)
		Chevron(g, t, x+26, ry+24, false, t.Text3)
		g.T(x+40, ry+28, "3 more that can wait", t.ui(szSmall, 400), t.Text2)
		if !phone {
			g.T(x+40+g.Tw("3 more that can wait", t.ui(szSmall, 400))+10, ry+28, "finished sessions, a tour, a saved search", t.ui(szSmall, 400), t.Text3)
		}
	}
}
