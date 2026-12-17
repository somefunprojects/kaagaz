package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// A passing note about a file's disk conflict always has words after the
// file's name (t3/conflict-empty-note): a disk change to bytes that are not
// text first waits ("File appears truncated…", a merge note while pending),
// then turns into the conflict with MergeNote "" — and the key line must
// never then say "a.go: " with nothing after it.
func TestZZConflictEmptyNoteNeverBare(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	tb := w.tabs["a.go"]
	if tb == nil {
		t.Fatal("premise: a.go not open")
	}
	bs := tb.doc.Buf.Snapshot()
	n := bs.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "// unsaved\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "a.go"), []byte("\x00\x01\x02 binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	tb.doc.CheckDisk()

	var said []string
	lastN, sawWait := w.msgN, false
	look := func() {
		s.frame()
		if tb.lastNote != "" {
			sawWait = true
		}
		if w.msgN != lastN {
			lastN = w.msgN
			said = append(said, w.msg)
		}
	}
	conflictAt := time.Time{}
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		look()
		if conflictAt.IsZero() && tb.doc.DiskConflict() {
			conflictAt = time.Now()
		}
		if !conflictAt.IsZero() && time.Since(conflictAt) > 300*time.Millisecond {
			break
		}
	}
	if conflictAt.IsZero() {
		t.Fatalf("premise: no disk conflict on a.go; notes said %q", said)
	}
	if !sawWait {
		t.Fatalf("premise: the change was never waited for with a note (MergeNote stayed \"\"); notes said %q", said)
	}
	if note := tb.doc.MergeNote(); note != "" {
		t.Fatalf("premise: MergeNote = %q at the conflict, want \"\"", note)
	}
	name := shortPath(tb.path)
	for _, m := range said {
		if m == name+": " || strings.HasSuffix(m, ": ") || strings.TrimSpace(m) == name+":" {
			t.Errorf("passing note says the file's name with nothing after it: %q (all: %q)", m, said)
		}
	}
}
