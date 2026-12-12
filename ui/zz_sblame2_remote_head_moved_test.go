package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
)

// TestZZSBlame2RemoteHeadMovedWhileClosed: on a remote workspace (Config.Blame != nil),
// when a file <= chgLiveMax is closed, HEAD moves while closed, and the file is
// reopened, trimBlameHeadText retains e.headText and e.looked == w.chgLook while
// t.chg.reloads == e.reloads == 0. stepBlameIn skips needCheck (w.cfg.Blame != nil),
// misses e.diffBuf (new buffer), and starts startBlameDiffJob against the stale
// e.headText and stale e.blame — permanently showing an older HEAD's blame or false
// "Uncommitted".
func TestZZSBlame2RemoteHeadMovedWhileClosed(t *testing.T) {
	type headState struct {
		mu    sync.Mutex
		head  string
		blob  string
		text  string
		blame *gitlist.Blame
	}
	makeBlame := func(head, blob, author, summary string, lines []uint32, text string) *gitlist.Blame {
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

	setup := func(t *testing.T, v1 string) (*memStore, *headState, *Workspace, *blameHost, func(time.Time) *testCanvas, func(string), *time.Time) {
		t.Helper()
		h1 := "1111111111111111111111111111111111111111"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		hs := &headState{
			head:  h1,
			blob:  b1,
			text:  v1,
			blame: makeBlame(h1, b1, "Alice", "commit-1", []uint32{1, 1, 1, 1}, v1),
		}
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
				hs.mu.Lock()
				defer hs.mu.Unlock()
				if prevHead == hs.head && prevBlob == hs.blob {
					return &gitlist.Blame{Head: hs.head, BlobID: hs.blob, Unchanged: true}, nil
				}
				cp := *hs.blame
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
		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-1") {
			t.Fatalf("premise: initial remote blame = %q, want commit-1", w.blame.text)
		}
		return ms, hs, w, h, frameAt, waitOpen, &now
	}

	t.Run("NewCommit", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		v2 := "package p\n\nfunc a2() {}\nfunc b() {}\n"
		ms, hs, w, h, frameAt, waitOpen, now := setup(t, v1)

		w.Run(h, CmdTabClose)
		frameAt(*now)

		// Remote edits and commits commit-2 while a.go is closed.
		ms.set("/remote/ws/a.go", v2)
		h2 := "2222222222222222222222222222222222222222"
		b2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		hs.mu.Lock()
		hs.head, hs.blob, hs.text = h2, b2, v2
		hs.blame = makeBlame(h2, b2, "Bob", "commit-2", []uint32{1, 1, 1, 1}, v2)
		hs.mu.Unlock()

		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(*now)
		*now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, *now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2") {
			t.Errorf("remote close + commit-2 + reopen: blame = %q, want commit-2", w.blame.text)
		}
	})

	t.Run("Amend", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		_, hs, w, h, frameAt, waitOpen, now := setup(t, v1)

		w.Run(h, CmdTabClose)
		frameAt(*now)

		h2 := "2222222222222222222222222222222222222222"
		b1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		hs.mu.Lock()
		hs.head, hs.blob = h2, b1
		hs.blame = makeBlame(h2, b1, "Bob", "commit-2-amended", []uint32{1, 1, 1, 1}, v1)
		hs.mu.Unlock()

		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(*now)
		*now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, *now, frameAt)
		if !strings.Contains(w.blame.text, "commit-2-amended") {
			t.Errorf("remote close + amend + reopen: blame = %q, want commit-2-amended", w.blame.text)
		}
	})

	t.Run("ResetSoft", func(t *testing.T) {
		v1 := "package p\n\nfunc a() {}\nfunc b() {}\n"
		v2 := "package p\n\nfunc a2() {}\nfunc b() {}\n"
		_, hs, w, h, frameAt, waitOpen, now := setup(t, v2)

		w.Run(h, CmdTabClose)
		frameAt(*now)

		// Soft reset: HEAD returns to v1 while disk keeps v2.
		h0 := "0000000000000000000000000000000000000000"
		b0 := "0000000000000000000000000000000000000001"
		hs.mu.Lock()
		hs.head, hs.blob, hs.text = h0, b0, v1
		hs.blame = makeBlame(h0, b0, "Alice", "commit-0", []uint32{1, 1, 1, 1}, v1)
		hs.mu.Unlock()

		waitOpen("a.go")
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(2), ed.TextView().Text.LineStart(2))
		frameAt(*now)
		*now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, *now, frameAt)
		if w.blame.text != "Uncommitted" {
			t.Errorf("remote close + reset --soft + reopen: blame = %q, want \"Uncommitted\"", w.blame.text)
		}
	})
}
