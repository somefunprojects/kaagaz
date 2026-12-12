package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
)

func boheadBlame(head, blob, author, summary string, lines []uint32, text string) *gitlist.Blame {
	return &gitlist.Blame{
		Head:   head,
		BlobID: blob,
		Commits: []gitlist.BlameCommit{
			{},
			{Hash: head, Author: author, AuthorTime: 1795176000, Summary: summary},
		},
		Lines:    lines,
		HeadText: []byte(text),
	}
}

// TestZZBoheadSharedBufReopen: blameEntry.buf tracks *buffer.Buffer identity,
// assuming closing and reopening a file allocates a new buffer. Whenever a
// second view (CmdTabSplit) or another holder (results multibuffer or closed
// review pane, t.holds > 0) keeps the document alive across close and reopen,
// t.doc.Buf is unchanged, so e.buf == weak.Make(t.doc.Buf) suppresses the
// reopen HEAD check. After HEAD moves, host-provided blame (cfg.Blame) keeps
// showing the older HEAD's commit for good, and a noBlame entry stays blank.
func TestZZBoheadSharedBufReopen(t *testing.T) {
	t.Run("SplitTabHostBlameAmend", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		h1 := "1111111111111111111111111111111111111111"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		var mu sync.Mutex
		curHead, curBlob := h1, b1
		curBlame := boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1)

		ms := newMemStore(map[string]string{"/remote/ws/a.go": v1})
		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Layout: LayoutFile,
			Store:  ms,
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
		}, "a.go")
		frameAt(now)

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("setup: CmdTabSplit returned false")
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

		// Close one of the two tabs on a.go, amend HEAD, reopen the second tab.
		w.Run(h, CmdTabClose)
		frameAt(now)
		if w.focusedEditor() == nil {
			w.Run(h, CmdOtherSide)
			frameAt(now)
		}
		h2 := "2222222222222222222222222222222222222222"
		mu.Lock()
		curHead = h2
		curBlame = boheadBlame(h2, b1, "Bob", "commit-2-amended", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("reopen CmdTabSplit returned false")
		}
		frameAt(now)
		ed = w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("split tab close + amend + reopen: blame = %q, want commit-2-amended", w.blame.text)
		}
	})

	t.Run("SplitTabHostBlameResetSoft", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		v2 := "package p\n\nfunc a2() {}\nfunc b() {}\n"
		h2 := "2222222222222222222222222222222222222222"
		b2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		var mu sync.Mutex
		curHead, curBlob := h2, b2
		curBlame := boheadBlame(h2, b2, "Bob", "commit-2", []uint32{1, 1, 1, 1}, v2)

		ms := newMemStore(map[string]string{"/remote/ws/a.go": v2})
		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Store:  ms,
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
		}, "a.go")
		frameAt(now)

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("setup: CmdTabSplit returned false")
		}
		frameAt(now)
		ed := w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2") {
			t.Fatalf("premise: %q", w.blame.text)
		}

		// Close one tab, soft-reset HEAD to v1 while disk keeps v2, reopen second tab.
		w.Run(h, CmdTabClose)
		frameAt(now)
		if w.focusedEditor() == nil {
			w.Run(h, CmdOtherSide)
			frameAt(now)
		}
		h1 := "1111111111111111111111111111111111111111"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		mu.Lock()
		curHead, curBlob = h1, b1
		curBlame = boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("reopen CmdTabSplit returned false")
		}
		frameAt(now)
		ed = w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if w.blame.text != "Uncommitted" {
			t.Errorf("split tab close + reset --soft + reopen: blame = %q, want \"Uncommitted\"", w.blame.text)
		}
	})

	t.Run("SplitTabInFlightHostBlameAcrossCloseReopen", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		h1 := "1111111111111111111111111111111111111111"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		h2 := "2222222222222222222222222222222222222222"

		var callNum atomic.Int32
		started1 := make(chan struct{})
		release1 := make(chan struct{})
		var mu sync.Mutex
		curHead, curBlob := h1, b1
		curBlame := boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1)

		ms := newMemStore(map[string]string{"/remote/ws/a.go": v1})
		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Layout: LayoutFile,
			Store:  ms,
			Blame: func(_ context.Context, path string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
				n := callNum.Add(1)
				mu.Lock()
				snapBlame := *curBlame
				snapHead, snapBlob := curHead, curBlob
				mu.Unlock()
				if n == 1 {
					close(started1)
					<-release1
					return &snapBlame, nil
				}
				if prevHead == snapHead && prevBlob == snapBlob {
					return &gitlist.Blame{Head: snapHead, BlobID: snapBlob, Unchanged: true}, nil
				}
				return &snapBlame, nil
			},
		}, "a.go")
		frameAt(now)
		if v := w.reviewTab(); v != nil {
			w.closeReview(h, w.whereIs(v), v)
			frameAt(now)
		}

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("setup: CmdTabSplit returned false")
		}
		frameAt(now)
		ed := w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		frameAt(now) // starts host blame call 1 (captures commit-1)
		<-started1

		// Close the second tab while call 1 is in flight, amend HEAD, reopen second tab, then let call 1 land.
		w.Run(h, CmdTabClose)
		frameAt(now)
		if w.focusedEditor() == nil {
			t.Fatalf("premise: expected paneLeft a.go focused after closing split tab, focus=%q", w.Focus())
		}
		mu.Lock()
		curHead = h2
		curBlame = boheadBlame(h2, b1, "Bob", "commit-2-amended", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("reopen CmdTabSplit returned false")
		}
		frameAt(now)
		close(release1)
		ed = w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("split tab in-flight host blame across close+reopen: blame = %q, want commit-2-amended", w.blame.text)
		}
	})

	t.Run("SplitTabNoBlameBinaryToText", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("binary\x00content\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "a.go")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Alice",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-m", "commit-1-binary")
		if err := os.WriteFile(p, []byte("package p\n\nfunc a() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir}, "a.go")
		frameAt(now)
		if !w.Run(h, CmdTabSplit) {
			t.Fatal("setup: CmdTabSplit returned false")
		}
		frameAt(now)
		ed := w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if e := w.blame.entries["a.go"]; e == nil || !e.noBlame {
			t.Fatalf("premise: expected noBlame=true, got %+v", e)
		}

		w.Run(h, CmdTabClose)
		frameAt(now)
		if w.focusedEditor() == nil {
			w.Run(h, CmdOtherSide)
			frameAt(now)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "commit-2-text")

		if !w.Run(h, CmdTabSplit) {
			t.Fatal("reopen CmdTabSplit returned false")
		}
		frameAt(now)
		ed = w.focusedEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-text") {
			t.Errorf("split tab close + commit text over binary HEAD + reopen: blame = %q, want commit-2-text", w.blame.text)
		}
	})

	t.Run("MultibufferHeldCloseReopenHostBlameAmend", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		h1 := "1111111111111111111111111111111111111111"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		var mu sync.Mutex
		curHead, curBlob := h1, b1
		curBlame := boheadBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1)

		ms := newMemStore(map[string]string{
			"/remote/ws/a.go":     v1,
			"/remote/ws/other.go": "package p\n",
		})
		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Store:  ms,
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
		}, "a.go")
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
		if err := w.OpenMultibuffer(h, []string{"a.go:1-2"}); err != nil {
			t.Fatal(err)
		}
		for w.Busy() {
			time.Sleep(2 * time.Millisecond)
			frameAt(now)
		}
		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: %q", w.blame.text)
		}

		// Close a.go's only file tab while the results multibuffer still holds it.
		w.Run(h, CmdTabClose)
		frameAt(now)
		if state, holds := w.FileState("a.go"); state != "held" || holds == 0 {
			t.Fatalf("premise: expected a.go state=held, got state=%q holds=%d", state, holds)
		}

		h2 := "2222222222222222222222222222222222222222"
		mu.Lock()
		curHead = h2
		curBlame = boheadBlame(h2, b1, "Bob", "commit-2-amended", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()

		waitOpen("a.go")
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("multibuffer-held close + amend + reopen: blame = %q, want commit-2-amended", w.blame.text)
		}
	})

	t.Run("MultibufferHeldCloseReopenNoBlameBinaryToText", func(t *testing.T) {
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
		if err := w.OpenMultibuffer(h, []string{"a.go:1-2"}); err != nil {
			t.Fatal(err)
		}
		for w.Busy() {
			time.Sleep(2 * time.Millisecond)
			frameAt(now)
		}
		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if e := w.blame.entries["a.go"]; e == nil || !e.noBlame {
			t.Fatalf("premise: expected noBlame=true, got %+v", e)
		}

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
			t.Errorf("multibuffer-held close + commit text over binary HEAD + reopen: blame = %q, want commit-2-text", w.blame.text)
		}
	})

	t.Run("ClosedReviewHeldCloseReopenHostBlameAmend", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		vMod := "package p\n\nfunc a() {}\nfunc b() {}\n\nfunc extra() {}\n"
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte(v1), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "a.go")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Alice",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-m", "commit-1")
		// Modify on disk so the review holds a live excerpt of a.go.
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
		}, "a.go")
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			frameAt(now)
			if w.rv.shown != nil && w.rv.code.src.Current().Doc != nil && !w.gitUp() && !w.Busy() {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		// Close the Review tab itself, leaving only the a.go file tab open.
		if v := w.reviewTab(); v != nil {
			w.closeReview(h, w.whereIs(v), v)
			frameAt(now)
		}
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: %q", w.blame.text)
		}

		// Close a.go's only file tab (zero open tabs anywhere in the workspace).
		w.Run(h, CmdTabClose)
		frameAt(now)
		if state, holds := w.FileState("a.go"); state != "held" || holds == 0 {
			t.Fatalf("premise: expected closed review to hold a.go, got state=%q holds=%d", state, holds)
		}

		h2 := "2222222222222222222222222222222222222222"
		mu.Lock()
		curHead = h2
		curBlame = boheadBlame(h2, b1, "Bob", "commit-2-amended", []uint32{1, 1, 1, 1}, v1)
		mu.Unlock()

		if err := w.Open(h, "a.go", nil); err != nil {
			t.Fatal(err)
		}
		for w.Busy() {
			time.Sleep(2 * time.Millisecond)
			frameAt(now)
		}
		frameAt(now)
		ed = w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("closed review held buffer + close + amend + reopen: blame = %q, want commit-2-amended", w.blame.text)
		}
	})
}
