package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestZZSBlameHeadMovedWhileClosed: on the non-shared blame path, when a file
// is closed, HEAD moves while closed, and the file is reopened, frame 1 after
// blameRest starts startBlameJob (justRested=true, b.runDiff=false) to check
// HEAD. Because the reopened buffer has a new weak pointer, frame 2 (while
// startBlameJob is still in flight and justRested is now false) misses the
// e.diffBuf check, falls through to line 423 (!b.runDiff is true), and calls
// startBlameDiffJob — cancelling the in-flight HEAD check and diffing the
// reopened buffer against the stale HEAD blob instead.
func TestZZSBlameHeadMovedWhileClosed(t *testing.T) {
	setup := func(t *testing.T, v1 string) (string, *Workspace, *blameHost, func(time.Time) *testCanvas, func(string), *time.Time) {
		t.Helper()
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte(v1), 0o644); err != nil {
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

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir}, "a.go")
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
			t.Fatalf("premise: initial blame = %q, want commit-1", w.blame.text)
		}
		return dir, w, h, frameAt, waitOpen, &now
	}

	t.Run("NewCommit", func(t *testing.T) {
		dir, w, h, frameAt, waitOpen, now := setup(t, "package p\n\nfunc a() {}\nfunc b() {}\n")
		w.Run(h, CmdTabClose)
		frameAt(*now)

		v2 := "package p\n\nfunc a2() {}\nfunc b() {}\n"
		if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(v2), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "commit-2")

		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(*now)
		*now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(*now) // starts HEAD-check startBlameJob (justRested=true)
		frameAt(*now) // next repaint while startBlameJob is in flight
		waitBlame(t, w, *now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2") {
			t.Errorf("after close + commit-2 + reopen: blame = %q, want commit-2", w.blame.text)
		}
	})

	t.Run("Amend", func(t *testing.T) {
		dir, w, h, frameAt, waitOpen, now := setup(t, "package p\n\nfunc a() {}\nfunc b() {}\n")
		w.Run(h, CmdTabClose)
		frameAt(*now)

		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-2-amended")

		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(*now)
		*now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(*now)
		frameAt(*now)
		waitBlame(t, w, *now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("after close + amend + reopen: blame = %q, want commit-2-amended", w.blame.text)
		}
	})

	t.Run("ResetSoft", func(t *testing.T) {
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
		if err := os.WriteFile(p, []byte("package p\n\nfunc a2() {}\nfunc b() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "commit-2")

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir}, "a.go")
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
		if !strings.Contains(w.blame.text, "commit-2") {
			t.Fatalf("premise: commit-2 blame = %q, want commit-2", w.blame.text)
		}

		// Close a.go, reset --soft HEAD~1 (HEAD returns to commit-1 while disk keeps a2), reopen.
		w.Run(h, CmdTabClose)
		frameAt(now)
		gitBlameExec(t, dir, nil, "reset", "--soft", "HEAD~1")

		waitOpen("a.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now)
		frameAt(now)
		waitBlame(t, w, now, frameAt)
		if w.blame.text != "Uncommitted" {
			t.Errorf("after close + reset --soft + reopen: blame = %q, want \"Uncommitted\"", w.blame.text)
		}
	})
}
