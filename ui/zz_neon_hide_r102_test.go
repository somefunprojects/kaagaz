package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// syntheticHiddenGeneratedChangeSet builds a ChangeSet with 2 visible Code
// files and nGen generated files (with uppercase in their base name, as real
// protoc/gRPC files often have, e.g. Service0001.pb.go).
func syntheticHiddenGeneratedChangeSet(dir string, nGen int) *changeset.ChangeSet {
	files := make([]*changeset.FileChange, 0, nGen+2)
	addFile := func(rel, oldSrc, newSrc string) {
		oldB, newB := []byte(oldSrc), []byte(newSrc)
		res, _ := diffcore.Diff(context.Background(), bytetext.New(oldB), bytetext.New(newB), diffcore.Options{})
		files = append(files, &changeset.FileChange{
			Status:  changeset.Modified,
			OldPath: rel,
			NewPath: rel,
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldB, Size: int64(len(oldB))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: newB, Size: int64(len(newB))},
			Changes: []changeset.Change{{
				Kind:  changeset.KindHunk,
				Path:  rel,
				Hunks: res.Hunks,
			}},
		})
	}
	addFile("a/a.go", "package a\n\nfunc Alpha() int { return 1 }\n", "package a\n\nfunc Alpha() int { return 2 }\n")
	addFile("b/b.go", "package b\n\nfunc Beta() int { return 1 }\n", "package b\n\nfunc Beta() int { return 2 }\n")
	for i := range nGen {
		rel := fmt.Sprintf("gen/Service%04d.pb.go", i)
		addFile(rel, "package gen\n\nvar V = 1\n", "package gen\n\nvar V = 2\n")
	}
	return &changeset.ChangeSet{
		Dir:    dir,
		Base:   changeset.Rev{Spec: "HEAD", ID: "0123456789abcdef0123456789abcdef01234567", Tree: "fedcba9876543210fedcba9876543210fedcba98", Source: changeset.SourceRepository},
		Target: changeset.Rev{Spec: "worktree"},
		Files:  files,
	}
}

// BIG (R102): callStep (alt-F6 / CmdCallNext / CmdCallPrevious) iterates
// linearly over every hidden item in co.seq on the UI goroutine, calling
// landItem (mutex + pmap lookup) and it.Section() -> pathkind.IsGenerated
// (strings.ToLower allocation) once per hidden file. With 2,000 hidden
// generated files, one alt-F6 keypress does O(N_hidden) work and allocations
// on the UI thread.
func TestZZNeonHideCallOrderStepGrowsWithHiddenFiles(t *testing.T) {
	measure := func(nGen int) (mallocs, bytes uint64, msg string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cs := syntheticHiddenGeneratedChangeSet(dir, nGen)
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		w, err := New(Config{
			Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Strict: true,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				return cs, nil, nil
			},
		}, "main.go")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.Close)
		w.SetWake(func() {})
		h := &perfHost{}
		c := &testCanvas{keep: true}
		now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
		frame := func() {
			now = now.Add(16 * time.Millisecond)
			c.texts = c.texts[:0]
			w.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 1200, Y: 900}, Scale: 1}, c, testShaper{W: 8})
		}
		w.Run(h, CmdReviewPane)
		waitIdle := func() {
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				frame()
				if !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.order != nil && w.rv.code.doc == w.rv.shown && w.rv.code.src.Current().Heads() == 2 {
					w.loaders.Wait()
					for _, tb := range w.tabs {
						w.syntax.Wait(tb.doc.Buf)
					}
					if snap := w.rv.code.src.Current(); snap != nil {
						for i := range snap.Len() {
							if it := snap.Item(i); it.Text != nil && it.Text.Doc != nil && w.syntax.Has(it.Text.Doc.Buf) {
								w.syntax.Wait(it.Text.Doc.Buf)
							}
						}
					}
					if !w.Busy() && !w.rv.loading && !w.codeBuilding() {
						return
					}
				}
				time.Sleep(time.Millisecond)
			}
			if w.rv.code.src.Current().Heads() != 2 {
				t.Fatalf("premise: expected 2 visible heads (2000 generated hidden by default), got %d", w.rv.code.src.Current().Heads())
			}
			t.Fatalf("workspace did not become idle (busy=%v loading=%v building=%v)", w.Busy(), w.rv.loading, w.codeBuilding())
		}
		waitIdle()
		w.setFocus(h, paneRight)
		frame()

		// Step onto the last visible item in call order (2 steps), then measure
		// one more CmdCallNext which walks past all nGen hidden items.
		for range 2 {
			if !w.Run(h, CmdCallNext) {
				t.Fatal("premise: warmup CmdCallNext not taken")
			}
		}
		frame()
		waitIdle()
		runtime.GC()

		// At the last visible item, CmdCallNext stops without moving the caret or
		// changing callAt, so repeating it K=5 times repeats the exact same walk
		// past all nGen hidden items. Take the minimum to exclude background noise.
		const samples = 5
		var minM, minB uint64
		for i := range samples {
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			if !w.Run(h, CmdCallNext) {
				t.Fatalf("CmdCallNext[%d] not taken", i)
			}
			runtime.ReadMemStats(&m1)
			m := m1.Mallocs - m0.Mallocs
			b := m1.TotalAlloc - m0.TotalAlloc
			if i == 0 || m < minM {
				minM = m
			}
			if i == 0 || b < minB {
				minB = b
			}
		}
		return minM, minB, w.Message()
	}

	loM, loB, loMsg := measure(20)
	hiM, hiB, hiMsg := measure(2000)
	t.Logf("CmdCallNext past hidden generated files: 20 -> %d allocs (%d B) %q; 2000 -> %d allocs (%d B) %q",
		loM, loB, loMsg, hiM, hiB, hiMsg)
	if !strings.Contains(hiMsg, "2,000 hidden items skipped") {
		t.Fatalf("premise: expected 2,000 hidden items skipped in message, got %q", hiMsg)
	}
	if hiM > loM*3+50 || hiB > loB*4+4096 {
		t.Fatalf("CmdCallNext grew linearly with hidden files (R102): 20 hidden -> %d allocs (%d B), 2000 hidden -> %d allocs (%d B)",
			loM, loB, hiM, hiB)
	}
}
