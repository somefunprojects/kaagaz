package front

// rev-h4: a reviewer's attacks on the h4 gopls lifecycle and limits. Each
// test names the promise it attacks; a failure is a finding.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// Promise 6 (stop-now during starting): two questions wait on one start
// (Definition and References, or two editors of the repo). Stop-now cuts
// the start; the second waiter must not start gopls again at once.
func TestRevH4StopNowTwoWaitersNoRestart(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	rec := &recorder{}
	h := fr.Handle(root, ModeGopls, rec.note)
	fk.set("holdinit", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := h.Definition(ctx, atCall(root), snapOf(t, atCall(root).Path))
			res <- err
		}()
	}
	rec.waitLast(t, StatusStarting)
	eventually(t, "both questions wait", func() bool {
		fr.mu.Lock()
		f := fr.folders[root]
		fr.mu.Unlock()
		if f == nil {
			return false
		}
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		return f.inflight == 2
	})
	h.StopNow()
	<-res // one waiter gets the stop
	time.Sleep(2 * time.Second)
	if n := len(fk.methods("start")); n > 1 {
		t.Errorf("stop-now during the start: %d gopls starts, want at most 1 (the other waiter restarted it at once)", n)
	}
	if s := h.Status(); s != StatusStopped {
		t.Errorf("status after stop-now = %q, want stopped", s)
	}
	fk.unset("holdinit")
	cancel()
	<-res
}

// The same with a failing start: one failure, two waiters, one start.
func TestRevH4FailedStartTwoWaitersOneStart(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	fk.set("holdinit", "")
	fk.set("failinit", "")
	res := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
			res <- err
		}()
	}
	eventually(t, "both questions wait", func() bool {
		fr.mu.Lock()
		f := fr.folders[root]
		fr.mu.Unlock()
		if f == nil {
			return false
		}
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		return f.inflight == 2
	})
	fk.unset("holdinit") // initialize now exits 4
	<-res
	<-res
	if n := len(fk.methods("start")); n != 1 {
		t.Errorf("one failing start, two waiters: %d starts, want 1", n)
	}
}

// Promise 4 ("never blocks the UI") and the question's budget: a peer
// process stopped while it holds lookup.slots (Ctrl-Z, SIGSTOP, a hung
// file system) is simulated by this test holding the flock. The question
// must still end within its context, and stop-now (a host call) must not
// block.
func TestRevH4StuckSlotsHolderBlocks(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 3
	fr := newHooked(t, o)
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	g, err := os.OpenFile(filepath.Join(o.LockDir, "lookup.slots"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := flock(g, syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	free := func() { once.Do(func() { g.Close() }) }
	t.Cleanup(free) // before the front's Shutdown (cleanups run last-first)
	snap := snapOf(t, atCall(root).Path)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	qdone := make(chan error, 1)
	go func() {
		_, err := h.Definition(ctx, atCall(root), snap)
		qdone <- err
	}()
	time.Sleep(400 * time.Millisecond) // the question is in claim now
	sdone := make(chan struct{})
	go func() { h.StopNow(); close(sdone) }()
	select {
	case <-sdone:
	case <-time.After(time.Second):
		t.Errorf("StopNow blocked > 1 s behind a peer holding lookup.slots (it waits for r.mu, held across a blocking flock)")
	}
	qgot := false
	select {
	case <-qdone:
		qgot = true
	case <-time.After(time.Second):
		t.Errorf("a question with a 300 ms budget did not return in 1.7 s: claim's flock ignores its context")
	}
	free()
	if !qgot {
		<-qdone
	}
	<-sdone
}

// Promise 4 with no cap (Cap < 0): a stop request left over from a holder
// killed with kill -9 must not stop the next gopls of that repo "for the
// cap" (claim removes it only when a cap applies).
func TestRevH4NoCapStaleStopFile(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), -1
	fr := newHooked(t, o)
	root := newRepo(t)
	write(t, stopName(fr.lockPath(mustCommon(t, root))), "") // a dead holder's leftover
	fr.answer(t, atCall(root))
	select {
	case why := <-fr.stop:
		t.Fatalf("with no cap, the new gopls was stopped at once: %q", why)
	case <-time.After(1500 * time.Millisecond):
	}
}

// Promise 4 under races: five repos, K=3, asked at the same instants by
// this process and two helper processes, with goplses slow to exit.
// Never more than three alive; every question returns.
func TestRevH4CapConcurrentThreeProcesses(t *testing.T) {
	fk := newFake(t)
	fk.set("slowexit", "")
	o := fk.options()
	o.LockDir, o.Cap, o.Idle = realTemp(t), 3, time.Hour
	fr := newHooked(t, o)
	repos := make([]string, 5)
	for i := range repos {
		repos[i] = newRepo(t)
	}
	h1 := startHelper(t, o.LockDir, fk, 3)
	h2 := startHelper(t, o.LockDir, fk, 3)
	most := watchAlive(fk)
	var wg sync.WaitGroup
	var asked atomic.Int64
	end := time.Now().Add(4 * time.Second)
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; time.Now().Before(end); i++ {
			h1.ask(t, repos[i%2])
			asked.Add(1)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; time.Now().Before(end); i++ {
			h2.ask(t, repos[2+i%2])
			asked.Add(1)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; time.Now().Before(end); i++ {
			r := repos[4]
			if i%3 == 0 {
				r = repos[0]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, err := fr.Definition(ctx, atCall(r), snapOf(t, atCall(r).Path))
			cancel()
			if errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("a question hung 10 s")
			}
			asked.Add(1)
		}
	}()
	wg.Wait()
	m := most()
	t.Logf("%d questions, %d starts, most alive %d", asked.Load(), len(fk.methods("start")), m)
	if m > 3 {
		t.Errorf("%d goplses alive at once across three processes, cap 3", m)
	}
}

// Promise 6 / R73: no status is sent once Release has returned. The
// sender pops an event, unlocks, then calls notify: a Release between the
// two lets one through.
func TestRevH4NoStatusAfterRelease(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	var late atomic.Int64
	for range 3000 {
		var gone atomic.Bool
		var h *Handle
		h = fr.Handle(root, ModeGopls, func(Status) {
			if gone.Load() {
				late.Add(1)
			}
		})
		go func() {
			h.SetMode(ModeIndex)
			h.SetMode(ModeGopls)
		}()
		h.Release()
		gone.Store(true)
	}
	time.Sleep(50 * time.Millisecond)
	if n := late.Load(); n > 0 {
		t.Errorf("%d status events after Release returned", n)
	}
}

// Promise 6: modes flipped fast with a question in flight; when the mode
// ends off, gopls ends and the status says off.
func TestRevH4ModeFlipWithQuestionInFlight(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	rec := &recorder{}
	h := fr.Handle(root, ModeGopls, rec.note)
	fr.answer(t, atCall(root)) // gopls up (asked directly; h asks below)
	fk.set("hold", "")
	done := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	h.SetMode(ModeOff)
	h.SetMode(ModeGopls)
	h.SetMode(ModeIndex)
	h.SetMode(ModeOff)
	fk.unset("hold")
	if err := <-done; err != nil {
		t.Logf("in-flight question: %v", err)
	}
	rec.waitLast(t, StatusOff)
	// The direct question (no handle) keeps the folder: only the handle's use is dropped.
	time.Sleep(200 * time.Millisecond)
	if s := rec.seq(); s[len(s)-1] != StatusOff {
		t.Errorf("status after the flips ends %q, want off", s[len(s)-1])
	}
}

// Lifetimes: the editor sleeps (Release) and is made again at once for the
// same worktree; the new editor's question is answered, its folder stays
// in gopls, and one gopls runs.
func TestRevH4SleepThenNewAtOnce(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Idle = realTemp(t), time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	most := watchAlive(fk)
	for i := range 30 {
		h := fr.Handle(root, ModeGopls, nil)
		if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil && !errors.Is(err, lookup.ErrRetry) {
			t.Fatalf("round %d: %v", i, err)
		}
		h.Release()
	}
	h := fr.Handle(root, ModeGopls, nil)
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
		t.Fatalf("last: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	fr.mu.Lock()
	f := fr.folders[root]
	fr.mu.Unlock()
	f.r.mu.Lock()
	in, cl := f.in, f.r.cl
	f.r.mu.Unlock()
	if !in || cl == nil {
		t.Errorf("the live editor's folder was dropped by the slept one's release (in %v, gopls %v)", in, cl != nil)
	}
	if m := most(); m > 1 {
		t.Errorf("%d goplses at once for one repo", m)
	}
	h.Release()
}

// Cost of a start under lookup.slots with the lock files a real socket
// directory gathers (the owner's has over 1100: lock files are never
// removed). claim runs under r.mu on the question's path.
func TestRevH4ClaimWithManyStaleLocks(t *testing.T) {
	loadbudget.Watch(t)
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 3
	for i := range 1200 {
		write(t, filepath.Join(o.LockDir, fmt.Sprintf("lookup-%016x.lock", i+1000)), "1 gone\n")
	}
	fr := New(o)
	start := time.Now()
	const n = 20
	for i := range n {
		l, err := fr.claim(fmt.Sprintf("/repo/%d/.git", i))
		if err != nil {
			t.Fatal(err)
		}
		unlock(l)
	}
	per := time.Since(start) / n
	t.Logf("claim with 1200 stale lock files: %v each", per)
	if per > loadbudget.Budget(50*time.Millisecond) {
		t.Errorf("claim takes %v with 1200 stale lock files (on the question's path)", per)
	}
}

// Promise 4 and "no lost answer": the least recently asked gopls has a
// question in flight (a slow References) when a newcomer needs its slot.
// The stop for the cap should wait for it (as the memory stop does),
// not cut it into a "restarting" retry.
func TestRevH4CapEvictionCutsQuestionInFlight(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 1
	fr := newHooked(t, o)
	a, b := newRepo(t), newRepo(t)
	fr.answer(t, atCall(a))
	fk.set("hold", "")
	res := make(chan error, 1)
	go func() {
		_, err := fr.def(context.Background(), t, atCall(a))
		res <- err
	}()
	time.Sleep(200 * time.Millisecond) // a's question waits in gopls
	if _, err := fr.def(context.Background(), t, atCall(b)); !isBusy(err) {
		t.Fatalf("b at cap 1 = %v, want refused", err)
	}
	time.Sleep(1500 * time.Millisecond) // a tick takes the stop request
	fk.unset("hold")
	select {
	case err := <-res:
		if err != nil {
			t.Errorf("a's question in flight was cut by the cap's stop: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("a's question never returned")
	}
}
