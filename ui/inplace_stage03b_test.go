package ui

// R103 Stage 0 part 3, last round. Promise 2: a comment gesture on an item
// that folded itself after a mark (R69a) is refused and says why in the
// status line, in one sentence; never silent (R84).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

func TestStage03bCommentOnFoldedHeadSaysWhy(t *testing.T) {
	for _, how := range []string{"key", "press", "press, the caret in no item"} {
		t.Run(how, func(t *testing.T) {
			g, _ := inplaceRig(t, 12)
			k := 5
			if err := g.w.CodeReveal(k); err != nil {
				t.Fatal(err)
			}
			g.rest()
			l := g.w.ReviewList()
			hd := g.w.codeHeads()[k-1]
			c := g.w.ReviewComposite().ItemOf(hd).Content
			ids := g.w.ReviewComposite().Texts(c)
			if len(ids) == 0 {
				t.Fatal("premise: the item shows text")
			}
			if how != "press, the caret in no item" {
				l.FocusItem(paneHost{g.h}, ids[0]) // the caret inside the item
			}
			g.w.setFocus(g.h, paneRight)
			g.frame()
			switch how {
			case "key":
				g.w.Run(g.h, CmdMarkReviewed)
			default:
				g.pressMark(k)
			}
			g.frame()
			if !g.w.rv.code.fold[c] {
				t.Fatalf("premise: the mark folded the item (R69a); message %q", g.w.Message())
			}
			if !g.w.caretOnFoldedHead() {
				t.Fatalf("the comment keys would not say the item folded (off text %v)", l.OffText)
			}
			for _, cmd := range []string{CmdComment, CmdCommentBox, CmdCommentEdit} {
				g.w.msg = ""
				g.w.Run(g.h, cmd)
				if g.w.comp != nil {
					t.Fatalf("%s on a folded head opened a comment box", cmd)
				}
				msg := g.w.Message()
				if !strings.HasPrefix(msg, "Folded: open it to comment") || strings.Count(msg, ". ") > 0 {
					t.Fatalf("%s on a folded head: status line %q, want one sentence saying it is folded", cmd, msg)
				}
				g.frame()
			}
			// opened again, the gesture acts: the refusal is the fold's alone
			g.w.setFolds(false, c)
			g.frame()
			l.FocusItem(paneHost{g.h}, ids[0])
			g.w.setFocus(g.h, paneRight)
			g.frame()
			if g.w.caretOnFoldedHead() {
				t.Fatal("the caret is still on a folded head after the item opened and took the caret")
			}
		})
	}
}

// Promise 3: the look at the tree (R61) a mark starts runs off the frame
// thread (R102): the mark's event and the frame after make no file system
// call, while the look itself (which does make one) runs.
func TestStage03bMarkTreeLookOffTheFrame(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the disk guard is not armed (KAAGAZ_BIGREPO)")
	}
	g, sc := inplaceRig(t, 12)
	for i := 0; i < 500 && g.w.rv.looking; i++ { // a look of the load's: at rest first
		time.Sleep(time.Millisecond)
		g.frame()
	}
	if g.w.rv.looking {
		t.Fatal("premise: no look under way before the mark")
	}
	looked := make(chan struct{}, 8)
	g.w.cfg.ReviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		_, _ = diskguard.Lstat(sc.root) // a file system call: a hit if this runs inside the frame or the event
		looked <- struct{}{}
		return "", nil
	}
	k := 5
	if err := g.w.CodeReveal(k); err != nil {
		t.Fatal(err)
	}
	g.rest()
	if pre := diskguard.Take(); len(pre) > 0 {
		for _, h := range pre {
			if !h.Allowed {
				t.Errorf("a hit from before this test's mark (not of it): %s %s inside %s", h.Op, h.Path, h.In)
			}
		}
	}
	s0 := g.w.ReviewComposite()
	g.pressMark(k) // the mark's event
	g.frame()      // and its frame
	select {
	case <-looked:
	case <-time.After(30 * time.Second):
		t.Fatal("the mark started no look at the tree (R61)")
	}
	if s1 := g.w.ReviewComposite(); markOf(t, g.w, s1, k) == markOf(t, g.w, s0, k) {
		t.Fatal("premise: the mark was made")
	}
	for _, h := range diskguard.Take() {
		t.Errorf("the mark's event or frame touched the disk: %s %s inside %s\n%s", h.Op, h.Path, h.In, h.Stack)
	}
}
