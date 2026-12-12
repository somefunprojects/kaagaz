package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// Finding (SMALL): when the background write of marks.json fails after the
// mark's frame has already painted (here, a large marks.json in a read-only
// StateDir so reading+marshaling takes ~50-150ms before CreateTemp fails with
// EACCES, as fsync/disk failures happen after the UI frame in practice),
// nothing wakes the workspace. While the editor sits idle, poll() never runs
// Behind.Failure() and the user is never told "Review marks not saved" in the
// strip.
func TestZZNeonFailedMarksWriteNeverWakesUIToTellTheUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	stateDir := filepath.Join(dir, "state")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Seed marks.json with another scope's marks (~5 MB) so the background
	// writer's read+marshal runs past the mark's immediate UI frame before
	// CreateTemp hits EACCES.
	marksPath := filepath.Join(stateDir, "marks.json")
	seed := reviewdoc.NewFileStore(marksPath)
	var bulk []reviewdoc.Mark
	for i := 0; i < 12000; i++ {
		bulk = append(bulk, reviewdoc.Mark{
			Scope:   "other-scope",
			Content: reviewdoc.ContentID{0x77, byte(i), byte(i >> 8), byte(i >> 16)},
			Title:   fmt.Sprintf("pkg/file%05d.go", i),
			At:      time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
		})
	}
	if err := seed.PutAll(bulk); err != nil {
		t.Fatal(err)
	}
	if err := seed.Flush(10 * time.Second); err != nil {
		t.Fatal(err)
	}

	l, err := OpenLoop(LoopOptions{
		Root: root, StateDir: stateDir,
		Open: Sample, Font: testFont(), ManualAgent: true, Strict: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		os.Chmod(stateDir, 0o700)
		l.Close()
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	}()

	// Produce one review item and let the 250ms file poll settle cleanly.
	if err := os.WriteFile(filepath.Join(root, Sample), []byte(SampleText+"\n// agent edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.settle()
	time.Sleep(350 * time.Millisecond)
	s.settle()

	snap := l.W.ReviewComposite()
	if snap.Doc == nil || len(snap.Doc.Items) == 0 {
		t.Fatal("premise: review has at least 1 item")
	}
	hd, ok := snap.Head(snap.Doc.Items[0].Content)
	if !ok {
		t.Fatal("premise: item head")
	}

	// Make StateDir read-only so the background write of marks.json fails with
	// EACCES once it finishes reading and marshaling the file.
	if err := os.Chmod(stateDir, 0o500); err != nil {
		t.Fatal(err)
	}

	// Mark the item and paint the mark's immediate frames while the write runs.
	l.W.codeAction(s.h, hd, reviewcomp.ActMark)
	s.settle()
	if strings.Contains(l.W.msg, "Review marks not saved") {
		t.Skipf("background write failed before the mark's own frame finished (%q)", l.W.msg)
	}

	// Now watch for the workspace to be woken once the background write fails.
	var woken atomic.Bool
	l.W.SetWake(func() { woken.Store(true) })

	// Wait long enough for the background write to fail (~150ms for 12k marks).
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) && !woken.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if woken.Load() {
		s.frame()
	}
	if note := l.W.msg; !strings.Contains(note, "Review marks not saved") {
		t.Fatalf("after background marks write failed with EACCES on real FileStore, woken=%v, strip note=%q (want 'Review marks not saved')", woken.Load(), note)
	}
}
