package front

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// The restart guard (DECISIONS "A gopls that crashes again and again"):
// the first crash restarts at once; from the second with no answer between,
// gopls questions hear "crashed" for failBackoff, doubling to 64 times.
// Time is only ever asserted as a lower bound (a start never comes before
// its wait), which load cannot break; bounds from above are counts. A check
// that something holds during a wait is made only while the wait lasts by
// the clock (load skips it, never fails it); those tests are in
// scripts/check.serial so that alone they are made.

// shortBackoff sets failBackoff for one test; call it before newHooked so it
// is put back after the front's Shutdown.
func shortBackoff(t *testing.T, d time.Duration) {
	t.Helper()
	was := failBackoff
	failBackoff = d
	t.Cleanup(func() { failBackoff = was })
}

// rgRig is one front, one editor on one repo, with a fake gopls.
type rgRig struct {
	t    *testing.T
	fk   *fake
	fr   *hooked
	root string
	h    *Handle
	rec  *recorder
}

func newRG(t *testing.T) *rgRig {
	g := &rgRig{t: t, fk: newFake(t), root: newRepo(t), rec: &recorder{}}
	g.fr = newHooked(t, g.fk.options())
	g.h = g.fr.Handle(g.root, ModeGopls, g.rec.note)
	if err := g.ask(g.h); err != nil {
		t.Fatalf("the first question: %v", err)
	}
	return g
}

func (g *rgRig) ask(h *Handle) error {
	_, err := h.Definition(context.Background(), atCall(g.root), snapOf(g.t, atCall(g.root).Path))
	return err
}

func (g *rgRig) starts() int { return len(g.fk.methods("start")) }

// crashAsk asks with the fake set to exit at the question: the gopls it
// reaches (the running one, or one this question starts) crashes.
func (g *rgRig) crashAsk() error {
	g.fk.set("crash", "")
	err := g.ask(g.h)
	_ = os.Remove(filepath.Join(g.fk.dir, "crash")) // a question that reached no gopls leaves it
	return err
}

func isCrashed(err error) bool {
	var re *lookup.RetryError
	return errors.As(err, &re) && re.Reason == "crashed"
}

func (g *rgRig) repo() *repo {
	g.fr.mu.Lock()
	defer g.fr.mu.Unlock()
	return g.fr.folders[g.root].r
}

func (g *rgRig) crashes() (n int, at time.Time) {
	r := g.repo()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.crashes, r.crashedAt
}

// The waits: none after the first crash, then failBackoff doubled for each
// further crash, capped at 64 times (3 s to 192 s); no overflow however
// many crashes come.
func TestRestartGuardWaitsDoubleToTheCap(t *testing.T) {
	want := []time.Duration{0, 0, 3 * time.Second, 6 * time.Second, 12 * time.Second, 24 * time.Second, 48 * time.Second, 96 * time.Second, 192 * time.Second, 192 * time.Second, 192 * time.Second}
	for n, w := range want {
		if got := (&repo{crashes: n}).crashWait(); got != w {
			t.Errorf("crashWait after %d crashes = %v, want %v", n, got, w)
		}
	}
	for _, n := range []int{64, 65, 1000, math.MaxInt32, math.MaxInt - 1, math.MaxInt} {
		if got := (&repo{crashes: n}).crashWait(); got != 192*time.Second {
			t.Errorf("crashWait after %d crashes = %v, want 192s", n, got)
		}
	}
}

// A gopls that dies at every question, asked every 10 ms for 3 s: on
// editor without the guard every question starts one (measured through
// lookup/serve: 19 starts in 20 s at one click a second); with it, the
// first crash restarts at once and each later start waits failBackoff
// (100 ms here), doubling: about 6 in 3 s. No start comes before its wait.
func TestRestartGuardEveryStartBounded(t *testing.T) {
	shortBackoff(t, 100*time.Millisecond)
	g := newRG(t)
	window := 3 * time.Second
	var at []time.Time // the crash of each gopls started (after its start)
	t0 := time.Now()
	for time.Since(t0) < window {
		n := g.starts()
		if err := g.crashAsk(); !isCrashed(err) {
			t.Fatalf("a question to a gopls that dies at it: %v, want RetryError crashed", err)
		}
		if g.starts() > n {
			_, c := g.crashes()
			at = append(at, c)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("%d gopls starts in %v after the first crash", len(at), window)
	// Crash 1 hit the warm gopls; at[0] is the crash of the restart at
	// once (the second); start k+1 waited failBackoff<<(k-1) after at[k-1],
	// and its crash at[k] came after it.
	if len(at) == 0 {
		t.Fatal("no restart after the first crash")
	}
	if len(at) > 8 {
		t.Errorf("%d gopls starts in %v, want at most 8 (100 ms doubling from the second crash)", len(at), window)
	}
	for k := 1; k < len(at); k++ {
		w := failBackoff << min(k-1, 6)
		if gap := at[k].Sub(at[k-1]); gap < w {
			t.Errorf("gopls %d crashed %v after gopls %d did: started before its wait %v", k+1, gap, k, w)
			break // the first is enough
		}
	}
}

// The first crash restarts at once: the next question gets a fresh gopls's
// answer, never "crashed". (Not red on editor: editor restarts at every
// crash; this holds the guard to the promise's first half.)
func TestRestartGuardFirstCrashRestartsAtOnce(t *testing.T) {
	shortBackoff(t, 30*time.Second) // a wait would be seen
	g := newRG(t)
	if err := g.crashAsk(); !isCrashed(err) {
		t.Fatalf("crash: %v", err)
	}
	if err := g.ask(g.h); err != nil {
		t.Fatalf("the question after one crash: %v, want a fresh gopls's answer", err)
	}
	if n := g.starts(); n != 2 {
		t.Fatalf("%d starts, want 2", n)
	}
}

// An answer between two crashes resets the count: crash, answer, crash,
// three times over, and each next question starts at once. (Not red on
// editor, as above: it holds the reset.)
func TestRestartGuardAnswerResets(t *testing.T) {
	shortBackoff(t, 30*time.Second)
	g := newRG(t)
	for i := range 3 {
		if err := g.crashAsk(); !isCrashed(err) {
			t.Fatalf("crash %d: %v", i+1, err)
		}
		if err := g.ask(g.h); err != nil {
			t.Fatalf("the question after crash %d (an answer before it): %v, want an answer at once", i+1, err)
		}
	}
	if n := g.starts(); n != 4 {
		t.Fatalf("%d starts, want 4", n)
	}
}

// During the wait: Definition and References hear "crashed", an as-is
// question and a hover "gopls crashed", the status stays "crashed", a
// second editor on the same folder hears the same, and nothing starts;
// several questions as the wait ends start exactly one gopls.
func TestRestartGuardDuringTheWait(t *testing.T) {
	shortBackoff(t, 2*time.Second)
	g := newRG(t)
	h2 := g.fr.Handle(g.root, ModeGopls, nil) // a second editor on the folder
	if err := g.crashAsk(); !isCrashed(err) {
		t.Fatalf("crash 1: %v", err)
	}
	if err := g.crashAsk(); !isCrashed(err) { // restarted at once; crashes at its question
		t.Fatalf("crash 2: %v", err)
	}
	g.rec.waitLast(t, StatusFailed)
	n, at := g.crashes()
	before := g.starts()
	snap := snapOf(t, atCall(g.root).Path)
	ctx := context.Background()
	asIsCrashed := func(err error) bool {
		var na *lookup.NotAsIs
		return errors.As(err, &na) && na.Why == "gopls crashed"
	}
	made, skipped := 0, 0
	during := func(ok bool, f string, a ...any) { // checked only while the wait lasts by the clock
		t.Helper()
		switch {
		case time.Since(at) >= failBackoff:
			skipped++
			t.Logf("past the wait (load), not checked: "+f, a...)
		case !ok:
			made++
			t.Errorf(f, a...)
		default:
			made++
		}
	}
	for _, h := range []*Handle{g.h, h2} {
		_, err := h.Definition(ctx, atCall(g.root), snap)
		during(isCrashed(err), "Definition during the wait: %v, want RetryError crashed", err)
		_, err = h.References(ctx, atCall(g.root), snap)
		during(isCrashed(err), "References during the wait: %v, want RetryError crashed", err)
		_, err = h.DefinitionAsIs(ctx, atCall(g.root), snap)
		during(asIsCrashed(err), "DefinitionAsIs during the wait: %v, want NotAsIs gopls crashed", err)
		_, err = h.Hover(ctx, atCall(g.root), snap)
		during(asIsCrashed(err), "Hover during the wait: %v, want NotAsIs gopls crashed", err)
	}
	if n != 2 {
		t.Errorf("crashes = %d, want 2", n)
	}
	during(g.h.Status() == StatusFailed, "status during the wait %q, want %q", g.h.Status(), StatusFailed)
	during(g.starts() == before, "%d gopls started during the wait", g.starts()-before)
	if made == 0 {
		t.Fatalf("all %d checks during the wait skipped: the wait (%v) was over before the first", skipped, failBackoff)
	}
	time.Sleep(time.Until(at.Add(failBackoff)))
	res := make(chan error, 5)
	for range 5 {
		go func() { res <- g.ask(g.h) }()
	}
	for range 5 {
		if err := <-res; err != nil {
			t.Errorf("a question after the wait: %v, want an answer", err)
		}
	}
	if got := g.starts(); got != before+1 {
		t.Errorf("%d starts for five questions after the wait, want 1", got-before)
	}
	if n, _ := g.crashes(); n != 0 {
		t.Errorf("crashes after an answer = %d, want 0", n)
	}
}

// What is not a crash is not counted: a stop-now, a mode change's drop, an
// idle stop, the cap's and the memory cap's stops, and a failed start
// (whose own wait stays failBackoff, not doubled). One crash is counted
// first; after each, the count is still one (the next crash restarts at
// once).
func TestRestartGuardNotACrashNotCounted(t *testing.T) {
	stops := map[string]func(g *rgRig){
		"stop-now": func(g *rgRig) { g.h.StopNow(); wait(g.t, g.fr.stop, "stopped") },
		"mode change": func(g *rgRig) {
			g.h.SetMode(ModeIndex)
			wait(g.t, g.fr.stop, "stopped")
			g.h.SetMode(ModeGopls)
		},
		"idle":   func(g *rgRig) { g.direct(StatusIdle) },
		"cap":    func(g *rgRig) { g.direct(StatusCap) },
		"memory": func(g *rgRig) { g.direct(StatusMemory) },
	}
	for name, stop := range stops {
		t.Run(name, func(t *testing.T) {
			shortBackoff(t, 30*time.Second)
			g := newRG(t)
			g.oneCrashRunning()
			r := g.repo()
			_, at := g.crashes()
			stop(g)
			var n int
			var at2 time.Time
			withLock(&r.mu, func() { n, at2 = r.crashes, r.crashedAt })
			if n != 1 || !at2.Equal(at) {
				t.Fatalf("after a %s: crashes = %d (at moved %v), want 1, unmoved", name, n, at2.Sub(at))
			}
			if err := g.crashAsk(); !isCrashed(err) { // the second crash
				t.Fatalf("crash: %v", err)
			}
			want := 2
			if g.repo() != r { // the only editor left gopls mode: the repo was forgotten, its count with it
				want = 1
			}
			if n, _ := g.crashes(); n != want {
				t.Fatalf("crashes = %d, want %d", n, want)
			}
		})
	}
	t.Run("failed start", func(t *testing.T) {
		shortBackoff(t, 300*time.Millisecond)
		g := newRG(t)
		if err := g.crashAsk(); !isCrashed(err) {
			t.Fatalf("crash: %v", err)
		}
		_, at := g.crashes()
		r := g.repo()
		for i := range 3 { // three failed starts in a row: each waits failBackoff, never longer
			g.fk.set("failinit", "")
			before := g.starts()
			if err := g.ask(g.h); !isCrashed(err) || g.starts() != before+1 {
				t.Fatalf("failed start %d: %v, %d starts, want crashed from one start", i+1, err, g.starts()-before)
			}
			if n, at2 := g.crashes(); n != 1 || !at2.Equal(at) {
				t.Fatalf("after failed start %d: crashes = %d, want 1, unmoved", i+1, n)
			}
			var failedAt time.Time
			withLock(&r.mu, func() { failedAt = r.failedAt })
			err := g.ask(g.h)
			if time.Since(failedAt) < failBackoff && (!isCrashed(err) || g.starts() != before+1) {
				t.Fatalf("within failBackoff of failed start %d: %v, %d starts, want crashed and none", i+1, err, g.starts()-before-1)
			}
			withLock(&r.mu, func() { failedAt = r.failedAt }) // a load-late ask may have failed a start again
			time.Sleep(time.Until(failedAt.Add(failBackoff)))
		}
		g.fk.unset("failinit")
		before := g.starts()
		if err := g.ask(g.h); err != nil || g.starts() != before+1 {
			t.Fatalf("after failBackoff (not doubled): %v, %d starts, want an answer from one start", err, g.starts()-before)
		}
	})
}

// oneCrashRunning: one crash counted, a gopls running again; the answer
// that would reset the count is undone, so a running gopls with a count of
// one is what each stop meets.
func (g *rgRig) oneCrashRunning() {
	g.t.Helper()
	if err := g.crashAsk(); !isCrashed(err) {
		g.t.Fatalf("crash: %v", err)
	}
	wait(g.t, g.fr.stop, "crashed") // its reap: each stop's own is waited for next
	_, at := g.crashes()
	if err := g.ask(g.h); err != nil { // restarts; its answer resets
		g.t.Fatalf("restart: %v", err)
	}
	r := g.repo()
	withLock(&r.mu, func() { r.crashes, r.crashedAt = 1, at })
}

// direct stops the running gopls as the tick does for why (idle, the cap's
// stop request, the memory cap: the footprint is macOS's only).
func (g *rgRig) direct(why Status) {
	g.t.Helper()
	r := g.repo()
	running := false
	withLock(&r.mu, func() { running = r.cl != nil })
	if !running {
		g.t.Fatal("no gopls running")
	}
	g.fr.stopRepo(r, nil, why, nil)
	wait(g.t, g.fr.stop, reason(why))
}
