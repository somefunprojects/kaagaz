package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZBlameRest1JustRestedKeepsStaleInFlightCheck: in ui/blame.go stepBlameIn,
// when a HEAD check is already in flight for t.path (e.g. git blame commit-2),
// moving the caret, editing the file, or closing a split view keeps sameFile==true
// so the check is not cancelled. If HEAD moves again to commit-3 and the caret
// rests (justRested==true) while that check is still running, line 384 skips
// starting a fresh check because (runPath, runLook, runReloads, runOpened) still
// match. When the in-flight job finishes, it paints commit-2 (an older HEAD).
func TestZZBlameRest1JustRestedKeepsStaleInFlightCheck(t *testing.T) {
	t.Run("HeadMovesTwiceWithSecondRest", func(t *testing.T) {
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
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "a.go")
		frameAt(now)
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: blame = %q, want commit-1", w.blame.text)
		}

		// Move HEAD #1 to commit-2; move caret and rest so git blame commit-2 starts and pauses.
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-2")

		ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
		frameAt(now)
		_ = os.WriteFile(arm, []byte("1"), 0o644)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // starts job #1 for commit-2
		waitSBlame2Flag(t, started)

		// Move HEAD #2 to commit-3 while job #1 is still in flight.
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Carol",
			"GIT_AUTHOR_DATE=1795348800 +0000",
			"GIT_COMMITTER_DATE=1795348800 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-3")

		// Move caret and rest again while job #1 is still in flight.
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		cRest := frameAt(now) // justRested=true AFTER commit-3
		if hasCanvasText(cRest, "commit-1") || hasCanvasText(cRest, "commit-2") {
			t.Errorf("frame during in-flight check painted older HEAD: %q", w.blame.text)
		}

		_ = os.WriteFile(release, []byte("1"), 0o644)
		cFinal := waitBlame(t, w, now, frameAt)
		if strings.Contains(w.blame.text, "commit-2") || hasCanvasText(cFinal, "commit-2") {
			t.Errorf("after HEAD moved twice and caret rested again, blame painted older HEAD commit-2: %q", w.blame.text)
		}
		if !strings.Contains(w.blame.text, "commit-3") {
			t.Errorf("after HEAD moved twice and caret rested again: blame = %q, want commit-3", w.blame.text)
		}
	})

	t.Run("EditMidCheckAfterHeadMoves", func(t *testing.T) {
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
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "a.go")
		frameAt(now)
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: blame = %q, want commit-1", w.blame.text)
		}

		// Amend to commit-2; move caret and rest to start paused HEAD check.
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-2")

		ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
		frameAt(now)
		_ = os.WriteFile(arm, []byte("1"), 0o644)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now)
		waitSBlame2Flag(t, started)

		// HEAD moves to commit-3 while check is running; user edits line 3 and rests on unchanged line 2.
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Carol",
			"GIT_AUTHOR_DATE=1795348800 +0000",
			"GIT_COMMITTER_DATE=1795348800 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-3")

		snap := w.cur.doc.Buf.Snapshot()
		end3 := snap.Text().LineEnd(3)
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: end3, End: end3, Text: " // edit"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		frameAt(now)
		snap = w.cur.doc.Buf.Snapshot()
		ed.SelectRange(h, snap.Text().LineStart(2), snap.Text().LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // justRested=true AFTER commit-3

		_ = os.WriteFile(release, []byte("1"), 0o644)
		cFinal := waitBlame(t, w, now, frameAt)
		if strings.Contains(w.blame.text, "commit-2") || hasCanvasText(cFinal, "commit-2") {
			t.Errorf("edited mid-check after commit-3 painted older HEAD commit-2: %q", w.blame.text)
		}
		if !strings.Contains(w.blame.text, "commit-3") {
			t.Errorf("edited mid-check after commit-3: blame = %q, want commit-3", w.blame.text)
		}
	})

	t.Run("SplitTabClosedMidCheckAfterHeadMoves", func(t *testing.T) {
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
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile}, "a.go")
		frameAt(now)
		if v := w.reviewTab(); v != nil {
			w.closeReview(h, w.whereIs(v), v)
			frameAt(now)
		}
		if !w.Run(h, CmdTabSplit) {
			t.Fatal("CmdTabSplit failed")
		}
		frameAt(now)

		ed := w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: %q", w.blame.text)
		}

		// Amend to commit-2; rest in split view so check #1 pauses in git blame commit-2.
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-2")
		ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
		frameAt(now)
		_ = os.WriteFile(arm, []byte("1"), 0o644)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now)
		waitSBlame2Flag(t, started)

		// Amend to commit-3, then close split tab mid-check (focus returns to paneLeft's a.go).
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Carol",
			"GIT_AUTHOR_DATE=1795348800 +0000",
			"GIT_COMMITTER_DATE=1795348800 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "commit-3")
		w.Run(h, CmdTabClose)
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // justRested=true in paneLeft AFTER commit-3

		_ = os.WriteFile(release, []byte("1"), 0o644)
		cFinal := waitBlame(t, w, now, frameAt)
		if strings.Contains(w.blame.text, "commit-2") || hasCanvasText(cFinal, "commit-2") {
			t.Errorf("split tab closed mid-check after commit-3 painted older HEAD commit-2: %q", w.blame.text)
		}
		if !strings.Contains(w.blame.text, "commit-3") {
			t.Errorf("split tab closed mid-check after commit-3: blame = %q, want commit-3", w.blame.text)
		}
	})
}
