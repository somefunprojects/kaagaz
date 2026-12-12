package giosurface

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Review 4: the input method with several cursors, driven through the real
// rig (this package's frame code on Gio's router and the transcribed macOS
// entry points, ime_gio_test.go). Each test names the promise it holds the
// editor to.

func zzr4Exec(g *imeRig, cmds ...string) {
	g.t.Helper()
	for _, c := range cmds {
		if _, err := g.ed.Exec(nopHost{}, c, view.Args{}); err != nil {
			g.t.Fatal(err)
		}
	}
	g.frame()
}

// zzr4Occurrences opens text with the main caret at 0, selects the word
// there and adds the next n-1 occurrences: n selections, on one line if
// the text says so; the main one is the last.
func zzr4Occurrences(t *testing.T, text string, n int) *imeRig {
	g := newIMERig(t, text, 0, 1, true)
	zzr4Exec(g, "select.word")
	for i := 1; i < n; i++ {
		zzr4Exec(g, "select.addNextOccurrence")
	}
	if got := len(g.ed.Selections().Ranges()); got != n {
		t.Fatalf("%d selections set up, want %d", got, n)
	}
	g.frame()
	return g
}

// Promise (R7): "on cancel nothing changed anywhere". Repro: three
// selections of "ab" on one line, compose k, か, then the input method
// cancels (marked text ""): the selected words are gone at every cursor.
// (DECISIONS lists this as a doubt; R7 does not allow it.)
func TestZZReview4IMECancelOverSelectionsChangesNothing(t *testing.T) {
	g := zzr4Occurrences(t, "ab ab ab\n", 3)
	g.compose("k")
	g.compose("か")
	g.compose("")
	g.frame()
	if got, want := g.ed.Text(), "ab ab ab\n"; got != want {
		t.Errorf("after a cancelled composition the text is %q, want %q (R7: nothing changed anywhere)", got, want)
	}
}

// Promise (DECISIONS "Text and positions": an agent's edit between the
// editor's answer and the input method's next call does not shift what the
// input method meant; R7: composing with several cursors works). The
// product's other writers are agents, so their edits land mid-composition.
// Repro: three carets, compose k, an agent inserts "ZZ" at the document's
// start, then か, 漢, commit 漢字.
func TestZZReview4IMEAgentEditDuringComposition(t *testing.T) {
	g := newIMERig(t, "aa\nbb\ncc\n", 2, 3, true)
	g.compose("k")
	if _, err := g.ed.AgentReplace(0, 0, "ZZ"); err != nil {
		t.Fatal(err)
	}
	g.frame()
	g.compose("か")
	g.compose("漢")
	g.commit("漢字")
	g.frame()
	if got, want := g.ed.Text(), "ZZaa漢字\nbb漢字\ncc漢字\n"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
	if g.w.discards != 0 {
		t.Errorf("Gio discarded the composition %d times after an agent's edit elsewhere", g.w.discards)
	}
}

// Promise (R7: "on commit the committed text is inserted at every cursor";
// R17 cluster cuts): a composition whose text joins the cluster before the
// caret. Repro: three carets after "하" (decomposed U+1112 U+1161), the
// input method marks U+11AB and commits it: every line should read 한; the
// suspended cursors get the jamo twice. Same for a combining mark after
// "e" and a regional indicator after another (a flag).
func TestZZReview4IMEComposeJoiningTheClusterBefore(t *testing.T) {
	for _, c := range []struct{ name, base, add string }{
		{"jamo", "\u1112\u1161", "\u11ab"},
		{"mark", "e", "\u0301"},
		{"flag", "🇯", "🇵"},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := c.base + "\n" + c.base + "\n" + c.base + "\n"
			g := newIMERig(t, text, len([]rune(c.base)), 3, true)
			g.compose(c.add)
			g.commit(c.add)
			g.frame()
			w := c.base + c.add + "\n"
			if got, want := g.ed.Text(), w+w+w; got != want {
				t.Errorf("text %q, want %q", got, want)
			}
			if n := len(g.ed.Selections().Ranges()); n != 3 {
				t.Errorf("%d cursors, want 3", n)
			}
			if g.w.discards != 0 {
				t.Errorf("%d discards", g.w.discards)
			}
		})
	}
}
