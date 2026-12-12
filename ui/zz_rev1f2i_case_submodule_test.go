package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SERIOUS: Case-only rename on macOS of a tracked file with no row
// (sub/s.txt -> sub/S.TXT, same bytes). This is a move's new name that a full
// reload DOES list (via wl.CaseOnly in loadFromGit), yet CheckDisk("sub/S.TXT")
// runs lookForUnaccounted -> cs.Moved -> listed.relist, which compares only
// wl.Rows and wl.Unconfirmed and ignores wl.CaseOnly! Review stays
// "1 reviewed · 0 open" with no WITHDRAWN / "changed since loaded".
func TestZZRev1F2iCaseOnlyRenameOfTrackedFileNotMarked(t *testing.T) {
	r := unaccOpen(t, map[string]string{"sub/s.txt": "s\n"})
	w := r.l.W

	// Verify case-folding filesystem (macOS APFS default).
	if _, err := os.Stat(filepath.Join(r.root, "sub", "S.TXT")); err != nil {
		t.Skip("file system does not fold case")
	}

	oldP := filepath.Join(r.root, "sub", "s.txt")
	newP := filepath.Join(r.root, "sub", "S.TXT")
	if err := os.Rename(oldP, newP); err != nil {
		t.Fatal(err)
	}

	w.CheckDisk(newP)
	r.rest(1500 * time.Millisecond)

	cov := r.cov()
	txt := w.ReviewText()
	if !strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "WITHDRAWN") {
		// Confirm a reload actually sees the case-only rename so this isn't
		// something git/review ignores.
		w.Run(r.s.h, CmdReviewReload)
		r.rest(1500 * time.Millisecond)
		reloaded := w.ReviewText()
		t.Fatalf("case-only rename sub/s.txt -> sub/S.TXT not marked by CheckDisk: cov=%q, first=%q (after reload, S.TXT in review=%v)",
			cov, rev1f2iFirstLine(txt), strings.Contains(reloaded, "S.TXT"))
	}
}

// SERIOUS: A dirty edit inside a committed submodule (clean at load, so no row
// in the loaded review). A full reload shows an unexamined submodule row
// ("submodule, modified content: not shown") via o.Git.Submodules, making the
// review not Done. Yet CheckDisk on the edited file inside the submodule runs
// lookForUnaccounted -> cs.Moved -> listed.relist, which runs git diff with
// --ignore-submodules=dirty and never calls Submodules! Review stays
// "1 reviewed · 0 open" with no WITHDRAWN / "changed since loaded".
func TestZZRev1F2iDirtySubmoduleEditNotMarked(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	subSrc := filepath.Join(dir, "subsrc")
	uiMBGit(t, dir, "init", "-q", "-b", "main", subSrc)
	uiMBWrite(t, subSrc, "inside.txt", "v1\n")
	uiMBGit(t, subSrc, "add", "-A")
	uiMBGit(t, subSrc, "commit", "-q", "-m", "sub init")

	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "main", root)
	uiMBWrite(t, root, "k.txt", "k1\nk2\n")
	uiMBWrite(t, root, "n.txt", "one\n")
	uiMBGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", subSrc, "sub")
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBGit(t, root, "checkout", "-q", "-b", "feat")
	uiMBWrite(t, root, "k.txt", "k1\nK2\n")

	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "n.txt", Font: testFont(), ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	w := l.W
	if w.rv.shown == nil || len(w.rv.shown.Items) != 1 {
		t.Fatalf("premise: want 1 item (k.txt only), got %v", w.rv.shown)
	}
	s.frame()
	w.markItem(w.rv.shown.Items[0])
	s.settle()
	cov, _ := w.Coverage()
	if cov != "1 reviewed · 0 open" {
		t.Fatalf("premise: cov=%q", cov)
	}

	// Agent modifies a tracked file inside the clean submodule and host reports it.
	uiMBWrite(t, filepath.Join(root, "sub"), "inside.txt", "v1\nv2 by agent\n")
	w.CheckDisk(filepath.Join(root, "sub", "inside.txt"))
	for start := time.Now(); time.Since(start) < 1500*time.Millisecond; {
		s.frame()
		time.Sleep(10 * time.Millisecond)
	}
	s.settle()

	cov, _ = w.Coverage()
	txt := w.ReviewText()
	if !strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "WITHDRAWN") {
		w.Run(s.h, CmdReviewReload)
		for start := time.Now(); time.Since(start) < 1500*time.Millisecond; {
			s.frame()
			time.Sleep(10 * time.Millisecond)
		}
		s.settle()
		reloadedCov, _ := w.Coverage()
		t.Fatalf("dirty submodule edit not marked by CheckDisk: cov=%q, first=%q (after reload, cov=%q)",
			cov, rev1f2iFirstLine(txt), reloadedCov)
	}
}
