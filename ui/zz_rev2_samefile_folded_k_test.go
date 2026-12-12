// not run when written: an independent reviewer wrote it without a Go toolchain; a manager runs it.

package ui

// Second review of R103 Stage 0 part 3b, replacement test (a), the front's
// ruling: the cmd-K half of "an agent streams into another item of the
// same file while he marks". File A has two items: its first function,
// which an agent rewrites reload after reload, and its last, which the
// person works on. In every round:
//
//   - cmd-K (and the comment box and edit keys) on A's last item, NOT
//     folded, the caret in its text, acts on the first press although the
//     agent's reload of A landed between the last frame and the key
//     (R84: one cmd-K opens the box; the press's own rows did not change);
//   - the person marks that item (the key, or a press on its mark), it
//     folds itself (R69a), the agent writes A again, and the same keys
//     refuse with the one sentence "Folded: open it to comment (click its
//     head...)" (promise 5), never with another message and never by
//     opening a box on hidden code;
//   - the mark is taken back at the head, the item opens, and the next
//     round's cmd-K acts again.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func TestZZRev2StreamSameFileCmdKFoldedAndNot(t *testing.T) {
	for _, how := range []string{"key", "press"} {
		t.Run(how, func(t *testing.T) {
			g, sc := inplaceRig(t, 60)
			rel := g.w.ReviewComposite().ItemOf(g.w.codeHeads()[29]).NewPath
			pkg := filepath.Dir(rel)
			version := 2
			write := func() { // the agent: F00000 changed again, F00001 as in the base, F00002 as before
				// premise: no load in flight while the agent rewrites the file; a tab's
				// late watcher load reading mid-write sees it empty and the reader's item "went"
				g.rest()
				version++
				text := fmt.Sprintf("package %s\n\n", pkg) + gfunc("F00000", 8, version, rel) + gfunc("F00001", 8, 0, rel) + gfunc("F00002", 8, 1, rel)
				if err := os.WriteFile(filepath.Join(sc.root, rel), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				g.w.reviewDirty.Store(true)
				g.frame() // the reload starts
				g.awaitLoad()
			}
			write()
			g.rest()
			var last reviewdoc.ContentID
			n := 0
			for _, it := range g.w.rv.shown.Items {
				if it.NewPath == rel {
					last = it.Content
					n++
				}
			}
			if n < 2 {
				t.Fatalf("premise: %s has two items, has %d", rel, n)
			}
			numOf := func() int {
				hd, ok := g.w.ReviewComposite().Head(last)
				if !ok {
					t.Fatal("the item has no head")
				}
				for i, h := range g.w.codeHeads() {
					if h == hd {
						return i + 1
					}
				}
				t.Fatal("the item's head is not among the heads")
				return 0
			}
			l := g.w.ReviewList()
			poll := func() { // an event between two frames takes the reload in: a patch of A
				at, ok := g.w.CodeMarkPoint(numOf())
				if !ok {
					at = port.Point{X: g.size.X - 300, Y: g.size.Y / 2}
				}
				g.w.Event(g.h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
				if g.w.codeBuilding() {
					t.Fatalf("premise: the reload is patched, not built (%q)", g.w.rv.code.src.Refusal())
				}
			}
			caretIn := func() {
				ids := g.w.ReviewComposite().Texts(last)
				if len(ids) == 0 {
					t.Fatal("the item shows no text")
				}
				l.FocusItem(paneHost{g.h}, ids[0])
				g.w.setFocus(g.h, paneRight)
				g.frame()
			}
			marked := func() bool {
				it, _ := g.w.rv.shown.Item(last)
				return it != nil && (it.State == reviewdoc.Reviewed)
			}
			if err := g.w.CodeReveal(numOf()); err != nil {
				t.Fatal(err)
			}
			g.rest()
			for round := 0; round < 6; round++ {
				// not folded: cmd-K acts at the first press, the agent's
				// reload of A landed since the frame
				write()
				poll()
				caretIn()
				write()
				poll()
				g.w.msg = ""
				g.w.Run(g.h, CmdComment)
				if g.w.comp == nil {
					t.Fatalf("round %d (%s): cmd-K on A's last item, not folded, refused while the agent writes A's first: %q", round, how, g.w.Message())
				}
				g.w.Event(g.h, port.KeyEvent{Key: port.KeyEscape})
				g.frame()
				// the mark: the item folds itself (R69a)
				caretIn()
				switch how {
				case "key":
					g.w.Run(g.h, CmdMarkReviewed)
				case "press":
					g.pressMark(numOf())
				}
				g.frame()
				if !marked() {
					t.Fatalf("round %d (%s): premise: the item is marked (%q)", round, how, g.w.Message())
				}
				if !g.w.rv.code.fold[last] {
					t.Fatalf("round %d (%s): premise: the mark folded the item (R69a)", round, how)
				}
				// the agent writes A again, between the frame and each key
				for _, cmd := range []string{CmdComment, CmdCommentBox, CmdCommentEdit} {
					write()
					poll()
					if !g.w.rv.code.fold[last] {
						t.Fatalf("round %d (%s): the agent's reload of A's other item opened the folded one", round, how)
					}
					g.w.msg = ""
					g.w.Run(g.h, cmd)
					if g.w.comp != nil {
						t.Fatalf("round %d (%s): %s on the self-folded item opened a comment box on code not shown", round, how, cmd)
					}
					msg := g.w.Message()
					if !strings.HasPrefix(msg, "Folded: open it to comment (click its head") {
						t.Fatalf("round %d (%s): %s on the item a mark folded, the agent writing the same file: status %q, want %q", round, how, cmd, msg, g.w.foldedNoComment())
					}
					g.frame()
				}
				// taken back at the head: the item opens (R69a's key at the head)
				g.w.Run(g.h, CmdMarkReviewed)
				g.frame()
				if marked() || g.w.rv.code.fold[last] {
					// a press on the mark takes it back as well
					g.pressMark(numOf())
					g.frame()
				}
				if marked() || g.w.rv.code.fold[last] {
					t.Fatalf("round %d (%s): premise: the mark taken back and the item open (marked %v, folded %v): %q", round, how, marked(), g.w.rv.code.fold[last], g.w.Message())
				}
				if err := g.w.CodeReveal(numOf()); err != nil {
					t.Fatal(err)
				}
				g.frame()
			}
		})
	}
}
