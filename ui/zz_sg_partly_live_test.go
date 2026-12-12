package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZSGPartlyLiveItemCopyPartUnsavedTicked checks an item that is partly
// live (one mutable excerpt) and partly a read-only copy (e.g., a second part
// with a hidden character U+200B): Snapshot.IsCopy and Snapshot.copyChanged
// both return false whenever st.hasMutable() is true, so editing only the copy
// part's lines unsaved leaves st.drifted() == false and lets markItem tick the
// item over unsaved edits.
func TestZZSGPartlyLiveItemCopyPartUnsavedTicked(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	oldSrc := "package p\n\nfunc Big() int {\n\ta := 1\n" +
		strings.Repeat("\t_ = 0\n", 20) +
		"\tb := 2\n\treturn a + b\n}\n"
	newSrc := "package p\n\nfunc Big() int {\n\ta := 10\n" +
		strings.Repeat("\t_ = 0\n", 20) +
		"\tb := 20 // \u200bhidden\n\treturn a + b\n}\n"
	if _, err := NewScratchWorkspace(root, map[string]string{"p.go": oldSrc}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "p.go"), []byte(newSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "p.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.size = port.Point{X: 1100, Y: 400}
	s.settle()
	s.until("review loaded", func() bool { return l.W.CodeView() && len(l.W.ReviewItems()) >= 1 && !l.W.Busy() })
	s.frame()

	snap := l.W.ReviewComposite()
	if len(l.W.rv.shown.Items) != 1 {
		t.Fatalf("premise: expected 1 item for Big(), got %d", len(l.W.rv.shown.Items))
	}
	it := l.W.rv.shown.Items[0]
	if texts := snap.Texts(it.Content); len(texts) < 2 {
		t.Fatalf("premise: expected >= 2 texts (1 live + 1 copy), got %d", len(texts))
	}

	// Edit ONLY the copy part's line ("b := 20") unsaved, leaving the live part untouched.
	l.W.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo("b := 20"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*unsaved-in-copy-part*/ ")
	s.frame()
	if !l.W.cur.doc.Modified() {
		t.Fatal("premise: tab not modified")
	}

	l.W.markItem(it)
	s.frame()
	if cur, _ := l.W.rv.shown.Item(it.Content); cur.State == reviewdoc.Reviewed {
		t.Errorf("markItem ticked partly-live item with unsaved edit in its read-only copy part (IsCopy=%v, msg=%q)", snap.IsCopy(it.Content), l.W.Message())
	}
}
