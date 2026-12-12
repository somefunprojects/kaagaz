package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review 2 of h5: findings. Each test is the shortest script that shows one.

// BIG, made by f49d2e1e. Plain keys the editor refuses (Locked, the limit,
// a refused comment's box) each leave a difference: the platform believes
// its letter is there. The line the change added to the plain-typing branch
// drops every difference inside the range it resolves, and a caret behind
// the refused "k" resolves to the k's own empty range: the second refused
// key "x" erases the platform's "k" from the picture. Once edits are taken
// again, the next composition's marked range is one rune off, over the
// person's text, and its cancel deletes the person's "A". Before the change
// (56062f73) the same script leaves the text as it was.
func TestRev2H5IMERefusedKeysThenComposition(t *testing.T) {
	for _, rf := range rv2Refusals {
		if rf.name == "window" {
			continue // moves the caret: TestRev2H5IMEWindowMovedBeforeFirstKey
		}
		t.Run(rf.name, func(t *testing.T) {
			const text = "AAAA\nBBBB\n"
			x := newHarness(t, text)
			refuse, allow := rf.setup(t, x, 2)
			x.setSel(0, selection.Caret(2))
			p := rv2New(t, x)
			refuse()
			p.commit("k") // refused: the platform believes "AAkAA"
			p.commit("x") // refused: it believes "AAkxAA"
			allow()
			p.marked("か")
			p.cancel()
			p.frame()
			x.wantText(text)
			x.wantSel("2")
		})
	}
}

// BIG, from before the change, on the window path the change names. The
// excerpt's window moves off the caret's line (an agent's edit, say) and,
// before a frame tells the platform, it types: the key is plain typing
// (the platform's selection) and goes to the editor's caret, which the
// window clamped onto another line, and no difference records that the
// platform believes its letter went where its caret was. The composition's
// next offsets are then the editor's own text: the marked range lands on
// the person's "A" and the commit or cancel replaces it.
func TestRev2H5IMEWindowMovedBeforeFirstKey(t *testing.T) {
	const text = "AAAA\nBBBB\n"
	person := func(s string) string { // the text without what was typed or composed
		for _, c := range []string{"仮名", "かな", "か", "k", "x"} {
			s = strings.ReplaceAll(s, c, "")
		}
		return s
	}
	win := rv2Refusals[3]
	if win.name != "window" {
		t.Fatal("rv2Refusals changed")
	}
	t.Run("beforeTheFirstKey", func(t *testing.T) {
		x := newHarness(t, text)
		refuse, allow := win.setup(t, x, 2)
		x.setSel(0, selection.Caret(2))
		p := rv2New(t, x)
		refuse()
		p.marked("k")
		allow()
		p.marked("かな")
		p.commit("仮名")
		p.frame()
		if got := person(x.text()); got != text {
			t.Errorf("text %q: the person's text is now %q, want %q", x.text(), got, text)
		}
	})
	t.Run("afterARefusedCommit", func(t *testing.T) {
		x := newHarness(t, text)
		refuse, allow := win.setup(t, x, 2)
		x.setSel(0, selection.Caret(2))
		p := rv2New(t, x)
		p.marked("k")
		refuse()
		p.commit("仮名") // refused
		allow()
		p.marked("x") // the next key, before a frame
		p.cancel()
		p.frame()
		if got := person(x.text()); got != text {
			t.Errorf("text %q: the person's text is now %q, want %q", x.text(), got, text)
		}
	})
}

// BIG, from before the change, with no refusal at all (outside h5's
// promise, found on its agent attack). An agent edits before the
// composition and the input method's next update arrives before it is told:
// ReplaceText resolves the update's offsets through the log, but then
// stamps the picture as of the agent's text, so the SetMarkedRange that
// follows in the same platform call is read in offsets the platform never
// saw. The marked range covers "AAか", and the cancel deletes the person's
// "AA".
func TestRev2H5IMEAgentEditThenUpdate(t *testing.T) {
	x := newHarness(t, "AAAA\nBBBB\n")
	x.setSel(0, selection.Caret(2))
	p := rv2New(t, x)
	p.marked("k")
	p.marked("かな")
	z2Agent(t, x, 0, 0, "ZZ")
	x.ed.sync()
	p.noPicture = true
	p.marked("かなn")
	p.cancel()
	p.frame()
	x.wantText("ZZAAAA\nBBBB\n")
}
