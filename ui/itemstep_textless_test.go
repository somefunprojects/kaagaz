package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// stepRig is a review of a change that edits one file and adds another:
// the new file's "whole file" row has no text to hold the caret.
func stepRig(t *testing.T) (*Workspace, *surface) {
	t.Helper()
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
	git("add", ".")
	git("commit", "-qm", "one")
	base := git("rev-parse", "HEAD")
	write("a.go", "package p\n\nfunc A() int {\n\treturn 2\n}\n")
	write("b.go", "package p\n\nimport \"strings\"\n\ntype B struct{ s string }\n\nfunc (b B) Up() string {\n\treturn strings.ToUpper(b.s)\n}\n")
	git("add", ".")
	git("commit", "-qm", "two")
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond}
		c.Base, c.BaseRef = base, "base"
	})
	s := newSurface(t, w)
	toReviewKeys(w, s)
	stepRest(w, s)
	return w, s
}

// toReviewKeys is Review Changes on a workspace with no file, pressed once the workspace takes
// commands. Run refuses every command, and says nothing, while the empty state is not up yet (the
// root not known: Run's first gate, ui/keymap.go); pressed before that, the keys stayed on the
// empty first side and every item key after was refused the same way. That was the cause of the
// land reds of 2026-12-14 on these tests ("no target", ""), shown with -cpu 1.
func toReviewKeys(w *Workspace, s *surface) {
	s.t.Helper()
	s.until("the empty workspace takes commands", w.emptyUp)
	if !w.Run(s.h, CmdReviewPane) || w.keysRole() != paneRight {
		s.t.Fatalf("premise: the keys are not in the review after Review Changes: %s", stepState(w))
	}
}

// stepRest waits, by the condition and not by a count of frames, until the
// review is loaded, built and painted with no row still loading and the
// workspace at rest: a step or a tick made before that is silently nothing
// (a row not painted yet is not acted on), and on a loaded machine a fixed
// number of frames is over before it (the land of 2026-12-14, load 29.8:
// "ended at 0 of 6 reviewed").
func stepRest(w *Workspace, s *surface) {
	s.t.Helper()
	s.until("the review loaded, built and painted", func() bool {
		cov, _ := w.Coverage()
		return w.reviewShown() && w.rv.shown != nil && w.rv.shown.Progress().Total > 0 && !w.Busy() && !w.codeBuilding() &&
			!strings.Contains(cov, "laying out") && !strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading")
	})
	s.settle()
}

// stepState says where the keys are, for a failure's line: three land reds of 2026-12-14 said only
// "no target" and "" (a step refused by the command's own gate says nothing and returns false).
func stepState(w *Workspace) string {
	id, _ := w.rv.code.list.Focused()
	_, aim := w.aimHead()
	_, head := w.headWithCaret()
	return fmt.Sprintf("keysRole=%v keysOff=%v focusedCode=%v focusedItem=%v headWithCaret=%v aimHead=%v busy=%v loading=%v",
		w.keysRole(), w.keysOff, w.focusedCode() != nil, id, head, aim, w.Busy(), w.rv.loading)
}

// textless is the review's items that have no text item.
func textless(w *Workspace) (out []*reviewdoc.Item) {
	snap := w.rv.code.src.Current()
	for _, hd := range w.codeHeads() {
		if it := snap.ItemOf(hd); it != nil && !hasText(snap, it) {
			out = append(out, it)
		}
	}
	return out
}

// The item keys reach every item: tick, next, tick from the top ends with
// every item reviewed, a new file's "whole file" row among them (the
// owner's seat, 2026-12-14: the walk ended at "42 reviewed · 3 open" with
// "No more review items", one row short for each added file).
func TestItemStepReachesAnItemWithNoText(t *testing.T) {
	w, s := stepRig(t)
	if len(textless(w)) == 0 {
		t.Fatalf("premise: no item without text in this review:\n%s", strings.Join(w.ReviewList().Dump(), "\n"))
	}
	total := w.rv.shown.Progress().Total
	// ticked is the state the document holds for the item the keys act on
	ticked := func(c reviewdoc.ContentID) bool {
		it, ok := w.rv.shown.Item(c)
		return ok && it.State == reviewdoc.Reviewed
	}
	for i := 0; i < 4*total; i++ {
		ran, before := w.Run(s.h, CmdItemNext), stepState(w)
		stepRest(w, s)
		it := w.targetItem()
		if it == nil {
			t.Fatalf("after step %d the item keys have no target: %q; the key ran=%v; at the key: %s; now: %s", i, w.Message(), ran, before, stepState(w))
		}
		if ticked(it.Content) {
			break // the step did not move: the end
		}
		c := it.Content
		w.Run(s.h, CmdMarkReviewed)
		s.until("the tick of the item stepped to", func() bool { return ticked(c) })
		stepRest(w, s)
	}
	// the count a person reads (it leaves out a ticked item whose tab is not
	// sure of the disk yet, so it is waited for, not read once)
	s.until("every item reviewed by tick, next, tick", func() bool { return w.progressNow().Reviewed == total })
}

// Stepping back reaches it too, and the step lands on its head: the item
// key's target is that item, with the caret in no item.
func TestItemStepBackLandsOnTheTextlessItemsHead(t *testing.T) {
	w, s := stepRig(t)
	tl := textless(w)
	if len(tl) == 0 {
		t.Fatalf("premise: no item without text in this review")
	}
	seen := map[reviewdoc.ContentID]bool{}
	for i := 0; i < 40; i++ {
		w.Run(s.h, CmdItemNext)
		stepRest(w, s)
	}
	for i := 0; i < 40; i++ {
		if it := w.targetItem(); it != nil {
			seen[it.Content] = true
			if it == tl[0] && w.caretItem() != nil {
				t.Fatalf("on the textless item the caret is in an item")
			}
		}
		w.Run(s.h, CmdItemPrevious)
		stepRest(w, s)
	}
	for _, it := range tl {
		if !seen[it.Content] {
			t.Fatalf("stepping back never landed on the item without text (%s)", it.NewPath)
		}
	}
}
