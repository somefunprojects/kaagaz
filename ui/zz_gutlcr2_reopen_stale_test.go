package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestZZGutLCR2BlameStaleAfterCloseEditReopen: blameEntry caches diffSpans and
// diffBaseLines keyed only by buffer.Rev (not buffer/text identity). When a tab
// on the non-shared blame path (e.g. Base == "" or Base != HEAD) is closed,
// edited on disk without changing HEAD, and reopened, the new buffer starts at
// Rev 0, takeBlameResult sees bl.Unchanged and retains the old diffSpans and
// diffBaseLines, so stepBlameIn reuses the stale diff and attributes the edited
// line to the old commit instead of "Uncommitted".
func TestZZGutLCR2BlameStaleAfterCloseEditReopen(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	p := filepath.Join(dir, "a.go")
	orig := "package p\n\nfunc a() {}\nfunc b() {}\n"
	if err := os.WriteFile(p, []byte(orig), 0o644); err != nil {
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
	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)
	if !strings.Contains(w.blame.text, "commit-1") {
		t.Fatalf("premise: initial blame = %q, want commit-1", w.blame.text)
	}

	waitOpen := func(name string) {
		if err := w.Open(h, name, nil); err != nil {
			t.Fatal(err)
		}
		for w.Busy() {
			time.Sleep(5 * time.Millisecond)
			frameAt(now)
		}
		frameAt(now)
	}
	waitOpen("other.go")
	waitOpen("a.go")
	w.Run(h, CmdTabClose)
	frameAt(now)

	edited := "package p\n\nfunc EDITED() {}\nfunc b() {}\n"
	if err := os.WriteFile(p, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	waitOpen("a.go")
	ed = w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)
	if w.blame.text != "Uncommitted" {
		t.Errorf("after close + disk edit + reopen: blame = %q, want \"Uncommitted\"", w.blame.text)
	}
}
