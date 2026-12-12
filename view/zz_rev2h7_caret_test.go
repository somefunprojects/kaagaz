package view

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// rev2-h7-ime: the second fresh reviewer's attacks on the caret after a
// commit, undo after it, and agent edits at the composition's edges. The
// platform is h7Gio.

// markedSel is gio_setMarkedText with a selectedRange: the input method's
// caret, or the clause it is converting, inside its marked text (Kotoeri
// selects the clause being converted; Gio calls SetEditorSelection with
// start+selRange). a..b are runes of text.
func (g *h7Gio) markedSel(text string, a, b int) {
	s, e := g.rng()
	g.replace(s, e, text)
	n := utf8.RuneCountInString(text)
	g.cs, g.ce = s, s+n
	g.ti().SetMarkedRange(g.cs, g.ce)
	g.selS, g.selE = s+a, s+b
	g.ti().SetSelection(g.selS, g.selE)
}

// Promise 4 (and 1): the input method selects a clause inside its marked
// text (Kotoeri while converting), then commits. Whether the committed text
// equals the marked text or not, the caret goes after the whole committed
// text, and the next key is typed there: it replaces none of what was
// committed.
func TestRev2H7CommitAfterClauseSelection(t *testing.T) {
	for _, tc := range []struct {
		name, commit string
	}{
		{"equal", "かな"},
		{"converted", "仮名"},
		{"sharedEnd", "仮な"},
	} {
		for _, clause := range [][2]int{{0, 1}, {1, 1}} {
			for _, n := range []int{1, 2} {
				t.Run(tc.name+"/"+string(rune('0'+n))+"/"+string(rune('0'+clause[0]))+string(rune('0'+clause[1])), func(t *testing.T) {
					x := newHarness(t, "aa\nbb\n")
					rs := []selection.Range{selection.Caret(2), selection.Caret(5)}[:n]
					x.setSel(0, rs...)
					g := h7Ed(t, x)
					g.marked("k")
					g.marked("かな")
					g.frame()
					g.markedSel("かな", clause[0], clause[1]) // the first clause selected, or the caret moved into it
					g.frame()
					g.commit(tc.commit)
					g.frame()
					g.commit("x")
					g.frame()
					want := "aa" + tc.commit + "x\nbb\n"
					if n == 2 {
						want = "aa" + tc.commit + "x\nbb" + tc.commit + "x\n"
					}
					if got := x.text(); got != want {
						t.Errorf("text %q, want %q (the next key after the commit)", got, want)
					}
				})
			}
		}
	}
}

// Promise 4: undo right after a commit is one step: the text before the
// composition began, at every cursor, the carets where they were.
func TestRev2H7UndoRightAfterCommit(t *testing.T) {
	for _, n := range []int{1, 3} {
		t.Run(string(rune('0'+n)), func(t *testing.T) {
			const text = "aa\nbb\ncc\n"
			x := newHarness(t, text)
			rs := []selection.Range{selection.Caret(2), selection.Caret(5), selection.Caret(8)}[:n]
			x.setSel(0, rs...)
			g := h7Ed(t, x)
			g.marked("k")
			g.marked("かな")
			g.frame()
			g.commit("仮名")
			g.frame()
			if !strings.Contains(x.text(), "仮名") {
				t.Fatalf("premise: commit %q", x.text())
			}
			x.do("edit.undo")
			g.frame()
			x.wantText(text)
			x.ed.sync()
			var got []int
			for _, r := range x.ed.sel.Ranges() {
				if !r.Empty() {
					t.Errorf("after undo a range %v, want carets", r)
				}
				got = append(got, r.Head)
			}
			wantAt := []int{2, 5, 8}[:n]
			if len(got) != n {
				t.Fatalf("after undo carets %v, want %v", got, wantAt)
			}
			for i := range got {
				if got[i] != wantAt[i] {
					t.Errorf("after undo carets %v, want %v", got, wantAt)
					break
				}
			}
			// redo is the committed text again, one step
			x.do("edit.redo")
			g.frame()
			if c := strings.Count(x.text(), "仮名"); c != n || strings.ContainsAny(x.text(), "kかな") {
				t.Errorf("redo: %q", x.text())
			}
		})
	}
}

// Promise 3, edges: an agent's insert exactly at the marked text's start
// or end does not touch it: the composition goes on, nothing is said, the
// commit lands in place, the agent's text stays, and the next key goes
// right after the committed text.
func TestRev2H7AgentInsertAtTheEdges(t *testing.T) {
	for _, edge := range []string{"start", "end"} {
		t.Run(edge, func(t *testing.T) {
			x := newHarness(t, "aa\nbb\n")
			x.setSel(0, selection.Caret(2))
			g := h7Ed(t, x)
			g.marked("k")
			g.marked("かな")
			g.frame()
			x.ed.sync()
			at := x.ed.markS
			if edge == "end" {
				at = x.ed.markE
			}
			z2Agent(t, x, at, at, "Z")
			x.ed.sync()
			if !x.ed.Composing() || x.ed.msg != "" {
				t.Fatalf("an insert at the %s: composing=%v line %q", edge, x.ed.Composing(), x.ed.msg)
			}
			g.frame()
			g.marked("かなn")
			g.commit("仮名に")
			g.frame()
			g.commit("x")
			g.frame()
			want := "aaZ仮名にx\nbb\n"
			if edge == "end" {
				want = "aa仮名にxZ\nbb\n"
			}
			x.wantText(want)
		})
	}
}

// Promise 1 and 3: an agent's edit right after the commit, in the same
// frame (before the platform hears the truth), at the caret. The next key
// goes to the editor's caret and replaces nothing.
func TestRev2H7AgentEditRightAfterCommit(t *testing.T) {
	x := newHarness(t, "aa\nbb\n")
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	g.frame()
	g.commit("仮名")
	x.ed.sync()
	at := x.ed.sel.Main().Head
	z2Agent(t, x, 0, 1, "QQQ") // before the commit, on its line
	_ = at
	g.commit("x") // the next key, before any frame
	g.frame()
	if got := x.text(); got != "QQQa仮名x\nbb\n" {
		t.Errorf("text %q, want %q", got, "QQQa仮名x\nbb\n")
	}
}
