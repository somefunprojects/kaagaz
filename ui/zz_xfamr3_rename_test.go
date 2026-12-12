// Cross-family review round 3 of ui/rename.go refuse form (commit c9cee9d99).

package ui

import (
	"context"
	"crypto/sha256"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func inRenameReplaceApply() bool {
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	sawApply, sawReplace := false, false
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.Function, "(*Buffer).apply") {
			sawApply = true
		}
		if strings.HasSuffix(f.Function, "(*Editor).Replace") {
			sawReplace = true
		}
		if !more {
			break
		}
	}
	return sawApply && sawReplace
}

// BIG: validateRenameResult proves HoldsBytes(curSnap, fe.DiskHash) at rev R,
// then renameLanded calls ow.tab.ed.Replace(h, ow.rev, ow.edits, ...).
// Editor.Replace checks e.rev == base in e.sync(), then Editor.commit calls
// Buf.Apply without HeadOnly: true (view/state.go:373). If a concurrent edit
// (such as an external merge) commits rev R+1 between e.sync() and Buf.Apply's
// commit lock, Buf.Apply rebases the rename edits onto rev R+1 and writes them
// into text gopls never answered for, leaving a newly-added Foo() call broken.
func TestZZXfamR3RenameHoldsBytesBufferChangesBeforeApplyRebasesOntoWrongText(t *testing.T) {
	const v0 = "package p\n\nfunc Foo() int {\n\treturn 1\n}\n"
	const agentAddition = "\nfunc Caller() int { return Foo() }\n"

	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": v0}, "a.go", nil)
	doc := w.cur.doc
	a1 := strings.Index(v0, "Foo() int")
	hashV0 := sha256.Sum256([]byte(v0))

	var armed, injected atomic.Bool
	var injectErr error
	yield.Set(t, func(point string) {
		if point != "buffer.head" || !armed.Load() || !inRenameReplaceApply() {
			return
		}
		if !injected.CompareAndSwap(false, true) {
			return
		}
		snap := doc.Buf.Snapshot()
		n := snap.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: agentAddition})
		if err != nil {
			injectErr = err
			return
		}
		_, injectErr = doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs, HeadOnly: true})
	})

	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		armed.Store(true)
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			FromOpen: false,
			DiskHash: hashV0,
			Edits:    []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
		}}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	w.Run(s.h, CmdRename)
	s.frame()
	if w.inp == nil || w.inp.kind != inputRename {
		t.Fatalf("setup: inputRename did not open (msg=%q)", w.Message())
	}
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)

	if !injected.Load() {
		t.Fatal("setup: concurrent edit did not fire inside Replace -> Buf.Apply")
	}
	if injectErr != nil {
		t.Fatalf("setup: concurrent agent edit failed: %v", injectErr)
	}

	got := w.cur.ed.Text()
	wantRefused := v0 + agentAddition
	if got != wantRefused {
		t.Fatalf("rename rebased edits onto text changed after HoldsBytes proof (applied to text gopls never answered for):\ngot:\n%s\nwant unchanged concurrent text:\n%s\nmessage: %q",
			got, wantRefused, w.Message())
	}
}

// BIG: same root cause on the FromOpen + FedRev proof path (a). After
// validateRenameResult verifies fe.FromOpen && fe.FedRev == curSnap.Rev() and
// Editor.Replace checks e.rev == base, a concurrent edit committing before
// Buf.Apply's commit lock causes Buf.Apply (lacking HeadOnly: true) to rebase
// the rename edits onto the newer text that gopls never answered for.
func TestZZXfamR3RenameFromOpenFedRevBufferChangesBeforeApplyRebasesOntoWrongText(t *testing.T) {
	const v0 = "package p\n\nfunc Foo() int {\n\treturn 1\n}\n"
	const userPrefix = "// unsaved edit\n"
	const agentAddition = "\nfunc Caller() int { return Foo() }\n"

	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": v0}, "a.go", nil)
	doc := w.cur.doc
	w.cur.ed.Replace(s.h, doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: 0, Text: userPrefix}}, view.ReplaceOpts{})
	s.frame()
	if !doc.Modified() {
		t.Fatal("setup: expected unsaved buffer")
	}
	v1 := doc.Buf.Snapshot().Text().String()
	rev1 := doc.Buf.Snapshot().Rev()
	a1 := strings.Index(v1, "Foo() int")

	var armed, injected atomic.Bool
	var injectErr error
	yield.Set(t, func(point string) {
		if point != "buffer.head" || !armed.Load() || !inRenameReplaceApply() {
			return
		}
		if !injected.CompareAndSwap(false, true) {
			return
		}
		snap := doc.Buf.Snapshot()
		n := snap.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: agentAddition})
		if err != nil {
			injectErr = err
			return
		}
		_, injectErr = doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs, HeadOnly: true})
	})

	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		armed.Store(true)
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			FromOpen: true,
			FedRev:   int64(rev1),
			Edits:    []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
		}}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	w.Run(s.h, CmdRename)
	s.frame()
	if w.inp == nil || w.inp.kind != inputRename {
		t.Fatalf("setup: inputRename did not open (msg=%q)", w.Message())
	}
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)

	if !injected.Load() {
		t.Fatal("setup: concurrent edit did not fire inside Replace -> Buf.Apply")
	}
	if injectErr != nil {
		t.Fatalf("setup: concurrent agent edit failed: %v", injectErr)
	}

	got := w.cur.ed.Text()
	wantRefused := v1 + agentAddition
	if got != wantRefused {
		t.Fatalf("rename rebased FromOpen/FedRev edits onto text changed before Buf.Apply:\ngot:\n%s\nwant unchanged concurrent text:\n%s\nmessage: %q",
			got, wantRefused, w.Message())
	}
}
