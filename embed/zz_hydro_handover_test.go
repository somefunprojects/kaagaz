package embed

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// mainBlockingView simulates a view where surface calls (SetFrame, Close)
// block waiting on the host's main thread (as macOS AppKit / dispatch_sync
// or a synchronous host-thread bridge would).
type mainBlockingView struct {
	*fakeSurface
	mainQ chan func()
}

func (v mainBlockingView) SetFrame(x, y, w, h float32) {
	v.fakeSurface.SetFrame(x, y, w, h)
	done := make(chan struct{})
	v.mainQ <- func() { close(done) }
	<-done
}

func (v mainBlockingView) Close() {
	done := make(chan struct{})
	v.mainQ <- func() {
		v.fakeSurface.Close()
		close(done)
	}
	<-done
}

// BIG: New on the host's main thread must never freeze waiting for drainSurface
// (e.wg.Wait in finish) when the old view's teardown needs that main thread.
func TestZZHydroHandoverNewDoesNotWaitForOldDrainSurfaceOnMainThread(t *testing.T) {
	loadbudget.Watch(t)
	root, dir := stateRoot(t)
	mainQ := make(chan func(), 16)
	m := &fakeMaker{}
	mk := func(c port.Client, so surfaceOptions) (surface, error) {
		s, err := m.make(c, so)
		if err != nil {
			return nil, err
		}
		return mainBlockingView{s.(*fakeSurface), mainQ}, nil
	}
	o := Options{Root: root, StateDir: dir}
	ed, err := newEditor(o, mk)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })

	// Goroutine 1 enters SetFrame (round 1) and blocks on mainQ.
	g1Done := make(chan struct{})
	go func() {
		defer close(g1Done)
		ed.SetFrame(1, 2, 300, 200)
	}()
	// Wait until round 1 is waiting on mainQ, then queue a SetFrame for round 2.
	time.Sleep(20 * time.Millisecond)
	ed.SetFrame(1, 2, 310, 200) // returns immediately (sfBusy == true), queued for round 2
	// Unblock round 1 so G1 enters round 2 (which blocks on mainQ for SetFrame #2).
	(<-mainQ)()
	time.Sleep(20 * time.Millisecond)
	// Now G1 is in round 2 (waiting on mainQ). Call Sleep() on G2: Sleep queues
	// Close for round 3 -> G1 spawns drainSurface (e.wg.Add(1)) when round 2 ends!
	if err := ed.Sleep(); err != nil {
		t.Fatalf("Sleep: %v", err)
	}
	// Unblock round 2 on mainQ so G1 finishes its 2 rounds and spawns drainSurface(Close).
	(<-mainQ)()
	<-g1Done

	// Now drainSurface is running Close (waiting on mainQ) under ed.wg!
	// Host's main thread calls New(StateDir) before running mainQ.
	start := time.Now()
	ed2, err := newEditor(o, m.make)
	took := time.Since(start)

	// Drain mainQ so old view can finish and test can clean up.
	go func() {
		for fn := range mainQ {
			fn()
		}
	}()
	defer close(mainQ)
	if err != nil {
		t.Fatalf("New after Sleep: %v", err)
	}
	defer func() {
		ed2.CloseDiscard()
		<-ed2.Done()
	}()
	<-ed.Done()

	if took >= loadbudget.Budget(50*time.Millisecond) {
		t.Fatalf("BIG host freeze: New on main thread blocked for %v (>= 50 ms) waiting for old drainSurface on mainQ", took)
	}
}

// BIG (R102): Serve called after the session's reopen already created the
// workspace runs ui.NewControl inside client.Frame (UI thread), violating R102
// with EvalSymlinks/Stat on disk.
func TestZZHydroHandoverServeAfterReopenNoDiskOnFrame(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("diskguard not armed")
	}
	root, dir := stateRoot(t)
	first := newRig(t, Options{Root: root, StateDir: dir})
	first.open("b.go", Lines{})
	closeOK(t, first.ed)
	<-first.ed.Done()

	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: root, StateDir: dir}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ed.CloseDiscard(); <-ed.Done() })
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "reopen made workspace", func() bool { return ed.cl.ws.Load() != nil })

	diskguard.Take() // clear earlier hits
	l := inproc.Listen("hydro-serve-reopen")
	if err := ed.Serve(context.Background(), l, ServeOptions{}); err != nil {
		t.Fatalf("Serve after reopen failed: %v", err)
	}
	waitFor(t, "control created", func() bool { return ed.control() != nil })
	hits := diskguard.Take()
	if len(hits) > 0 {
		t.Fatalf("BIG R102: Serve after reopen touched disk on UI thread inside Frame: %+v", hits[0])
	}
}

// BIG: After old.Sleep() (or Close) has decided to close (e.closed=true,
// e.cl.shutForClose()), client.Frame and queued cl.do jobs (such as Send or
// CmdTabClose) still pass c.in() and execute on ws before finish() calls
// retire()/drop(), writing to the Book or mutating session state after
// Sleep decided to close.
func TestZZHydroHandoverFrameAndQueuedJobsRunAfterSleepDecidedToClose(t *testing.T) {
	root, dir := stateRoot(t)
	m := &fakeMaker{}
	enteredClose := make(chan struct{})
	var ranAfterClose atomic.Bool

	type hookCloseView struct {
		*fakeSurface
	}
	var ed *Editor
	mk := func(c port.Client, so surfaceOptions) (surface, error) {
		s, err := m.make(c, so)
		if err != nil {
			return nil, err
		}
		fs := s.(*fakeSurface)
		hook := func(method string) {
			if method == "Close" {
				close(enteredClose)
				// Simulate the view's goroutine calling Frame right after
				// e.close() decided to close (before finish() calls retire).
				fs.on(func(cl port.Client, h port.Host) {
					cl.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 800, Y: 600}, Scale: 2}, &testCanvas{}, testShaper{W: 8})
				})
			}
		}
		fs.hook.Store(&hook)
		return fs, nil
	}

	var delivered atomic.Int32
	ed, err := newEditor(Options{
		Root:     root,
		StateDir: dir,
		Deliver: func(context.Context, Batch) (Reach, error) {
			delivered.Add(1)
			return HandedOver, nil
		},
	}, mk)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })

	// Add a draft comment, then queue a CmdTabClose (or Send) right before Sleep.
	sf := m.last()
	sf.spec("ctrl-alt-C")
	sf.typeText("keep my draft")
	sf.key(port.KeyEnter, 0)
	waitFor(t, "draft added", func() bool { return ed.State().Drafts == 1 })

	// Pause the view goroutine briefly? Better: queue a cl.do job that checks
	// if it ran after e.closed became true, AND queue ed.Send() right before Sleep.
	ed.cl.do(func(_ port.Host, ws *ui.Workspace) {
		if ed.isClosed() {
			ranAfterClose.Store(true)
		}
	})
	if err := ed.Send(); err != nil {
		t.Fatal(err)
	}
	if err := ed.Sleep(); err != nil {
		t.Fatalf("Sleep: %v", err)
	}
	<-enteredClose
	<-ed.Done()

	// Verify draft is still a draft (not sealed into a batch) in the woken editor.
	ed2, err := newEditor(Options{Root: root, StateDir: dir}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ed2.CloseDiscard(); <-ed2.Done() }()
	s := ed2.State()
	if ranAfterClose.Load() || delivered.Load() > 0 || s.Drafts != 1 || s.Batches != 0 {
		t.Fatalf("BIG: view Frame / queued jobs ran after Sleep decided to close (ranAfterClose=%v, delivered=%d, woken state=%+v)",
			ranAfterClose.Load(), delivered.Load(), s)
	}
}

// SMALL: RequestClose/RequestSleep modal completion calls decideAs, which
// panics out if sf.Close() panics in close(), skipping e.answer(a, ClosedSaved)
// and letting safego report CloseRefused even though the editor actually closed.
func TestZZHydroHandoverModalSaveAllPanickingViewCloseStillAnswersClosed(t *testing.T) {
	wasStrict := strict.Swap(false)
	defer strict.Store(wasStrict)

	st := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      500 * time.Millisecond,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// dirty\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	hook := func(m string) {
		if m == "Close" {
			panic("view Close panicked")
		}
	}
	r.sf.hook.Store(&hook)
	defer r.sf.hook.Store(nil)

	r.ed.RequestClose()
	waitFor(t, "close modal open", func() bool {
		var open bool
		r.sf.on(func(port.Client, port.Host) {
			if ws := r.ed.cl.ws.Load(); ws != nil {
				open = ws.CloseModalOpen()
			}
		})
		return open
	})
	r.sf.on(func(port.Client, port.Host) {
		r.ed.cl.ws.Load().TestAnswerCloseModal(ui.ChooseSaveAll)
	})

	var got CloseOutcome
	select {
	case got = <-outcomes:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for OnCloseOutcome")
	}
	<-r.ed.Done()

	if got.Kind != ClosedSaved {
		t.Fatalf("OnCloseOutcome after SaveAll + panicking view Close = %+v, want ClosedSaved (editor actually closed=%v)", got, r.ed.isClosed())
	}
}
