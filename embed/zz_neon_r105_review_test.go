package embed

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// TestNeonR105CloseOnMainThreadWhileInputWaitsForMainThread:
// Close called from the host's main thread while an input on the view's
// goroutine is waiting for that same main thread (e.g. c.Event -> c.run ->
// Open's Show -> e.Focus -> sf.Focus on macOS, or any port.Host call that
// dispatches to the main thread). decideInput blocks the host's main thread
// for the entire inputWait (2 s by default; shortened here to 300 ms so the
// test finishes fast) waiting for c.busy == 0, which cannot end while the
// main thread is blocked in Close — a self-inflicted deadlock / main-thread
// freeze that then fails Close with ErrInputStuck on a clean editor.
func TestNeonR105CloseOnMainThreadWhileInputWaitsForMainThread(t *testing.T) {
	loadbudget.Watch(t)
	t.Skip("front ruling 2026-11-26: unreachable with the real view (embed/DECISIONS.md R105); applies again if a view call ever waits for the main thread")
	const bound = 300 * time.Millisecond
	was := inputWait.Swap(int64(bound))
	defer inputWait.Store(was)

	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})

	// Simulate the host's main thread: while Close runs on it, anything that
	// needs the main thread (like sf.Focus) must wait until mainDone closes.
	inFocus := make(chan struct{})
	mainDone := make(chan struct{})
	var focusOnce sync.Once
	hook := func(method string) {
		if method == "Focus" {
			focusOnce.Do(func() {
				close(inFocus)
				<-mainDone
			})
		}
	}
	r.sf.hook.Store(&hook)
	defer r.sf.hook.Store(nil)

	// Queue a job that calls e.Focus() (the exact thing Open's Show does)
	// and immediately enter c.Event on the view's goroutine so c.Event runs
	// c.run(h) while holding c.busy == 1.
	go r.sf.on(func(c port.Client, h port.Host) {
		r.ed.cl.do(func(_ port.Host, _ *ui.Workspace) { r.ed.Focus() })
		c.Event(h, port.FocusEvent{Focused: true})
	})

	select {
	case <-inFocus:
	case <-time.After(5 * time.Second):
		t.Fatal("input never reached sf.Focus")
	}

	// Host's main thread calls Close while input is waiting on it.
	start := time.Now()
	err := r.ed.Close()
	took := time.Since(start)
	close(mainDone)

	if took >= loadbudget.Budget(50*time.Millisecond) {
		t.Errorf("Close on the host's main thread froze that thread for %v (inputWait=%v) while input waited for the main thread (err=%v)", took, bound, err)
	}
	if err != nil {
		t.Errorf("Close on a clean editor failed with %v", err)
	}
}

// TestNeonR105DeliverBlockingHoldsCloseDoneStateDirAndBook:
// Requirement 4: Close and Done never wait on a host callback that is still
// running; releasing StateDir and the comment Book never waits on one either;
// a New on the same StateDir right after Close is quick.
// Here Options.Deliver blocks (e.g. waiting for the host's UI thread or an
// unresponsive transport, ignoring ctx). finish calls ws.Close() ->
// outbox.Close() -> <-o.done before close(finished), e.state.release(), and
// e.unbook(). So Done waits the full CloseWait, New on the same StateDir
// freezes the host's thread for handNow (1 s), and Book is never released.
func TestNeonR105DeliverBlockingHoldsCloseDoneStateDirAndBook(t *testing.T) {
	loadbudget.Watch(t)
	root, dir := stateRoot(t)
	book := r101Book(t)

	inDeliver := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var once sync.Once

	r := newRig(t, Options{
		Root:      root,
		StateDir:  dir,
		Book:      book,
		CloseWait: 2 * time.Second,
		Deliver: func(_ context.Context, _ Batch) (Reach, error) {
			once.Do(func() {
				close(inDeliver)
				<-release
			})
			return HandedOver, nil
		},
	})
	r.open("b.go", Lines{})
	r.comment("b.go", Lines{1, 1}, "blocking deliver")
	if err := r.ed.Send(); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case <-inDeliver:
	case <-time.After(5 * time.Second):
		t.Fatal("Deliver was not called")
	}

	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 1. New on the same StateDir right after Close must be quick (not
	// blocked for handNow = 1 s on the host's thread).
	newStart := time.Now()
	m := &fakeMaker{}
	next, err := newEditor(Options{Root: root, StateDir: dir}, m.make)
	newTook := time.Since(newStart)
	if err != nil {
		t.Fatalf("New on same StateDir after Close: %v", err)
	}
	defer func() {
		_ = next.Close()
		<-next.Done()
	}()
	if newTook > loadbudget.Budget(250*time.Millisecond) {
		t.Errorf("New on the same StateDir took %v after Close while Deliver blocked (froze host thread for handNow)", newTook)
	}

	// 2. Done must not wait for CloseWait (2 s) behind a blocking Deliver.
	doneStart := time.Now()
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done never closed")
	}
	doneTotal := time.Since(newStart)
	if doneTotal > loadbudget.Budget(500*time.Millisecond) {
		t.Errorf("Done closed %v after Close (waited on blocking Deliver up to CloseWait; %v after New)", doneTotal, time.Since(doneStart))
	}

	// 3. StateDir and the host's Book must be released even while Deliver is still blocked.
	holders.Lock()
	stateStillHeld := false
	for _, h := range holders.m {
		if h == r.ed.hold {
			stateStillHeld = true
		}
	}
	holders.Unlock()
	if stateStillHeld {
		t.Errorf("StateDir is still held by the closed editor while Deliver blocks")
	}

	bookHolders.Lock()
	bookStillHeld := bookHolders.m[book] != nil
	bookHolders.Unlock()
	if bookStillHeld {
		t.Errorf("host Book is still held by the closed editor while Deliver blocks")
	}
}

// TestNeonR105RequestCloseBlocksCallerWhenInputRaces:
// RequestClose promises "It does not block", and request() only checks
// e.cl.busy.Load() != 0 before calling e.decide(sleep) synchronously on the
// caller's thread. If input arrives during the look (between busy.Load()==0
// and shut), RequestClose blocks the caller's thread for up to inputWait.
func TestNeonR105RequestCloseBlocksCallerWhenInputRaces(t *testing.T) {
	loadbudget.Watch(t)
	const bound = 300 * time.Millisecond
	was := inputWait.Swap(int64(bound))
	defer inputWait.Store(was)

	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})

	// When RequestClose's synchronous decideInput reaches shut(), an input
	// enters and holds the gate for 250 ms — simulating input arriving right
	// after busy.Load() == 0.
	var entered atomic.Bool
	shutHook = func() {
		if entered.CompareAndSwap(false, true) {
			if r.ed.cl.enter() {
				go func() {
					time.Sleep(250 * time.Millisecond)
					r.ed.cl.leave()
				}()
			}
		}
	}
	defer func() { shutHook = nil }()

	start := time.Now()
	r.ed.RequestClose()
	took := time.Since(start)
	if took >= loadbudget.Budget(50*time.Millisecond) {
		t.Errorf("RequestClose blocked the caller's thread for %v when input arrived after busy.Load()==0", took)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("editor did not close")
	}
}

// TestNeonR105OnEventStartsAfterCloseReturned:
// Requirement 6: No OnEvent starts after Close decided.
// dispatcher.loop() unlocks d.mu before calling fn(), so d.close() (and
// Close()) can return while dispatcher.loop() is between d.mu.Unlock() and
// fn(), causing OnEvent to start after Close() has already returned nil.
//
// Assertion rewritten by the front's ruling (B) on R105: the promise is
// that no OnEvent STARTS after Close has decided; one already running may
// finish and may observe closing. So the test counts callback starts after
// the decision (the dispatcher counts each start it commits to with the
// decision, closing, already made), not callbacks that see closing; and, as the
// host sees it, at most the one callback in flight at the decision enters
// after Close returned.
func TestNeonR105OnEventStartsAfterCloseReturned(t *testing.T) {
	root := localRoot(t)
	var violations atomic.Int32
	for iter := range 1500 {
		var edp atomic.Pointer[Editor]
		seen := make(chan struct{})
		var once sync.Once
		var entered atomic.Int64
		m := &fakeMaker{}
		ed, err := newEditor(Options{
			Root: root,
			OnEvent: func(Event) {
				once.Do(func() { close(seen) })
				entered.Add(1)
			},
		}, m.make)
		if err != nil {
			t.Fatal(err)
		}
		edp.Store(ed)
		if err := ed.Attach(1); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					ed.post(Event{Kind: EvNote})
				}
			}
		}()
		select {
		case <-seen:
		case <-time.After(5 * time.Second):
			close(stop)
			t.Fatalf("iter %d: no OnEvent delivered", iter)
		}
		if err := ed.Close(); err != nil && !errors.Is(err, ErrClosed) {
			close(stop)
			t.Fatalf("iter %d: Close: %v", iter, err)
		}
		atClose := entered.Load()
		close(stop)
		<-ed.Done()
		<-ed.ev.gone // the callback in flight at the decision, if any, has ended
		if n := ed.ev.startedAfterDecision(); n > 0 {
			violations.Add(int32(n))
		}
		if n := entered.Load() - atClose; n > 1 {
			t.Fatalf("iter %d: %d OnEvent callbacks entered after Close returned; at most the one in flight at the decision may", iter, n)
		}
		if violations.Load() > 0 {
			t.Fatalf("iter %d: %d OnEvent callback(s) started after Close decided", iter, violations.Load())
		}
	}
}
