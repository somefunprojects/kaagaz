package front

// h4 fix round: attacks on what the fix touched.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// waiters starts n questions on h and waits until all are counted.
func waiters(t *testing.T, fr *hooked, h *Handle, root string, n int) chan error {
	t.Helper()
	res := make(chan error, n)
	snap := snapOf(t, atCall(root).Path)
	for range n {
		go func() {
			_, err := h.Definition(context.Background(), atCall(root), snap)
			res <- err
		}()
	}
	eventually(t, fmt.Sprintf("%d questions wait", n), func() bool {
		fr.mu.Lock()
		f := fr.folders[root]
		fr.mu.Unlock()
		if f == nil {
			return false
		}
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		return f.inflight == n
	})
	return res
}

// Every waiter of a start cut by stop-now gets "stopped"; nothing starts
// again until a later question, which does.
func TestH4FixStopNowWaiters(t *testing.T) {
	for _, n := range []int{1, 2, 5} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			fk := newFake(t)
			fr := newHooked(t, fk.options())
			root := newRepo(t)
			rec := &recorder{}
			h := fr.Handle(root, ModeGopls, rec.note)
			fk.set("holdinit", "")
			res := waiters(t, fr, h, root, n)
			eventually(t, "the fake is up", func() bool { return len(fk.methods("start")) == 1 })
			h.StopNow()
			for range n {
				var re *lookup.RetryError
				if err := <-res; !errors.As(err, &re) || re.Reason != string(StatusStopped) {
					t.Fatalf("a waiter got %v, want gopls stopped", err)
				}
			}
			time.Sleep(300 * time.Millisecond)
			if s, k := h.Status(), len(fk.methods("start")); s != StatusStopped || k != 1 {
				t.Fatalf("status %q, %d starts: want stopped, 1", s, k)
			}
			fk.unset("holdinit")
			if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
				t.Fatalf("a later question: %v", err)
			}
		})
	}
}

// A failed start: its three waiters all get "crashed", one start; a
// question within failBackoff gets index answers without a start; one
// after it starts again.
func TestH4FixFailedStartWaiters(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	fk.set("holdinit", "")
	fk.set("failinit", "")
	res := waiters(t, fr, h, root, 3)
	fk.unset("holdinit")
	for range 3 {
		if err := <-res; !errors.Is(err, lookup.ErrRetry) {
			t.Fatalf("waiter: %v", err)
		}
	}
	ask := func() error {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		return err
	}
	if err := ask(); !errors.Is(err, lookup.ErrRetry) || len(fk.methods("start")) != 1 {
		t.Fatalf("within the backoff: %v, %d starts", err, len(fk.methods("start")))
	}
	fk.unset("failinit")
	time.Sleep(failBackoff)
	if err := ask(); err != nil || len(fk.methods("start")) != 2 {
		t.Fatalf("after the backoff: %v, %d starts", err, len(fk.methods("start")))
	}
}

// A peer stuck holding lookup.slots: a question ends at its budget (index
// answers), StopNow and Release return, a running gopls stops (its release
// takes no shared lock), all while the peer still holds it; the start
// gives up after slotsWait, said as the cap. Measured: each returns before
// the peer lets go (bounds are generous, for load).
func TestH4FixStuckPeer(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	fr := newHooked(t, o)
	a, b := newRepo(t), newRepo(t)
	fr.answer(t, atCall(a)) // running before the peer sticks
	g, err := os.OpenFile(filepath.Join(o.LockDir, "lookup.slots"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if err := flock(g, syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	returns := func(what string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { fn(); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatalf("%s blocked behind the stuck peer", what)
		}
	}
	hb := fr.Handle(b, ModeGopls, nil)
	snapB := snapOf(t, atCall(b).Path)
	returns("a question with a budget", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		if _, err := hb.Definition(ctx, atCall(b), snapB); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("question past its budget: %v", err)
		}
	})
	returns("StopNow", hb.StopNow)
	ha := fr.Handle(a, ModeGopls, nil)
	returns("a question on a running gopls", func() {
		if _, err := ha.Definition(context.Background(), atCall(a), snapOf(t, atCall(a).Path)); err != nil {
			t.Error(err)
		}
	})
	returns("Release", ha.Release)
	returns("the idle tick", func() { idleOrphans(fr.Front) }) // gopls-keep: Release leaves the stop to it
	wait(t, fr.stop, "idle")                                   // a's gopls goes; its lock file is removed without lookup.slots
	returns("a start", func() {
		if _, err := hb.Definition(context.Background(), atCall(b), snapB); statusOf(err) != StatusCap {
			t.Errorf("a start behind a stuck peer = %v, want the cap's retry after %v", err, slotsWait)
		}
	})
}

// Stop-now while questions wait in the claim (behind a stuck peer): every
// one is cut, none starts gopls.
func TestH4FixStopNowWaitersInClaim(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	fr := newHooked(t, o)
	root := newRepo(t)
	g, err := os.OpenFile(filepath.Join(o.LockDir, "lookup.slots"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if err := flock(g, syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	h := fr.Handle(root, ModeGopls, nil)
	res := waiters(t, fr, h, root, 3)
	h.StopNow()
	for range 3 {
		var re *lookup.RetryError
		if err := <-res; !errors.As(err, &re) || re.Reason != string(StatusStopped) {
			t.Fatalf("a waiter in the claim got %v, want stopped", err)
		}
	}
	if n := len(fk.methods("start")); n != 0 {
		t.Fatalf("%d starts", n)
	}
}

// Two editors of one worktree: one keeps asking in gopls mode while the
// other flips modes and asks, 50 rounds. The flipping one never starts
// gopls, the asking one is never refused, and at the end the flipper's
// status says what serves it.
func TestH4FixSharedWorktreeFlips(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	h1 := fr.Handle(root, ModeGopls, nil)
	defer h1.Release()
	if _, err := h1.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	h2 := fr.Handle(root, ModeIndex, nil)
	defer h2.Release()
	stop := make(chan struct{})
	asked := make(chan error, 1)
	go func() {
		var bad error
		for {
			select {
			case <-stop:
				asked <- bad
				return
			default:
			}
			if _, err := h1.Definition(context.Background(), atCall(root), snap); err != nil && bad == nil {
				bad = err
			}
		}
	}()
	for i := range 50 {
		h2.SetMode(Mode(i % 3))
		_, _ = h2.Definition(context.Background(), atCall(root), snap)
	}
	close(stop)
	if err := <-asked; err != nil {
		t.Fatalf("the gopls editor was refused while the other flipped: %v", err)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d starts, want 1", n)
	}
	h2.SetMode(ModeIndex)
	h2.SetMode(ModeGopls)
	if s := h2.Status(); s != StatusReady {
		t.Fatalf("flipper back in gopls mode on a running gopls holding its worktree: %q, want ready", s)
	}
}

// 200 worktrees opened (an unsaved buffer each) and released, 20 of them
// asked: no record, no buffer text, no gopls is left.
func TestH4Fix200WorktreesReleased(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	n := 200
	if testing.Short() {
		n = 40 // 200 is the full tier's: ~95 s under -race
	}
	for i := range n {
		root := newRepo(t)
		h := fr.Handle(root, ModeGopls, nil)
		if err := h.Open(atCall(root).Path, 1, srcA+"// unsaved\n"); err != nil {
			t.Fatal(err)
		}
		if i%10 == 0 {
			if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
				t.Fatal(err)
			}
		}
		h.Release()
	}
	idleOrphans(fr.Front) // gopls-keep: Release leaves the drop to the idle tick
	eventually(t, "no records left", func() bool {
		fr.mu.Lock()
		defer fr.mu.Unlock()
		return len(fr.folders)+len(fr.repos) == 0
	})
	eventually(t, "no gopls", func() bool { return alive(fk) == 0 })
}

// A stale stop request (a dead holder's) never stops a new holder, with
// the cap on.
func TestH4FixStaleStopCapOn(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 3
	fr := newHooked(t, o)
	root := newRepo(t)
	stop := stopName(fr.lockPath(mustCommon(t, root)))
	write(t, stop, "")
	old := time.Now().Add(-time.Minute)
	_ = os.Chtimes(stop, old, old)
	fr.answer(t, atCall(root))
	select {
	case why := <-fr.stop:
		t.Fatalf("stopped by a stale request: %q", why)
	case <-time.After(1500 * time.Millisecond):
	}
}

// Lock files are removed on release (outside lookup.slots) and the file
// taken is the one at the path: two fronts (two "processes") taking (under
// lookup.slots, as every start does) and releasing one repo's lock as fast
// as they can, while a third prunes, never hold it at once.
func TestH4FixPruneRacesTake(t *testing.T) {
	dir := realTemp(t)
	fronts := []*Front{New(Options{LockDir: dir, Cap: -1}), New(Options{LockDir: dir, Cap: -1}), New(Options{LockDir: dir})}
	var holders, worst atomic.Int32
	var wg sync.WaitGroup
	end := time.Now().Add(time.Second)
	for _, fr := range fronts[:2] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(end) {
				l, err := fr.claim("/the/repo/.git")
				if err != nil {
					continue
				}
				if n := holders.Add(1); n > worst.Load() {
					worst.Store(n)
				}
				time.Sleep(50 * time.Microsecond)
				holders.Add(-1)
				unlock(l)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; time.Now().Before(end); i++ {
			if l, err := fronts[2].claim(fmt.Sprintf("/other/%d/.git", i)); err == nil {
				unlock(l)
			}
			fronts[2].prune(pruneMax)
		}
	}()
	wg.Wait()
	if worst.Load() > 1 {
		t.Fatalf("%d holders of one lock at once", worst.Load())
	}
	fronts[2].prune(pruneMax) // stale ones are the tick's to prune
	if left, _ := filepath.Glob(filepath.Join(dir, "lookup-*.lock")); len(left) != 0 {
		t.Fatalf("lock files left after release and a prune: %v", left)
	}
}

// What a start costs with 2000 dead holders' lock files: claims only
// count the listed locks (no unlink on the question's path); prune, run by the tick,
// removes them pruneMax at a time, after which a claim scans none.
func TestH4FixCostWithStaleLocks(t *testing.T) {
	dir := realTemp(t)
	for i := range 2000 {
		write(t, filepath.Join(dir, fmt.Sprintf("lookup-%016x.lock", i+1)), "1 gone\n")
	}
	fr := New(Options{LockDir: dir, Cap: 3})
	count := func() int {
		left, _ := filepath.Glob(filepath.Join(dir, "lookup-*.lock"))
		return len(left)
	}
	for i := range 3 {
		t0 := time.Now()
		l, err := fr.claim(fmt.Sprintf("/repo/%d/.git", i))
		if err != nil {
			t.Fatal(err)
		}
		unlock(l)
		t.Logf("claim with %d stale files: %v", count(), time.Since(t0))
	}
	if n := count(); n != 2000 {
		t.Fatalf("a claim removed files: %d left", n)
	}
	fr.prune(pruneMax)
	if n := count(); n != 2000-pruneMax {
		t.Fatalf("one prune: %d left, want %d", n, 2000-pruneMax)
	}
	for count() > 0 {
		fr.prune(pruneMax)
	}
}

// Sleep (Release) with a question in flight, then New (a new handle) on
// the same worktree at once: never two goplses; the slept editor's
// question returns; the worktree stays in gopls (gopls-keep), and the new
// editor's next question is answered there and told ready.
func TestH4FixSleepNewQuestionInFlight(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Idle = realTemp(t), time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	most := watchAlive(fk)
	old := fr.Handle(root, ModeGopls, nil)
	if _, err := old.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	fk.set("hold", "")
	res := make(chan error, 1)
	go func() {
		_, err := old.Definition(context.Background(), atCall(root), snap)
		res <- err
	}()
	time.Sleep(20 * time.Millisecond) // in gopls
	old.Release()                     // Sleep
	rec := &recorder{}
	h := fr.Handle(root, ModeGopls, rec.note) // New
	defer h.Release()
	fk.unset("hold")
	// answered, or refused as the editor's (ErrOff: released before it reached the front)
	if err := <-res; err != nil && !errors.Is(err, lookup.ErrRetry) && !errors.Is(err, lookup.ErrOff) {
		t.Fatalf("the slept editor's question: %v", err)
	}
	if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("the new editor's question: %v", err)
	}
	adds := 0
	for _, r := range fk.methods("workspace/didChangeWorkspaceFolders") {
		if strings.Contains(string(r.Params), `"added":[{`) {
			adds++
		}
	}
	if adds != 1 { // gopls-keep: the slept worktree stays in gopls for the new editor
		t.Fatalf("%d folder adds, want the worktree kept (added once)", adds)
	}
	rec.waitLast(t, StatusReady)
	if m := most(); m > 1 {
		t.Fatalf("%d goplses at once", m)
	}
}

// h9: an editor in index or off mode feeds no gopls and is no user of the
// folder; leaving gopls mode takes its unsaved texts out of the gopls
// another editor keeps running, at once; coming back feeds again.
func TestH9OverlaysFollowTheMode(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	keep := fr.Handle(root, ModeGopls, nil)
	defer keep.Release()
	if _, err := keep.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(root, "a.go")
	h := fr.Handle(root, ModeIndex, nil)
	defer h.Release()
	if err := h.Open(a, 1, srcA+"// index\n"); !errors.Is(err, ErrNotFed) {
		t.Fatalf("index mode Open = %v, want ErrNotFed", err)
	}
	fr.mu.Lock()
	users := fr.folders[root].users
	fr.mu.Unlock()
	if users != 1 || len(fk.methods("textDocument/didOpen")) != 0 {
		t.Fatalf("index editor: folder users %d, didOpens %d", users, len(fk.methods("textDocument/didOpen")))
	}
	h.SetMode(ModeGopls)
	if err := h.Open(a, 2, srcA+"// gopls\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "fed to the running gopls", func() bool { return len(fk.methods("textDocument/didOpen")) == 1 })
	h.SetMode(ModeOff)
	eventually(t, "taken out at once", func() bool { return len(fk.methods("textDocument/didClose")) == 1 })
	fr.mu.Lock()
	f := fr.folders[root]
	fr.mu.Unlock()
	f.mu.Lock()
	n := len(f.ov)
	f.mu.Unlock()
	if n != 0 || alive(fk) != 1 {
		t.Fatalf("after off: %d overlays kept, %d alive (the other editor's gopls stays)", n, alive(fk))
	}
	h.SetMode(ModeGopls)
	if err := h.Open(a, 3, srcA+"// gopls\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "fed again", func() bool { return len(fk.methods("textDocument/didOpen")) == 2 })
}
