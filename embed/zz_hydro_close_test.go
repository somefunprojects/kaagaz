package embed

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// Promise: a discard the person chose applies only to the text they discarded;
// if they reopen the file and type new edits, Sleep refuses and Close saves
// those new edits (never silently dropped).
func TestHydroDiscardDuringMergeThenReopenAndType(t *testing.T) {
	root := baseRepo(t)
	agent := func(n int) string { return sample + strings.Repeat("\n// agent\n", n) }
	baseWrite(t, root, "a.go", agent(1))
	r := newRig(t, Options{Root: root})
	r.open("b.go", Lines{From: 1, To: 1})
	r.open("a.go", Lines{From: 1, To: 1})
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	if s := r.reviewText(); !strings.Contains(s, "a.go") {
		t.Skipf("the review does not list a.go:\n%s", s)
	}
	r.settle()
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.settle()
	fileState := func() (st string, holds int) {
		r.onWS(func(ws *ui.Workspace, _ port.Host) { st, holds = ws.FileState("a.go") })
		return
	}
	if st, holds := fileState(); st != "tab" || holds == 0 {
		t.Skipf("after closing review tab a.go is %q with %d holds", st, holds)
	}
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// thrown away\n")
	r.state("a.go dirty", func(s State) bool { return s.Path == "a.go" && s.Dirty })
	var doc *view.Document
	r.onWS(func(ws *ui.Workspace, _ port.Host) { doc = ws.DocumentOf("a.go") })

	clicked := false
	for try := 2; try < 40 && !clicked; try++ {
		prompt := ""
		r.onWS(func(ws *ui.Workspace, _ port.Host) { prompt = ws.ModalText() })
		if prompt == "" {
			r.sf.spec("cmd-W")
			waitFor(t, "the close prompt", func() bool {
				r.onWS(func(ws *ui.Workspace, _ port.Host) { prompt = ws.ModalText() })
				return prompt != ""
			})
			r.settle()
		}
		baseWrite(t, root, "a.go", agent(try))
		if err := r.ed.FileChanged("a.go"); err != nil {
			t.Fatal(err)
		}
		end := time.Now().Add(2 * time.Second)
		for !doc.Busy() && time.Now().Before(end) {
			time.Sleep(200 * time.Microsecond)
		}
		r.sf.on(func(c port.Client, h port.Host) {
			ws := r.ed.cl.ws.Load()
			pt, ok := ws.ModalButton(1)
			if !ok || !doc.Busy() {
				return
			}
			c.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt, Clicks: 1})
			c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
			clicked = true
		})
		if !clicked {
			doc.WaitSave()
			r.settle()
		}
	}
	if !clicked {
		t.Skip("discard was never clicked while the change was being brought in")
	}
	waitFor(t, "close modal closed after Discard", func() bool {
		var open bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) { open = ws.CloseModalOpen() })
		return !open
	})

	// Reopen a.go right after discard (while the reload/wait is still in flight)
	// and type new edits that the person expects to be kept.
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// keep this new edit\n")
	// Check Sleep immediately (without waiting for background discardText to settle).
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "a.go") {
		t.Errorf("Sleep after reopening discarded file and typing succeeded or failed to name a.go: %v", err)
	}

	rep := r.saveAllClose() // R95: SaveAll, then Close
	got, err := os.ReadFile(filepath.Join(root, "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "// keep this new edit") {
		if slices.Contains(rep.unsaved, "a.go") && errors.Is(rep.err, ErrUnsaved) {
			return
		}
		t.Fatalf("new edits typed after reopening discarded file were lost silently (Unsaved %v, Err %v):\n%s",
			rep.unsaved, rep.err, got)
	}
}

// Promise: if discard's reload fails (e.g. file deleted on disk while held by
// a closed review tab) and discardTries runs out, reopening the file and typing
// new edits must still be tracked as unsaved (Sleep refuses, Close saves or reports).
func TestHydroDiscardWhenReloadFailsThenReopenAndType(t *testing.T) {
	root := baseRepo(t)
	baseWrite(t, root, "a.go", sample+"\n// agent\n")
	r := newRig(t, Options{Root: root})
	r.open("b.go", Lines{From: 1, To: 1})
	r.open("a.go", Lines{From: 1, To: 1})
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	if s := r.reviewText(); !strings.Contains(s, "a.go") {
		t.Skipf("the review does not list a.go:\n%s", s)
	}
	r.settle()
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	r.settle()

	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// thrown away\n")
	r.state("a.go dirty", func(s State) bool { return s.Path == "a.go" && s.Dirty })

	r.sf.spec("cmd-W")
	waitFor(t, "the close prompt", func() bool {
		var p string
		r.onWS(func(ws *ui.Workspace, _ port.Host) { p = ws.ModalText() })
		return p != ""
	})
	r.settle()

	// Delete a.go on disk right before clicking Discard so discard's Reload fails.
	if err := os.Remove(filepath.Join(root, "a.go")); err != nil {
		t.Fatal(err)
	}
	r.sf.on(func(c port.Client, h port.Host) {
		ws := r.ed.cl.ws.Load()
		pt, ok := ws.ModalButton(1)
		if !ok {
			t.Fatal("no Discard all button")
		}
		c.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt, Clicks: 1})
		c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
	})
	// Let discardTries finish (the tab closes).
	waitFor(t, "a.go tab closed", func() bool {
		var st string
		r.onWS(func(ws *ui.Workspace, _ port.Host) { st, _ = ws.FileState("a.go") })
		return st != "tab"
	})
	for range 20 {
		time.Sleep(25 * time.Millisecond)
		r.settle()
	}

	// Recreate a.go on disk, reopen it, and type new edits.
	baseWrite(t, root, "a.go", sample)
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// new edit after failed discard\n")
	r.settle()

	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "a.go") {
		t.Fatalf("Sleep after reopening file and typing: %v", err)
	}
	rep := r.saveAllClose() // R95: SaveAll, then Close
	got, err := os.ReadFile(filepath.Join(root, "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "// new edit after failed discard") {
		if slices.Contains(rep.unsaved, "a.go") && errors.Is(rep.err, ErrUnsaved) {
			return
		}
		t.Fatalf("new edits lost silently (Unsaved %v, Err %v): %q", rep.unsaved, rep.err, got)
	}
}

// Promise: Close saves every dirty file by its own name even when quick-open
// or go-to box is open over a split, with a file opened in the background.
func TestHydroCloseWithQuickOpenAndGoToAndSplit(t *testing.T) {
	for _, box := range []string{CmdQuickOpen, CmdGoToLine} {
		t.Run(box, func(t *testing.T) {
			st := newMemStore(map[string]string{
				"/mem/ws/a.go": "package a\n\nvar A = 1\n",
				"/mem/ws/b.go": "package a\n\nvar B = 1\n",
				"/mem/ws/c.go": "package a\n\nvar C = 1\n",
			})
			r := newRig(t, Options{Root: "/mem/ws", Store: st})
			r.open("a.go", Lines{From: 1, To: 1})
			r.sf.key(port.KeyUp, port.ModCmd)
			r.typeOK("// edit a\n")
			r.sf.on(func(_ port.Client, h port.Host) { r.ed.cl.ws.Load().Run(h, ui.CmdTabSplit) })
			r.settle()
			r.open("b.go", Lines{From: 1, To: 1})
			r.sf.key(port.KeyUp, port.ModCmd)
			r.typeOK("// edit b\n")
			r.state("two dirty", func(s State) bool { return s.Unsaved == 2 })

			if err := r.ed.Run(box); err != nil {
				t.Fatal(err)
			}
			r.typeOK("1")
			if err := r.ed.Open("c.go", Lines{From: 2, To: 2}); err != nil {
				t.Fatal(err)
			}
			r.settle()

			rep := r.saveAllClose() // R95: SaveAll, then Close
			if rep.err != nil || len(rep.unsaved) != 0 {
				t.Fatalf("Err %v, Unsaved %v", rep.err, rep.unsaved)
			}
			if a := st.get("/mem/ws/a.go"); !strings.Contains(a, "// edit a") || strings.Contains(a, "// edit b") {
				t.Fatalf("a.go: %q", a)
			}
			if b := st.get("/mem/ws/b.go"); !strings.Contains(b, "// edit b") || strings.Contains(b, "// edit a") {
				t.Fatalf("b.go: %q", b)
			}
			if c := st.get("/mem/ws/c.go"); strings.Contains(c, "// edit") {
				t.Fatalf("c.go: %q", c)
			}
		})
	}
}

// Promise: Sleep then New on the same StateDir and the same Book at once
// hands over cleanly and keeps the session state.
func TestHydroSleepThenNewSameStateDirAndBook(t *testing.T) {
	root, dir := stateRoot(t)
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		r1 := newRig(t, Options{Root: root, StateDir: dir, Book: book})
		r1.open("b.go", Lines{From: 2, To: 2})
		r1.settle()
		if err := r1.ed.Sleep(); err != nil {
			t.Fatalf("round %d: Sleep: %v", i, err)
		}
		r2 := newRig(t, Options{Root: root, StateDir: dir, Book: book})
		r2.reopened()
		r2.state("b.go reopened", func(s State) bool { return s.Path == "b.go" })
		<-r1.ed.Done()
		if r1.ed.Err() != nil {
			t.Fatalf("round %d: r1 Err: %v", i, r1.ed.Err())
		}
		r2.closeNow()
	}
}

// Promise: Close, Sleep and CloseDiscard called twice and from several
// goroutines at once never panic and settle cleanly.
func TestHydroCloseSleepCloseDiscardConcurrent(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.settle()

	start := make(chan struct{})
	var wg sync.WaitGroup
	for g := range 9 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			switch g % 3 {
			case 0:
				closeOK(t, r.ed)
				closeOK(t, r.ed)
			case 1:
				_ = r.ed.Sleep()
				_ = r.ed.Sleep()
			case 2:
				r.ed.CloseDiscard()
				r.ed.CloseDiscard()
			}
		}()
	}
	close(start)
	wg.Wait()
	<-r.ed.Done()
}

// Promise: after Close begins, no input-method call (including SetSelection)
// is handled by the workspace.
func TestHydroNoTextInputSelectionAfterClose(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"})
	r, hs := revh10Rig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.settle()
	var beforeA, beforeB int
	r.sf.on(func(c port.Client, _ port.Host) {
		beforeA, beforeB = c.TextInput().Selection()
	})
	closeOK(t, r.ed)
	r.sf.on(func(c port.Client, _ port.Host) {
		c.TextInput().SetSelection(5, 10)
	})
	var afterA, afterB int
	r.sf.on(func(_ port.Client, _ port.Host) {
		if ws := r.ed.cl.ws.Load(); ws != nil {
			afterA, afterB = ws.TextInput().Selection()
		}
	})
	close(hs.release)
	<-r.ed.Done()
	if afterA != beforeA || afterB != beforeB {
		t.Fatalf("SetSelection after Close moved selection from (%d,%d) to (%d,%d)", beforeA, beforeB, afterA, afterB)
	}
}

// Promise: a save that fails before Close, then Close, reports the file in
// Unsaved and Err (never silently clean).
func TestHydroCloseAfterFailedSave(t *testing.T) {
	st := &failOneStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"}), fail: "a.go"}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edit\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.chord('S', 0)
	waitFor(t, "save failure recorded", func() bool {
		var failed bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) {
			if d := ws.DocumentOf("a.go"); d != nil {
				failed = d.SaveFailure() != ""
			}
		})
		return failed
	})
	rep := r.saveAllClose() // R95: SaveAll, then Close
	if !slices.Contains(rep.unsaved, "a.go") || !errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("failed save before Close: Unsaved %v, Err %v", rep.unsaved, rep.err)
	}
}

// Promise: a refused Sleep with a composition in flight never drops input and
// leaves the editor working for further composition and typing.
func TestHydroSleepRefusedWithCompositionThenTyping(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("b.go", Lines{From: 3, To: 3})
	r.settle()
	r.typeOK("// dirty\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	var at int
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		a, _ := ti.Selection()
		at = a
		ti.ReplaceText(at, at, "か")
		ti.SetMarkedRange(at, at+1)
	})
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) {
		t.Fatalf("Sleep with dirty + composition: %v", err)
	}
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		ti.ReplaceText(at, at+1, "仮名")
		ti.SetMarkedRange(-1, -1)
	})
	r.typeOK("!")
	r.settle()
	if got := r.text(); !strings.Contains(got, "仮名!") {
		t.Fatalf("composition + typing after refused Sleep: %q", got)
	}
	r.closeNow()
}
