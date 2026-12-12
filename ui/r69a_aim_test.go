package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// rev11f, by class: what ends the aim, and where input at the head goes.

// landed is a review with the caret on the head of item i, which the key
// marked and folded.
func landed(t *testing.T, i int) *foldRig {
	r := threeItems(t, -1)
	r.caret(i, false)
	r.s.driver().Press("ctrl-alt-E")
	r.frames()
	r.want(i, reviewdoc.Reviewed, true)
	return r
}

func TestR69aWhatEndsTheAim(t *testing.T) {
	for name, act := range map[string]func(r *foldRig){
		"the keys to the file and back": func(r *foldRig) {
			r.w.Run(r.s.h, CmdFilePane)
			r.w.Run(r.s.h, CmdReviewPane)
		},
		"a press on the review's title": func(r *foldRig) {
			rc := r.w.reviewTitleRect()
			r.s.driver().Click(port.Point{X: (rc.Min.X + rc.Max.X) / 2, Y: (rc.Min.Y + rc.Max.Y) / 2}, 1)
		},
		"a press in the file": func(r *foldRig) {
			rc := r.w.fileRect()
			r.s.driver().Click(port.Point{X: (rc.Min.X + rc.Max.X) / 2, Y: rc.Min.Y + 20}, 1)
			r.w.Run(r.s.h, CmdReviewPane)
		},
		"a press on a lane": func(r *foldRig) {
			rc := r.w.lay.lanes
			r.s.driver().Click(port.Point{X: rc.Min.X + 2, Y: rc.Min.Y + 4}, 1)
		},
		"a press on empty review": func(r *foldRig) {
			rc := r.w.reviewRect()
			r.s.driver().Click(port.Point{X: rc.Min.X + 40, Y: rc.Max.Y - 3}, 1)
			r.w.ReviewList().Unfocus(paneHost{r.s.h}) // wherever it fell, in no item
		},
		"the caret into an item and out": func(r *foldRig) {
			r.caret(1, false)
			r.w.ReviewList().Unfocus(paneHost{r.s.h})
		},
		"a step to a comment": func(r *foldRig) {
			r.w.setFocus(r.s.h, paneLeft)
			if err := r.s.driver().GoTo("// Union returns"); err != nil {
				r.t.Fatal(err)
			}
			r.w.Run(r.s.h, CmdComment)
			r.s.driver().Type("a comment")
			r.s.driver().Key(port.KeyEnter, 0)
			r.frames()
			r.w.setFocus(r.s.h, paneRight)
			r.w.landHead(r.s.h, r.content(0)) // on the head again
			r.w.Run(r.s.h, CmdCommentNext)
			r.w.Run(r.s.h, CmdReviewPane)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := landed(t, 0)
			r.s.settle()
			act(r)
			r.frames()
			if it := r.w.targetItem(); it != nil && it.Content == r.content(0) {
				t.Fatal("the head is still the keys' target")
			}
			r.w.Run(r.s.h, CmdMarkReviewed)
			r.frames()
			r.want(0, reviewdoc.Reviewed, true)
		})
	}
}

// The landed head's item goes away and comes back: it is not the aim again.
func TestR69aTheAimDoesNotComeBackWithItsItem(t *testing.T) {
	r := landed(t, 0)
	a, w := r.content(0), r.w
	p := filepath.Join(w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		text string
		in   bool
	}{
		{strings.Replace(string(data), "func Zero()", "// more\nfunc Zero()", 1), false},
		{string(data), true},
	} {
		if err := os.WriteFile(p, []byte(c.text), 0o644); err != nil {
			t.Fatal(err)
		}
		r.s.until("the write's load", func() bool {
			_, ok := w.rv.shown.Item(a)
			return !w.Busy() && ok == c.in
		})
		r.frames()
	}
	if it := w.targetItem(); it != nil {
		t.Fatalf("the keys' target is %v again", it.Content)
	}
}

// A press on the landed head itself is on the aim: it opens it and stays.
func TestR69aPressOnTheLandedHeadKeepsTheAim(t *testing.T) {
	r := landed(t, 0)
	r.s.driver().Click(headPoint(t, r.w, r.head(0)), 1)
	r.frames()
	r.want(0, reviewdoc.Reviewed, false)
	if it := r.w.targetItem(); it == nil || it.Content != r.content(0) {
		t.Fatal("a press on the head itself ended its aim")
	}
}

// Off the head: Up to the text above, Down to the text below.
func TestR69aArrowsLeaveTheHeadBothWays(t *testing.T) {
	for _, c := range []struct {
		key port.Key
		to  int
	}{{port.KeyUp, 0}, {port.KeyDown, 2}} {
		r := landed(t, 1)
		r.s.driver().Key(c.key, 0)
		r.frames()
		if it := r.w.caretItem(); it == nil || it.Content != r.content(c.to) {
			t.Fatalf("the arrow from the second head is not in item %d", c.to)
		}
	}
}

// A step before the fold's frame stops at the item that just folded; it
// does not put the caret in the one under it.
func TestR69aStepBeforeTheFoldsFrameStopsAtItsHead(t *testing.T) {
	r := threeItems(t, -1)
	r.caret(0, false)
	r.w.markMany([]*reviewdoc.Item{r.w.rv.shown.Items[1]}, "bulk")
	r.w.Run(r.s.h, CmdItemNext)
	r.frames()
	if r.w.caretItem() != nil {
		t.Fatal("the step went through the folded item into the next")
	}
	if it := r.w.targetItem(); it == nil || it.Content != r.content(1) {
		t.Fatal("the step did not stop at the folded head")
	}
	r.w.ReviewList().FocusItem(paneHost{r.s.h}, r.w.ReviewComposite().Texts(r.content(1))[0])
	if r.w.caretItem() != nil {
		t.Fatal("a folded item took the caret")
	}
}

// cmd-S at the head saves the item's file.
func TestR69aSaveAtTheHeadSaves(t *testing.T) {
	r := threeItems(t, -1)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.s.driver().GoTo("// Union returns"); err != nil {
		t.Fatal(err)
	}
	r.s.driver().Type("// not saved yet\n")
	r.frames()
	r.caret(0, false)
	r.s.driver().Press("ctrl-alt-E")
	r.frames()
	r.s.driver().Chord('S', 0)
	r.s.until("the save", func() bool { return !r.w.Document().Modified() && !r.w.Busy() })
}

// cmd-R whose one read failed folds at no later, automatic load.
func TestR69aFailedReloadFoldsAtNoLaterLoad(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(0)
	r.openItem(0)
	w := r.w
	n := w.rv.loads
	w.Run(r.s.h, CmdReviewReload)
	r.s.frame() // starts it
	rev11fResult(t, w, func(res *rvResult) { res.err = errors.New("git: index.lock") })
	r.s.until("cmd-R's failure", func() bool { return w.rv.loads > n })
	n = w.rv.loads
	w.reviewDirty.Store(true)
	r.s.until("the automatic load", func() bool { return w.rv.loads > n && !w.Busy() })
	r.frames()
	r.want(0, reviewdoc.Reviewed, false)
}
