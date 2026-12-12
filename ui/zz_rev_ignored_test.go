package ui

import (
	"strings"
	"testing"
)

// Reviewer (R104): the ignored count is as of the last load, and a save
// is a load: after a save (no cmd-R), a new ignored file written meanwhile
// is in the count. An ignored file saved from the editor is never an item.
func TestZZRevIgnoredCountAfterSave(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write(".gitignore", "*.zzlog\n")
		r.write("a.zzlog", "log\n")
		r.change(1)
	})
	r.reload()
	if l := ignoredLines(r.w.ReviewText()); len(l) != 1 || !strings.Contains(l[0], "1 ignored path is not shown") {
		t.Fatalf("before: %q", l)
	}
	r.write("b.zzlog", "log\n")
	n := r.w.rv.loads
	if err := r.w.Open(r.s.h, "main.go", nil); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	r.s.typeText("// edited\n")
	r.s.key("cmd-S")
	r.s.until("the save and the review load after it", func() bool {
		return !r.w.Document().Modified() && r.w.rv.loads > n && !r.w.Busy()
	})
	r.s.settle()
	text := r.w.ReviewText()
	if l := ignoredLines(text); len(l) != 1 || !strings.Contains(l[0], "2 ignored paths are not shown") {
		t.Errorf("after a save: %q", l)
	}
	for _, it := range r.w.ReviewItems() {
		if strings.HasSuffix(it.Path, ".zzlog") {
			t.Errorf("an ignored file is an item: %s", it.Path)
		}
	}
}
