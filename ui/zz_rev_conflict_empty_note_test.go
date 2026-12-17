package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func revUnsavedEdit(t *testing.T, s *surface, tb *tab, text string) {
	t.Helper()
	bs := tb.doc.Buf.Snapshot()
	n := bs.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	s.settle()
}

// revTriggerNonTextConflict writes non-text bytes to name and pumps frames until
// DiskConflict() becomes true.
func revTriggerNonTextConflict(t *testing.T, w *Workspace, s *surface, tb *tab, name string, payload []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.cfg.Root, name), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	tb.doc.CheckDisk()
	var conflictAt time.Time
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		s.frame()
		if conflictAt.IsZero() && tb.doc.DiskConflict() {
			conflictAt = time.Now()
		}
		if !conflictAt.IsZero() && time.Since(conflictAt) > 250*time.Millisecond {
			return
		}
	}
	t.Fatalf("premise: no disk conflict on %s", name)
}

func revHasConflictText(texts []string) bool {
	return slices.ContainsFunc(texts, func(s string) bool {
		return strings.Contains(s, "CHANGED ON DISK") || s == "CONFLICT"
	})
}

// Two files in conflict on the same painted side (a.go active, b.go background tab):
// with MergeNote() == "" silenced in pollTab, nothing visible names b.go as conflicted
// (its strip tab only shows the ordinary unsaved dot).
func TestZZRevConflictEmptyNoteBackgroundTabConflict(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": "package a\n\nfunc A() {}\n",
		"b.go": "package b\n\nfunc B() {}\n",
	})
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	s.settle()

	ta, tb := w.tabs["a.go"], w.tabs["b.go"]
	revUnsavedEdit(t, s, ta, "// unsaved a\n")
	revUnsavedEdit(t, s, tb, "// unsaved b\n")

	revTriggerNonTextConflict(t, w, s, ta, "a.go", []byte("\x00\x01a"))
	revTriggerNonTextConflict(t, w, s, tb, "b.go", []byte("\x00\x02b"))

	s.frame()
	hasBConflict := slices.ContainsFunc(s.c.texts, func(txt string) bool {
		return strings.Contains(txt, "b.go") && (strings.Contains(txt, "CONFLICT") || strings.Contains(txt, "CHANGED ON DISK"))
	}) || strings.Contains(w.msg, "b.go")
	if !hasBConflict {
		t.Fatalf("background tab b.go is in DiskConflict alongside a.go, yet nothing visible names b.go as conflicted (msg=%q texts=%q)", w.msg, s.c.texts)
	}
}
