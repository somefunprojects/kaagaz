package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func installSBlame2GitPause(t *testing.T, subcmd string) (armFlag, startedFlag, releaseFlag string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	flagDir := t.TempDir()
	armFlag = filepath.Join(flagDir, "arm")
	startedFlag = filepath.Join(flagDir, "started")
	releaseFlag = filepath.Join(flagDir, "release")
	t.Cleanup(func() { _ = os.WriteFile(releaseFlag, []byte("1"), 0o644) })

	binDir := t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" %s "*)
    if [ -f %q ]; then
      rm -f %q
      : > %q
      i=0
      while [ ! -f %q ] && [ $i -lt 500 ]; do
        sleep 0.01
        i=$((i+1))
      done
    fi
    ;;
esac
exec %q "$@"
`, subcmd, armFlag, armFlag, startedFlag, releaseFlag, realGit)
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return armFlag, startedFlag, releaseFlag
}

func waitSBlame2Flag(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

// TestZZSBlame2InFlightHeadCheckPaintsStaleHead: in stepBlameIn, the guard
// `if b.running && b.runPath == t.path && !b.runDiff { return }` sits after
// e.notInHead (line 389), sharedBlob (line 400), and e.diffValid (line 415).
// While a HEAD check started on frame 1 (justRested=true) is still in flight,
// frame 2 (justRested=false, needCheck=false) falls into those branches and
// paints the older HEAD's blame onto the canvas.
func TestZZSBlame2InFlightHeadCheckPaintsStaleHead(t *testing.T) {
	t.Run("SharedBlobBaseHeadAmend", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("package p\n\nfunc a() {}\nfunc b() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other.go"), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "a.go", "other.go")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Alice",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-m", "commit-1")

		arm, started, release := installSBlame2GitPause(t, "blame")

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "a.go")
		frameAt(now)
		waitOpen := func(name string) {
			if err := w.Open(h, name, nil); err != nil {
				t.Fatal(err)
			}
			for w.Busy() {
				time.Sleep(2 * time.Millisecond)
				frameAt(now)
			}
			frameAt(now)
		}
		waitOpen("other.go")
		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: %q", w.blame.text)
		}

		w.Run(h, CmdTabClose)
		frameAt(now)
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-2-amended")

		waitOpen("a.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		_ = os.WriteFile(arm, []byte("1"), 0o644)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // frame 1: starts HEAD check
		waitSBlame2Flag(t, started)

		c2 := frameAt(now) // frame 2: repaint while HEAD check is still in flight
		_ = os.WriteFile(release, []byte("1"), 0o644)
		if hasCanvasText(c2, "commit-1") || strings.Contains(w.blame.text, "commit-1") {
			t.Errorf("frame 2 while HEAD check in flight painted stale older HEAD blame %q", w.blame.text)
		}
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("after HEAD check settled: blame = %q, want commit-2-amended", w.blame.text)
		}
	})

	t.Run("SharedBlobBaseMainNewCommit", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("package p\n\nfunc a() {}\nfunc b() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other.go"), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "a.go", "other.go")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Alice",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-m", "commit-1")
		gitBlameExec(t, dir, nil, "checkout", "-q", "-b", "feat")

		arm, started, release := installSBlame2GitPause(t, "blame")

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "main"}, "a.go")
		frameAt(now)
		waitOpen := func(name string) {
			if err := w.Open(h, name, nil); err != nil {
				t.Fatal(err)
			}
			for w.Busy() {
				time.Sleep(2 * time.Millisecond)
				frameAt(now)
			}
			frameAt(now)
		}
		waitOpen("other.go")
		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: %q", w.blame.text)
		}

		// Close, edit and commit commit-2 on feat (Base "main" still has commit-1's blob).
		w.Run(h, CmdTabClose)
		frameAt(now)
		if err := os.WriteFile(p, []byte("package p\n\nfunc a2() {}\nfunc b() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "commit-2")

		waitOpen("a.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		_ = os.WriteFile(arm, []byte("1"), 0o644)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // frame 1: starts HEAD check
		waitSBlame2Flag(t, started)

		c2 := frameAt(now) // frame 2: repaint while HEAD check is still in flight
		_ = os.WriteFile(release, []byte("1"), 0o644)
		if hasCanvasText(c2, "Uncommitted") || w.blame.text != "" {
			t.Errorf("frame 2 while HEAD check in flight painted stale blame %q against older HEAD blob", w.blame.text)
		}
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2") {
			t.Errorf("after HEAD check settled: blame = %q, want commit-2", w.blame.text)
		}
	})

	t.Run("UntrackedThenCommittedWhileClosed", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "newfile.go")
		if err := os.WriteFile(p, []byte("package p\n\nfunc a() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		arm, started, release := installSBlame2GitPause(t, "blame")

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir}, "newfile.go")
		frameAt(now)
		waitOpen := func(name string) {
			if err := w.Open(h, name, nil); err != nil {
				t.Fatal(err)
			}
			for w.Busy() {
				time.Sleep(2 * time.Millisecond)
				frameAt(now)
			}
			frameAt(now)
		}
		waitOpen("main.go")
		waitOpen("newfile.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if w.blame.text != "Uncommitted" {
			t.Fatalf("premise: %q", w.blame.text)
		}

		w.Run(h, CmdTabClose)
		frameAt(now)
		gitBlameExec(t, dir, nil, "add", "newfile.go")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-m", "commit-newfile")

		waitOpen("newfile.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		_ = os.WriteFile(arm, []byte("1"), 0o644)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // frame 1: starts HEAD check
		waitSBlame2Flag(t, started)

		c2 := frameAt(now) // frame 2: repaint while HEAD check is still in flight
		_ = os.WriteFile(release, []byte("1"), 0o644)
		if hasCanvasText(c2, "Uncommitted") || w.blame.text != "" {
			t.Errorf("frame 2 while HEAD check in flight painted stale %q for committed file", w.blame.text)
		}
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-newfile") {
			t.Errorf("after HEAD check settled: blame = %q, want commit-newfile", w.blame.text)
		}
	})

	t.Run("OpenFileAmendMoveCaret", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("package p\n\nfunc a() {}\nfunc b() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "a.go")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Alice",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-m", "commit-1")

		arm, started, release := installSBlame2GitPause(t, "blame")

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir}, "a.go")
		frameAt(now)
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: %q", w.blame.text)
		}

		// Amend HEAD while a.go stays open, then move caret and rest.
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-2-amended")

		ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
		frameAt(now)
		_ = os.WriteFile(arm, []byte("1"), 0o644)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // frame 1: starts HEAD check
		waitSBlame2Flag(t, started)

		c2 := frameAt(now) // frame 2: hits e.diffValid && e.diffBuf before line 423
		_ = os.WriteFile(release, []byte("1"), 0o644)
		if hasCanvasText(c2, "commit-1") || strings.Contains(w.blame.text, "commit-1") {
			t.Errorf("frame 2 while HEAD check in flight painted stale older HEAD blame %q", w.blame.text)
		}
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("after HEAD check settled: blame = %q, want commit-2-amended", w.blame.text)
		}
	})
}
