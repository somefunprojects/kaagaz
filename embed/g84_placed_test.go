package embed

// R84, round 7's promise: the comment key acts when the lines under the
// caret were in the latest painted frame and are byte for byte as it
// painted them; edits elsewhere never refuse, and no sequence loops (R60a).

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// g84AgentLine replaces line (from 1) of path with with, as the agent, on
// the UI goroutine.
func g84AgentLine(t *testing.T, ws *ui.Workspace, path string, line int, with string) {
	b := ws.DocumentOf(path).Buf
	s := b.Snapshot()
	tx := s.Text()
	a, z := tx.LineStart(line-1), tx.LineEnd(line-1)
	cs, err := change.New(tx.Len(), change.Replace{Start: a, End: z, Text: with})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

var g84Key = port.KeyEvent{Key: port.KeyRune, Rune: 'C', Mods: port.ModCtrl | port.ModAlt}

// The agent edits line 2 at every frame for two seconds; the person, whose
// caret is on line 10, presses the comment key once: the box opens on line
// 10 at that first press.
func TestG84StreamElsewhereOneKeyOpens(t *testing.T) {
	t.Parallel() // two seconds each: together, inside check fast's five minutes
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.settle()
	keyed := false
	for i, end := 0, time.Now().Add(2*time.Second); time.Now().Before(end); i++ {
		p.sf.on(func(c port.Client, h port.Host) {
			g84AgentLine(t, p.ed.cl.ws.Load(), r4File, 2, strings.Repeat("x", i%7))
			if !keyed && i == 10 {
				c.Event(h, g84Key) // after an edit no frame painted yet
				keyed = true
			}
		})
		p.frame()
	}
	if !p.composing() {
		t.Fatalf("one comment key while the agent edits line 2: refused %q", p.note())
	}
	p.say(g84Words)
	p.send()
	p.wantOne(r4At(10, "target new"))
}

// The same with the person's press made while the stream runs: one press on
// line 10, then one comment key, both between an edit and its frame.
func TestG84StreamElsewherePressThenKeyOpens(t *testing.T) {
	t.Parallel() // two seconds each: together, inside check fast's five minutes
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	at := p.r4Line(10, "target new")
	for i, end := 0, time.Now().Add(2*time.Second); time.Now().Before(end); i++ {
		p.sf.on(func(c port.Client, h port.Host) {
			g84AgentLine(t, p.ed.cl.ws.Load(), r4File, 2, strings.Repeat("x", i%7))
			switch i {
			case 10:
				c.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
				c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
			case 20:
				c.Event(h, g84Key)
			}
		})
		p.frame()
	}
	if !p.composing() {
		t.Fatalf("one press and one comment key while the agent edits line 2: refused %q", p.note())
	}
	p.say(g84Words)
	p.send()
	p.wantOne(r4At(10, "target new"))
}

// The agent rewrites the caret's own line again and again: each comment key
// pressed between such an edit and its frame refuses, saying "press again",
// and nothing hangs.
func TestG84StreamOnTheLineRefusesEachTime(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	for i := range 20 {
		p.settle()
		p.press(p.r4Line(10, "target new"), 1, 0) // a refusal holds the keys until a press (E1)
		p.sf.on(func(c port.Client, h port.Host) {
			g84AgentLine(t, p.ed.cl.ws.Load(), r4File, 10, "target new"+strings.Repeat("!", i%5+1))
			c.Event(h, g84Key)
		})
		p.frame()
		if p.composing() || !strings.Contains(p.note(), "try again") {
			t.Fatalf("key %d after the agent rewrote line 10, before its frame: composing %v, note %q", i, p.composing(), p.note())
		}
	}
}

// Clicks into code while the agent edits line 2 at every frame: each click,
// made between an edit and its frame, puts the caret on the line clicked at
// once.
func TestG84StreamElsewhereClicksLandFirstTime(t *testing.T) {
	t.Parallel() // two seconds each: together, inside check fast's five minutes
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	lines := map[int]string{10: "target new", 12: "", 5: "bodyE"}
	at := map[int]port.Point{}
	for ln, text := range lines {
		if text != "" {
			at[ln] = p.r4Line(ln, text)
		}
	}
	clicks := 0
	for i, end := 0, time.Now().Add(2*time.Second); time.Now().Before(end); i++ {
		ln := []int{10, 5}[i%2]
		p.sf.on(func(c port.Client, h port.Host) {
			g84AgentLine(t, p.ed.cl.ws.Load(), r4File, 2, strings.Repeat("x", i%7))
			c.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: at[ln], Clicks: 1})
			c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at[ln]})
		})
		if s := p.ed.State(); s.Selection != (Lines{ln, ln}) || strings.Contains(p.note(), "press again") {
			t.Fatalf("click %d on line %d while the agent edits line 2: caret on %v, note %q", i, ln, s.Selection, p.note())
		}
		clicks++
		p.frame()
	}
	t.Logf("%d clicks, each placed at once", clicks)
}

// The person types on line 10 and presses the comment key before a frame
// painted what was typed: their own edit counts as seen.
func TestG84TypedThenKeyBeforeTheFrame(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	_, end := p.seeLine(10, "target new")
	p.press(port.Point{X: end.X + 40, Y: end.Y}, 1, 0)
	p.settle()
	p.sf.on(func(c port.Client, h port.Host) {
		ti := c.TextInput()
		a, b := ti.Selection()
		ti.ReplaceText(min(a, b), max(a, b), "!")
		c.Event(h, g84Key)
	})
	p.frame()
	if !p.composing() {
		t.Fatalf("typed on line 10, then the key before the frame: refused %q", p.note())
	}
	p.say(g84Words)
	p.send()
	p.wantOne(r4At(10, "target new!"))
}

// The same in an excerpt of each List: the agent rewrites line 9 (inside
// the excerpt, above the line clicked) at every frame; each click on line 10
// as painted, made between an edit and its frame, lands at once; then the
// comment key comments on line 10.
func TestG84StreamExcerptClicksLandFirstTime(t *testing.T) {
	t.Parallel() // two seconds each: together, inside check fast's five minutes
	for _, s := range []ev12Surface{ev12Multi, ev12Review} {
		t.Run(string(s), func(t *testing.T) {
			t.Parallel()
			root, head := r4Roots()[0].mk(t)
			p := ev12New(t, root, head, "")
			p.into(s, r4File)
			at := p.r4Line(10, "target new")
			clicks := 0
			for i, end := 0, time.Now().Add(2*time.Second); time.Now().Before(end); i++ {
				if s == ev12Review && i > 0 {
					// R117 A: the agent's edit of line 9 paints its removed row
					// above it while the line differs from the base, so line
					// 10 moves a row as the edit comes and goes: aim where it is
					at = p.r4Line(10, "target new")
				}
				p.sf.on(func(c port.Client, h port.Host) {
					g84AgentLine(t, p.ed.cl.ws.Load(), r4File, 9, "bodyI"+strings.Repeat("x", i%7))
					c.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
					c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
				})
				if n := p.note(); strings.Contains(n, "press again") {
					t.Fatalf("click %d on line 10 while the agent edits line 9: %q", i, n)
				}
				clicks++
				p.frame()
			}
			t.Logf("%d clicks, none refused", clicks)
			p.sf.on(func(c port.Client, h port.Host) {
				g84AgentLine(t, p.ed.cl.ws.Load(), r4File, 9, "bodyI")
				c.Event(h, g84Key)
			})
			p.frame()
			if !p.composing() {
				t.Fatalf("the comment key after the clicks: refused %q", p.note())
			}
			p.say(g84Words)
			p.send()
			p.wantOne(r4At(10, "target new"))
		})
	}
}
