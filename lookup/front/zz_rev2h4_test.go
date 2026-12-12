package front

// rev2-h4: second review of the gopls lifecycle and limits. Each test
// names the promise it attacks.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// rev2Locker, when set, makes the test binary a claimer process
// (rev2LockerMain); init runs before TestMain, so fake_test.go is not touched.
const rev2Locker = "REV2H4_LOCKER"

func init() {
	if os.Getenv(rev2Locker) != "" {
		rev2LockerMain()
		os.Exit(0)
	}
}

// rev2LockerMain claims random repos of REV2H4_REPOS under the lock dir
// REV2H4_LOCKER at cap REV2H4_CAP for REV2H4_MS milliseconds, as a front's
// start does (claim, then hold as a running gopls would, then release as a
// reap does, after a slow exit). While it holds a repo it keeps
// MARK/repo-<i> (created O_EXCL: two holders of one repo collide) and
// MARK/held-<pid>-<i> (counted right after the claim: more than the cap
// is K+1). It also leaves unheld lock files behind for prunes. It prints
// one line per violation and "done N" at the end.
func rev2LockerMain() {
	dir, mark := os.Getenv(rev2Locker), os.Getenv("REV2H4_MARK")
	capN, _ := strconv.Atoi(os.Getenv("REV2H4_CAP"))
	nrepo, _ := strconv.Atoi(os.Getenv("REV2H4_REPOS"))
	ms, _ := strconv.Atoi(os.Getenv("REV2H4_MS"))
	fr := New(Options{LockDir: dir, Cap: capN})
	pid := os.Getpid()
	end := time.Now().Add(time.Duration(ms) * time.Millisecond)
	n := 0
	for time.Now().Before(end) {
		if rand.IntN(4) == 0 { // a crashed holder's file: pruned by some claim
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("lookup-%016x.lock", rand.Uint64())), nil, 0o600)
		}
		i := rand.IntN(nrepo)
		at := time.Now()
		lock, err := fr.claim(fmt.Sprintf("/rev2/repo%d/.git", i))
		if err != nil {
			time.Sleep(time.Duration(rand.IntN(3)) * time.Millisecond)
			continue
		}
		n++
		repoMark := filepath.Join(mark, fmt.Sprintf("repo-%d", i))
		heldMark := filepath.Join(mark, fmt.Sprintf("held-%d-%d", pid, i))
		f, err := os.OpenFile(repoMark, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Printf("DOUBLE repo%d: %v\n", i, err)
		} else {
			f.Close()
		}
		_ = os.WriteFile(heldMark, nil, 0o600)
		if held, _ := filepath.Glob(filepath.Join(mark, "held-*")); len(held) > capN {
			fmt.Printf("OVER %d held at cap %d\n", len(held), capN)
		}
		// Run until asked to stop (or a while), then exit slowly.
		hold := time.Now().Add(time.Duration(rand.IntN(40)) * time.Millisecond)
		for time.Now().Before(hold) && !stopAsked(lock, at) {
			time.Sleep(time.Millisecond)
		}
		time.Sleep(time.Duration(rand.IntN(5)) * time.Millisecond) // a slow exit, lock held
		_ = os.Remove(heldMark)
		if err == nil {
			_ = os.Remove(repoMark)
		}
		unlock(lock)
	}
	fmt.Printf("done %d\n", n)
}

// Promises 2 and 4 at the lock level, across five processes: claims,
// releases (unlink while held), prunes of crashed holders' files and stop
// requests interleave for 3 s. Never two holders of one repo, never more
// than the cap held.
func TestRev2H4LockStressProcesses(t *testing.T) {
	dir, mark := realTemp(t), realTemp(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const procs = 5
	outs := make([]strings.Builder, procs)
	var wg sync.WaitGroup
	for p := range procs {
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), rev2Locker+"="+dir, "REV2H4_MARK="+mark, "REV2H4_CAP=3",
			"REV2H4_REPOS=6", "REV2H4_MS=3000", "GORACE=atexit_sleep_ms=0")
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }) // only the pids started here
		wg.Add(1)
		go func() {
			defer wg.Done()
			sc := bufio.NewScanner(out)
			for sc.Scan() {
				outs[p].WriteString(sc.Text() + "\n")
			}
		}()
	}
	wg.Wait()
	claims := 0
	for p := range procs {
		for _, l := range strings.Split(strings.TrimSpace(outs[p].String()), "\n") {
			if n, ok := strings.CutPrefix(l, "done "); ok {
				c, _ := strconv.Atoi(n)
				claims += c
				continue
			}
			t.Errorf("process %d: %s", p, l)
		}
	}
	t.Logf("%d claims taken across %d processes", claims, procs)
	if claims < 50 {
		t.Errorf("only %d claims: the stress did not run", claims)
	}
}

// Promise 6: an editor set to index mode while its first question is on
// its way (routed, not yet counted as the handle's) keeps no gopls.
// SetMode(ModeIndex) drops the folders the handle has counted; the
// question then counts its folder for the handle (use) and starts gopls,
// which then stays, held by an editor in index mode, until Idle (15 min)
// or the editor closes.
func TestRev2H4IndexModeDuringFirstQuestion(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	for round := range 40 {
		h := fr.Handle(root, ModeGopls, nil)
		done := make(chan error, 1)
		go func() {
			_, err := h.Definition(context.Background(), atCall(root), snap)
			done <- err
		}()
		time.Sleep(time.Duration(rand.IntN(400)) * time.Microsecond)
		h.SetMode(ModeIndex)
		<-done
		time.Sleep(50 * time.Millisecond) // a drop in the background
		if alive(fk) != 0 {
			fr.mu.Lock()
			f := fr.folders[root]
			users := f.users
			fr.mu.Unlock()
			t.Fatalf("round %d: the editor is in index mode, no other editor exists, yet a gopls runs (folder users %d) until Idle", round, users)
		}
		h.Release()
		eventually(t, "no gopls between rounds", func() bool { return alive(fk) == 0 })
	}
}

// Promise 6, status: two editors of one worktree; the second goes to index
// mode and back while the first keeps gopls up with the worktree loaded.
// The second's status says "stopped" (gopls "not running") and never says
// ready again, though its questions are answered by that running gopls.
func TestRev2H4StatusAfterModeBackSharedGopls(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	h1 := fr.Handle(root, ModeGopls, nil)
	defer h1.Release()
	rec := &recorder{}
	h2 := fr.Handle(root, ModeGopls, rec.note)
	defer h2.Release()
	snap := snapOf(t, atCall(root).Path)
	if _, err := h1.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	rec.waitLast(t, StatusReady)
	h2.SetMode(ModeIndex)
	h2.SetMode(ModeGopls)
	if _, err := h2.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if len(fk.methods("start")) != 1 || alive(fk) != 1 {
		t.Fatalf("starts %d alive %d, want one gopls throughout", len(fk.methods("start")), alive(fk))
	}
	if s := h2.Status(); s != StatusReady {
		t.Errorf("status %q after a question answered by the running gopls that holds the worktree, want ready (sequence %v)", s, rec.seq())
	}
}

// Promise 6, stop-now: a question already waiting for the last gopls to be
// reaped (an idle or cap stop in progress) when the host presses stop-now.
// Stop-now cuts a start under way and leaves the status stopped until a
// new question; the waiting question is not new, yet it starts gopls
// right after the stop-now, which is then running against the host's
// order. (The reap is held open by the test through r.stopping.)
func TestRev2H4StopNowCutsQuestionWaitingOnReap(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	rec := &recorder{}
	h := fr.Handle(root, ModeGopls, rec.note)
	defer h.Release()
	snap := snapOf(t, atCall(root).Path)
	if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	fr.mu.Lock()
	r := fr.folders[root].r
	fr.mu.Unlock()
	h.StopNow()
	wait(t, fr.stop, "stopped")
	eventually(t, "the stopped gopls exits", func() bool { return alive(fk) == 0 })
	// A reap in progress (as after an idle stop of a slow-exiting gopls).
	gone := make(chan struct{})
	r.mu.Lock()
	r.stopping = gone
	r.mu.Unlock()
	res := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snap)
		res <- err
	}()
	eventually(t, "the question waits for the reap", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.inflight == 1
	})
	h.StopNow() // the host: stop gopls now
	r.mu.Lock()
	r.stopping = nil
	r.mu.Unlock()
	close(gone)
	err := <-res
	time.Sleep(200 * time.Millisecond)
	if n := alive(fk); n != 0 || err == nil {
		t.Errorf("after stop-now: %d gopls running, waiting question = %v (want none running, the question cut)", n, err)
	}
}

// Promise 4, clock: the holder's lock was taken at a wall time later than
// "now" (the clock stepped back, as at wake from sleep or an NTP step).
// At cap 1 a newcomer asks it to stop; the holder ignores the request as
// older than its lock; after 10 s the newcomer calls it deaf and asks no
// one else; it never gets gopls while the holder idles (Idle 1 h).
func TestRev2H4ClockStepBackStarvesCap(t *testing.T) {
	if testing.Short() {
		t.Log("runs ~13 s; kept in -short: it is the finding")
	}
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap, o.Idle = realTemp(t), 1, time.Hour
	a := newHooked(t, o)
	b := newHooked(t, o) // another process for the locks
	ra, rb := newRepo(t), newRepo(t)
	a.answer(t, atCall(ra))
	a.mu.Lock()
	r := a.folders[ra].r
	a.mu.Unlock()
	r.mu.Lock()
	r.lockAt = time.Now().Add(time.Minute) // taken 1 min "later": the wall clock stepped back since
	r.mu.Unlock()
	end := time.Now().Add(13 * time.Second)
	for {
		_, err := b.def(context.Background(), t, atCall(rb))
		if err == nil {
			return
		}
		if !isBusy(err) {
			t.Fatalf("newcomer: %v", err)
		}
		if time.Now().After(end) {
			t.Fatalf("newcomer refused for 13 s at cap 1 after a clock step: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// Promise 6, re-entrancy: the host's status callback presses stop-now on
// every "ready" and changes the mode; nothing deadlocks, every question
// returns, and gopls is gone at the end.
func TestRev2H4StopNowFromCallback(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	var h *Handle
	h = fr.Handle(root, ModeGopls, func(s Status) {
		if s == StatusReady {
			h.StopNow()
			h.SetMode(ModeGopls)
		}
	})
	defer h.Release()
	snap := snapOf(t, atCall(root).Path)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			_, _ = h.Definition(context.Background(), atCall(root), snap)
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("questions hung with stop-now in the callback")
	}
	eventually(t, "gopls gone after the last stop-now", func() bool { return alive(fk) == 0 })
}

// Promise 3 and no lost answer: idle drops (Idle 20 ms) race questions
// asked at random gaps around it. Every question is answered by gopls;
// an idle stop never cuts one.
func TestRev2H4IdleDropRacesQuestions(t *testing.T) {
	fk := newFake(t)
	fk.set("def.json", defJSON("/x", 1, 1))
	o := fk.options()
	o.Idle = 20 * time.Millisecond
	fr := newHooked(t, o)
	root, wt := newRepo(t), ""
	wt = linkedWorktree(t, root)
	var bad atomic.Int64
	var wg sync.WaitGroup
	for _, rt := range []string{root, wt} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h := fr.Handle(rt, ModeGopls, nil)
			defer h.Release()
			snap := snapOf(t, atCall(rt).Path)
			for range 60 {
				time.Sleep(time.Duration(rand.IntN(45)) * time.Millisecond)
				if _, err := h.Definition(context.Background(), atCall(rt), snap); err != nil {
					bad.Add(1)
					t.Logf("%s: %v", filepath.Base(rt), err)
				}
			}
		}()
	}
	wg.Wait()
	if n := bad.Load(); n > 0 {
		t.Errorf("%d of 120 questions lost to the idle drop", n)
	}
	if m := len(fk.methods("start")); m > 0 {
		t.Logf("%d starts", m)
	}
}

// Lifetimes: Sleep then New, 20 rounds, the slept editor's question still
// in flight (held in gopls) when the new one asks. One gopls at most; the
// live editor's folder stays loaded; every new editor's question answers.
func TestRev2H4SleepNewWithQuestionsInFlight(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Idle = realTemp(t), time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	most := watchAlive(fk)
	h := fr.Handle(root, ModeGopls, nil)
	if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	var pending []chan error
	for round := range 20 {
		fk.set("hold", "")
		res := make(chan error, 1)
		pending = append(pending, res)
		old := h
		go func() {
			_, err := old.Definition(context.Background(), atCall(root), snap)
			res <- err
		}()
		time.Sleep(5 * time.Millisecond)
		old.Release() // Sleep
		h = fr.Handle(root, ModeGopls, nil)
		fk.unset("hold")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := h.Definition(ctx, atCall(root), snap)
		cancel()
		if err != nil && !errors.Is(err, lookup.ErrRetry) {
			t.Fatalf("round %d: new editor's question: %v", round, err)
		}
	}
	for _, p := range pending {
		select {
		case <-p:
		case <-time.After(10 * time.Second):
			t.Fatal("a slept editor's question never returned")
		}
	}
	if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("last editor: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	fr.mu.Lock()
	f := fr.folders[root]
	fr.mu.Unlock()
	f.r.mu.Lock()
	in, cl := f.in, f.r.cl
	f.r.mu.Unlock()
	if !in || cl == nil {
		t.Errorf("the live editor's folder was dropped (in %v, gopls %v)", in, cl != nil)
	}
	if m := most(); m > 1 {
		t.Errorf("%d goplses at once for one repo", m)
	}
	h.Release()
}

// Lifetimes over weeks: each session is a new git worktree, editors come
// and go. Once every editor of a worktree is released and its gopls has
// gone, the front keeps no record of it (folder, repo, the dirty buffer
// texts it was fed); records of 30 slept worktrees stay forever, and the
// tick walks them all.
func TestRev2H4ReleasedWorktreesForgotten(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	for range 30 {
		root := newRepo(t)
		h := fr.Handle(root, ModeGopls, nil)
		if err := h.Open(atCall(root).Path, 1, srcA+"\n// unsaved\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
			t.Fatal(err)
		}
		h.Release()
	}
	idleOrphans(fr.Front) // gopls-keep: Release leaves the stop to the idle tick
	eventually(t, "every gopls gone", func() bool { return alive(fk) == 0 })
	time.Sleep(100 * time.Millisecond)
	fr.mu.Lock()
	nf, nr, ov := len(fr.folders), len(fr.repos), 0
	for _, f := range fr.folders {
		ov += len(f.ov)
	}
	fr.mu.Unlock()
	if nf+nr > 0 {
		t.Errorf("after 30 released worktrees: %d folder and %d repo records kept, holding %d unsaved buffer texts", nf, nr, ov)
	}
}
