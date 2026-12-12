package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// BIG (R102 + 8-frames threshold): Workspace.foldFile sets PatchBudget to
// 8*codeStep (ui/foldfile.go:50), AND builder.file in a patch calls
// mbuf.Builder.PatchFile on EVERY item (never caching per file in the patch),
// so opening an N-item folded file re-reads the entire file's rope into a new
// string (and charges tickFile=2048) N times — O(N * filesize):
//   - Opening an 80-item folded file succeeds synchronously in one UI call
//     doing ~215,000 build ticks (~6.5x codeStep) on the UI thread.
//   - Opening a 2,500-item folded file re-reads the ~100 KB file ~95 times
//     (~10+ MB allocated), builds and discards ~95 live excerpts (8*codeStep),
//     and then runs refreshCode() in the same UI call.
func TestZZFFR102OpenLargeFoldedFileExceedsFrameBudget(t *testing.T) {
	t.Run("open_80_item_file_exceeds_one_frame_slice", func(t *testing.T) {
		l, s := fcSurface(t, 80)
		defer l.Close()
		w := l.W
		fcTabsCaughtUp(t, l, s, 80)

		ffFold(t, w, s, "gen/g.go", true)
		id := fileHeadID(t, w, "gen/g.go")
		w.ReviewList().ScrollToItem(id)
		s.frame()

		work.Start()
		end := work.Call()
		w.codeAction(s.h, id, reviewcomp.ActFoldFile)
		end()
		c := work.Stop()
		t.Logf("open 80-item folded file in 1 UI call: build=%d (codeStep=%d), rows=%d, building=%v, refusal=%q",
			c[work.Build], codeStep, c[work.Rows], w.codeBuilding(), w.rv.code.src.Refusal())
		if c[work.Build] > int64(2*codeStep) {
			t.Fatalf("opening 80-item folded file did %d build ticks in one UI call (> 2*codeStep=%d; R102)",
				c[work.Build], 2*codeStep)
		}
	})

	t.Run("open_2500_item_file_burns_quadratic_patchfile_reads_before_refusing", func(t *testing.T) {
		l, s := fcSurface(t, 2500)
		defer l.Close()
		w := l.W
		fcTabsCaughtUp(t, l, s, 2500)

		ffFold(t, w, s, "gen/g.go", true)
		id := fileHeadID(t, w, "gen/g.go")
		w.ReviewList().ScrollToItem(id)
		s.frame()

		work.Start()
		end := work.Call()
		w.codeAction(s.h, id, reviewcomp.ActFoldFile)
		end()
		c := work.Stop()
		refusal := w.rv.code.src.Refusal()
		t.Logf("open 2500-item folded file in 1 UI call: rows=%d, build=%d (codeStep=%d), building=%v, refusal=%q",
			c[work.Rows], c[work.Build], codeStep, w.codeBuilding(), refusal)
		// Opening a 2,500-item folded file must refuse the synchronous patch and
		// hand off to a sliced build within one frame's build budget (R102),
		// measured deterministically via work.Build rather than process-wide MemStats.
		if refusal == "" || !w.codeBuilding() {
			t.Fatalf("opening 2500-item folded file did not hand off to sliced build: building=%v refusal=%q build=%d",
				w.codeBuilding(), refusal, c[work.Build])
		}
		if c[work.Build] > int64(2*codeStep) {
			t.Fatalf("opening 2500-item folded file did %d build ticks in one UI call (> 2*codeStep=%d; R102)",
				c[work.Build], 2*codeStep)
		}
	})
}

func syntheticCodeFilesChangeSet(dir string, n int) *changeset.ChangeSet {
	files := make([]*changeset.FileChange, 0, n)
	oldB := []byte("package p\n\nfunc F() int { return 1 }\n")
	newB := []byte("package p\n\nfunc F() int { return 2 }\n")
	res, _ := diffcore.Diff(context.Background(), bytetext.New(oldB), bytetext.New(newB), diffcore.Options{})
	for i := range n {
		rel := fmt.Sprintf("pkg/f%04d.go", i)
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
	return &changeset.ChangeSet{
		Dir:    dir,
		Base:   changeset.Rev{Spec: "HEAD", ID: "0123456789abcdef0123456789abcdef01234567", Tree: "fedcba9876543210fedcba9876543210fedcba98", Source: changeset.SourceRepository},
		Target: changeset.Rev{Spec: "worktree"},
		Files:  files,
	}
}

// BIG (R102, 1000 folded files): beginCode() (called from poll() on EVERY
// Frame and Event) calls Snapshot.FoldsFiles(cv.foldFiles) -> maps.Equal over
// every folded file, and Source.FoldFile clones and compares the entire
// FoldFiles map three times. With 1,000 folded files, per-frame cost and
// single-file fold cost grow linearly with the number of folded files.
func TestZZFFR102CostGrowsWith1000FoldedFiles(t *testing.T) {
	measure := func(n int) (frameDur time.Duration, foldBytes uint64) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cs := syntheticCodeFilesChangeSet(dir, n)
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
		s := newSurface(t, w)
		w.Run(s.h, CmdReviewPane)
		s.until("review loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.Items) == n
		})
		s.frame()

		// Fold n-1 files in one build (leaving the last file open so we can fold it and measure).
		w.rv.code.foldFiles = make(map[string]bool, n)
		for i := range n - 1 {
			w.rv.code.foldFiles[fmt.Sprintf("pkg/f%04d.go", i)] = true
		}
		w.refreshCode()
		s.until("all folded", func() bool {
			return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles)
		})
		for range 3 {
			s.frame()
		}

		// 1) Measure folding one more file (allocations from maps.Clone / maps.Equal in FoldFile).
		last := fmt.Sprintf("pkg/f%04d.go", n-1)
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		ok := w.foldFile(true, last)
		runtime.ReadMemStats(&m1)
		if !ok {
			t.Fatalf("premise (n=%d): foldFile(%s) did not patch (refusal=%q)", n, last, w.rv.code.src.Refusal())
		}
		foldBytes = m1.TotalAlloc - m0.TotalAlloc
		s.frame()

		// 2) Measure 200 calls to beginCode() (the exact check poll() runs on every frame & event).
		const reps = 200
		start := time.Now()
		for range reps {
			if w.beginCode() {
				t.Fatalf("premise (n=%d): idle beginCode() started a build", n)
			}
		}
		frameDur = time.Since(start) / reps
		return frameDur, foldBytes
	}

	loDur, loBytes := measure(20)
	hiDur, hiBytes := measure(1000)
	t.Logf("20 folded files: beginCode=%v/frame, foldFile=%d B; 1000 folded files: beginCode=%v/frame, foldFile=%d B",
		loDur, loBytes, hiDur, hiBytes)
	if hiBytes > loBytes*3+4096 {
		t.Errorf("FoldFile allocation grew linearly with folded files (R102): 20 -> %d B, 1000 -> %d B", loBytes, hiBytes)
	}
	if hiDur > loDur*5+5*time.Microsecond {
		t.Errorf("per-frame beginCode() grew linearly with folded files (R102): 20 -> %v, 1000 -> %v", loDur, hiDur)
	}
}
