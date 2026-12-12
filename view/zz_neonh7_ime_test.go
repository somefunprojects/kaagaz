package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// h7 review: reviewer's failing tests against the h7 IME sync promise.

// Converting the first clause of a multi-clause composition shares a suffix
// with the previous marked text ("かな" -> "仮な", "にほんご" -> "日本ご").
// The whole updated text must remain marked, so a later commit replaces all
// of it and a cancel removes all of it, at every cursor.
func TestNeonH7CommonSuffixUpdateKeepsWholeMark(t *testing.T) {
	for _, end := range []string{"commit", "cancel"} {
		for _, cursors := range []int{1, 2} {
			name := end + "/" + string(rune('0'+cursors))
			t.Run(name, func(t *testing.T) {
				x := newHarness(t, "aa\nbb\n")
				rs := []selection.Range{selection.Caret(2), selection.Caret(5)}[:cursors]
				x.setSel(0, rs...)
				g := h7Ed(t, x)
				g.marked("k")
				g.marked("かな")
				g.frame()
				// First clause converted while trailing "な" stays the same.
				g.marked("仮な")
				g.frame()
				if end == "commit" {
					g.commit("仮名")
					g.frame()
					want := "aa仮名\nbb\n"
					if cursors == 2 {
						want = "aa仮名\nbb仮名\n"
					}
					if got := x.text(); got != want {
						t.Errorf("after commit: %q, want %q", got, want)
					}
				} else {
					g.cancel()
					g.frame()
					if got := x.text(); got != "aa\nbb\n" {
						t.Errorf("after cancel: %q, want %q", got, "aa\nbb\n")
					}
				}
			})
		}
	}
}

// Once a composition has ended (Escape, or an agent edit touching it), a
// subsequent edit from the input method targeting a subrange inside its
// still-open composing range (such as replacing a selected clause or
// inserting at its caret inside the marked text) must be dropped, not
// treated as plain typing.
func TestNeonH7EndedCompositionSubrangeEditDropped(t *testing.T) {
	t.Run("escapeWithClauseSelected", func(t *testing.T) {
		x := newHarness(t, "aa\nbb\n")
		x.setSel(0, selection.Caret(2))
		g := h7Ed(t, x)
		g.marked("k")
		g.marked("かな")
		g.frame()
		// Kotoeri selects the first clause "か" (runes 2..3 inside marked 2..4).
		g.markedSel("かな", 0, 1)
		g.frame()
		x.ed.Event(x.host, port.Stroke{Key: port.KeyEscape})
		if x.ed.Composing() {
			t.Fatal("Escape left the composition open")
		}
		asTyped := x.text()
		g.frame()
		// Platform still believes 2..4 is marked with 2..3 selected and
		// replaces the selected clause.
		g.replace(2, 3, "仮")
		g.frame()
		if got := x.text(); got != asTyped {
			t.Errorf("ended composition's clause edit landed: %q, want %q", got, asTyped)
		}
	})

	t.Run("agentCancelThenClauseEdit", func(t *testing.T) {
		x := newHarness(t, "aa\nbb\n")
		x.setSel(0, selection.Caret(2))
		g := h7Ed(t, x)
		g.marked("k")
		g.marked("かな")
		g.frame()
		g.markedSel("かな", 0, 1)
		g.frame()
		// Agent edits inside the marked text, cancelling the composition.
		ms := x.ed.markS
		z2Agent(t, x, ms, ms+len("か"), "Z")
		x.ed.sync()
		afterCancel := x.text()
		// Before the next frame, the IME replaces its selected clause 2..3.
		g.replace(2, 3, "仮")
		g.frame()
		if got := x.text(); got != afterCancel {
			t.Errorf("cancelled composition's clause edit landed: %q, want %q", got, afterCancel)
		}
	})
}

// With multiple cursors composing, if two agent edits arrive before sync—
// the first replacing the main cursor's marked text completely, the second
// editing inside a suspended cursor's text—the composition cancels and
// neither agent edit may be lost.
func TestNeonH7TwoAgentEditsKeepSecondAgentText(t *testing.T) {
	x := newHarness(t, "aa\nbb\n")
	x.setSel(0, selection.Caret(2), selection.Caret(5))
	g := h7Ed(t, x)
	g.marked("ka") // "aaka\nbbka\n"
	g.frame()
	if x.text() != "aaka\nbbka\n" || !x.ed.Composing() {
		t.Fatalf("setup: %q composing=%v", x.text(), x.ed.Composing())
	}
	// Agent edit 1 completely replaces main cursor's "ka" (bytes 2..4).
	z2Agent(t, x, 2, 4, "AGENT1")
	// Agent edit 2 (before sync) inserts inside cursor 2's "ka" ("aaAGENT1\nbbka\n", k is at 11, a at 12).
	z2Agent(t, x, 12, 12, "AGENT2")
	x.ed.sync()
	g.commit("仮")
	g.frame()
	got := x.text()
	if !strings.Contains(got, "AGENT1") || !strings.Contains(got, "AGENT2") {
		t.Errorf("agent text lost on cancel: %q", got)
	}
	if strings.Contains(got, "仮") || strings.Contains(got, "ka") {
		t.Errorf("composition text survived cancel: %q", got)
	}
}
