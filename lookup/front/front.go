// Package front is the server-side gopls supervisor of note 16 §12 ("the
// front"): the lookup.Answerer for Go Definition and References. Only the
// front starts gopls (R49(1)): lazily per repository on the first Go query,
// one stock gopls per repository holding every worktree queried so far as a
// folder (R53), shut down after an idle time. Answers are returned as
// computed (R49(2)); before each query gopls is told of the Go files that
// changed in the caller's index snapshot (R49b). It speaks to gopls only
// through lookup/goplsclient. See DECISIONS.md.
package front

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/gocmd"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// Options configures a Front.
type Options struct {
	Binary string        // gopls; "" = exec.LookPath("gopls"), else $(go env GOPATH)/bin/gopls; none → ErrOff
	Idle   time.Duration // a worktree with no query this long is dropped as a folder; 0 = DefaultIdle
	Env    []string      // environment for gopls and go env; nil = this process's
	Off    bool          // Go lookups turned off: every query is ErrOff

	// R49a: one gopls per repo across editors. With LockDir set, gopls
	// runs only while this front holds an flock on
	// LockDir/lookup-<hash of the repo>.lock (written "pid Owner");
	// otherwise queries are lookup.ErrElsewhere.
	LockDir string
	Owner   string // this editor's wire address

	// Cap is the most gopls processes started by fronts sharing LockDir,
	// across processes (slots.go); 0 = DefaultCap, < 0 = none. Without a
	// LockDir there is no cap.
	Cap int
	// MemLimit, if > 0, stops a gopls whose footprint passes it (checked
	// every 5 s, only with no query in flight); the next query restarts it
	// warm. macOS only (phys_footprint); elsewhere it does nothing.
	MemLimit uint64
}

// DefaultIdle is the idle time when Options.Idle is 0; DefaultCap the cap
// when Options.Cap is 0.
const (
	DefaultIdle = 15 * time.Minute
	DefaultCap  = 3
)

var _ lookup.Answerer = (*Front)(nil)

// Front supervises one gopls per repository. Its methods are safe for
// concurrent use.
type Front struct {
	o        Options
	ctx      context.Context // cancelled by Shutdown: background loads stop
	cancel   context.CancelFunc
	wg       sync.WaitGroup // background goroutines
	kick     chan struct{}  // a tick now (an eviction asked of this front)
	memEvery time.Duration  // footprint check period (5 s; tests shorten it)

	onStop func(common, reason string) // test hook, set before first use
	// onRouted is a test seam, set before first use: run after a question
	// has its folder (routed and counted) and before it acquires gopls.
	onRouted func(f *folder)

	ownMu sync.Mutex
	own   map[string]int // R49a lock paths this front holds open (takeLock to unlock): never elsewhere

	// dead is the panic the lookups service stopped on (die); nil while it
	// runs. Once set: every question is refused (ErrDead), a result that
	// lands later is dropped, every handle is told StatusDead, and gopls
	// processes are stopped. It never runs again: Shared makes a fresh
	// Front for the next editor.
	dead atomic.Pointer[deadPanic]

	binMu       sync.Mutex
	binKey, bin string
	binSet      bool

	mu       sync.Mutex // a leaf lock but for Handle.mu: nothing else is taken while it is held
	closed   bool
	repos    map[string]*repo   // by workspace ID.Common
	folders  map[string]*folder // by worktree root
	handles  map[*Handle]bool
	ticking  bool   // the tick loop runs
	tickGen  uint64 // raised by every start: the loop exits only when none came
	idle     time.Duration
	capN     int
	memLimit uint64
	stops    map[string]time.Time // lock path → when its stop request was first seen (claim)
}

// repo is one repository: at most one gopls.
type repo struct {
	common  string
	folders []*folder // under Front.mu

	mu          sync.Mutex // short holds only, no I/O but the lock files'; may take Front.mu
	cl          *goplsclient.Client
	lock        *os.File           // the R49a lock, held while cl runs, until it is gone
	lockAt      time.Time          // when lock was taken (said only: eviction never compares wall times)
	up          *startRec          // while gopls starts
	startCancel context.CancelFunc // cuts the start (stop-now)
	stopWhy     Status             // a stop asked during the start
	stopping    chan struct{}      // while a stopped gopls is reaped; closed after
	failedAt    time.Time          // the last start failed: none again for failBackoff
	crashes     int                // gopls failures under it since its last answer
	crashedAt   time.Time          // the last of them: from the second, none starts again for crashWait
	stopGen     uint64             // raised by stop-now: questions waiting since are cut
	inflight    int                // queries between acquire and release
	nloaded     int                // folders added to cl
	lastUse     time.Time
	memAt       time.Time // the last footprint check
	memNext     bool      // the next gopls follows a memory stop: not checked
	memExempt   bool
}

// startRec is one start of gopls; every question waiting on it gets its
// outcome: err, set before done is closed (nil: r.cl runs).
type startRec struct {
	done chan struct{}
	err  error
}

// failBackoff: after a failed start, questions get index answers this long
// without starting gopls again; the step of crashWait. A var for the tests.
var failBackoff = 3 * time.Second

// folder is one worktree root, a gopls workspace folder.
type folder struct {
	root   string
	r      *repo
	users  int    // handles that asked here (Front.mu)
	orphan bool   // the last of them was released (Front.mu)
	status Status // as last told (Front.mu)

	in        bool // added to r.cl (r.mu)
	inflight  int  // (r.mu)
	lastAsked time.Time

	// Under mu, which serialises loads, file-change batches and overlay
	// sends and is held across their pipe writes (may take r.mu).
	mu     sync.Mutex
	loaded *goplsclient.Client       // the gopls this folder was added to; nil = none
	sent   map[string]workspace.Blob // Go-relevant files as last forwarded
	ov     map[string]*overlay       // dirty buffers by abs path
	env    goEnv                     // `go env` as loaded's gopls sees it, read when it was added
	// load: the last load, until a question after it is answered and its
	// table swept (recheck); asIs refuses while set.
	load atomic.Pointer[loadRec]

	// Under pmu, held for nothing else: entries recheck found gopls may
	// hold differently, applied to sent (applyMarks) by the next send or
	// asIs. recheck never waits for mu.
	pmu   sync.Mutex
	marks []mark

	// owners is f.ov's overlays in gopls as of their last change under mu
	// (own): abs path → who fed it, read by a question with no wait on mu.
	owners atomic.Pointer[map[string]owned]
	churn  atomic.Uint64 // odd while the overlays change (changing)
}

type owned struct {
	by *Handle
	cl *goplsclient.Client
}

type overlay struct {
	version int64
	text    string
	by      *Handle             // the editor that fed it (nil: the Front asked directly)
	sentTo  *goplsclient.Client // the gopls it was last sent to; nil = none
	fed     map[*Handle]bool    // every editor that fed this file since it was opened (lose)
}

// New returns a Front. Nothing starts until the first query. Fronts made
// by New count as separate processes for R49a's lock; editors of one
// process share Shared's.
func New(o Options) *Front {
	ctx, cancel := context.WithCancel(context.Background())
	fr := &Front{o: o, ctx: ctx, cancel: cancel, kick: make(chan struct{}, 1), memEvery: 5 * time.Second,
		repos: map[string]*repo{}, folders: map[string]*folder{}, handles: map[*Handle]bool{}}
	fr.setLimits(o)
	return fr
}

var shared struct {
	sync.Mutex
	m map[string]*Front
}

// Shared returns this process's Front for o.LockDir, made by the first
// call; a later call changes its Idle, Cap and MemLimit to its own nonzero
// ones (the last editor's limits hold for all).
func Shared(o Options) *Front {
	shared.Lock()
	defer shared.Unlock()
	if fr := shared.m[o.LockDir]; fr != nil && fr.dead.Load() == nil { // a dead one is replaced: a new editor starts lookups fresh
		fr.setLimits(o)
		return fr
	}
	if shared.m == nil {
		shared.m = map[string]*Front{}
	}
	fr := New(o)
	shared.m[o.LockDir] = fr
	return fr
}

func (fr *Front) setLimits(o Options) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if o.Idle > 0 || fr.idle == 0 {
		fr.idle = cmp.Or(max(o.Idle, 0), DefaultIdle)
	}
	if o.Cap != 0 || fr.capN == 0 {
		fr.capN = cmp.Or(o.Cap, DefaultCap)
	}
	if o.MemLimit > 0 {
		fr.memLimit = o.MemLimit
	}
}

func (fr *Front) limits() (idle time.Duration, capN int, mem uint64) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return fr.idle, fr.capN, fr.memLimit
}

// binary resolves gopls, again whenever PATH, GOPATH or HOME changed
// (a shared Front outlives any one editor's environment); "" means none.
func (fr *Front) binary() string {
	key := os.Getenv("PATH") + "\x00" + os.Getenv("GOPATH") + "\x00" + os.Getenv("HOME")
	fr.binMu.Lock()
	defer fr.binMu.Unlock()
	if fr.binKey == key && fr.binSet {
		return fr.bin
	}
	fr.binKey, fr.binSet, fr.bin = key, true, ""
	if b := fr.o.Binary; b != "" {
		if fi, err := diskguard.Stat(b); err == nil && !fi.IsDir() {
			fr.bin = b
		}
		return fr.bin
	}
	if p, err := exec.LookPath("gopls"); err == nil {
		fr.bin = p
		return fr.bin
	}
	cmd := gocmd.Command(fr.o.Env, "env", "GOPATH")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	for _, gp := range filepath.SplitList(strings.TrimSpace(string(out))) {
		p := filepath.Join(gp, "bin", "gopls")
		if fi, err := diskguard.Stat(p); err == nil && !fi.IsDir() {
			fr.bin = p
			return fr.bin
		}
	}
	return ""
}

// usable is ErrOff unless gopls may run.
func (fr *Front) usable() error {
	if err := fr.deadErr(); err != nil {
		return err
	}
	var closed bool
	withLock(&fr.mu, func() { closed = fr.closed })
	if fr.o.Off || closed || fr.binary() == "" {
		return lookup.ErrOff
	}
	return nil
}

// deadPanic is what the front stopped on.
type deadPanic struct{ val any }

// ErrDead: the lookups service stopped on a panic (the error names it).
var ErrDead = errors.New("lookups stopped: internal error")

// deadErr is ErrDead with the panic, or nil while the front runs.
func (fr *Front) deadErr() error {
	if p := fr.dead.Load(); p != nil {
		return fmt.Errorf("%w (%v)", ErrDead, p.val)
	}
	return nil
}

// withLock runs fn holding mu, and lets go of it however fn ends: a panic
// in a lookups section never leaves a lock held for the shutdown that
// follows the death, nor for an editor's Release (R100; lockdefer_test.go
// holds every section here to it).
func withLock(mu sync.Locker, fn func()) {
	mu.Lock()
	defer mu.Unlock()
	fn()
}

// handBack is the one check every answer of the front's passes as it is
// handed back (query, rename): an answer, success or not, from a service
// that died while it was asked is dropped (ErrDead), whichever path made
// it (the gopls client's own hand-back covers its answers; a path that
// never reached gopls, such as a repo stopped by the death, is covered
// here). R100.
func handBack[T any](fr *Front, v T, err error) (T, error) {
	if dead := fr.deadErr(); dead != nil {
		var zero T
		return zero, dead
	}
	return v, err
}

// die is the handler of every goroutine of the front's, and of its gopls
// clients' (R100, front's ruling: a shared service that panics is marked
// dead for the process, report and run): reported once (ServiceDown), every
// handle told StatusDead, the gopls processes stopped in the background.
// The editors run on without lookups.
func (fr *Front) die(what string, r any, stack []byte) {
	if !fr.dead.CompareAndSwap(nil, &deadPanic{r}) {
		return
	}
	safego.ServiceDown("lookups", what, r, stack)
	safego.Go("lookup/front: stopping after a panic", fr.die, func() {
		var hs []*Handle
		withLock(&fr.mu, func() { hs = slices.Collect(maps.Keys(fr.handles)) })
		for _, h := range hs {
			h.push(StatusDead, false)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
}

// goBg runs fn in the background; false (fn not run) once the front is
// shut down.
func (fr *Front) goBg(fn func()) bool {
	if !fr.enter() {
		return false
	}
	safego.GoDone(&fr.wg, "lookup/front: a background job", fr.die, func() {
		fn()
	})
	return true
}

// enter counts a background job; false once the front is shut down.
func (fr *Front) enter() bool {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if fr.closed {
		return false
	}
	fr.wg.Add(1)
	return true
}

// realFile is path's realpath; a missing file resolves through its directory.
func realFile(path string) (string, error) {
	abs, err := diskguard.Abs(path)
	if err != nil {
		return "", err
	}
	if r, err := diskguard.EvalSymlinks(abs); err == nil {
		return r, nil
	}
	d, err := diskguard.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	return filepath.Join(d, filepath.Base(abs)), nil
}

// route finds the folder holding path, creating its record (nothing
// starts). module requires a go.mod or go.work between the file's directory
// and the worktree root. The returned path is spelled under the folder root.
func (fr *Front) route(ctx context.Context, path string, module bool) (*folder, string, error) {
	abs, err := realFile(path)
	if err != nil {
		return nil, "", err
	}
	ws, err := workspace.Open(ctx, filepath.Dir(abs))
	if errors.Is(err, workspace.ErrNotWorktree) {
		return nil, "", lookup.ErrNoFolder
	}
	if err != nil {
		return nil, "", err
	}
	id := ws.ID()
	// workspace spells the root in the file system's own case; respell abs.
	if len(abs) > len(id.Root) && strings.EqualFold(abs[:len(id.Root)], id.Root) {
		abs = id.Root + abs[len(id.Root):]
	}
	if module && !inModule(filepath.Dir(abs), id.Root) {
		return nil, "", lookup.ErrNoFolder
	}
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if f := fr.folders[id.Root]; f != nil {
		return f, abs, nil
	}
	r := fr.repos[id.Common]
	if r == nil {
		r = &repo{common: id.Common}
		fr.repos[id.Common] = r
	}
	f := &folder{root: id.Root, r: r, ov: map[string]*overlay{}}
	fr.folders[id.Root] = f
	r.folders = append(r.folders, f)
	return f, abs, nil
}

// routeUse is route, with the folder counted as a's handle's (use); a
// folder forgotten in between is routed again.
func (fr *Front) routeUse(ctx context.Context, path string, module bool, a *asker) (*folder, string, error) {
	var h *Handle
	if a != nil {
		h = a.h
	}
	for {
		f, abs, err := fr.route(ctx, path, module)
		if err != nil {
			return f, abs, err
		}
		if fr.use(h, f) {
			if fr.onRouted != nil {
				fr.onRouted(f)
			}
			return f, abs, nil
		}
	}
}

// inModule reports a go.mod or go.work in dir or above it, up to root.
func inModule(dir, root string) bool {
	for d := dir; len(d) >= len(root); d = filepath.Dir(d) {
		for _, n := range []string{"go.mod", "go.work"} {
			if fi, err := diskguard.Stat(filepath.Join(d, n)); err == nil && fi.Mode().IsRegular() {
				return true
			}
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return false
}

// acquire returns r's gopls, starting it if none runs and waiting for the
// start within ctx, and counts the query in flight: the caller calls
// release after it, error or not.
func (fr *Front) acquire(ctx context.Context, f *folder, a *asker) (*goplsclient.Client, error) {
	r := f.r
	var gen uint64
	withLock(&r.mu, func() { gen = r.stopGen })
	for {
		cl, wait, rec, after, done, err := fr.acquireStep(ctx, f, a, gen)
		if after != nil {
			after() // with r.mu let go
		}
		if done {
			return cl, err
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if rec != nil && rec.err != nil {
			return nil, rec.err // every waiter of a start that failed or was stopped
		}
		fr.release(f) // counted again at the top
	}
}

// acquireStep is one turn of acquire under r.mu (let go by defer: R100):
// done with the gopls or an error, or what to wait for; after runs once
// the lock is let go.
func (fr *Front) acquireStep(ctx context.Context, f *folder, a *asker, gen uint64) (cl *goplsclient.Client, wait chan struct{}, rec *startRec, after func(), done bool, err error) {
	r := f.r
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inflight++
	f.inflight++
	r.lastUse = time.Now()
	f.lastAsked = r.lastUse
	if a != nil {
		err = a.h.gate(a.gen) // a mode change, Release or StopNow since the question began
	}
	if err == nil && r.stopGen != gen {
		err = &lookup.RetryError{Reason: string(StatusStopped)} // another editor's stop-now
	}
	if err == nil {
		err = ctx.Err() // counted, so release balances it: never a start for a question already ended
	}
	switch {
	case fr.ctx.Err() != nil:
		return nil, nil, nil, nil, true, lookup.ErrOff
	case err != nil:
		return nil, nil, nil, nil, true, err
	case r.cl != nil:
		cl, lock := r.cl, r.lock
		return cl, nil, nil, func() { touch(lock) }, true, nil // the slot's last question (slots.go)
	case a != nil && (a.asIs || a.hover): // gone since its pre-check: an as-is question or a hover never starts or waits for one
		return nil, nil, nil, nil, true, &lookup.NotAsIs{Why: "gopls not running"}
	case r.stopping != nil: // the last gopls is still being reaped; its lock is held
		wait = r.stopping
	case r.up != nil:
		rec = r.up
	case time.Since(r.failedAt) < failBackoff, time.Since(r.crashedAt) < r.crashWait():
		return nil, nil, nil, nil, true, &lookup.RetryError{Reason: "crashed"}
	default: // the lock is taken in the start: never a file lock under r.mu
		rec = &startRec{done: make(chan struct{})}
		sctx, cancel := context.WithCancel(fr.ctx)
		r.up, r.startCancel = rec, cancel
		if !fr.goBg(func() { fr.start(sctx, r, f.root, rec) }) {
			r.up, r.startCancel = nil, nil
			return nil, nil, nil, cancel, true, lookup.ErrOff
		}
		fr.ticker()
	}
	if rec != nil {
		wait = rec.done
		fr.setStatus(f, StatusStarting)
	}
	return nil, wait, rec, nil, false, nil
}

// release ends a query counted by acquire.
func (fr *Front) release(f *folder) {
	r := f.r
	var done, orphan, off bool
	withLock(&r.mu, func() {
		r.inflight--
		f.inflight--
		r.lastUse = time.Now()
		f.lastAsked = r.lastUse
		done = f.inflight == 0
	})
	withLock(&fr.mu, func() { orphan, off = f.orphan, f.orphan && fr.offAt(f.root) })
	switch {
	case !done || !orphan: // a user still holds f, or a question is still in it
	case off: // its editors left gopls mode while this question ran: dropped at once
		fr.dropOrphan(f)
	default: // released while this question ran: f stays for the idle tick, but
		// a gopls that holds no folder (its start outlived its editors) stops,
		// and records no gopls holds (a failed start's) are forgotten
		fr.goBg(func() {
			var cl *goplsclient.Client
			withLock(&r.mu, func() { cl = r.cl })
			if cl != nil {
				fr.stopRepo(r, cl, StatusStopped, func() bool { return r.nloaded == 0 && r.inflight == 0 })
			}
			fr.forget(r)
		})
	}
}

// live is the gopls that holds f, if any (f.mu held).
func (f *folder) live() *goplsclient.Client {
	r := f.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cl == nil || f.loaded != r.cl {
		return nil
	}
	return r.cl
}

// start takes r's lock within the cap (claim) and runs gopls with no
// folders (dir is its working directory only; each folder is added by its
// first query); rec gets the outcome.
func (fr *Front) start(ctx context.Context, r *repo, dir string, rec *startRec) {
	defer close(rec.done)
	at := time.Now() // a stop request older than this is stale (claim removes it)
	lock, err := fr.claimCtx(ctx, r.common)
	claimed := err == nil
	var cl *goplsclient.Client
	if claimed {
		cl, err = goplsclient.Start(ctx, goplsclient.Options{Binary: fr.binary(), Dir: dir, Env: fr.o.Env, OnPanic: fr.die, Alive: fr.deadErr})
	}
	ok := false
	withLock(&r.mu, func() {
		why := r.stopWhy
		r.up, r.startCancel, r.stopWhy = nil, nil, ""
		if err == nil && why == "" && fr.ctx.Err() == nil { // checked under r.mu: Shutdown sees r.cl or none
			r.cl, r.lock, r.lockAt, r.memExempt, r.memNext = cl, lock, at, r.memNext, false
			ok = true
			return
		}
		s := StatusFailed
		switch {
		case why != "" || fr.ctx.Err() != nil:
			s = cmp.Or(why, StatusStopped)
			rec.err = &lookup.RetryError{Reason: string(s)}
		case !claimed: // elsewhere, or the cap: nothing failed
			s, rec.err = statusOf(err), err
		default:
			r.failedAt, rec.err = time.Now(), &lookup.RetryError{Reason: "crashed"}
		}
		fr.tell(r, s)
	})
	if ok {
		var left bool
		withLock(&fr.mu, func() {
			left = !slices.ContainsFunc(r.folders, func(f *folder) bool { return f.users > 0 }) &&
				(len(r.folders) == 0 || slices.ContainsFunc(r.folders, func(f *folder) bool { return f.orphan }))
		})
		if left { // its editors closed during the start
			fr.stopRepo(r, cl, StatusStopped, func() bool { return r.nloaded == 0 && r.inflight == 0 })
		}
		return
	}
	if cl != nil {
		_ = cl.Shutdown(context.Background())
	}
	fr.unlock(lock)
}

// crashWait is how long after crashedAt no gopls starts (r.mu held):
// none after the first failure (the question in flight gets a fresh
// gopls); from the second with no answer between, failBackoff, doubled for
// each further one, to 64 times (3 s to 192 s).
func (r *repo) crashWait() time.Duration {
	if r.crashes < 2 {
		return 0
	}
	return failBackoff << min(r.crashes-2, 6)
}

// tell sets the status of r's loaded folders and of those with a query in
// flight (r.mu held: statuses change in the order of the state they say).
func (fr *Front) tell(r *repo, s Status) {
	var folders []*folder
	withLock(&fr.mu, func() { folders = slices.Clone(r.folders) })
	for _, f := range folders {
		if f.in || f.inflight > 0 {
			fr.setStatus(f, s)
		}
	}
}

// failed handles a client error outside a query: a dead gopls is dropped
// (the next query restarts it).
func (fr *Front) failed(r *repo, cl *goplsclient.Client, err error) {
	if errors.Is(err, goplsclient.ErrExited) {
		fr.stopRepo(r, cl, StatusFailed, nil)
	}
}

// stopRepo stops r's gopls (cl, or whichever runs if nil) if cond, run
// under r.mu, allows: its loaded folders are told why; it is reaped in the
// background, holding its lock until gone, and a query meanwhile waits
// for that. A start under way is cut (stop-now only).
func (fr *Front) stopRepo(r *repo, cl *goplsclient.Client, why Status, cond func() bool) {
	var lock *os.File
	var gone chan struct{}
	stop := false
	withLock(&r.mu, func() {
		if cl == nil && why == StatusStopped { // stop-now: every waiter is cut
			r.stopGen++
			if r.up != nil {
				r.stopWhy = why
				r.startCancel()
			}
			var folders []*folder
			withLock(&fr.mu, func() { folders = slices.Clone(r.folders) }) // as tell: r.folders is Front.mu's
			for _, f := range folders {                                    // every editor of r hears it, loaded or not, running or not
				fr.setStatus(f, why)
			}
		}
		if r.cl == nil || cl != nil && r.cl != cl || cond != nil && !cond() {
			return
		}
		stop = true
		if why == StatusFailed { // counted: a gopls that fails each time is not started again at once, forever
			r.crashes, r.crashedAt = r.crashes+1, time.Now()
		}
		cl, lock = r.cl, r.lock
		r.cl, r.lock, r.nloaded = nil, nil, 0
		r.memNext = why == StatusMemory
		gone = make(chan struct{})
		r.stopping = gone
		fr.tell(r, why)
		withLock(&fr.mu, func() {
			for _, f := range r.folders {
				f.in = false
			}
		})
	})
	if !stop {
		return
	}
	reap := func() {
		_ = cl.Close()
		fr.unlock(lock)
		withLock(&r.mu, func() { r.stopping = nil })
		close(gone)
		fr.forget(r)
		if fr.onStop != nil {
			fr.onStop(r.common, reason(why))
		}
	}
	if !fr.goBg(reap) {
		reap() // Shutdown no longer sees cl: reap it here
	}
}

// reason is the test hook's word for a stop.
func reason(s Status) string {
	switch s {
	case StatusFailed:
		return "crashed"
	case StatusIdle:
		return "idle"
	}
	return string(s)
}

// dropFolder removes f from its gopls (didChangeWorkspaceFolders; its
// overlays are closed there and replayed at its next load) if no query is
// in flight in it and cond, run under r.mu, allows; then stops the gopls
// if it holds no folder and no query is in flight. try: give up if f is
// busy (a load holds it; the tick must not wait for one).
func (fr *Front) dropFolder(f *folder, why Status, try bool, cond func() bool) {
	r := f.r
	var cl *goplsclient.Client
	var err error
	dropped := func() bool { // f.mu let go by defer: a panic here leaves no lock held (R100)
		if !try {
			f.mu.Lock()
		} else if !f.mu.TryLock() {
			return false
		}
		defer f.mu.Unlock()
		drop := false
		withLock(&r.mu, func() {
			cl = r.cl
			if !f.in || cl == nil || f.loaded != cl || f.inflight > 0 || cond != nil && !cond() {
				return
			}
			drop = true
			f.in, f.loaded = false, nil
			r.nloaded--
			fr.setStatus(f, why)
		})
		if !drop {
			return false
		}
		ctx, cancel := context.WithTimeout(fr.ctx, 2*time.Second)
		defer cancel()
		for p, o := range f.ov {
			if o.sentTo == cl {
				_ = cl.DidClose(ctx, p)
				o.sentTo = nil
			}
		}
		f.own()
		err = cl.RemoveFolders(ctx, f.root)
		return true
	}()
	if !dropped {
		return
	}
	fr.failed(r, cl, err)
	fr.stopRepo(r, cl, why, func() bool { return r.nloaded == 0 && r.inflight == 0 })
	fr.forget(r) // a folder no editor uses goes with its drop, gopls running or not
}

// ticker runs the tick loop unless it runs (r.mu may be held).
func (fr *Front) ticker() {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.tickGen++
	if fr.ticking || fr.closed {
		return
	}
	fr.ticking = true
	fr.wg.Add(1)
	safego.GoDone(&fr.wg, "lookup/front: the ticker", fr.die, func() {
		fr.tickLoop()
	})
}

// tickLoop runs while a gopls runs: idle folders are dropped, a stop asked
// for the cap is taken, footprint is checked.
func (fr *Front) tickLoop() {
	idle, _, _ := fr.limits()
	t := time.NewTicker(min(max(idle/4, 5*time.Millisecond), time.Second))
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-fr.kick:
		case <-fr.ctx.Done():
			return
		}
		var gen uint64
		withLock(&fr.mu, func() { gen = fr.tickGen })
		if fr.tick() {
			continue
		}
		end := false
		withLock(&fr.mu, func() {
			if gen == fr.tickGen || fr.closed {
				fr.ticking, end = false, true
			}
		})
		if end {
			return
		}
	}
}

// tick is one round of tickLoop; false when no gopls runs or starts.
func (fr *Front) tick() bool {
	idle, _, mem := fr.limits()
	fr.prune(pruneMax)
	var repos []*repo
	withLock(&fr.mu, func() { repos = slices.Collect(maps.Values(fr.repos)) })
	running := false
	for _, r := range repos {
		var cl *goplsclient.Client
		var lock *os.File
		var lockAt time.Time
		var busy, check bool
		withLock(&r.mu, func() {
			cl, lock, lockAt, busy = r.cl, r.lock, r.lockAt, r.up != nil || r.stopping != nil
			check = mem > 0 && !r.memExempt && time.Since(r.memAt) >= fr.memEvery
			if check {
				r.memAt = time.Now()
			}
		})
		running = running || busy || cl != nil
		if cl == nil {
			continue
		}
		if stopAsked(lock, lockAt) {
			fr.stopRepo(r, cl, StatusCap, nil)
			continue
		}
		if check {
			if fp, ok := footprint(cl.PID()); ok && fp > mem {
				fr.stopRepo(r, cl, StatusMemory, func() bool { return r.inflight == 0 })
				continue
			}
		}
		var folders []*folder
		withLock(&fr.mu, func() { folders = slices.Clone(r.folders) })
		for _, f := range folders {
			fr.dropFolder(f, StatusIdle, true, func() bool { return time.Since(f.lastAsked) >= idle })
		}
		// started for a query that never added its folder
		fr.stopRepo(r, cl, StatusIdle, func() bool {
			return r.nloaded == 0 && r.inflight == 0 && time.Since(r.lastUse) >= idle
		})
	}
	return running
}

// Shutdown stops every gopls and waits for the front's background work.
// Later queries are ErrOff.
func (fr *Front) Shutdown(ctx context.Context) error {
	var repos []*repo
	withLock(&fr.mu, func() {
		fr.closed = true
		repos = slices.Collect(maps.Values(fr.repos))
	})
	fr.cancel()
	var first error
	for _, r := range repos {
		var cl *goplsclient.Client
		var lock *os.File
		withLock(&r.mu, func() {
			cl, lock = r.cl, r.lock
			r.cl, r.lock = nil, nil // a start in flight releases its own lock
		})
		if cl != nil {
			if err := cl.Shutdown(ctx); err != nil && first == nil {
				first = err
			}
			fr.unlock(lock)
		}
	}
	done := make(chan struct{})
	safego.Go("lookup/front: the wait for its goroutines", fr.die, func() { fr.wg.Wait(); close(done) })
	select {
	case <-done:
	case <-ctx.Done():
		if first == nil {
			first = ctx.Err()
		}
	}
	return first
}
