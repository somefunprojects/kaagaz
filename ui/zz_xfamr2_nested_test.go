package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Cross-family round-2 review of 682f7a4ed (ui/reviewcomp/project.go):
// When a nested repository is shown in a done review, its section header now
// shows MarkBlocked ("nothing to review") and its item header shows
// MarkBlocked, but its file header (HeadFile) right between them still shows
// MarkOpen — an open, unticked checkbox that can never be ticked.
func TestZZXfamR2NestedFileHeadNotShownOpen(t *testing.T) {
	r := newR77(t, nil)
	nested := filepath.Join(r.o.Root, "tests", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, nested, "init", "-q")
	r.write("tests/nested/n.txt", "n\n")
	r.write("f1.txt", "two\n")
	r.reload()

	for _, it := range r.w.rv.shown.Items {
		if it.Unmarkable == "" {
			if err := r.w.rv.sess.Mark(it.Content); err != nil {
				t.Fatalf("mark %s: %v", it.NewPath, err)
			}
		}
	}
	r.w.refreshReview()
	r.s.settle()

	if !r.w.rv.shown.Progress().Done() {
		t.Fatalf("premise: review not done: %+v", r.w.rv.shown.Progress())
	}

	snap := r.w.rv.code.src.Current()
	foundFileHead := false
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		var pathText string
		var mark view.MarkState
		hasMark := false
		for _, cell := range it.Head.Cells {
			switch cell.Role {
			case view.CellDir, view.CellPath:
				pathText += cell.Text
			case view.CellMark:
				mark, hasMark = cell.Mark, true
			}
		}
		if pathText == "f1.txt" {
			continue
		}
		foundFileHead = true
		if !hasMark {
			t.Fatalf("premise: file head for %q has no CellMark: %+v", pathText, it.Head.Cells)
		}
		if mark == view.MarkOpen {
			t.Errorf("file head for not-examined nested repo (rendered path %q) shows MarkOpen in a done review (between MarkBlocked section head and MarkBlocked item head); want MarkBlocked", pathText)
		}
	}
	if !foundFileHead {
		t.Fatal("premise: HeadFile for tests/nested/ not found in composite snapshot")
	}
}
