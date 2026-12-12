package embed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rev-h10: attacks on the close-saves-by-identity fix. Each test asserts the
// promise: every dirty file's own edits reach its own file on disk, or the
// file is in Unsaved and Err wraps ErrUnsaved; nothing typed after Close
// begins is handled.

// gateStore blocks the first write of one file until release is closed,
// and can run a hook while it is blocked (the disk changing under it).
type gateStore struct {
	*memStore
	name    string
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	writes  atomic.Int32
}

func (s *gateStore) Replace(ctx context.Context, name string, e filestore.Expect, hash filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if strings.HasSuffix(name, "/"+s.name) {
		first := s.writes.Add(1) == 1
		if first {
			s.once.Do(func() { close(s.entered) })
			<-s.release
		}
	}
	return s.memStore.Replace(ctx, name, e, hash, b, o)
}

// remove deletes a file from the store, as rm on disk would.
func (m *memStore) revh10Remove(name string) {
	m.mu.Lock()
	delete(m.files, name)
	m.n++
	fns := append([]func(filestore.Identity){}, m.watch[name]...)
	m.mu.Unlock()
	for _, fn := range fns {
		go fn(filestore.Identity{})
	}
}

// revh10Has reports whether the file exists in the store.
func (m *memStore) revh10Has(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.files[name]
	return ok
}

// revh10Check: name holds want on disk, or the editor says it was not saved.
func revh10Check(t *testing.T, rep r95Report, st *memStore, name, want string) {
	t.Helper()
	got := st.get("/mem/ws/" + name)
	if strings.Contains(got, want) {
		return
	}
	if !slices.Contains(rep.unsaved, name) || !errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("%s lost %q silently: disk %q, Unsaved %v, Err %v", name, want, got, rep.unsaved, rep.err)
	}
}

// Close while cmd-S's save of the same file is still in flight, with more
// typed after cmd-S: both edits land, or the file is named.
func TestRevH10CloseWhileSameFileSaveInFlight(t *testing.T) {
	for _, diskMoves := range []bool{false, true} {
		t.Run(fmt.Sprintf("diskMoves=%v", diskMoves), func(t *testing.T) {
			st := &gateStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"}),
				name: "a.go", entered: make(chan struct{}), release: make(chan struct{})}
			r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 15 * time.Second})
			r.open("a.go", Lines{From: 1, To: 1})
			r.sf.key(port.KeyUp, port.ModCmd)
			r.typeOK("// one\n")
			r.state("dirty", func(s State) bool { return s.Dirty })
			r.sf.chord('S', 0)
			select {
			case <-st.entered:
			case <-time.After(10 * time.Second):
				t.Fatal("cmd-S never wrote")
			}
			r.typeOK("// two\n")
			if diskMoves { // an agent writes the file while the save is held
				st.set("/mem/ws/a.go", "package a\n\nvar A = 2 // agent\n")
			}
			go func() {
				time.Sleep(50 * time.Millisecond)
				close(st.release)
			}()
			rep := r.saveAllClose() // R95: SaveAll, then Close
			revh10Check(t, rep, st.memStore, "a.go", "// one\n")
			revh10Check(t, rep, st.memStore, "a.go", "// two\n")
		})
	}
}

// Close with a dirty file deleted, or renamed, on disk: the other dirty file
// is saved; the gone one is saved with its own text or named; no other
// file (the rename's new name) gets its bytes.
func TestRevH10CloseWithFileGoneOnDisk(t *testing.T) {
	for _, how := range []string{"deleted", "renamed"} {
		t.Run(how, func(t *testing.T) {
			st := newMemStore(map[string]string{
				"/mem/ws/a.go": "package a\n\nvar A = 1\n",
				"/mem/ws/b.go": "package a\n\nvar B = 1\n",
			})
			r := newRig(t, Options{Root: "/mem/ws", Store: st})
			for _, n := range []string{"a.go", "b.go"} {
				r.open(n, Lines{From: 1, To: 1})
				r.sf.key(port.KeyUp, port.ModCmd)
				r.typeOK("// edit " + n + "\n")
			}
			r.state("two dirty", func(s State) bool { return s.Unsaved == 2 })
			st.revh10Remove("/mem/ws/a.go")
			if how == "renamed" {
				st.set("/mem/ws/c.go", "package a\n\nvar A = 1\n")
			}
			r.settle()
			rep := r.saveAllClose() // R95: SaveAll, then Close
			revh10Check(t, rep, st, "b.go", "// edit b.go\n")
			if strings.Contains(st.get("/mem/ws/b.go"), "edit a.go") {
				t.Fatalf("b.go holds a.go's edit")
			}
			if c := st.get("/mem/ws/c.go"); strings.Contains(c, "// edit") {
				t.Fatalf("c.go got an edit: %q", c)
			}
			if st.revh10Has("/mem/ws/a.go") && strings.Contains(st.get("/mem/ws/a.go"), "edit a.go") {
				return // saved with its own text
			}
			if !slices.Contains(rep.unsaved, "a.go") || !errors.Is(rep.err, ErrUnsaved) {
				t.Fatalf("a.go's edit is nowhere: Unsaved %v, Err %v", rep.unsaved, rep.err)
			}
		})
	}
}

// Five dirty files across both sides, one of them shown on both sides with
// an edit made through each, and a host Open landing in the background
// under the close prompt: each file gets its own edits only.
func TestRevH10CloseFiveDirtyAcrossBothSides(t *testing.T) {
	files := map[string]string{}
	var names []string
	for i := range 6 {
		n := fmt.Sprintf("f%d.go", i)
		names = append(names, n)
		files["/mem/ws/"+n] = fmt.Sprintf("package f\n\nvar F%d = 0\n", i)
	}
	st := newMemStore(files)
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	edit := func(n, mark string) {
		r.open(n, Lines{From: 1, To: 1})
		r.sf.key(port.KeyUp, port.ModCmd)
		r.typeOK(mark)
	}
	run := func(id string) {
		r.sf.on(func(_ port.Client, h port.Host) { r.ed.cl.ws.Load().Run(h, id) })
		r.settle()
	}
	typeHere := func(mark string) {
		r.sf.key(port.KeyUp, port.ModCmd)
		r.typeOK(mark)
	}
	edit("f0.go", "// e0a\n")
	run(ui.CmdTabSplit) // f0 on both sides, the keys on the second
	typeHere("// e0b\n")
	edit("f1.go", "// e1\n")
	edit("f2.go", "// e2\n")
	run(ui.CmdTabToFirst)
	edit("f3.go", "// e3\n")
	run(ui.CmdTabToSecond)
	edit("f4.go", "// e4\n")
	r.state("five dirty", func(s State) bool { return s.Unsaved == 5 })
	r.sf.on(func(port.Client, port.Host) {
		for i, side := range r.ed.cl.ws.Load().TabsState() {
			var ps []string
			for _, tb := range side.Tabs {
				ps = append(ps, tb.Path)
			}
			t.Logf("side %d: %v", i, ps)
		}
	})
	r.sf.spec("cmd-W")
	waitFor(t, "the close prompt", func() bool {
		var p string
		r.sf.on(func(port.Client, port.Host) { p = r.ed.cl.ws.Load().ModalText() })
		return p != ""
	})
	if err := r.ed.Open("f5.go", Lines{From: 2, To: 2}); err != nil { // lands in the background
		t.Fatal(err)
	}
	r.settle()
	rep := r.saveAllClose() // R95: SaveAll, then Close
	want := map[string][]string{"f0.go": {"// e0a", "// e0b"}, "f1.go": {"// e1"}, "f2.go": {"// e2"}, "f3.go": {"// e3"}, "f4.go": {"// e4"}, "f5.go": nil}
	for n, marks := range want {
		got := st.get("/mem/ws/" + n)
		if strings.Count(got, "// e") != len(marks) {
			if len(marks) > 0 && slices.Contains(rep.unsaved, n) && errors.Is(rep.err, ErrUnsaved) {
				continue
			}
			t.Errorf("%s: %q, want only %v (Unsaved %v, Err %v)", n, got, marks, rep.unsaved, rep.err)
		}
		for _, m := range marks {
			if !strings.Contains(got, m) {
				t.Errorf("%s lacks %s: %q", n, m, got)
			}
		}
	}
	if rep.err != nil || len(rep.unsaved) != 0 {
		t.Errorf("Err %v Unsaved %v", rep.err, rep.unsaved)
	}
}

// revh10Rig is a rig whose surface's Done waits for release, so input can
// reach the client after Close began (a native view still tearing down).
func revh10Rig(t *testing.T, o Options) (*rig, *holdingSurface) {
	t.Helper()
	var hs *holdingSurface
	r := &rig{t: t, h: &host{t: t}, m: &fakeMaker{}}
	o.Deliver = r.h.deliver
	o.OnEvent = r.h.onEvent
	mk := func(c port.Client, so surfaceOptions) (surface, error) {
		base, err := r.m.make(c, so)
		if err != nil {
			return nil, err
		}
		hs = &holdingSurface{fakeSurface: base.(*fakeSurface), release: make(chan struct{}), done: make(chan struct{})}
		return hs, nil
	}
	ed, err := newEditor(o, mk)
	if err != nil {
		t.Fatal(err)
	}
	r.ed = ed
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	r.sf = hs.fakeSurface
	t.Cleanup(func() {
		r95Close(ed) // R95: Close refuses while files are not clean
		select {
		case <-hs.release:
		default:
			close(hs.release)
		}
		<-ed.Done()
	})
	return r, hs
}

// Sleep refused (dirty), then Close: typing, a composition, a paste and a
// key that arrive after Close began are not handled; the edit made before
// is saved; later Sleep/Close calls do not reopen the gate.
func TestRevH10SleepRefusedThenCloseTakesNoLateInput(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"})
	r, hs := revh10Rig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// kept\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) {
		t.Fatalf("Sleep with a dirty file: %v", err)
	}
	_, _ = r.ed.SaveAll(context.Background()) // R95: SaveAll, then Close
	closeOK(t, r.ed)
	if err := r.ed.Sleep(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Sleep after Close: %v", err)
	}
	r.ed.CloseDiscard()
	closeOK(t, r.ed)
	r.typeOK("LATE1")
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		a, _ := ti.Selection()
		ti.ReplaceText(a, a, "LATE2")
		ti.SetMarkedRange(a, a+5)
	})
	r.sf.event(port.PasteEvent{Text: "LATE3"})
	r.sf.event(port.KeyEvent{Key: port.KeyRune, Rune: 'Z'})
	r.sf.key(port.KeyEnter, 0)
	close(hs.release)
	<-r.ed.Done()
	got := st.get("/mem/ws/a.go")
	if strings.Contains(got, "LATE") || strings.Contains(got, "Z") {
		t.Fatalf("input after Close began reached the file: %q", got)
	}
	if !strings.Contains(got, "// kept") || r.ed.Err() != nil || len(r.ed.Unsaved()) != 0 {
		t.Fatalf("the edit before Close: %q, Err %v, Unsaved %v (a CloseDiscard after Close must not discard)", got, r.ed.Err(), r.ed.Unsaved())
	}
}

// A host Open just before and just after Close, with a different file
// dirty: the dirty file keeps its own bytes, the opened one is untouched,
// and the Open after Close says closed.
func TestRevH10HostOpenDuringClose(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n", "/mem/ws/b.go": "package a\n\nvar B = 1\n"})
	r, hs := revh10Rig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	_ = r.ed.Open("b.go", Lines{From: 2, To: 2})
	_, _ = r.ed.SaveAll(context.Background()) // R95: SaveAll, then Close
	closeOK(t, r.ed)
	if err := r.ed.Open("b.go", Lines{From: 3, To: 3}); err == nil {
		t.Errorf("Open after Close returned nil")
	}
	r.typeOK("LATE")
	close(hs.release)
	<-r.ed.Done()
	if a := st.get("/mem/ws/a.go"); !strings.Contains(a, "// mine") || strings.Contains(a, "LATE") {
		t.Fatalf("a.go: %q (Unsaved %v Err %v)", a, r.ed.Unsaved(), r.ed.Err())
	}
	if b := st.get("/mem/ws/b.go"); b != "package a\n\nvar B = 1\n" {
		t.Fatalf("b.go changed: %q", b)
	}
	if r.ed.Err() != nil || len(r.ed.Unsaved()) != 0 {
		t.Fatalf("Err %v Unsaved %v", r.ed.Err(), r.ed.Unsaved())
	}
}

// An edit made through a results tab on a file never opened as a tab of
// its own (held by the list only) is saved at Close, to that file.
func TestRevH10CloseSavesFileHeldOnlyByResults(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n", "/mem/ws/b.go": "package a\n\nvar B = 1\nvar B2 = 2\n"})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.on(func(_ port.Client, h port.Host) { r.ed.cl.ws.Load().OpenMultibuffer(h, []string{"b.go:3-4"}) })
	r.settle()
	held := ""
	r.sf.on(func(port.Client, port.Host) { held, _ = r.ed.cl.ws.Load().FileState("b.go") })
	if held != "held" {
		t.Skipf("b.go is %q, not held by the list alone", held)
	}
	r.typeOK("// via results\n")
	r.settle()
	dirty := []string{}
	r.sf.on(func(port.Client, port.Host) { dirty = r.ed.cl.ws.Load().Dirty() })
	if len(dirty) == 0 {
		t.Skip("typing did not reach the excerpt")
	}
	rep := r.saveAllClose() // R95: SaveAll, then Close
	for _, n := range dirty {
		revh10Check(t, rep, st, n, "// via results")
	}
	if a := st.get("/mem/ws/a.go"); strings.Contains(a, "via results") && !slices.Contains(dirty, "a.go") {
		t.Fatalf("a.go got the results' edit: %q", a)
	}
}

// Close gives up waiting (CloseWait) while cmd-S's save of the file is
// still held by the store: the file is in Unsaved and Unknown, Err says so.
func TestRevH10CloseGivesUpOnHeldSave(t *testing.T) {
	st := &gateStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": "package a\n\nvar A = 1\n"}),
		name: "a.go", entered: make(chan struct{}), release: make(chan struct{})}
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 300 * time.Millisecond})
	defer close(st.release)
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// one\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.chord('S', 0)
	<-st.entered
	rep := r.saveAllClose() // R95: SaveAll, then Close
	if !slices.Contains(rep.unsaved, "a.go") || !slices.Contains(rep.unknown, "a.go") || !errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("held save: Unsaved %v Unknown %v Err %v", rep.unsaved, rep.unknown, rep.err)
	}
}

// State names the shown file with the shown file's selection when a host
// Open lands in the background (the close prompt keeps the pane): never the
// background file's name with the shown one's lines, or the reverse.
func TestRevH10StateAfterBackgroundOpen(t *testing.T) {
	st := newMemStore(map[string]string{
		"/mem/ws/a.go": "package a\n\nvar A = 1\nvar A2 = 2\nvar A3 = 3\n",
		"/mem/ws/b.go": "package a\n\nvar B = 1\nvar B2 = 2\nvar B3 = 3\nvar B4 = 4\nvar B5 = 5\n",
	})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("b.go", Lines{From: 1, To: 1})
	r.typeOK("// b\n")
	r.open("a.go", Lines{From: 3, To: 3})
	r.typeOK("x")
	before := r.state("a.go dirty", func(s State) bool { return s.Path == "a.go" && s.Unsaved == 2 })
	r.sf.spec("cmd-W")
	waitFor(t, "the close prompt", func() bool {
		var p string
		r.sf.on(func(port.Client, port.Host) { p = r.ed.cl.ws.Load().ModalText() })
		return p != ""
	})
	if err := r.ed.Open("b.go", Lines{From: 6, To: 6}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	s := r.ed.State()
	switch {
	case s.Path == "a.go" && s.Selection != before.Selection:
		t.Fatalf("State says a.go with %v; a.go's selection was %v (b.go's Open asked 6)", s.Selection, before.Selection)
	case s.Path == "b.go" && s.Selection != (Lines{From: 6, To: 6}):
		t.Fatalf("State says b.go with %v, asked 6", s.Selection)
	}
	var text string
	r.sf.on(func(port.Client, port.Host) { text = r.ed.cl.ws.Load().Text() })
	if (s.Path == "a.go") != strings.Contains(text, "var A3") {
		t.Fatalf("State.Path %s but the pane shows %q", s.Path, text)
	}
}
