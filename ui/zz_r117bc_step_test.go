package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// r117bcDeletedLoop opens a review of a.go (edited), gone.go (deleted) and
// z.go (edited), against HEAD.
func r117bcDeletedLoop(t *testing.T) (*Loop, *surface) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	body := func(name string) string {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for i := range 12 {
			b.WriteString("// " + name + " line " + string(rune('a'+i)) + "\n")
		}
		return b.String()
	}
	files := map[string]string{"a.go": body("a"), "gone.go": body("gone"), "z.go": body("z")}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "gone.go")); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.go", "z.go"} {
		if err := os.WriteFile(filepath.Join(root, n), []byte(strings.Replace(files[n], "line c\n", "line c edited\n", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	s.until("review loaded", func() bool { return l.W.CodeView() && len(l.W.ReviewItems()) >= 3 && !l.W.Busy() })
	for range 3 {
		s.frame()
	}
	return l, s
}

// BIG. cmd-alt-J steps "between items" (R66). Before r117-b a deleted
// file's item was a read-only copy with no Window, and itemStep landed on its
// start (TestZZRev11dNextItemSkipsAnItemShownAsACopy kept that for copies).
// Now a deleted file's text item has a Window whose Window.Hide is true, and
// itemStep (codeview.go) skips every text item with win.Hide: stepping from
// a.go goes straight past gone.go's item to z.go.
func TestZZR117BCStepReachesDeletedFile(t *testing.T) {
	l, s := r117bcDeletedLoop(t)
	w := l.W
	snap := w.ReviewComposite()
	heads := w.codeHeads()
	var order []string
	gone := -1
	for i, hd := range heads {
		it := snap.ItemOf(hd)
		if it == nil {
			t.Fatalf("premise: head %d has no item", i)
		}
		name := it.NewPath
		if name == "" {
			name = "(deleted) " + it.OldPath
			if gone < 0 || i > 0 && snap.ItemOf(heads[i-1]).NewPath != "" {
				gone = i
			}
		}
		order = append(order, name)
	}
	if gone < 0 {
		t.Fatalf("premise: no deleted file's item among %q", order)
	}
	// start on the item before the deleted one (or after it, stepping back)
	from, cmd := gone-1, CmdItemNext
	if gone == 0 {
		from, cmd = gone+1, CmdItemPrevious
		for from < len(heads) && snap.ItemOf(heads[from]).NewPath == "" {
			from++
		}
		if from == len(heads) {
			t.Fatalf("premise: no live item after the deleted one: %q", order)
		}
		gone = from - 1
	}
	fromIt := snap.ItemOf(heads[from])
	var fromText view.ItemID
	for _, id := range snap.Texts(fromIt.Content) {
		if i, ok := snap.Index(id); ok && snap.Item(i).Text != nil && snap.Item(i).Text.Path != "" {
			fromText = id
			break
		}
	}
	if fromText == 0 {
		t.Fatalf("premise: item %q has no live text", order[from])
	}
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, fromText)
	if c := w.caretItem(); c != fromIt {
		t.Fatalf("premise: caret not in %q", order[from])
	}
	w.Run(s.h, cmd)
	s.frame()
	if c := w.caretItem(); c != snap.ItemOf(heads[gone]) {
		got := "nothing"
		if c != nil {
			got = c.NewPath + c.OldPath
		}
		t.Fatalf("stepping from %q in %q lands on %s, not the deleted file's item (%q)", order[from], order, got, w.Message())
	}
}
