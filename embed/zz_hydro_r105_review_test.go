package embed

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// TestHydroR105LateDeliverErrorDoesNotTouchBookOrNext:
// Promise (A): a Deliver still running at Close leaves its batch in the Book
// as Uncertain, and a late error returned by Deliver (plus late Turn/Ready)
// cannot touch the Book or the next editor after hand-over.
func TestHydroR105LateDeliverErrorDoesNotTouchBookOrNext(t *testing.T) {
	deadbWatchdog(t, 90*time.Second, "late Deliver error after hand-over")
	root, head := h11Repo(t)
	canon, err := comments.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	sidecar := t.TempDir()
	book, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: sidecar}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })

	a := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
	release, answered := make(chan struct{}), make(chan struct{})
	var batchID atomic.Value
	a.answers(func(_ int, b Batch) (Reach, error) {
		batchID.Store(b.ID)
		<-release
		defer close(answered)
		return 0, errors.New("late host failure")
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	a.comment12(ev12File, 10, "in flight")
	a.sendKey()
	a.state("a sending", func(st State) bool { return st.Last.Delivery == comments.Sending })
	waitFor(t, "a's Deliver entered", func() bool { return len(a.deliveries()) == 1 })

	if err := a.ed.Close(); err != nil {
		t.Fatalf("a.Close: %v", err)
	}
	b, err := New(Options{Root: root, Book: book})
	if err != nil {
		t.Fatalf("New b: %v", err)
	}
	t.Cleanup(func() { b.Close(); <-b.Done() })

	select {
	case <-a.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("a.Done waited for Deliver")
	}
	waitFor(t, "b has Book with Uncertain", func() bool {
		st := b.State()
		return st.Batches == 1 && st.Last.Delivery == comments.Uncertain
	})

	// Deliver returns an error late and also tries late Turn/Ready calls.
	close(release)
	<-answered
	if id, _ := batchID.Load().(string); id != "" {
		a.ed.Turn(id, TurnFailed, "late fail")
	}
	a.ed.Ready()
	time.Sleep(200 * time.Millisecond)

	if bs := book.Batches(); len(bs) != 1 || bs[0].Delivery != comments.Uncertain {
		t.Fatalf("late error changed Book: %+v; want Uncertain", bs)
	}
	if st := b.State(); st.Batches != 1 || st.Last.Delivery != comments.Uncertain {
		t.Fatalf("late error reached b: %+v", st.Last)
	}

	b.Close()
	<-b.Done()
	book.Close()
	again, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: sidecar}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if bs := again.Batches(); len(bs) != 1 || bs[0].Delivery != comments.Uncertain {
		t.Fatalf("reopened Book: %+v; want Uncertain", bs)
	}
}

// TestHydroR105TwoClosesAndNewsInARowWithSlowDeliver:
// Promise (A): two Close+New transitions in a row, each with a slow Deliver
// still running, never drop or corrupt batches and never let either late answer
// touch the Book or the latest editor.
func TestHydroR105TwoClosesAndNewsInARowWithSlowDeliver(t *testing.T) {
	deadbWatchdog(t, 90*time.Second, "two closes and News in a row")
	root, head := h11Repo(t)
	canon, err := comments.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	sidecar := t.TempDir()
	book, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: sidecar}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })

	a := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
	relA, ansA := make(chan struct{}), make(chan struct{})
	a.answers(func(int, Batch) (Reach, error) {
		<-relA
		defer close(ansA)
		return HandedOver, nil
	})
	t.Cleanup(func() {
		select {
		case <-relA:
		default:
			close(relA)
		}
	})
	a.comment12(ev12File, 10, "batch 1")
	a.sendKey()
	a.state("a sending", func(st State) bool { return st.Last.Delivery == comments.Sending })
	waitFor(t, "a's Deliver entered", func() bool { return len(a.deliveries()) == 1 })

	if err := a.ed.Close(); err != nil {
		t.Fatalf("a.Close: %v", err)
	}
	b := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
	relB, ansB := make(chan struct{}), make(chan struct{})
	b.answers(func(int, Batch) (Reach, error) {
		<-relB
		defer close(ansB)
		return 0, errors.New("late b error")
	})
	t.Cleanup(func() {
		select {
		case <-relB:
		default:
			close(relB)
		}
	})

	select {
	case <-a.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("a.Done waited for Deliver")
	}
	b.state("b sees batch 1 uncertain", func(st State) bool {
		return st.Batches == 1 && st.Last.Delivery == comments.Uncertain
	})

	b.comment12(ev12File, 10, "batch 2")
	b.sendKey()
	b.state("b held behind uncertain", func(st State) bool { return st.Batches == 2 && st.Last.Delivery == comments.Held })

	if err := b.ed.Close(); err != nil {
		t.Fatalf("b.Close: %v", err)
	}
	c, err := New(Options{Root: root, Book: book})
	if err != nil {
		t.Fatalf("New c: %v", err)
	}
	t.Cleanup(func() { c.Close(); <-c.Done() })

	select {
	case <-b.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("b.Done waited")
	}
	waitFor(t, "c sees batch 1 uncertain and batch 2 held", func() bool {
		st := c.State()
		return st.Batches == 2 && st.Last.Delivery == comments.Held
	})

	close(relA)
	close(relB)
	<-ansA
	time.Sleep(200 * time.Millisecond)

	bs := book.Batches()
	if len(bs) != 2 || bs[0].Delivery != comments.Uncertain || bs[1].Delivery != comments.Held {
		t.Fatalf("after late answer: %+v; want Uncertain then Held", bs)
	}

	c.Close()
	<-c.Done()
	book.Close()
	again, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: sidecar}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if bs := again.Batches(); len(bs) != 2 || bs[0].Delivery != comments.Uncertain || bs[1].Delivery != comments.Held {
		t.Fatalf("reopened Book: %+v; want Uncertain then Held", bs)
	}
}

// TestHydroR105StateDirSlowDeliverAndCrashReopenMidHandover:
// Promise (A) for StateDir (no Options.Book): New does not wait for a's slow
// Deliver; a's Done comes without waiting; reopening StateDir's Book from disk
// mid-hand-over (while Deliver still runs) finds the batch Uncertain; b takes
// StateDir and sees Uncertain; late Deliver answer touches neither StateDir nor b.
func TestHydroR105StateDirSlowDeliverAndCrashReopenMidHandover(t *testing.T) {
	loadbudget.Watch(t)
	deadbWatchdog(t, 90*time.Second, "StateDir slow Deliver")
	root, head := h11Repo(t)
	stateDir := t.TempDir()

	a := ev12New(t, root, head, "", ev12With(func(o *Options) { o.StateDir = stateDir }))
	release, answered := make(chan struct{}), make(chan struct{})
	a.answers(func(int, Batch) (Reach, error) {
		<-release
		defer close(answered)
		return HandedOver, nil
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	a.comment12(ev12File, 10, "in flight statedir")
	a.sendKey()
	a.state("a sending", func(st State) bool { return st.Last.Delivery == comments.Sending })
	waitFor(t, "a's Deliver entered", func() bool { return len(a.deliveries()) == 1 })

	if err := a.ed.Close(); err != nil {
		t.Fatalf("a.Close: %v", err)
	}
	start := time.Now()
	b, err := New(Options{Root: root, StateDir: stateDir})
	if err != nil {
		t.Fatalf("New b: %v", err)
	}
	t.Cleanup(func() { b.Close(); <-b.Done() })
	if d := time.Since(start); d > loadbudget.Budget(time.Second) {
		t.Fatalf("New took %v behind a.Close", d)
	}
	select {
	case <-a.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("a.Done waited for Deliver")
	}

	waitFor(t, "b has StateDir Book with Uncertain", func() bool {
		st := b.State()
		return st.Batches == 1 && st.Last.Delivery == comments.Uncertain
	})

	select {
	case <-answered:
		t.Fatal("Deliver answered before release")
	default:
	}

	close(release)
	<-answered
	time.Sleep(200 * time.Millisecond)

	if st := b.State(); st.Batches != 1 || st.Last.Delivery != comments.Uncertain {
		t.Fatalf("late answer reached b: %+v", st.Last)
	}

	b.Close()
	<-b.Done()

	// Reopen StateDir's Book from disk directly to simulate crash/restart.
	again, err := comments.OpenWorkspace(root, comments.PerUser{Dir: filepath.Join(stateDir, "comments")}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if bs := again.Batches(); len(bs) != 1 || bs[0].Delivery != comments.Uncertain {
		t.Fatalf("reopened StateDir Book: %+v; want Uncertain", bs)
	}
}

// TestHydroR105LateDeliverAtExactHandover:
// Promise (A): racing Deliver's return right at Close/New hand-over never loses
// the batch, never leaves it Sending, and never lets a late answer mutate the
// Book after b has taken it.
func TestHydroR105LateDeliverAtExactHandover(t *testing.T) {
	deadbWatchdog(t, 90*time.Second, "Deliver at exact handover")
	root, head := h11Repo(t)
	for iter := range 20 {
		book := h11MemBook(t)
		a := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
		release := make(chan struct{})
		answered := make(chan struct{})
		a.answers(func(int, Batch) (Reach, error) {
			<-release
			defer close(answered)
			return HandedOver, nil
		})
		a.comment12(ev12File, 10, "race")
		a.sendKey()
		a.state("a sending", func(st State) bool { return st.Last.Delivery == comments.Sending })
		waitFor(t, "a's Deliver entered", func() bool { return len(a.deliveries()) == 1 })

		// Release Deliver right as Close is called.
		go close(release)
		if err := a.ed.Close(); err != nil {
			t.Fatalf("iter %d: a.Close: %v", iter, err)
		}
		b, err := New(Options{Root: root, Book: book})
		if err != nil {
			t.Fatalf("iter %d: New b: %v", iter, err)
		}
		<-a.ed.Done()
		waitFor(t, "b has batch", func() bool {
			st := b.State()
			return st.Batches == 1 && (st.Last.Delivery == comments.Uncertain || st.Last.Delivery == comments.HandedOver)
		})
		firstSeen := b.State().Last.Delivery
		<-answered
		time.Sleep(20 * time.Millisecond)
		if got := b.State().Last.Delivery; got != firstSeen {
			b.Close()
			<-b.Done()
			t.Fatalf("iter %d: Book delivery changed after b took it: %v -> %v", iter, firstSeen, got)
		}
		b.Close()
		<-b.Done()
	}
}

// TestHydroR105OnEventRacingCloseFromManyGoroutines:
// Promise (B): no OnEvent starts after Close has decided, even when multiple
// goroutines race Close/CloseDiscard/Sleep/RequestClose against event posts.
func TestHydroR105OnEventRacingCloseFromManyGoroutines(t *testing.T) {
	root := localRoot(t)
	for iter := range 200 {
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
		if err := ed.Attach(1); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		var postWG sync.WaitGroup
		for range 4 {
			postWG.Add(1)
			go func() {
				defer postWG.Done()
				for {
					select {
					case <-stop:
						return
					default:
						ed.post(Event{Kind: EvNote})
					}
				}
			}()
		}
		select {
		case <-seen:
		case <-time.After(5 * time.Second):
			close(stop)
			postWG.Wait()
			t.Fatalf("iter %d: no OnEvent delivered", iter)
		}

		var closeWG sync.WaitGroup
		for g := range 4 {
			closeWG.Add(1)
			go func(id int) {
				defer closeWG.Done()
				switch id {
				case 0:
					_ = ed.Close()
				case 1:
					ed.CloseDiscard()
				case 2:
					_ = ed.Sleep()
				case 3:
					ed.RequestClose()
				}
			}(g)
		}
		closeWG.Wait()
		atClose := entered.Load()
		close(stop)
		postWG.Wait()
		<-ed.Done()
		<-ed.ev.gone

		if n := ed.ev.startedAfterDecision(); n > 0 {
			t.Fatalf("iter %d: %d OnEvent callback(s) started after Close decided", iter, n)
		}
		if n := entered.Load() - atClose; n > 1 {
			t.Fatalf("iter %d: %d OnEvent callbacks entered after Close returned (at most 1 in flight allowed)", iter, n)
		}
	}
}

// TestHydroR105OnEventBlockedInFlightThenClose:
// Promise (B): when an OnEvent is already running (blocked in flight), Close
// returns without waiting for it, and NO additional OnEvent starts after Close
// returns (not even 1).
func TestHydroR105OnEventBlockedInFlightThenClose(t *testing.T) {
	root := localRoot(t)
	inFlight := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var entered atomic.Int64
	m := &fakeMaker{}
	ed, err := newEditor(Options{
		Root: root,
		OnEvent: func(Event) {
			entered.Add(1)
			once.Do(func() {
				close(inFlight)
				<-release
			})
		},
	}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}

	ed.post(Event{Kind: EvNote})
	select {
	case <-inFlight:
	case <-time.After(5 * time.Second):
		t.Fatal("OnEvent did not enter")
	}

	// Queue more events while the first is in flight.
	for range 10 {
		ed.post(Event{Kind: EvNote})
	}

	if err := ed.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	atClose := entered.Load()

	close(release)
	<-ed.Done()
	<-ed.ev.gone

	if n := ed.ev.startedAfterDecision(); n > 0 {
		t.Fatalf("%d OnEvent callback(s) started after Close decided", n)
	}
	if got := entered.Load(); got != atClose {
		t.Fatalf("OnEvent entered after Close while one was already in flight: before=%d after=%d", atClose, got)
	}
}
