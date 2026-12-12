package view

import (
	"fmt"
	"math/rand"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Every step here has another writer commit between the moment the editor
// reads the head and what it does next (hookSource, from the review). The
// class of bug this guards against is a position computed at one revision
// and used at another: whatever the editor does must come out as if the
// other writer had finished first.
func TestEveryStepWithAWriterInBetween(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		r := rand.New(rand.NewSource(seed))
		x := newHarness(t, numbered(300))
		src := &hookSource{buf: x.doc.Buf}
		x.ed.Src = src
		x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 100 * 21}})
		x.frame()
		agent := func(lines int) func() {
			return func() {
				b := x.doc.Buf
				s := b.Snapshot()
				at := 0
				if r.Intn(2) == 0 { // or somewhere in the first 50 lines, always above the view
					at = s.Text().LineStart(r.Intn(50))
				}
				cs, _ := change.New(s.Text().Len(), change.Replace{Start: at, End: at, Text: strings.Repeat("agent\n", lines)})
				if _, err := b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
					t.Error(err)
				}
			}
		}
		for step := 0; step < 150; step++ {
			x.frame()
			top := x.ed.TopLine()
			lines := strings.Split(x.text(), "\n")
			src.hook = agent(1 + r.Intn(3))
			fail := func(format string, a ...any) {
				t.Helper()
				t.Fatalf("seed %d step %d: %s", seed, step, fmt.Sprintf(format, a...))
			}
			switch r.Intn(5) {
			case 0: // scroll k lines: the line that was k below the top is the top
				k := r.Intn(7) - 3
				if top+k < 0 || top+k >= len(lines)-1 {
					k = 0
				}
				x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: float32(k) * 21}})
				x.frame()
				if got := x.ed.line(x.ed.TopLine()); got != lines[top+k] {
					fail("scrolled %d lines from %q: the top line is %q, want %q", k, lines[top], got, lines[top+k])
				}
			case 1: // type: the text lands at the caret and the caret after it
				was := x.ed.sel.Main().Head // of the revision before the hook fires
				word := fmt.Sprintf("<%d>", step)
				before := lines2off(lines, was)
				x.doArgs("edit.insert", Args{Text: word})
				h := x.ed.Selections().Main().Head
				txt := x.text()
				if h < len(word) || txt[h-len(word):h] != word {
					fail("after typing %q the caret is at %d, after %q", word, h, txt[max(0, h-12):h])
				}
				if !strings.HasPrefix(txt[h:], before) {
					fail("typed text landed before %q, the caret was before %q", txt[h:min(len(txt), h+12)], before)
				}
			case 2: // a composition: the marked text is what the input method typed
				a, _ := x.ed.Selection()
				x.ed.ReplaceText(a, a, "k")
				src.hook = agent(1)
				_, h := x.ed.Selection()
				x.ed.SetMarkedRange(h-1, h)
				ms, me, ok := x.ed.MarkedRange()
				if !ok || x.ed.TextForRange(ms, me) != "k" {
					fail("marked text %q (%v)", x.ed.TextForRange(ms, me), ok)
				}
				// the platform asks, a writer commits, the platform acts on
				// the answer it got
				src.hook = agent(2)
				ms, me, _ = x.ed.MarkedRange()
				x.ed.ReplaceText(ms, me, "か")
				ms, me, _ = x.ed.MarkedRange()
				if got := x.ed.TextForRange(ms, me); got != "か" {
					fail("marked text %q after the update", got)
				}
				x.ed.SetMarkedRange(0, 0)
			case 3: // a click, then a drag: the gesture's origin moves with the text
				x.press(top+3, 2, 1, 0)
				o := x.ed.sel.Main().Head
				want := x.ed.line(x.ed.pt(o).Line)
				src.hook = agent(2)
				x.dragTo(x.ed.TopLine()+5, 4)
				x.release()
				m := x.ed.Selections().Main()
				if got := x.ed.line(x.ed.pt(m.Anchor).Line); got != want {
					fail("the drag began on %q, its anchor is now on %q", want, got)
				}
			case 4:
				x.do([]string{"cursor.lineDown", "select.wordRight", "cursor.lineEnd", "delete.charLeft", "edit.newline"}[r.Intn(5)])
			}
			b := boundaries(x.text())
			for _, rg := range x.ed.Selections().Ranges() {
				if !b[rg.Anchor] || !b[rg.Head] {
					fail("selection %s off a caret stop", x.sel())
				}
			}
			x.setSel(0, selection.Caret(x.ed.text.LineStart(x.ed.TopLine()+2+r.Intn(10))+r.Intn(4)))
		}
	}
}

// lines2off returns up to 12 bytes of the text that starts at offset off.
func lines2off(lines []string, off int) string {
	txt := strings.Join(lines, "\n")
	return txt[off:min(len(txt), off+12)]
}

// A change committed by another goroutine asks for a frame; the editor's
// own typing does not ask for a second one.
func TestOffThreadChangeWakesTheView(t *testing.T) {
	x := newHarness(t, "one\ntwo\n")
	var woke atomic.Int32
	x.ed.SetWake(func() { woke.Add(1) })
	x.typ("abc")
	x.do("edit.undo")
	x.do("agent.simulateEdit") // the stand-in agent runs on the UI goroutine
	if n := woke.Load(); n != 0 {
		t.Errorf("the editor woke itself %d times for its own edits", n)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s := x.doc.Buf.Snapshot()
		cs, _ := change.New(s.Text().Len(), change.Replace{Text: "from elsewhere\n"})
		x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs})
	}()
	<-done
	if n := woke.Load(); n != 1 {
		t.Errorf("woken %d times by an edit from another goroutine, want 1", n)
	}
	x.ed.Close()
	x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: x.doc.Buf.Snapshot().Rev(), Changes: mustInsert(x.doc.Buf.Snapshot().Text().Len(), "x")})
	if n := woke.Load(); n != 1 {
		t.Errorf("woken after Close")
	}
}

func mustInsert(n int, s string) change.Set {
	cs, err := change.New(n, change.Replace{Text: s})
	if err != nil {
		panic(err)
	}
	return cs
}

// Without a marker (a writer that never lets one be placed) the scroll
// anchor is a plain offset of the editor's revision, mapped like the rest.
func TestScrollAnchorWithoutAMarker(t *testing.T) {
	x := newHarness(t, numbered(300))
	x.ed.noMarker = true
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 100*21 + 5}})
	x.frame()
	y0, _ := visibleY(x.frame(), "line 104")
	x.ed.AgentReplace(0, 0, "a\nb\nc\n")
	x.ed.AgentReplace(x.ed.text.LineStart(20), x.ed.text.LineStart(40), "")
	if y, ok := visibleY(x.frame(), "line 104"); !ok || y != y0 {
		t.Errorf("line 104 at %v (drawn %v), was %v", y, ok, y0)
	}
	if x.doc.Buf.Snapshot().Markers().Len() != 0 {
		t.Error("a marker was placed")
	}
}
