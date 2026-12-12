package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZBohead2ReviewTabReopenStaleBlame: inline blame serves both file tabs
// (kindFile) and live review code excerpts (kindReview, blameDecorReview).
// addTab only advances blameOpen when v.kind == kindFile, so closing the Review
// tab when a file has no file tab open, moving HEAD without changing working-tree
// bytes (amend or commit over matching text), and reopening the Review tab never
// re-checks HEAD for host-provided blame or a sticky noBlame entry.
func TestZZBohead2ReviewTabReopenStaleBlame(t *testing.T) {
	focusReviewExcerpt := func(t *testing.T, w *Workspace, h *blameHost, frameAt func(time.Time) *testCanvas, now time.Time, path string, line int) {
		t.Helper()
		w.Run(h, CmdReviewPane)
		frameAt(now)
		snap := w.rv.code.src.Current()
		var excerptID view.ItemID
		for i := range snap.Len() {
			it := snap.Item(i)
			if it.Text != nil && it.Text.Path == path {
				excerptID = it.ID
				break
			}
		}
		if excerptID == 0 {
			t.Fatalf("no live excerpt for %s in review", path)
		}
		w.rv.code.list.FocusItem(paneHost{h}, excerptID)
		frameAt(now)
		_, revEd := w.rv.code.list.Focused()
		if revEd == nil {
			t.Fatal("review excerpt editor not focused")
		}
		tab := w.tabs[path]
		if tab == nil {
			t.Fatalf("tab for %s not held by review", path)
		}
		revEd.SelectRange(h, tab.doc.Buf.Snapshot().Text().LineStart(line), tab.doc.Buf.Snapshot().Text().LineStart(line))
		frameAt(now)
	}

	waitReviewLoaded := func(t *testing.T, w *Workspace, frameAt func(time.Time) *testCanvas, now time.Time) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			frameAt(now)
			if w.rv.shown != nil && w.rv.code.src.Current().Doc != nil && !w.gitUp() && !w.Busy() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("review code view did not load")
	}

	t.Run("HostBlameAmend", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		vMod := "package p\n\nfunc a() {}\nfunc b() {}\n\nfunc extra() {}\n"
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
		if err := os.WriteFile(p, []byte(vMod), 0o644); err != nil {
			t.Fatal(err)
		}

		h1 := "1111111111111111111111111111111111111111"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		var mu sync.Mutex
		curHead, curBlob := h1, b1
		curBlame := boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1)

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   dir,
			Base:   "HEAD",
			Layout: LayoutSplit,
			Blame: func(_ context.Context, path string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
				mu.Lock()
				defer mu.Unlock()
				if prevHead == curHead && prevBlob == curBlob {
					return &gitlist.Blame{Head: curHead, BlobID: curBlob, Unchanged: true}, nil
				}
				cp := *curBlame
				if !wantText {
					cp.HeadText = nil
				}
				return &cp, nil
			},
		}, "other.go")
		waitReviewLoaded(t, w, frameAt, now)

		focusReviewExcerpt(t, w, h, frameAt, now, "a.go", 2)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: review blame = %q, want commit-1", w.blame.text)
		}

		// Close Review tab (now zero open tabs show a.go), amend HEAD, reopen Review.
		if v := w.reviewTab(); v != nil {
			w.closeReview(h, w.whereIs(v), v)
			frameAt(now)
		}
		h2 := "2222222222222222222222222222222222222222"
		mu.Lock()
		curHead = h2
		curBlame = boheadBlame(h2, b1, "Bob", "commit-2-amended", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()

		focusReviewExcerpt(t, w, h, frameAt, now, "a.go", 2)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("review tab close + amend + reopen: blame = %q, want commit-2-amended", w.blame.text)
		}
	})

	t.Run("NoBlameBinaryToText", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("package p\n"), 0o644); err != nil {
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
		}, "commit", "-q", "-m", "commit-0-base")
		baseSHA := gitBlameExec(t, dir, nil, "rev-parse", "HEAD")

		if err := os.WriteFile(p, []byte("binary\x00content\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Alice",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-am", "commit-1-binary")
		if err := os.WriteFile(p, []byte("package p\n\nfunc a() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   dir,
			Base:   baseSHA,
			Layout: LayoutSplit,
		}, "other.go")
		waitReviewLoaded(t, w, frameAt, now)

		focusReviewExcerpt(t, w, h, frameAt, now, "a.go", 2)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if e := w.blame.entries["a.go"]; e == nil || !e.noBlame {
			t.Fatalf("premise: expected noBlame=true for binary HEAD in review, got %+v", e)
		}

		// Close Review tab, commit text replacing binary HEAD (working tree unchanged), reopen Review.
		if v := w.reviewTab(); v != nil {
			w.closeReview(h, w.whereIs(v), v)
			frameAt(now)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "commit-2-text")

		focusReviewExcerpt(t, w, h, frameAt, now, "a.go", 2)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-text") {
			t.Errorf("review tab close + commit text over binary HEAD + reopen: blame = %q, want commit-2-text", w.blame.text)
		}
	})
}
