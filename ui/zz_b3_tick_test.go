package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func b3GoFile(n, stray, bump int) string {
	var b strings.Builder
	b.WriteString("package main\n\n")
	for i := range n {
		switch i {
		case stray:
			fmt.Fprintf(&b, "func F%d() int { return %d } // caf\xe9\n", i, i)
		case bump:
			fmt.Fprintf(&b, "func F%d() int { return %d }\n", i, i+1000)
		default:
			fmt.Fprintf(&b, "func F%d() int { return %d }\n", i, i)
		}
	}
	return b.String()
}

// Tick and fold on the owner's case, in a real loop: a UTF-8 Go file an
// agent wrote one stray Latin-1 byte into. The tick holds across a
// reload, a fold and unfold of its file leave it ticked, and a further
// edit (the agent fixes the byte) lapses it.
func TestZZB3StrayByteTickFoldLapse(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"src/main.go": b3GoFile(120, -1, -1), "src/other.go": "package main\n"}); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "src/other.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.settle()
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "src/main.go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	find := func() *reviewdoc.Item {
		for _, it := range w.ReviewComposite().Doc.Items {
			if it.NewPath == "src/main.go" {
				return it
			}
		}
		return nil
	}
	reload := func(what string) {
		t.Helper()
		w.Run(s.h, CmdReviewReload)
		s.until(what, func() bool { return !w.Busy() && find() != nil })
		s.settle()
	}
	write(b3GoFile(120, 60, 20))
	w.Run(s.h, CmdReviewPane)
	reload("loaded")
	it := find()
	if err := w.rv.sess.Mark(it.Content); err != nil {
		t.Fatalf("Mark: %v", err)
	}
	reload("reloaded")
	if got := find().State; got != reviewdoc.Reviewed {
		t.Errorf("after tick and reload: %v, want Reviewed", got)
	}
	if w.rv.code.foldFiles == nil {
		w.rv.code.foldFiles = map[string]bool{}
	}
	w.rv.code.foldFiles[it.Header.Title] = true
	reload("folded")
	delete(w.rv.code.foldFiles, it.Header.Title)
	reload("unfolded")
	if got := find().State; got != reviewdoc.Reviewed {
		t.Errorf("after fold and unfold: %v, want Reviewed", got)
	}
	write(b3GoFile(120, -1, 20)) // the byte fixed: text on both sides again
	reload("lapsed")
	if got := find(); got == nil || got.State == reviewdoc.Reviewed {
		t.Errorf("the file changed again and the tick still counts: %v", got)
	}
}
