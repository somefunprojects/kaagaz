package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
)

// The one-shot review text is read from disk: with unsaved text in an open
// file it says so under its head, by name; with none it says nothing.
func TestOneshotUnsavedHeadNamesTheFiles(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	r.mark(0, 1, 2)
	w.SetFrameLive(false) // frames not live: the ask is answered from disk
	path, clean, err := tlServePath(t, w, s, false)
	w.SetFrameLive(true)
	if err != nil || path != "one-shot" {
		t.Fatalf("premise: path %q, err %v", path, err)
	}
	if strings.Contains(clean, "UNSAVED") {
		t.Fatalf("nothing is unsaved, the text says UNSAVED:\n%s", clean)
	}
	tlEdit(t, r, "// Point is", "/*x*/ ")
	files, _ := w.UnsavedNow()
	if len(files) != 1 {
		t.Fatalf("premise: unsaved files %q", files)
	}
	w.SetFrameLive(false)
	defer w.SetFrameLive(true)
	path, text, err := tlServePath(t, w, s, false)
	if err != nil || path != "one-shot" {
		t.Fatalf("premise: path %q, err %v", path, err)
	}
	want := "UNSAVED (edits in " + files[0] + " are not in this answer): reflects what is saved on disk\n"
	if strings.Count(text, want) != 1 {
		t.Fatalf("want one line %q in:\n%s", want, text)
	}
	if got := strings.Replace(text, want, "", 1); got != clean {
		t.Errorf("the text differs by more than the one line:\nwith:\n%s\nwithout:\n%s", text, clean)
	}
	if strings.Count(text, "\n[x] ") != 3 {
		t.Errorf("item lines changed:\n%s", text)
	}
}

func TestUnsavedNamesFiveThenCounts(t *testing.T) {
	n := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	if got, want := claim.Unsaved(n), "UNSAVED (edits in a, b, c, d, e and 3 more are not in this answer): reflects what is saved on disk"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := claim.Unsaved(n[:2]), "UNSAVED (edits in a, b are not in this answer): reflects what is saved on disk"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// With no file tab open the review text is the one-shot's too (a known
// limit): an edit typed in the review pane is then named by the same line.
func TestOneshotUnsavedHeadNamesAReviewPaneEdit(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	r.mark(0, 1, 2)
	w.setFolds(false, r.content(1))
	r.frames()
	w.setFocus(s.h, paneLeft)
	s.key("cmd-W")
	s.settle()
	r.frames()
	if !w.reviewShown() || !w.canFrame() || w.HasFile() {
		t.Fatalf("premise: shown %v, frames %v, file %v", w.reviewShown(), w.canFrame(), w.HasFile())
	}
	w.setFocus(s.h, paneRight)
	r.caret(1, true)
	s.driver().Type("/*in-review-edit*/ ")
	r.frames()
	if p := w.progressNow(); p.LapsedItems != 1 {
		t.Fatalf("premise: the pane says %d lapsed, want 1", p.LapsedItems)
	}
	path, text, err := tlServePath(t, w, s, true)
	if err != nil || path != "one-shot" {
		t.Fatalf("premise: path %q, err %v", path, err)
	}
	files, _ := w.UnsavedNow()
	t.Logf("unsaved now: %q", files)
	if len(files) != 1 || !strings.Contains(text, "UNSAVED (edits in "+files[0]+" are not in this answer): reflects what is saved on disk\n") {
		t.Errorf("the edit typed in the review pane is not named (unsaved %q):\n%s", files, text)
	}
}
