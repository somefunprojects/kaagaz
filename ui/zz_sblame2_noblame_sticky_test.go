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

// TestZZSBlame2NoBlameStickyAcrossReopen: when a cached blameEntry has noBlame=true
// (e.g. HEAD was binary while the working tree had text, or a transient git failure
// occurred during a HEAD check), closing the file, committing/fixing it outside, and
// reopening it never re-checks HEAD because stepBlameIn's needCheck guards justRested
// with !e.noBlame. Blame stays permanently blank instead of showing the reopened text's blame.
func TestZZSBlame2NoBlameStickyAcrossReopen(t *testing.T) {
	t.Run("BinaryHeadReplacedWithCommittedText", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("binary\x00content\n"), 0o644); err != nil {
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
		}, "commit", "-q", "-m", "commit-1-binary")

		// Working tree already has valid text while HEAD is binary.
		if err := os.WriteFile(p, []byte("package p\n\nfunc a() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}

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
		if e := w.blame.entries["a.go"]; e == nil || !e.noBlame {
			t.Fatalf("premise: expected noBlame=true for binary HEAD, got %+v", e)
		}

		// Close, commit the text file as commit-2, reopen.
		w.Run(h, CmdTabClose)
		frameAt(now)
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "commit-2-text")

		waitOpen("a.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-text") {
			t.Errorf("after close + commit text replacing binary HEAD + reopen: blame = %q, want commit-2-text", w.blame.text)
		}
	})

	t.Run("TransientGitErrorThenReopen", func(t *testing.T) {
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

		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		failOnce := filepath.Join(t.TempDir(), "fail")
		binDir := t.TempDir()
		script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" blame "*)
    if [ -f %q ]; then
      rm -f %q
      exit 1
    fi
    ;;
esac
exec %q "$@"
`, failOnce, failOnce, realGit)
		if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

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
			t.Fatalf("premise: %q", w.blame.text)
		}

		// Close, commit commit-2, fail git blame once on reopen.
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

		_ = os.WriteFile(failOnce, []byte("1"), 0o644)
		waitOpen("a.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)

		// Now git works again; close and reopen a.go.
		w.Run(h, CmdTabClose)
		frameAt(now)
		waitOpen("a.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2") {
			t.Errorf("after transient git error cleared and file reopened: blame = %q, want commit-2", w.blame.text)
		}
	})
}
