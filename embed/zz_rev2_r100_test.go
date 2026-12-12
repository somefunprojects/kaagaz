package embed

// Second review of R100 (round-1 fixes, ce997e9b). Each test runs as a host
// runs the editor (hcLax: strict off) and bounds every wait, so a hang is a
// failure, not a stuck binary.

import (
	"context"
	"errors"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// zzRev2R100Rig is newRig without its cleanup's unbounded SaveAll: the
// cleanup here gives up after a bound and says so.
func zzRev2R100Rig(t *testing.T, o Options) *rig {
	t.Helper()
	r := &rig{t: t, h: &host{t: t}, m: &fakeMaker{}}
	if o.Deliver == nil {
		o.Deliver = r.h.deliver
	}
	if o.OnEvent == nil {
		o.OnEvent = r.h.onEvent
	}
	ed, err := newEditor(o, r.m.make)
	if err != nil {
		t.Fatal(err)
	}
	r.ed = ed
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	r.sf = r.m.last()
	t.Cleanup(func() {
		ended := make(chan struct{})
		go func() { ed.CloseDiscard(); close(ended) }()
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			t.Error("cleanup: CloseDiscard did not return in 10s")
			return
		}
		select {
		case <-ed.Done():
		case <-time.After(10 * time.Second):
			t.Error("cleanup: Done did not close in 10s after CloseDiscard")
		}
	})
	return r
}

// zzRev2R100Bounded runs fn and reports whether it returned within d.
func zzRev2R100Bounded(d time.Duration, fn func()) bool {
	ended := make(chan struct{})
	go func() { defer close(ended); fn() }()
	select {
	case <-ended:
		return true
	case <-time.After(d):
		return false
	}
}

// zzRev2R100BuggyStore stands for a bug in the editor's own save path (the
// view's write goroutine: encoding, the R39 retry loop, ask): the first
// Replace that reaches it panics on the save goroutine itself, below the
// host's guarded Store, as the view's own code would. Later Replaces go to
// the real store.
type zzRev2R100BuggyStore struct {
	filestore.Store
	fired atomic.Bool
}

func (s *zzRev2R100BuggyStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if s.fired.CompareAndSwap(false, true) {
		panic("view save goroutine bug")
	}
	return s.Store.Replace(ctx, name, expect, h, content, opt)
}

// (a) A panic on a document's save goroutine (view: the editor's own code,
// on a goroutine the embedded editor started). R100: reported to the host
// once (EvStopped, Err wraps ErrStopped), the editor stops, the unsaved
// text stays reachable: a later SaveAll writes it and Close ends.
// Round 1 only logs it (safego.Go with a nil handler): the save's done
// channel is never closed, so the document stays "saving" forever.
func TestZZRev2R100SaveGoroutinePanic(t *testing.T) {
	hcLax(t)
	st := newMemStore(map[string]string{"/ws/a.go": sample})
	r := zzRev2R100Rig(t, Options{Root: "/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.typeText("XYZZY")
	r.state("dirty", func(s State) bool { return s.Dirty })
	bug := &zzRev2R100BuggyStore{}
	r.sf.on(func(port.Client, port.Host) {
		d := r.ed.cl.ws.Load().Document()
		bug.Store = d.Store
		d.Store = bug
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	res, err := r.ed.SaveAll(ctx)
	cancel()
	t.Logf("first SaveAll (its save goroutine panics): %+v, %v", res, err)
	if !bug.fired.Load() {
		t.Fatal("the save never reached the store")
	}
	for _, f := range res {
		if f.Outcome == FileSaved {
			t.Errorf("a save whose goroutine panicked reported FileSaved: %+v", f)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if err := r.ed.Err(); !errors.Is(err, ErrStopped) {
		t.Errorf("a panic on the editor's save goroutine: Err = %v, want ErrStopped (the host was never told)", err)
	}
	if n := len(r.h.seen(EvStopped)); n != 1 {
		t.Errorf("EvStopped told %d times, want once", n)
	}
	if u := r.ed.Unsaved(); len(u) != 1 {
		t.Errorf("Unsaved after the panicked save = %v, want a.go (its text is not on disk)", u)
	}

	// The unsaved text stays reachable: a second SaveAll writes it.
	var res2 []FileResult
	var err2 error
	if !zzRev2R100Bounded(6*time.Second, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		res2, err2 = r.ed.SaveAll(ctx)
	}) {
		t.Fatal("the second SaveAll did not return in 6s (its ctx was 4s)")
	}
	if err2 != nil || len(res2) != 1 || res2[0].Outcome != FileSaved {
		t.Errorf("the second SaveAll after a save goroutine panicked: %+v, %v (want a.go FileSaved: the text must stay saveable)", res2, err2)
	}
	st.mu.Lock()
	onDisk := string(st.files["/ws/a.go"])
	st.mu.Unlock()
	if !strings.Contains(onDisk, "XYZZY") {
		t.Errorf("the typed text never reached the store after the panicked save")
	}

	// Close (the host's normal close after SaveAll) ends and Done closes.
	var cerr error
	if !zzRev2R100Bounded(5*time.Second, func() { cerr = r.ed.Close() }) {
		t.Fatal("Close did not return in 5s after a save goroutine panicked")
	}
	if cerr != nil {
		t.Logf("Close: %v (CloseDiscard follows)", cerr)
		if !zzRev2R100Bounded(5*time.Second, r.ed.CloseDiscard) {
			t.Fatal("CloseDiscard did not return in 5s after a save goroutine panicked")
		}
	}
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done did not close in 5s after Close, after a save goroutine panicked")
	}
}

// zzRev2R100MergeBug stands for a bug in the view's merge of a disk change
// (the inflight goroutine: the editor's own code): the Read made from the
// merge panics, once.
type zzRev2R100MergeBug struct {
	filestore.Store
	fired atomic.Bool
}

func (s *zzRev2R100MergeBug) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if strings.Contains(string(debug.Stack()), "view.(*Document).merge") && s.fired.CompareAndSwap(false, true) {
		panic("view merge goroutine bug")
	}
	return s.Store.Read(ctx, name)
}

// (a) The same class on the other inflight path: an agent changes the file
// while the person has unsaved text, the merge goroutine panics. The host
// is told (EvStopped, Err) and the person's text stays saveable: SaveAll
// writes it. Round 1: logged only; the document stays "merging" forever and
// every save waits behind it.
func TestZZRev2R100MergeGoroutinePanic(t *testing.T) {
	hcLax(t)
	st := newMemStore(map[string]string{"/ws/a.go": sample})
	r := zzRev2R100Rig(t, Options{Root: "/ws", Store: st})
	r.open("a.go", Lines{From: 1, To: 1})
	bug := &zzRev2R100MergeBug{}
	r.sf.on(func(port.Client, port.Host) {
		d := r.ed.cl.ws.Load().Document()
		bug.Store = d.Store
		d.Store = bug
	})
	r.sf.typeText("XYZZY")
	r.state("dirty", func(s State) bool { return s.Dirty })
	st.set("/ws/a.go", sample+"\n// an agent's line\n")
	deadline := time.Now().Add(10 * time.Second)
	for !bug.fired.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !bug.fired.Load() {
		t.Skip("no merge read happened in 10s; the scenario did not arise")
	}
	time.Sleep(300 * time.Millisecond)
	if err := r.ed.Err(); !errors.Is(err, ErrStopped) {
		t.Errorf("a panic on the editor's merge goroutine: Err = %v, want ErrStopped (the host was never told)", err)
	}
	var res []FileResult
	var err error
	if !zzRev2R100Bounded(6*time.Second, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		res, err = r.ed.SaveAll(ctx)
	}) {
		t.Fatal("SaveAll did not return in 6s (its ctx was 4s)")
	}
	if err != nil || len(res) != 1 || res[0].Outcome != FileSaved {
		t.Errorf("SaveAll after the merge goroutine panicked: %+v, %v (want a.go FileSaved: the person's text must stay saveable)", res, err)
	}
	st.mu.Lock()
	onDisk := string(st.files["/ws/a.go"])
	st.mu.Unlock()
	if !strings.Contains(onDisk, "XYZZY") {
		t.Errorf("the person's typed text never reached the store after the merge goroutine panicked")
	}
}

// (d) The host asked to close (RequestClose) with unsaved text; the close
// modal is open, the host waits for OnCloseOutcome. The editor then stops
// on its own bug (a panic in its frame). The modal will never be answered:
// the workspace is not run again. R100: the host is not left waiting: it
// is told an outcome (CloseRefused, "SaveAll or DiscardAll, then Close", as
// dropOutcome says when the modal had not opened yet), and SaveAll then
// Close end it.
func TestZZRev2R100StopWithCloseModalOpenTellsOutcome(t *testing.T) {
	hcLax(t)
	told := make(chan CloseOutcome, 4)
	st := newMemStore(map[string]string{"/ws/a.go": sample})
	r := zzRev2R100Rig(t, Options{Root: "/ws", Store: st, OnCloseOutcome: func(o CloseOutcome) { told <- o }})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.typeText("XYZZY")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.ed.RequestClose()
	open := false
	for deadline := time.Now().Add(5 * time.Second); !open && time.Now().Before(deadline); {
		r.sf.on(func(port.Client, port.Host) {
			if ws := r.ed.cl.ws.Load(); ws != nil {
				open = ws.CloseModalOpen()
			}
		})
		time.Sleep(10 * time.Millisecond)
	}
	if !open {
		t.Fatal("the close modal never opened")
	}
	select {
	case o := <-told:
		t.Fatalf("an outcome before the stop: %+v", o)
	default:
	}
	r.sf.on(func(c port.Client, h port.Host) {
		c.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, &panicCanvas{}, testShaper{W: 8})
	})
	waitFor(t, "stopped", func() bool { return errors.Is(r.ed.Err(), ErrStopped) })
	select {
	case o := <-told:
		if o.Kind != CloseRefused {
			t.Errorf("outcome after the stop: %+v, want CloseRefused", o)
		}
	case <-time.After(5 * time.Second):
		t.Errorf("the editor stopped with the host's close request open (modal up): no OnCloseOutcome in 5s; a host waiting for it hangs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if res, err := r.ed.SaveAll(ctx); err != nil || len(res) != 1 || res[0].Outcome != FileSaved {
		t.Errorf("SaveAll after the stop with the modal open: %+v, %v", res, err)
	}
	var cerr error
	if !zzRev2R100Bounded(5*time.Second, func() { cerr = r.ed.Close() }) {
		t.Fatal("Close did not return in 5s")
	}
	if cerr != nil {
		t.Errorf("Close after SaveAll saved everything: %v", cerr)
	}
}
