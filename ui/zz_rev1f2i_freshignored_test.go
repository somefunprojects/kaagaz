package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// SERIOUS (Open Question 1): A fresh ignored folder (dist/ covered by
// .gitignore, absent at load) is not in ChangeSet.Ignored, and relist never
// caches or remembers newly-seen ignored paths. When a build writes ignored
// files one by one over time (paced reports with frames in between), EVERY
// report after the previous look finishes starts a brand-new git look (each
// spawning ~8-11 git processes and copying .git/index), instead of being
// bounded.
func TestZZRev1F2iFreshIgnoredFolderPacedStorm(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	r := unaccOpen(t, map[string]string{".gitignore": "dist/\n"})
	w := r.l.W
	r.s.settle()

	// Wrap git in PATH after load so we count exact git subprocess spawns
	// caused solely by the paced CheckDisk reports.
	shimDir := t.TempDir()
	logFile := filepath.Join(shimDir, "git.log")
	shim := fmt.Sprintf("#!/bin/sh\necho x >> %q\nexec %q \"$@\"\n", logFile, realGit)
	if err := os.WriteFile(filepath.Join(shimDir, "git"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	before := r.looks.Load()
	const files = 12
	for i := 0; i < files; i++ {
		p := fmt.Sprintf("dist/chunk%03d.js", i)
		uiMBWrite(t, r.root, p, "console.log(1)\n")
		w.CheckDisk(filepath.Join(r.root, p))
		// Drive frames until this look finishes (simulating paced build output
		// where the next file arrives after the previous look completes).
		r.s.settle()
	}

	looks := r.looks.Load() - before
	data, _ := os.ReadFile(logFile)
	gitSpawns := strings.Count(string(data), "\n")
	t.Logf("%d paced writes into fresh ignored dist/: %d looks, %d git spawns (%.1f git/look), cov=%q",
		files, looks, gitSpawns, float64(gitSpawns)/float64(max(looks, 1)), r.cov())

	if looks > 2 {
		t.Fatalf("paced writes into fresh ignored folder dist/ triggered %d looks (%d git spawns); unbounded look storm (want <= 2)", looks, gitSpawns)
	}
}

// SERIOUS (Open Question 3): A host-asked look with the review pane hidden
// counts as Workspace.Busy() (w.rv.looking / w.treeRes are not gated on
// reviewShown(), unlike reviewDirty/rv.again). When a host reports writes into
// a fresh ignored folder while the pane is hidden, the editor stays Busy
// continuously across looks (starving WritePNG / idle waiters).
func TestZZRev1F2iHiddenPaneLookKeepsBusyContinuously(t *testing.T) {
	r := unaccOpen(t, map[string]string{".gitignore": "dist/\n"})
	w := r.l.W
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.settle()
	if w.reviewShown() {
		t.Fatal("premise: review pane must be hidden")
	}

	started := make(chan int, 8)
	release := make(chan struct{})
	var call atomic.Int32
	prev := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		n := int(call.Add(1))
		started <- n
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "", nil
	}
	t.Cleanup(func() {
		reviewMoved = prev
	})

	// Report 1 starts hidden-pane look #1.
	uiMBWrite(t, r.root, "dist/a.js", "a\n")
	w.CheckDisk(filepath.Join(r.root, "dist/a.js"))
	for {
		r.s.frame()
		select {
		case <-started:
			goto look1Running
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
look1Running:
	if !w.Busy() {
		close(release)
		t.Fatal("premise: hidden-pane look did not mark Busy")
	}
	// While look #1 is running, report 2 arrives and queues againHost.
	uiMBWrite(t, r.root, "dist/b.js", "b\n")
	w.CheckDisk(filepath.Join(r.root, "dist/b.js"))
	r.s.frame()
	// Finish look #1: takeTreeLook immediately starts look #2 on the same frame
	// without Busy ever clearing — and Busy is true despite the review pane
	// being hidden.
	release <- struct{}{}
	busyCleared := false
	for start := time.Now(); time.Since(start) < 2*time.Second; {
		r.s.frame()
		if !w.Busy() {
			busyCleared = true
		}
		select {
		case <-started:
			goto look2Running
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	close(release)
	t.Fatal("look #2 did not start")
look2Running:
	busyDuringHiddenLook := w.Busy()
	close(release)
	r.s.settle()
	if busyDuringHiddenLook && !busyCleared {
		t.Fatalf("hidden-pane look kept Workspace.Busy()=true continuously across back-to-back host reports (busyCleared=%v, busyDuringHiddenLook=%v)",
			busyCleared, busyDuringHiddenLook)
	}
}
