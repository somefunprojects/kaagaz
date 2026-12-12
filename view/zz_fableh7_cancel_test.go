package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// h7 review, the last review of design 18. Found by the random run in
// backend/giosurface (TestFableH7Timing) and cut down here to the port's
// calls (h7Gio).

// fableProbe runs steps and reports a panic as a failure with the text.
func fableProbe(t *testing.T, x *harness, steps func()) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("panic: %v\nbuffer %q", p, x.doc.Buf.Snapshot().Text().String())
		}
	}()
	steps()
}

func fableCarets(n int) []selection.Range {
	var rs []selection.Range
	for i := range n {
		rs = append(rs, selection.Caret(2+5*i))
	}
	return rs
}

const fableText = "AAAA\nBBBB\nCCCC\n"

// The input method selects the clause it is converting inside its marked
// text (Kotoeri). The agent's edit lands inside that clause: the
// composition is cancelled and the agent's text stays (R87, design 18
// "Built"). The next character the person types must not take the agent's
// text with it. It does: the cancel leaves the main cursor a selection over
// the agent's text (two pieces are taken back, so the selection is mapped
// as a range, ime.go cancelComposition -> imeMapSel -> sel.Map), and the
// next key types over it.
func TestFableH7AgentTextInSelectedClauseThenKey(t *testing.T) {
	for _, cursors := range []int{1, 3} {
		for _, late := range []string{"key", "commit"} {
			t.Run(fmt.Sprintf("%dcursors/%s", cursors, late), func(t *testing.T) {
				x := newHarness(t, fableText)
				x.setSel(0, fableCarets(cursors)...)
				g := h7Ed(t, x)
				fableProbe(t, x, func() {
					g.markedSel("かなに", 1, 3) // "なに" is the clause
					g.frame()
					z2Agent(t, x, 2+6, 2+6, "Z") // between な and に
					if late == "commit" {
						// the input method commits before the platform hears
						g.commit("仮名に")
						g.frame()
					} else {
						g.frame() // the cancel is reported; Gio discards
					}
					g.commit("x") // the next key
					g.frame()
				})
				got := x.text()
				if !strings.Contains(got, "Z") {
					t.Errorf("text %q: the agent's Z is gone", got)
				}
				for _, c := range []string{"か", "な", "に", "仮", "名"} {
					if strings.Contains(got, c) {
						t.Errorf("text %q: %q of the cancelled composition is in it", got, c)
					}
				}
				if p := strings.NewReplacer("Z", "", "x", "").Replace(got); p != fableText {
					t.Errorf("text %q: the person's text is now %q, want %q", got, p, fableText)
				}
			})
		}
	}
}

// Two of the agent's entries reach the editor in one sync (it streams, and
// the editor looks at a frame or an event). The first takes the whole
// marked text out; the second puts text inside what a suspended cursor
// holds. The composition is cancelled and the agent's text stays. It does
// not: once the marked range is empty and nothing is left of it (markS ==
// markE, markLeft nil), advance no longer shows later entries to foreignHit
// (state.go: "if e.markS != e.markE || e.markLeft != nil"), so the second
// entry marks no slot hit, and the cancel puts back "what was there before"
// over the slot, the agent's text with it.
func TestFableH7AgentSecondEntryInSuspendedSlot(t *testing.T) {
	x := newHarness(t, fableText)
	x.setSel(0, fableCarets(3)...)
	g := h7Ed(t, x)
	fableProbe(t, x, func() {
		g.marked("かな")
		g.frame()
		if x.text() != "AAかなAA\nBBかなBB\nCCかなCC\n" {
			t.Fatalf("composing: %q", x.text())
		}
		z2Agent(t, x, 2, 8, "")    // the main cursor's marked text goes
		z2Agent(t, x, 10, 10, "Z") // between か and な on the second line
		g.marked("かなに")            // sent before the platform hears: it lands nowhere
		g.frame()
	})
	x.wantText("AAAA\nBBZBB\nCCCC\n")
}

// The same two entries where the second is elsewhere, before the marked
// text: the empty marked range is not carried through it (the same test in
// advance), so it is left at a stale byte. Beside text that is not ASCII
// that byte is inside a rune and the cancel panics (closeWith slices the
// text there); the workspace catches it ("INTERNAL ERROR") and the
// composition is left half cancelled.
func TestFableH7AgentSecondEntryBeforeEmptiedMark(t *testing.T) {
	for _, cursors := range []int{1, 3} {
		t.Run(fmt.Sprintf("%dcursors", cursors), func(t *testing.T) {
			text := "日本語\n日本語\n日本語\n"
			x := newHarness(t, text)
			var rs []selection.Range
			for i := range cursors {
				rs = append(rs, selection.Caret(9+10*i)) // the end of each line
			}
			x.setSel(0, rs...)
			g := h7Ed(t, x)
			fableProbe(t, x, func() {
				g.marked("か")
				g.frame()
				z2Agent(t, x, 9, 12, "") // the main cursor's marked text goes
				z2Agent(t, x, 0, 0, "Z") // and text comes before it
				g.marked("かな")           // sent before the platform hears: it lands nowhere
				g.frame()
			})
			x.wantText("Z" + text)
		})
	}
}

// The person's move ends a composition as typed and the caret goes where
// the person put it. The input method, which has not heard, sends its
// marked text again with its own caret moved (Kotoeri on an arrow key or a
// clause change: the same text, another selectedRange). The text is not
// typed again (the gate drops it by name), but the caret it names is taken
// by offset (imegate.go SetSelection: the picture is still "exact", since
// the dropped edit replaced the text by itself), so the person's caret
// jumps back into the text they left and the next key lands there.
func TestFableH7ResentMarkedTextMovesThePersonsCaret(t *testing.T) {
	for _, move := range []string{"jump", "press"} {
		t.Run(move, func(t *testing.T) {
			x := newHarness(t, fableText)
			x.setSel(0, selection.Caret(2))
			g := h7Ed(t, x)
			g.marked("かな")
			g.frame()
			end := len(x.text()) - 1
			if move == "jump" {
				x.ed.SelectRange(x.host, end, end) // a command of the person's: go to a place
			} else {
				x.frame()
				x.click(2, 3, 1, 0) // the third line
			}
			x.ed.sync()
			at := x.ed.sel.Main().Head
			if at < 12 {
				t.Fatalf("the person's move put the caret at %d", at)
			}
			g.markedSel("かな", 1, 1) // the same text, the input method's caret between its runes
			if got := x.ed.sel.Main().Head; got != at {
				t.Errorf("the caret is at byte %d, the person put it at %d", got, at)
			}
			g.frame()
			g.frame()
			g.commit("x")
			g.frame()
			if got, want := x.text(), fableText[:2]+"かな"+fableText[2:at-6]+"x"+fableText[at-6:]; got != want {
				t.Errorf("text %q, want %q", got, want)
			}
		})
	}
}
