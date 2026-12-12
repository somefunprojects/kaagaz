package embed

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestCloseWorkAndLetGoHaveOneCallSite: Close's work (finish) is started
// in one place, close, which runs it once (e.closed); finish runs
// finishSteps, whose deferred step lets go of StateDir (letGoState), which
// names itself once more (its run once load is done). That chain, not a
// flag, is why StateDir is let go once. Every reference counts, called or
// passed as a method value (safego.Go(..., e.letGoState)): a second one
// anywhere fails here.
func TestCloseWorkAndLetGoHaveOneCallSite(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	// want: method -> the functions naming it, each exactly once
	want := map[string][]string{
		"finish":      {"close"},
		"finishSteps": {"finish"},
		"letGoState":  {"finishSteps", "letGoState"},
	}
	got := map[string][]string{}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if s, ok := n.(*ast.SelectorExpr); ok {
					if _, ok := want[s.Sel.Name]; ok {
						got[s.Sel.Name] = append(got[s.Sel.Name], fd.Name.Name+" at "+fset.Position(s.Pos()).String())
					}
				}
				return true
			})
		}
	}
	for name, in := range want {
		var w []string
		for _, s := range got[name] {
			w = append(w, s[:strings.Index(s, " at ")])
		}
		slices.Sort(w)
		if !slices.Equal(w, slices.Sorted(slices.Values(in))) {
			t.Errorf("%s named in %v, want once in each of %v", name, got[name], in)
		}
	}
}

// A panic in Close's work before load is done (the only step before the
// wait for load is the client's retire) still lets go of StateDir, once
// load is done and only then; Done closes, and a New on the same StateDir
// owns it at once. The test holds "load" open by giving the Editor a
// ready channel of its own after the real load ended.
func TestPanicBeforeLoadLetsGoOfStateDirOnceLoaded(t *testing.T) {
	hcLax(t)
	root, dir := stateRoot(t)
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: root, StateDir: dir, CloseWait: 2 * time.Second}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	<-ed.ready
	loaded := make(chan struct{})
	ed.ready = loaded // load not done, as far as Close's work can tell
	held := func(h *holder) bool {
		holders.Lock()
		defer holders.Unlock()
		return h != nil && !h.sealed
	}
	h := func(e *Editor) {
		if e == ed {
			panic("injected: Close's work before load")
		}
	}
	closeWorkHook.Store(&h)
	t.Cleanup(func() { closeWorkHook.Store(nil) })
	var once bool
	t.Cleanup(func() {
		if !once {
			close(loaded)
		}
	})

	closeOK(t, ed)
	time.Sleep(200 * time.Millisecond) // Close's work has panicked and its deferred steps ran
	select {
	case <-ed.released:
		t.Fatal("StateDir let go before load was done")
	case <-ed.Done():
		t.Fatal("Done closed before load was done (inside doneBy)")
	default:
	}
	if !held(ed.hold) {
		t.Fatal("StateDir's ticket sealed before load was done")
	}

	once = true
	close(loaded)
	select {
	case <-ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed after load ended")
	}
	select {
	case <-ed.released:
	default:
		t.Fatal("Done closed with StateDir not let go")
	}
	if err := ed.Err(); !errors.Is(err, ErrStopped) {
		t.Errorf("Err() = %v, want ErrStopped (the panic in Close's work)", err)
	}

	ed2, err := newEditor(Options{Root: root, StateDir: dir}, m.make)
	if err != nil {
		t.Fatalf("second New: %v", err)
	}
	t.Cleanup(func() {
		ed2.CloseDiscard()
		<-ed2.Done()
	})
	select {
	case <-ed2.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("second editor never loaded")
	}
	if ed2.state == nil {
		t.Fatal("second editor did not get StateDir")
	}
	time.Sleep(100 * time.Millisecond)
	if !held(ed2.hold) {
		t.Fatal("second editor's ticket on StateDir sealed while it is open")
	}
	// The injected panic is the one fault: a second letting go of StateDir
	// (a second close of released, a second release) would be a panic of
	// its own, counted past the first.
	if f := ed.fault.Load(); f == nil || f.Value != "injected: Close's work before load" {
		t.Errorf("fault %v, want the injected panic", f)
	}
	if n := ed.stopPanics.Load(); n != 0 {
		t.Errorf("%d panics past the injected one", n)
	}
}

// closedAnswer over every combination of the call (sleep, fromModal) and
// the state it reads (closed, asleep, modalDone, modalSleepable). Pinned
// from first principles: open, not done; closed, done, and ErrClosed only
// for a Sleep that did not put it to sleep and that no joined modal close
// answers as sleepable.
func TestClosedAnswerTable(t *testing.T) {
	answers := map[string]func(e *Editor, sleep, fromModal bool) (bool, error){
		"closedAnswer": (*Editor).closedAnswer,
		"closedAnswerLocked": func(e *Editor, sleep, fromModal bool) (bool, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.closedAnswerLocked(sleep, fromModal)
		},
	}
	n := 0
	for i := range 64 {
		bit := func(k int) bool { return i&(1<<k) != 0 }
		sleep, fromModal, closed, asleep, modalDone, modalSleepable := bit(0), bit(1), bit(2), bit(3), bit(4), bit(5)
		wantDone := closed
		var wantErr error
		if closed && sleep && !asleep && !(fromModal && modalDone && modalSleepable) {
			wantErr = ErrClosed
		}
		for name, fn := range answers {
			e := &Editor{closed: closed, asleep: asleep, modalDone: modalDone, modalSleepable: modalSleepable}
			done, err := fn(e, sleep, fromModal)
			if done != wantDone || err != wantErr {
				t.Errorf("%s(sleep=%v, fromModal=%v) closed=%v asleep=%v modalDone=%v modalSleepable=%v: (%v, %v), want (%v, %v)",
					name, sleep, fromModal, closed, asleep, modalDone, modalSleepable, done, err, wantDone, wantErr)
			}
			n++
		}
	}
	if n != 64*len(answers) {
		t.Fatalf("%d cases", n)
	}
}

// decideWithin's last look: another decision (CloseDiscard, closing past
// input it found stuck: Close's own look) closes the editor between
// Close's or Sleep's shut of the gate and its own close. Close answers nil
// (the editor is closed); Sleep answers ErrClosed (it did not sleep).
func TestDecisionClosedByAnotherAfterTheShut(t *testing.T) {
	for _, c := range []struct {
		name  string
		sleep bool
		want  error
	}{{"close", false, nil}, {"sleep", true, ErrClosed}} {
		t.Run(c.name, func(t *testing.T) {
			was := inputWait.Swap(int64(100 * time.Millisecond))
			defer inputWait.Store(was)
			r := newRig(t, Options{Root: localRoot(t)})
			r.open("b.go", Lines{From: 1, To: 1})
			r.settle()
			ran := false
			shutHook = func() { // Close's look is open: CloseDiscard finds input stuck, closes
				shutHook = nil
				ran = true
				r.ed.CloseDiscard()
				if !r.ed.isClosed() {
					t.Error("premise: CloseDiscard did not close")
				}
			}
			defer func() { shutHook = nil }()
			var err error
			if c.sleep {
				err = r.ed.Sleep() // close error checked elsewhere: compared with c.want below
			} else {
				err = r.ed.Close() // close error checked elsewhere: compared with c.want below
			}
			if !ran {
				t.Fatal("premise: the shut never came")
			}
			if (c.want == nil && err != nil) || (c.want != nil && !errors.Is(err, c.want)) {
				t.Fatalf("err %v, want %v", err, c.want)
			}
			r.ed.mu.Lock()
			asleep, modal := r.ed.asleep, r.ed.modalDone
			r.ed.mu.Unlock()
			if asleep || modal {
				t.Fatalf("asleep=%v modalDone=%v set after another decision closed it", asleep, modal)
			}
		})
	}
}
