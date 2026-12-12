package front

// h4: gopls lifecycle and limits. Each test states the promise it attacks.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

const helperEnv = "FRONT_HELPER" // the lock dir; the process is another editor

// helperMain is another editor process: a Front on FRONT_HELPER's lock
// dir, its fake gopls scripted by FRONT_HELPER_FAKE, capped at
// FRONT_HELPER_CAP. Each stdin line "ask ROOT" asks Definition there and
// prints "ok" or the error; at EOF it exits without shutting down.
func helperMain() {
	exe, _ := os.Executable()
	capN, _ := strconv.Atoi(os.Getenv("FRONT_HELPER_CAP"))
	env := append(os.Environ(), fakeEnv+"="+os.Getenv("FRONT_HELPER_FAKE"), "GORACE=atexit_sleep_ms=0")
	fr := New(Options{Binary: exe, Env: env, LockDir: os.Getenv(helperEnv), Cap: capN, Idle: time.Hour})
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		root, _ := strings.CutPrefix(sc.Text(), "ask ")
		at := atCall(root)
		snap, err := snapshot(at.Path)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, err = fr.Definition(ctx, at, snap)
			cancel()
		}
		if err != nil {
			fmt.Println("err", err)
		} else {
			fmt.Println("ok")
		}
	}
}

// helper is a running helperMain.
type helper struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Scanner
}

func startHelper(t *testing.T, lockDir string, fk *fake, capN int) *helper {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), helperEnv+"="+lockDir, "FRONT_HELPER_FAKE="+fk.dir, "FRONT_HELPER_CAP="+strconv.Itoa(capN), "GORACE=atexit_sleep_ms=0")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h := &helper{cmd: cmd, in: in, out: bufio.NewScanner(out)}
	t.Cleanup(func() { // only the pid this test started
		in.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return h
}

func (h *helper) ask(t *testing.T, root string) string {
	t.Helper()
	fmt.Fprintf(h.in, "ask %s\n", root)
	if !h.out.Scan() {
		t.Fatalf("helper gone: %v", h.out.Err())
	}
	return h.out.Text()
}

// alive counts the fake goplses logged as started that still run.
func alive(fk *fake) int {
	n := 0
	for _, r := range fk.methods("start") {
		if syscall.Kill(r.PID, 0) == nil {
			n++
		}
	}
	return n
}

// watchAlive samples alive every millisecond until the returned func is
// called, which returns the most seen at once.
func watchAlive(fk *fake) func() int {
	var most atomic.Int64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if n := int64(alive(fk)); n > most.Load() {
				most.Store(n)
			}
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	return func() int { close(stop); <-done; return int(most.Load()) }
}

// eventually polls cond for up to 10 s.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("not in 10 s: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func isBusy(err error) bool { return statusOf(err) == StatusCap }

// recorder collects a handle's statuses.
type recorder struct {
	mu  sync.Mutex
	got []Status
}

func (r *recorder) note(s Status) { r.mu.Lock(); r.got = append(r.got, s); r.mu.Unlock() }

func (r *recorder) seq() []Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Status(nil), r.got...)
}

func (r *recorder) waitLast(t *testing.T, want Status) {
	t.Helper()
	eventually(t, "status "+string(want), func() bool {
		s := r.seq()
		return len(s) > 0 && s[len(s)-1] == want
	})
}

// Promise 4, one process: four repos asked in turn at K=3. Never more than
// three run; the fourth's first question is refused for the cap (index
// answers, "stopped: cap"), the least recently asked one is stopped, and a
// later question gets gopls.
func TestH4CapLRUInProcess(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 3
	h := newHooked(t, o)
	repos := []string{newRepo(t), newRepo(t), newRepo(t), newRepo(t)}
	most := watchAlive(fk)
	for _, r := range repos[:3] {
		h.answer(t, atCall(r))
	}
	h.answer(t, atCall(repos[1])) // repos[0] is now the least recently asked
	h.answer(t, atCall(repos[2]))
	_, err := h.def(context.Background(), t, atCall(repos[3]))
	if !isBusy(err) || !errors.Is(err, lookup.ErrRetry) {
		t.Fatalf("fourth repo = %v, want the cap's RetryError", err)
	}
	wait(t, h.stop, "stopped: cap")
	h.answer(t, atCall(repos[3]))
	if n := len(fk.methods("start")); n != 4 {
		t.Fatalf("%d starts, want 4", n)
	}
	h.mu.Lock()
	r0 := h.repos[mustCommon(t, repos[0])]
	h.mu.Unlock()
	r0.mu.Lock()
	gone := r0.cl == nil
	r0.mu.Unlock()
	if !gone {
		t.Fatal("the least recently asked repo still runs")
	}
	if m := most(); m > 3 {
		t.Fatalf("%d gopls at once, cap 3", m)
	}
}

func mustCommon(t *testing.T, root string) string {
	t.Helper()
	s := snapOf(t, filepath.Join(root, "a.go"))
	return s.ID.Common
}

// Promise 4, two processes: this process runs two, a helper process two
// more at K=3; the helper's second is refused and this process's least
// recently asked one stops for it, within a tick.
func TestH4CapAcrossProcesses(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 3
	h := newHooked(t, o)
	repos := []string{newRepo(t), newRepo(t), newRepo(t), newRepo(t)}
	most := watchAlive(fk)
	h.answer(t, atCall(repos[0]))
	h.answer(t, atCall(repos[1]))
	h.answer(t, atCall(repos[0])) // repos[1] is the LRU here
	other := startHelper(t, o.LockDir, fk, 3)
	if got := other.ask(t, repos[2]); got != "ok" {
		t.Fatalf("helper's first repo: %s", got)
	}
	if got := other.ask(t, repos[3]); !strings.Contains(got, busyReason) {
		t.Fatalf("helper's second repo = %q, want refused for the cap", got)
	}
	wait(t, h.stop, "stopped: cap")
	eventually(t, "the helper gets gopls", func() bool { return other.ask(t, repos[3]) == "ok" })
	if m := most(); m > 3 {
		t.Fatalf("%d gopls at once across two processes, cap 3", m)
	}
	h.answer(t, atCall(repos[0])) // still running here
}

// Promise 4: a holder killed with SIGKILL frees its slot (the kernel drops
// its flock); stale lock and stop files of dead holders count for nothing.
func TestH4KilledHolderFreesSlot(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 1
	for i := range 3 { // dead holders' leftovers
		p := filepath.Join(o.LockDir, fmt.Sprintf("lookup-%016x.lock", i))
		write(t, p, "1 gone\n")
		write(t, stopName(p), "")
	}
	a, b := newRepo(t), newRepo(t)
	other := startHelper(t, o.LockDir, fk, 1)
	if got := other.ask(t, a); got != "ok" {
		t.Fatalf("helper: %s", got)
	}
	h := newHooked(t, o)
	_, err := h.def(context.Background(), t, atCall(b))
	if !isBusy(err) {
		t.Fatalf("second process at cap 1 = %v, want refused", err)
	}
	if err := other.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = other.cmd.Wait()
	eventually(t, "the slot frees after kill -9", func() bool {
		_, err := h.def(context.Background(), t, atCall(b))
		return err == nil
	})
	eventually(t, "the killed holder's gopls exits (stdin EOF)", func() bool { return alive(fk) == 1 })
}

// Promise 2: two editors (handles) on two worktrees of one repo in one
// process share one gopls, one folder each. One releases: its folder is
// removed, the other is untouched; both release: gopls exits.
func TestH4TwoEditorsOneRepo(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	fr := newHooked(t, o)
	main := newRepo(t)
	wt := linkedWorktree(t, main)
	h1, h2 := fr.Handle(main, ModeGopls, nil), fr.Handle(wt, ModeGopls, nil)
	for _, c := range []struct {
		h    *Handle
		root string
	}{{h1, main}, {h2, wt}} {
		if _, err := c.h.Definition(context.Background(), atCall(c.root), snapOf(t, atCall(c.root).Path)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls for one repo, want 1", n)
	}
	h1.Release()
	idleOrphans(fr.Front) // gopls-keep: Release leaves the drop to the idle tick
	eventually(t, "main's folder removed", func() bool { return removed(fk, main) })
	if removed(fk, wt) || alive(fk) != 1 {
		t.Fatal("the other editor's folder or gopls went too")
	}
	if _, err := h2.Definition(context.Background(), atCall(wt), snapOf(t, atCall(wt).Path)); err != nil {
		t.Fatal(err)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d starts after one editor closed, want 1", n)
	}
	h2.Release()
	idleOrphans(fr.Front) // gopls-keep
	wait(t, fr.stop, "idle")
	eventually(t, "gopls exits", func() bool { return alive(fk) == 0 })
	if Shared(Options{LockDir: o.LockDir}) != Shared(Options{LockDir: o.LockDir}) {
		t.Fatal("two editors of one process get two fronts")
	}
}

// removed: a didChangeWorkspaceFolders removed root.
func removed(fk *fake, root string) bool {
	for _, r := range fk.methods("workspace/didChangeWorkspaceFolders") {
		if hasFolder(r, "removed", root) { // whole URI: a base name such as "003" may sit in another root's path
			return true
		}
	}
	return false
}

// Promise 3: a worktree idle for Idle is dropped while another is busy;
// the process exits when its last folder goes.
func TestH4IdleFolderDrop(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour // idleness is set below, not waited for: no question's time matters
	h := newHooked(t, o)
	main := newRepo(t)
	wt := linkedWorktree(t, main)
	h.answer(t, atCall(main))
	h.answer(t, atCall(wt))
	idle := func(root string) { // as if its last question were two Idles ago
		h.mu.Lock()
		f := h.folders[root]
		h.mu.Unlock()
		f.r.mu.Lock()
		f.lastAsked = time.Now().Add(-2 * o.Idle)
		f.r.mu.Unlock()
	}
	idle(main)
	eventually(t, "main dropped at a tick", func() bool { return removed(fk, main) })
	h.answer(t, atCall(wt)) // wt busy all along
	if removed(fk, wt) || alive(fk) != 1 {
		t.Fatalf("after main idled: wt removed %v, %d alive", removed(fk, wt), alive(fk))
	}
	idle(wt)
	wait(t, h.stop, "idle")
	eventually(t, "gopls exits", func() bool { return alive(fk) == 0 })
}

// Promise 3 at the edge: questions arriving as the folder is dropped and
// gopls exits. Every one is answered, never two goplses at once.
func TestH4QuestionAtTheDrop(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = 5 * time.Millisecond
	h := newHooked(t, o)
	root := newRepo(t)
	fk.set("slowexit", "") // a stopping gopls lingers: a new start would overlap it
	most := watchAlive(fk)
	for i := range 60 {
		if _, err := h.def(context.Background(), t, atCall(root)); err != nil {
			t.Fatalf("question %d: %v", i, err)
		}
		time.Sleep(time.Duration(i%8) * time.Millisecond)
	}
	if m := most(); m > 1 {
		t.Fatalf("%d goplses at once for one repo", m)
	}
	if n := len(fk.methods("start")); n < 2 {
		t.Fatalf("%d starts: the drop was never hit", n)
	}
}

// Promise 6: mode at runtime off → gopls → index → off; status sent once
// per change, in order; index and off never start gopls; leaving gopls
// drops the worktree and its gopls.
func TestH4ModesAndStatus(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	rec := &recorder{}
	h := fr.Handle(root, ModeOff, rec.note)
	ask := func() error {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		return err
	}
	if err := ask(); !errors.Is(err, lookup.ErrIndexOnly) {
		t.Fatalf("off: %v", err)
	}
	h.SetMode(ModeGopls)
	if err := ask(); err != nil {
		t.Fatal(err)
	}
	h.SetMode(ModeIndex)
	wait(t, fr.stop, "stopped")
	if err := ask(); !errors.Is(err, lookup.ErrIndexOnly) {
		t.Fatalf("index: %v", err)
	}
	h.SetMode(ModeOff)
	h.SetMode(ModeOff)
	rec.waitLast(t, StatusOff)
	time.Sleep(20 * time.Millisecond)
	want := []Status{StatusOff, StatusStopped, StatusStarting, StatusLoading, StatusReady, StatusOff} // gopls-keep: loading from the add to the first answer
	if got := rec.seq(); !slicesEqual(got, want) {
		t.Fatalf("statuses %q, want %q", got, want)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d starts, want 1 (only in gopls mode)", n)
	}
}

func slicesEqual(a, b []Status) bool {
	return len(a) == len(b) && strings.Join(toStrings(a), "|") == strings.Join(toStrings(b), "|")
}

func toStrings(s []Status) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = string(v)
	}
	return out
}

// Promise 6: stop-now during the start cuts it; the waiting question gets
// index answers; nothing runs; a later question starts gopls.
func TestH4StopNowWhileStarting(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	rec := &recorder{}
	h := fr.Handle(root, ModeGopls, rec.note)
	fk.set("holdinit", "")
	res := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		res <- err
	}()
	rec.waitLast(t, StatusStarting)
	eventually(t, "gopls spawned", func() bool { return alive(fk) == 1 })
	h.StopNow()
	err := <-res
	if !errors.Is(err, lookup.ErrRetry) {
		t.Fatalf("question cut by stop-now = %v", err)
	}
	rec.waitLast(t, StatusStopped)
	eventually(t, "the cut gopls exits", func() bool { return alive(fk) == 0 })
	fk.unset("holdinit")
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
		t.Fatal(err)
	}
	rec.waitLast(t, StatusReady)
}

// Promise 6: the status callback may block or call the handle back; the
// front never waits for it.
func TestH4StatusCallbackCannotBlock(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	gate := make(chan struct{})
	defer close(gate)
	var h *Handle
	var calls atomic.Int32
	h = fr.Handle(root, ModeGopls, func(s Status) {
		calls.Add(1)
		_ = h.Status()
		h.SetMode(ModeGopls)
		<-gate
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 3 {
			_, _ = h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
			h.StopNow()
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("questions blocked behind a status callback")
	}
	if calls.Load() != 1 {
		t.Fatalf("%d callbacks running, want 1 (one sender)", calls.Load())
	}
}

// Promise 6 and the failure rows: gopls that fails at start, and one that
// crashes under a question, say failed; questions get index answers; no
// start happens without a question.
func TestH4FailedNoLoop(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	rec := &recorder{}
	h := fr.Handle(root, ModeGopls, rec.note)
	ask := func() error {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		return err
	}
	fk.set("failinit", "")
	if err := ask(); !errors.Is(err, lookup.ErrRetry) {
		t.Fatalf("failed start = %v", err)
	}
	rec.waitLast(t, StatusFailed)
	time.Sleep(300 * time.Millisecond)
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d starts with one question, want 1", n)
	}
	fk.unset("failinit")
	if err := ask(); err != nil && !errors.Is(err, lookup.ErrRetry) {
		t.Fatal(err)
	}
	eventually(t, "a later question gets gopls", func() bool { return ask() == nil })
	fk.set("crash", "")
	if err := ask(); !errors.Is(err, lookup.ErrRetry) {
		t.Fatalf("crash under a question = %v", err)
	}
	rec.waitLast(t, StatusFailed)
	n := len(fk.methods("start"))
	time.Sleep(300 * time.Millisecond)
	if m := len(fk.methods("start")); m != n {
		t.Fatalf("restarted without a question: %d → %d starts", n, m)
	}
}

// Promise 1: overlays for 200 tabs (a restored session) start nothing.
func TestH4ManyTabsStartNothing(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	n := 200
	if testing.Short() {
		n = 50 // 200 is the full tier's: ~30 s under -race
	}
	for i := range n {
		p := filepath.Join(root, fmt.Sprintf("f%03d.go", i))
		write(t, p, "package a\n")
		if err := h.Open(p, int64(i+1), "package a\n// edited\n"); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if got := fk.log(); len(got) != 0 {
		t.Fatalf("gopls started by opening tabs: %d records", len(got))
	}
}

// Promise 5: over the memory limit gopls is stopped with no question in
// flight; the next question restarts it, and that one is not stopped
// again for memory (no restart loop).
func TestH4MemoryLimit(t *testing.T) {
	if _, ok := footprint(os.Getpid()); !ok {
		t.Skip("no footprint on this OS")
	}
	fk := newFake(t)
	o := fk.options()
	o.MemLimit = 1
	fr := newHooked(t, o)
	fr.memEvery = 10 * time.Millisecond
	root := newRepo(t)
	fr.answer(t, atCall(root))
	wait(t, fr.stop, "stopped: memory")
	fr.answer(t, atCall(root))
	time.Sleep(100 * time.Millisecond)
	if n := len(fk.methods("start")); n != 2 || alive(fk) != 1 {
		t.Fatalf("%d starts, %d alive: want 2 and 1", n, alive(fk))
	}
}

// Standard axes: spaces and non-ASCII in the repo path; a worktree deleted
// while it is a live folder is dropped at idle without harm; no go.mod
// starts nothing.
func TestH4Axes(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Idle = realTemp(t), time.Hour // no idle drop while both are asked, however slow
	h := newHooked(t, o)
	most := watchAlive(fk)
	base := filepath.Join(realTemp(t), "dé jà vu")
	main := filepath.Join(base, "répo x")
	write(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(main, "go.mod"), "module example.com/a\n\ngo 1.21\n")
	write(t, filepath.Join(main, "a.go"), srcA)
	wt := linkedWorktree(t, main)
	h.answer(t, atCall(main))
	h.answer(t, atCall(wt))
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	h.setLimits(Options{Idle: time.Millisecond}) // now both are idle: the next tick drops them
	wait(t, h.stop, "idle")
	eventually(t, "gopls exits", func() bool { return alive(fk) == 0 })
	bare := realTemp(t)
	write(t, filepath.Join(bare, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(bare, "a.go"), srcA)
	if _, err := h.Definition(context.Background(), atCall(bare), snapOf(t, atCall(bare).Path)); !errors.Is(err, lookup.ErrNoFolder) {
		t.Fatalf("no go.mod = %v", err)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d starts, want 1", n)
	}
	if m := most(); m > 1 {
		t.Fatalf("%d goplses at once", m)
	}
}

// Promise 7: a gopls this code did not start (no lock) is never counted,
// asked or signalled, whatever the cap does.
func TestH4ForeignGoplsUntouched(t *testing.T) {
	foreign := exec.Command("sleep", "30")
	if err := foreign.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = foreign.Process.Kill(); _ = foreign.Wait() })
	fk := newFake(t)
	o := fk.options()
	o.LockDir, o.Cap = realTemp(t), 1
	h := newHooked(t, o)
	a, b := newRepo(t), newRepo(t)
	h.answer(t, atCall(a))
	eventually(t, "b gets gopls", func() bool { _, err := h.def(context.Background(), t, atCall(b)); return err == nil })
	if syscall.Kill(foreign.Process.Pid, 0) != nil {
		t.Fatal("a process this code did not start was signalled")
	}
}

// snapshot is snapOf without a testing.T (the helper process).
func snapshot(p string) (*workspace.Snapshot, error) {
	ws, err := workspace.Open(context.Background(), filepath.Dir(p))
	if err != nil {
		return nil, err
	}
	return ws.Refresh(context.Background())
}

// Promise 7 / 3: the editor closes while the gopls its question started is
// still starting (the question gave up first): that gopls goes when the
// start ends, not after Idle.
func TestH4CloseDuringStart(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	fk.set("holdinit", "")
	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan error, 1)
	go func() {
		_, err := h.Definition(ctx, atCall(root), snapOf(t, atCall(root).Path))
		res <- err
	}()
	eventually(t, "gopls spawned", func() bool { return alive(fk) == 1 })
	cancel() // the question gives up (its budget)
	if err := <-res; !errors.Is(err, context.Canceled) {
		t.Fatalf("question = %v", err)
	}
	h.Release()
	fk.unset("holdinit")
	wait(t, fr.stop, "stopped")
	eventually(t, "gopls exits", func() bool { return alive(fk) == 0 })
}
