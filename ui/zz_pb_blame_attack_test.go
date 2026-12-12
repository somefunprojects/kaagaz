package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func TestZZPBBlameLRU33Files(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	for i := range 33 {
		name := fmt.Sprintf("f%02d.go", i)
		src := fmt.Sprintf("package main\n\nfunc fn%02d() int { return %d }\n", i, i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitBlameExec(t, dir, nil, "add", ".")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=LRU Author",
		"GIT_AUTHOR_DATE=1795176000 +0000",
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "add 33 files")

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile}, "f00.go")
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)

	for i := 1; i < 33; i++ {
		name := fmt.Sprintf("f%02d.go", i)
		if err := w.Open(h, name, nil); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			frameAt(now)
			if w.cur != nil && w.cur.path == name && !w.Busy() {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		now = now.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now, frameAt)
		if !hasCanvasText(c, "LRU Author, 3 days ago · add 33 files") {
			t.Fatalf("file %s missing blame text: %q", name, w.blame.text)
		}
	}

	if got := len(w.blame.entries); got > blameCacheMax {
		t.Fatalf("LRU cache grew past cap: got %d, max %d", got, blameCacheMax)
	}
	if w.blame.entries["f32.go"] == nil {
		t.Fatalf("33rd file f32.go was evicted instead of keeping most-recent entry (f00.go present=%v)", w.blame.entries["f00.go"] != nil)
	}
	if w.blame.entries["f00.go"] != nil {
		t.Fatalf("oldest file f00.go was not evicted at 33 files")
	}

	// Subsequent steady frames on f32.go must not re-spawn blame jobs.
	seqBefore := w.blame.runSeq
	frameAt(now)
	frameAt(now)
	if w.blame.runSeq != seqBefore {
		t.Fatalf("f32.go re-ran blame after caching: runSeq %d -> %d", seqBefore, w.blame.runSeq)
	}
}

func TestZZPBBlameHeadMovedWhileTabOpen(t *testing.T) {
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)

	t.Run("CommitWhileFocusedInLayoutFile", func(t *testing.T) {
		t.Skip("premise dropped per manager ruling: no per-frame HEAD polling while caret is stationary without focus/disk change")
		dir, _ := newBlameGitRepo(t)
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile}, "main.go")
		w.Event(h, port.FocusEvent{Focused: true})
		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c, "A. Author") {
			t.Fatalf("initial blame = %q", w.blame.text)
		}

		// Commit an amend changing author & summary while window stays focused and review is hidden.
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=B. Committer",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "--amend", "--reset-author", "-q", "-m", "amended commit")

		now2 = now2.Add(blameRest + 50*time.Millisecond)
		c2 := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c2, "B. Committer") {
			t.Fatalf("stale blame after HEAD moved without focus bounce: got %q, want B. Committer", w.blame.text)
		}
	})

	t.Run("CheckoutDiskReloadInLayoutFile", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		gitBlameExec(t, dir, nil, "checkout", "-q", "-b", "other")
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc gate() error {\n\treturn otherBranch()\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=B. Branch",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "other branch change")
		gitBlameExec(t, dir, nil, "checkout", "-q", "main")

		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile, Store: filestore.Local{Poll: time.Millisecond}}, "main.go")
		w.Event(h, port.FocusEvent{Focused: true})
		ed := w.FileEditor()
		ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c, "A. Author") {
			t.Fatalf("initial blame = %q", w.blame.text)
		}

		// Checkout other branch while window stays focused: disk reloads buffer via filestore.
		gitBlameExec(t, dir, nil, "checkout", "-q", "other")
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			frameAt(now2)
			if strings.Contains(w.cur.doc.Buf.Snapshot().Text().String(), "otherBranch") {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		now2 = now2.Add(blameRest + 50*time.Millisecond)
		c2 := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c2, "B. Branch") {
			t.Fatalf("stale blame after checkout reloaded buffer: got %q, want B. Branch", w.blame.text)
		}
	})

	t.Run("CommitWithFocusBounce", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile}, "main.go")
		w.Event(h, port.FocusEvent{Focused: true})
		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now2, frameAt)

		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc gate() error {\n\treturn retry()\n}\n\nfunc added() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=B. Second",
			"GIT_AUTHOR_DATE=1795262400 +0000",
			"GIT_COMMITTER_DATE=1795262400 +0000",
		}, "commit", "-q", "-am", "second commit")

		w.Event(h, port.FocusEvent{Focused: false})
		w.Event(h, port.FocusEvent{Focused: true})
		frameAt(now2)
		now2 = now2.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c, "A. Author") {
			t.Fatalf("line 0 after refocus = %q", w.blame.text)
		}
	})
}

func TestZZPBBlameBinaryTextFirstLine(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	bin := []byte("%PDF-1.4\n\x00\x01\x02\x03\x04\n")
	if err := os.WriteFile(filepath.Join(dir, "doc.bin"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "doc.bin")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=Bin Author",
		"GIT_AUTHOR_DATE=1795176000 +0000",
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "commit binary with ascii header")

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, _, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "doc.bin")
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	if w.blame.text != "" || hasCanvasText(c, "Bin Author") {
		t.Fatalf("binary file with ASCII line 0 showed blame: %q", w.blame.text)
	}
}

func TestZZPBBlameAgentEditDeleteAboveFindCopyGitFailAndR102(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)

	// Guard UI thread against disk/git calls during blame.
	var uiG uint64
	var inUI atomic.Bool
	var hitsMu sync.Mutex
	var hits []string
	stop := diskguard.Observe(func(op, path string) {
		if inUI.Load() && goid() == uiG {
			hitsMu.Lock()
			hits = append(hits, op+" "+path)
			hitsMu.Unlock()
		}
	})
	defer stop()

	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "main.go")
	uiG = goid()
	guardFrame := func(at time.Time) *testCanvas {
		inUI.Store(true)
		defer inUI.Store(false)
		return frameAt(at)
	}

	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
	guardFrame(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, guardFrame)
	want := "A. Author, 3 days ago · fix the gate's retry"
	if !hasCanvasText(c, want) {
		t.Fatalf("initial blame = %q, want %q", w.blame.text, want)
	}
	hitsMu.Lock()
	if len(hits) > 0 {
		t.Fatalf("UI thread disk hits during blame: %v", hits)
	}
	hitsMu.Unlock()

	// Find text matching blame string must find 0 matches.
	w.Run(h, CmdFind)
	guardFrame(now)
	w.inp.ed.SelectRange(h, 0, w.inp.ed.TextView().Text.Len())
	snapIn := w.inp.doc.Buf.Snapshot()
	csIn, _ := change.New(snapIn.Text().Len(), change.Replace{Start: 0, End: snapIn.Text().Len(), Text: "A. Author"})
	_, _ = w.inp.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snapIn.Rev(), Changes: csIn})
	w.findSync(h)
	if w.inp.find != nil && len(w.inp.find.ms) != 0 {
		t.Fatalf("find matched blame tail string: %d matches", len(w.inp.find.ms))
	}
	w.closeInput(h, false)

	// Copy of selection ending at line 3 excludes blame text.
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(h, snap.Text().LineStart(3), snap.Text().LineEnd(3))
	if _, err := ed.Exec(h, "clipboard.copy", view.Args{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h.clip, "A. Author") || strings.Contains(h.clip, "fix the gate") {
		t.Fatalf("clipboard included blame text: %q", h.clip)
	}

	// Agent edit inserts 3 lines above line 3 -> shifted line 6 keeps original blame; inserted line is Uncommitted.
	insAt := snap.Text().LineStart(2)
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: insAt, End: insAt, Text: "// agent 1\n// agent 2\n// agent 3\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	guardFrame(now)
	snap = w.cur.doc.Buf.Snapshot()
	ed.SelectRange(h, snap.Text().LineStart(6), snap.Text().LineStart(6))
	guardFrame(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c = waitBlame(t, w, now, guardFrame)
	if !hasCanvasText(c, want) {
		t.Fatalf("line moved by agent edit got %q, want %q", w.blame.text, want)
	}

	// Git / remote failing: returns error, clears stale blame, does not spin-retry.
	var failCalls atomic.Int32
	ms := &memStore{files: map[string][]byte{"/r/a.go": []byte("package a\nfunc f() {}\n")}}
	wFail, _, frameFail := openBlameWS(t, Config{
		Root:   "/r",
		Remote: true,
		Store:  ms,
		Blame: func(context.Context, string, int64, bool, string, string) (*gitlist.Blame, error) {
			failCalls.Add(1)
			return nil, errors.New("git boom")
		},
	}, "a.go")
	frameFail(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, wFail, now, frameFail)
	callsAfter := failCalls.Load()
	frameFail(now)
	frameFail(now)
	if wFail.blame.text != "" || failCalls.Load() != callsAfter {
		t.Fatalf("git fail: text=%q calls %d->%d", wFail.blame.text, callsAfter, failCalls.Load())
	}
}

func TestZZPBBlameOverChgLiveMaxWithUnsavedEdits(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	// > chgLiveMax (512 KiB) and < blameMaxBytes (2 MiB): ~600 KiB.
	var sb strings.Builder
	sb.WriteString("package big\n")
	for i := range 25000 {
		fmt.Fprintf(&sb, "// line %05d padding text\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "medium.go"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "medium.go")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=Med Author",
		"GIT_AUTHOR_DATE=1795176000 +0000",
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "commit 600k file")

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "medium.go")
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)

	// Insert 2 lines at top -> t.chg stops diffing because > chgLiveMax && Modified().
	// Caret on shifted line 100 must still blame Med Author via on-rest blame diff.
	snap := w.cur.doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// new 1\n// new 2\n"})
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	frameAt(now)
	snap = w.cur.doc.Buf.Snapshot()
	w.FileEditor().SelectRange(h, snap.Text().LineStart(100), snap.Text().LineStart(100))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "Med Author") {
		t.Fatalf("600 KiB edited file shifted blame = %q, want Med Author", w.blame.text)
	}
}

func TestZZPBBlameDeleteHunkAboveAndEmptyCommittedFile(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "empty.go"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "empty.go")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=Empty Author",
		"GIT_AUTHOR_DATE=1795176000 +0000",
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "empty committed file")

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "main.go")
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)

	// Delete line 2 (`func gate() error {`) completely via unsaved edit -> lines below keep original blame.
	snap := w.cur.doc.Buf.Snapshot()
	delStart, delEnd := snap.Text().LineStart(2), snap.Text().LineStart(3)
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: delStart, End: delEnd, Text: ""})
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	frameAt(now)
	snap = w.cur.doc.Buf.Snapshot()
	w.FileEditor().SelectRange(h, snap.Text().LineStart(2), snap.Text().LineStart(2)) // now `\treturn retry()`
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "A. Author, 3 days ago · fix the gate's retry") {
		t.Fatalf("after delete above, shifted line blame = %q", w.blame.text)
	}

	// Open committed 0-byte file: must not falsely claim "Uncommitted".
	if err := w.Open(h, "empty.go", nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		frameAt(now)
		if w.cur != nil && w.cur.path == "empty.go" && !w.Busy() {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	now = now.Add(blameRest + 50*time.Millisecond)
	waitBlame(t, w, now, frameAt)
	if w.blame.text == "Uncommitted" {
		t.Fatalf("committed empty 0-byte file showed %q, want empty", w.blame.text)
	}
}
