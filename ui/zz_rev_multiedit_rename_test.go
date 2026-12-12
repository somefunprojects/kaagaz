package ui

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG: Esc while rename is writing unopened files leaves a half-renamed
// workspace without a word. renameLanded has already applied the open
// file's edits in memory; closeInput cancels the apply context; the disk
// loop stops at the next file (rename.go ctx.Err check) and
// renameApplyLanded returns early when the box is gone (`if !live
// { return }`) before w.say, so nothing tells the person that a.go was
// renamed and b.go/c.go perhaps not: the code no longer builds.
func TestZZRevMultieditRenameEscDuringDiskApplySaysWhatWasDone(t *testing.T) {
	const c = "package p\n\nfunc Other() int {\n\treturn Foo()\n}\n"
	w, _, s := newRenameWorkspace(t, map[string]string{
		"a.go": renameSampleA,
		"b.go": renameSampleB,
		"c.go": c,
	}, "a.go", nil)

	hashA := sha256.Sum256([]byte(renameSampleA))
	hashB := sha256.Sum256([]byte(renameSampleB))
	hashC := sha256.Sum256([]byte(c))
	a1 := strings.Index(renameSampleA, "Foo() int")
	a2 := strings.Index(renameSampleA, "Foo() + 1")
	b1 := strings.Index(renameSampleB, "Foo()")
	c1 := strings.Index(c, "Foo()")

	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{
			{Path: "a.go", DiskHash: hashA, Edits: []RenameTextEdit{
				{Start: a1, End: a1 + 3, NewText: r.NewName},
				{Start: a2, End: a2 + 3, NewText: r.NewName},
			}},
			{Path: "b.go", DiskHash: hashB, Edits: []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}}},
			{Path: "c.go", DiskHash: hashC, Edits: []RenameTextEdit{{Start: c1, End: c1 + 3, NewText: r.NewName}}},
		}}, nil
	})

	hs := &hookStore{Store: w.cfg.Store}
	w.cfg.Store = hs
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	hs.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, content []byte, opt filestore.Options) (bool, filestore.Result, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return false, filestore.Result{}, nil
	}

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	deadline := time.After(5 * time.Second)
	for waiting := true; waiting; {
		select {
		case <-entered:
			waiting = false
		case <-deadline:
			close(release)
			t.Fatalf("premise: the disk apply never reached Replace (msg %q, box %q)", w.Message(), w.FindCount())
		default:
			s.frame()
			time.Sleep(2 * time.Millisecond)
		}
	}
	if !strings.Contains(w.cur.ed.Text(), "func Bar() int") {
		close(release)
		t.Fatalf("premise: open a.go not renamed in memory: %q", w.cur.ed.Text())
	}
	before := w.Message()
	s.press(port.KeyEscape, 0)
	close(release)
	s.until("idle", func() bool { s.frame(); return !w.Busy() })

	if msg := w.Message(); msg == before || !strings.Contains(msg, "renamed") {
		t.Fatalf("a partial rename (a.go renamed in memory, disk files cut off) ended without a word: message %q (before Esc %q)", msg, before)
	}
}
