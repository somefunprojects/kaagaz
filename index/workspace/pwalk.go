package workspace

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// The parallel worktree walk (a worktree's first pass; a folder's walk,
// with its caps, and the second pass stay serial).
//
// Workers make the walk's guarded calls, the same calls as the serial walk
// (list), each under its own guard: a subdirectory's open and listing and
// its ignore files' reads (a listing job), and a directory's file stats in
// one gitobj.GuardEach run followed by the reads and hashes of the files
// whose stat calls for one (a stat job). Everything that decides is done
// in one place at a time:
//   - plan, under pw.plan, as each listing lands (any order): the
//     directory's record, the ignore rules (a directory's own file added
//     before its entries are asked about), which files are stat'ed and
//     which subdirectories are entered, and the jobs for them. The answers
//     of the ignore rules for a path depend only on the files of the
//     directories above it, so the order listings land in changes nothing.
//   - commit, on the caller's goroutine once every job has ended: list's
//     own loop over the entries, in the serial walk's order, taking each
//     call's result from the job that made it. Every write the snapshot
//     sees (files, Skipped and its slices, ignored, stats counts) and the
//     error the walk ends with are the serial walk's: the first give-up in
//     walk order wins, whichever landed first.
//
// Workers and descriptors are bounded (walkWorkers, walkOpenDirs); the pool
// lives inside one walk and ends before it returns. An abandoned guarded
// call holds only its own values, as in the serial walk.

// walkWorkers is the number of workers of a worktree's walk; 1 walks
// serially (list). Eight, measured on a kubernetes copy (6,181
// directories, 32,084 files; M4 Pro, 8+4 cores, load about 4): warm walk
// medians over three interleaved rounds were 3 workers 147-160 ms, 4
// 143-155, 6 138-142, 8 136-139 (the tightest spread), 12 156; serial 365.
var walkWorkers = 8

// walkOpenDirs bounds the directories the parallel walk holds open (the
// root aside), from a listing job's start until the directory's last job
// ends, waiting for its plan included. Only when nothing else can move
// (every job left is a listing not started) does the first listing in walk
// order pass it, so the walk always moves on: what is open past the bound
// is then one chain of directories, the serial walk's own bound.
var walkOpenDirs = 64

// pdir is one directory of the parallel walk.
type pdir struct {
	rel, name string
	parent    *pdir
	root      bool         // the walk's root: its descriptor is the caller's
	f         *os.File     // open from its listing until its last use ends
	refs      atomic.Int32 // the plan's hold and each job still to use f

	// The listing job's.
	l    dirListing
	ign  []ignRead
	lerr error // the open and listing's error

	// The plan's.
	err     error // a give-up: the walk ends here
	unread  bool  // not opened or listed: counted unreadable
	nested  bool  // another worktree (or the registry's): not entered
	planned bool  // its entries are planned
	ents    []os.DirEntry
	fate    []fileFate
	ignDir  []bool  // the entry is a directory the ignore rules leave out
	kids    []*pdir // the entry's directory, entered
	names   []string

	// The stat job's.
	st    *dirStats
	sterr error // statAll's give-up
	// A stat job that stopped before a read for an earlier job (walk-pick):
	// it goes on from file next, ranked at at, that read's own walk
	// position. Written under pw.mu.
	part *dirStats
	next int
	at   string
}

// pos is d's job's place in walk order: its directory, or the read a stat
// job stopped before.
func (d *pdir) pos() string {
	if d.part != nil {
		return d.at
	}
	return d.rel
}

// ignRead is a directory's ignore file as its listing job read it.
type ignRead struct {
	name string
	data []byte
	err  error
}

// readRes is a file's read and hash, made by a stat job.
type readRes struct {
	data        []byte
	open, after statKey
	sum         Blob
	err         error
}

// pwalk is one parallel walk.
type pwalk struct {
	wk    *walker
	isIgn func(string) bool // the rules' IsIgnoreFile: reads only what NewIgnoreRules set
	// entries is the manifest as the walk began (w.entries, read only): a
	// job abandoned by this walk may still read it after the next Refresh
	// has replaced w.entries.
	entries map[string]entry

	plan sync.Mutex // the planner's: the walker's state (rules, dirs, NestedRoots)

	mu      sync.Mutex
	cond    *sync.Cond
	lists   []*pdir // listing jobs not started, a heap in walk order
	stats   []*pdir // stat jobs not started, a heap in walk order
	planQ   []*pdir // listings landed, not planned yet
	planned *pdir   // the listing being planned (out of planQ, its jobs not queued yet)
	running map[*wjob]bool
	pending int // jobs queued, running or waiting for their plan
	open    int // directories held open, a listing job's from its start
	live    int // workers the walk waits for (an abandoned job's worker is not one)
	quit    bool
	stopAt  string        // the first give-up in walk order so far
	stopped atomic.Bool   // a give-up was recorded (read without mu)
	panic   *safego.Error // the first panic outside a guarded call, re-raised on the caller's goroutine
}

// wjob is a job a worker runs.
type wjob struct {
	d       *pdir
	listing bool
	// abandoned (under pw.mu): a give-up came before it in walk order
	// while it ran. The walk no longer waits for it: its worker drops what
	// the job made (closing a directory it opened), writes nothing, and
	// ends. Its guarded calls start no step past the give-up.
	abandoned bool
}

// listRes and statRes are what a job made; its worker hands them over
// under pw.mu unless the job was abandoned.
type listRes struct {
	skipped bool // past the first give-up: not run
	o       *openDir
	err     error
	ign     []ignRead
}

type statRes struct {
	skipped bool
	st      *dirStats
	err     error
	next    int // st's files from next on are not read yet: the job goes back on the queue
	at      string
	yield   bool
}

// listAll is list over the root's listing ents, in parallel unless
// walkWorkers is 1.
func (wk *walker) listAll(root *os.File, ents []os.DirEntry) (*node, error) {
	n := walkWorkers
	if n <= 1 {
		return wk.list("", root, ents)
	}
	pw := &pwalk{wk: wk, isIgn: wk.rules.IsIgnoreFile, entries: wk.w.entries, running: map[*wjob]bool{}}
	pw.cond = sync.NewCond(&pw.mu)
	top := &pdir{root: true, f: root, ents: ents}
	top.refs.Store(1)
	pw.pending = 1 // the root's plan
	pw.planQ = append(pw.planQ, top)
	pw.run(pw.drainPlan)
	pw.mu.Lock()
	for i := 0; i < n; i++ {
		pw.spawnLocked()
	}
	for !pw.quit || pw.live > 0 {
		pw.cond.Wait()
	}
	p := pw.panic
	pw.mu.Unlock()
	if p != nil {
		panic(p) // as a panic in the serial walk's own code would
	}
	return wk.commit(top)
}

// spawnLocked starts a worker, with pw.mu held.
func (pw *pwalk) spawnLocked() {
	pw.live++
	// A panic in a job is run's (re-raised on Refresh's goroutine); one in
	// the worker's own bookkeeping is reported as shared code's (R100).
	safego.Go("index/workspace: a walk worker", safego.Unowned, pw.work)
}

// endedLocked is the end of a job (a listing's once planned), with pw.mu
// held.
func (pw *pwalk) endedLocked() {
	pw.pending--
	switch {
	case pw.pending == 0:
		pw.quit = true
		pw.cond.Broadcast()
	case len(pw.lists) > 0: // the first listing in walk order may be past the bound now
		pw.cond.Signal()
	}
}

// work is one worker: it runs jobs until every job has ended, or until
// the job it runs is abandoned.
func (pw *pwalk) work() {
	for {
		pw.mu.Lock()
		var j *wjob
		for {
			if pw.quit {
				pw.live--
				pw.cond.Broadcast()
				pw.mu.Unlock()
				return
			}
			if j = pw.pick(); j != nil {
				break
			}
			pw.cond.Wait()
		}
		pw.running[j] = true
		pw.mu.Unlock()
		if j.listing {
			if !pw.listJob(j) {
				return
			}
			pw.run(pw.drainPlan)
		} else if !pw.statJob(j) {
			return
		}
	}
}

// pick takes the next job, with pw.mu held: the first in walk order of
// the first listing and the first stat job, so that no job waits behind
// later work (a later job hung on a dead mount holds only its worker). A
// listing goes while fewer than walkOpenDirs directories are open, or past
// the bound when it is the first job left in walk order (one chain past
// the bound at most); a listing held by the bound lets the first stat job
// go, which lets go of a directory.
func (pw *pwalk) pick() *wjob {
	if len(pw.lists) > 0 {
		l := pw.lists[0]
		if (len(pw.stats) == 0 || walkBefore(l.rel, pw.stats[0].pos())) && (pw.open < walkOpenDirs || pw.firstLocked(l.rel, nil)) {
			pw.open++
			return &wjob{d: popDir(&pw.lists), listing: true}
		}
	}
	if len(pw.stats) > 0 {
		return &wjob{d: popDir(&pw.stats)}
	}
	return nil
}

// firstLocked reports whether no job running (but self), waiting for its
// plan or being planned comes before rel in walk order, with pw.mu held.
func (pw *pwalk) firstLocked(rel string, self *wjob) bool {
	if pw.planned != nil && walkBefore(pw.planned.rel, rel) {
		return false
	}
	for _, d := range pw.planQ {
		if walkBefore(d.rel, rel) {
			return false
		}
	}
	for j := range pw.running {
		if j != self && walkBefore(j.d.pos(), rel) {
			return false
		}
	}
	return true
}

// earlierWaits reports whether pick would give a worker a job before p in
// walk order: a stat job running for j then stops before its read at p
// and goes back on the queue, so that no earlier job waits behind a read
// hung on a dead mount.
func (pw *pwalk) earlierWaits(p string, self *wjob) bool {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	if len(pw.stats) > 0 && walkBefore(pw.stats[0].pos(), p) {
		return true
	}
	if len(pw.lists) > 0 {
		l := pw.lists[0]
		return walkBefore(l.rel, p) && (pw.open < walkOpenDirs || pw.firstLocked(l.rel, self))
	}
	return false
}

// run runs fn; a panic outside a guarded call ends the walk and is
// re-raised on the caller's goroutine. It reports whether fn panicked.
func (pw *pwalk) run(fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			e := &safego.Error{What: "index/workspace: the walk", Val: r, Stack: debug.Stack()}
			pw.mu.Lock()
			if pw.panic == nil {
				pw.panic = e
			}
			pw.stopLocked("")
			pw.mu.Unlock()
			panicked = true
		}
	}()
	fn()
	return false
}

// drainPlan plans the listings that landed, one planner at a time: a
// worker that finds the planner busy goes back to its jobs, and the
// planner takes what it queued. Each listing's job ends once planned.
func (pw *pwalk) drainPlan() {
	for pw.plan.TryLock() {
		func() {
			defer pw.plan.Unlock()
			for {
				pw.mu.Lock()
				n := len(pw.planQ)
				if n == 0 {
					pw.mu.Unlock()
					return
				}
				d := pw.planQ[n-1]
				pw.planQ = pw.planQ[:n-1]
				pw.planned = d
				pw.mu.Unlock()
				stat, kids := pw.planSafe(d)
				pw.mu.Lock()
				pw.planned = nil
				if stat {
					pw.pending++
					pushDir(&pw.stats, d)
					pw.cond.Signal()
				}
				for _, k := range kids {
					pw.pending++
					pushDir(&pw.lists, k)
					pw.cond.Signal()
				}
				pw.endedLocked()
				pw.mu.Unlock()
				pw.release(d) // the plan's hold
			}
		}()
		// A listing queued after the last look and before the unlock
		// found the planner busy: take it now.
		pw.mu.Lock()
		more := len(pw.planQ) > 0
		pw.mu.Unlock()
		if !more {
			return
		}
	}
}

// planSafe is planDir, a panic in it recorded (run's) so that d's job
// still ends: the walk ends with the panic, never waits for it. planDir
// takes its holds on d for the jobs it returns last, after any panic.
func (pw *pwalk) planSafe(d *pdir) (stat bool, kids []*pdir) {
	pw.run(func() { stat, kids = pw.planDir(d) })
	return stat, kids
}

// listJob runs j's listing: d opened and listed in one guarded call (as
// openList), then its ignore files read (as listed); the results are d's
// and it waits for its plan, unless j was abandoned (false: the worker
// ends) or not run (past the first give-up).
func (pw *pwalk) listJob(j *wjob) bool {
	d := j.d
	r := &listRes{}
	panicked := pw.run(func() { pw.listBody(d, r) })
	pw.mu.Lock()
	if j.abandoned { // its holds were let go by stopLocked
		pw.mu.Unlock()
		if r.o != nil {
			r.o.f.Close()
		}
		return false
	}
	delete(pw.running, j)
	if panicked || r.skipped {
		if r.o != nil {
			r.o.f.Close()
		}
		pw.open--
		pw.endedLocked()
		pw.mu.Unlock()
		pw.release(d.parent)
		return true
	}
	d.lerr, d.ign = r.err, r.ign
	d.refs.Store(1) // the plan's hold
	if r.o != nil {
		d.f, d.l = r.o.f, r.o.l
	} else {
		pw.open--
		pw.cond.Signal()
	}
	pw.planQ = append(pw.planQ, d)
	pw.mu.Unlock()
	pw.release(d.parent)
	return true
}

// listBody is a listing job's calls. It writes only r.
func (pw *pwalk) listBody(d *pdir, r *listRes) {
	wk := pw.wk
	if pw.past(d.rel) {
		r.skipped = true
		return
	}
	if r.err = wk.b.Err(); r.err != nil {
		return
	}
	touch("open", d.rel)
	touch("readdir", d.rel)
	r.o, r.err = guardedOpenList(wk.b, d.parent.f, d.rel, d.name)
	if r.err == nil {
		r.ign = pw.readIgnores(d.rel, r.o)
	}
}

// readIgnores reads the ignore files of o (at rel), in name order, until
// one gives up or the walk has given up before rel: what listed would
// read, when the directory is entered.
func (pw *pwalk) readIgnores(rel string, o *openDir) []ignRead {
	ents := o.l.ents
	if holdsGit(ents) || pw.wk.registered[rel] {
		return nil
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() }) // as listed does
	var out []ignRead
	for _, e := range ents {
		if pw.isIgn(e.Name()) && e.Type().IsRegular() {
			if pw.past(rel) {
				break // its plan does not run
			}
			touch("read", join(rel, e.Name()))
			data, _, _, err := readAt(pw.wk.b, o.f, e.Name(), join(rel, e.Name()), 4<<20)
			out = append(out, ignRead{e.Name(), data, err})
			if err != nil && budgetErr(err) {
				break
			}
		}
	}
	return out
}

// guardedOpenList is openList's guarded call: name in dir (at p) opened and
// listed through a descriptor of its own.
func guardedOpenList(b *gitobj.Budget, dir *os.File, p, name string) (*openDir, error) {
	hold := testHold
	return gitobj.GuardValue(b, func() (*openDir, error) {
		sub, err := openDirAt(dir, name)
		if err != nil {
			return nil, err
		}
		kept := false
		defer func() { // closed on every path but the hand-back, a panic included
			if !kept {
				sub.Close()
			}
		}()
		if hold != nil {
			hold("readdir", p)
		}
		l, err := listDir(sub)
		if err != nil {
			return nil, err
		}
		kept = true
		return &openDir{sub, l}, nil
	})
}

// planDir is the plan of d, whose listing has landed, with pw.plan held:
// what openList, listed and list decide before list's loop, in the same
// calls. It returns whether d's files are to be stat'ed (a stat job) and
// the subdirectories entered (a listing job each), each holding d.
func (pw *pwalk) planDir(d *pdir) (stat bool, kids []*pdir) {
	wk := pw.wk
	if !d.root {
		if d.lerr != nil {
			if budgetErr(d.lerr) {
				d.err = d.lerr
				pw.stop(d.rel)
			} else {
				d.unread = true
			}
			return false, nil
		}
		if pw.past(d.rel) {
			return false, nil
		}
		ign := d.ign
		ents, err := wk.listedBy(d.rel, d.l, func(name string) ([]byte, error) {
			for i, r := range ign {
				if r.name == name {
					ign = ign[i+1:]
					return r.data, r.err
				}
			}
			// Never: the listing job read what listed reads. Read it here.
			touch("read", join(d.rel, name))
			data, _, _, err := readAt(wk.b, d.f, name, join(d.rel, name), 4<<20)
			return data, err
		})
		if err != nil {
			d.err = err
			pw.stop(d.rel)
			return false, nil
		}
		if ents == nil {
			d.nested = true
			return false, nil
		}
		d.ents = ents
	}
	// list's own: the files' fates, the subdirectories entered.
	d.fate = make([]fileFate, len(d.ents))
	d.ignDir = make([]bool, len(d.ents))
	d.kids = make([]*pdir, len(d.ents))
	for i, e := range d.ents {
		name := e.Name()
		if strings.EqualFold(name, ".git") || !e.Type().IsRegular() {
			continue
		}
		p := join(d.rel, name)
		switch {
		case wk.rules.File(p):
			d.fate[i] = fateIgnored
		case !wk.early && !wk.isTracked(p):
			d.fate[i] = fateLater
		default:
			d.fate[i] = fateStat
			d.names = append(d.names, name)
		}
	}
	for i, e := range d.ents {
		name := e.Name()
		if strings.EqualFold(name, ".git") || e.Type()&fs.ModeSymlink != 0 || !e.Type().IsDir() {
			continue
		}
		p := join(d.rel, name)
		if wk.rules.Dir(p) {
			d.ignDir[i] = true
			continue
		}
		k := &pdir{rel: p, name: name, parent: d}
		d.kids[i] = k
		kids = append(kids, k)
	}
	d.planned = true
	if len(d.names) == 0 { // statAll's checks, which GuardEach makes before its first step
		if _, err := gitobj.GuardEach(wk.b, 0, func(int) statted { return statted{} }); err != nil && budgetErr(err) {
			d.sterr = err
			pw.stop(d.rel)
			return false, nil
		}
	}
	d.refs.Add(int32(len(kids)))
	if len(d.names) > 0 {
		d.refs.Add(1)
	}
	return len(d.names) > 0, kids
}

// statJob runs j's stat job on d: its files stat'ed in one guarded run
// (statAll), then the files file would read read and hashed, each in a
// guarded call of its own. The results are d's unless j was abandoned
// (false: the worker ends).
func (pw *pwalk) statJob(j *wjob) bool {
	d := j.d
	r := &statRes{}
	panicked := pw.run(func() { pw.statBody(j, r) })
	pw.mu.Lock()
	if j.abandoned { // its hold on d was let go by stopLocked
		pw.mu.Unlock()
		return false
	}
	delete(pw.running, j)
	if !panicked && r.yield { // back on the queue, d still held
		// d.st holds what is read so far: should a give-up abandon the
		// rest, the commit reaches no file it did not read.
		d.st, d.part, d.next, d.at = r.st, r.st, r.next, r.at
		pushDir(&pw.stats, d)
		pw.cond.Signal()
		pw.mu.Unlock()
		return true
	}
	if !panicked && !r.skipped {
		d.st, d.sterr = r.st, r.err
	}
	pw.endedLocked()
	pw.mu.Unlock()
	pw.release(d)
	return true
}

// statBody is a stat job's calls. It writes only r (and the reads into
// st, the job's own until the commit). Each step of its stat run and each
// read starts only while the walk has not given up before it. Before a read
// it stops for an earlier job waiting for a worker (r.yield).
func (pw *pwalk) statBody(j *wjob, r *statRes) {
	wk, d := pw.wk, j.d
	st, i0 := d.part, d.next
	if st == nil {
		if pw.past(d.rel) {
			r.skipped = true
			return
		}
		var err error
		st, err = wk.statAll(d.rel, d.f, d.names, func() bool { return pw.past(d.rel) })
		if err != nil {
			r.err = err
			pw.stop(d.rel)
			return
		}
	}
	for i := i0; i < len(st.got); i++ {
		s := &st.got[i]
		p := join(d.rel, d.names[i])
		if s.err != nil || s.k != kindFile || s.key.size > MaxFile {
			continue
		}
		if old, ok := pw.entries[p]; ok && old.key == s.key && !old.racy {
			continue
		}
		if pw.past(p) {
			break // file reads it, if the walk gets there
		}
		if pw.earlierWaits(p, j) {
			r.st, r.next, r.at, r.yield = st, i, p, true
			return
		}
		rd := &readRes{}
		rd.data, rd.open, rd.after, rd.err = readAt(wk.b, d.f, d.names[i], p, MaxFile)
		if rd.err == nil {
			rd.sum = Blob(sha256.Sum256(rd.data))
		}
		s.rd = rd
		if rd.err != nil && budgetErr(rd.err) {
			pw.stop(p)
			break
		}
	}
	r.st = st
}

// release lets go of one use of d's descriptor; the last closes it.
func (pw *pwalk) release(d *pdir) {
	if d.refs.Add(-1) != 0 || d.root || d.f == nil {
		return
	}
	d.f.Close()
	pw.mu.Lock()
	pw.open--
	pw.cond.Signal()
	pw.mu.Unlock()
}

// releaseLocked is release with pw.mu held.
func (pw *pwalk) releaseLocked(d *pdir) {
	if d.refs.Add(-1) != 0 || d.root || d.f == nil {
		return
	}
	d.f.Close()
	pw.open--
	pw.cond.Signal()
}

// stop records a give-up at p (a path in walk order): jobs after the first
// one are not run, as the serial walk would not have reached them.
func (pw *pwalk) stop(p string) {
	pw.mu.Lock()
	pw.stopLocked(p)
	pw.mu.Unlock()
}

func (pw *pwalk) stopLocked(p string) {
	if pw.stopped.Load() && !walkBefore(p, pw.stopAt) {
		return
	}
	pw.stopAt = p
	pw.stopped.Store(true)
	// Jobs running past it are abandoned: the walk does not wait for them
	// (the serial walk would not have started them), and a worker takes
	// each one's place.
	for j := range pw.running {
		if !walkBefore(p, j.d.pos()) {
			continue
		}
		j.abandoned = true
		delete(pw.running, j)
		if j.listing {
			pw.open-- // its directory, if it opens one, is closed by its worker
			pw.releaseLocked(j.d.parent)
		} else {
			pw.releaseLocked(j.d)
		}
		pw.live--
		pw.spawnLocked()
		pw.endedLocked()
	}
}

// past reports whether p comes after the first give-up in walk order.
func (pw *pwalk) past(p string) bool {
	if !pw.stopped.Load() {
		return false
	}
	pw.mu.Lock()
	defer pw.mu.Unlock()
	return walkBefore(pw.stopAt, p)
}

// pushDir and popDir keep a job list (pw.lists, pw.stats) a heap in walk
// order: the earliest job first, so the first give-up is the earliest and
// abandons everything after it.
func pushDir(hp *[]*pdir, d *pdir) {
	h := append(*hp, d)
	for i := len(h) - 1; i > 0; {
		j := (i - 1) / 2
		if !walkBefore(h[i].pos(), h[j].pos()) {
			break
		}
		h[i], h[j] = h[j], h[i]
		i = j
	}
	*hp = h
}

func popDir(hp *[]*pdir) *pdir {
	h := *hp
	d := h[0]
	n := len(h) - 1
	h[0] = h[n]
	h[n] = nil
	h = h[:n]
	for i := 0; ; {
		l, m := 2*i+1, i
		if l < n && walkBefore(h[l].pos(), h[m].pos()) {
			m = l
		}
		if r := l + 1; r < n && walkBefore(h[r].pos(), h[m].pos()) {
			m = r
		}
		if m == i {
			break
		}
		h[i], h[m] = h[m], h[i]
		i = m
	}
	*hp = h
	return d
}

// walkBefore reports whether the walk reaches a before b: a directory
// before what it holds, entries in name order.
func walkBefore(a, b string) bool {
	for {
		if a == b {
			return false
		}
		if a == "" {
			return true
		}
		if b == "" {
			return false
		}
		ca, ra, _ := strings.Cut(a, "/")
		cb, rb, _ := strings.Cut(b, "/")
		if ca != cb {
			return ca < cb
		}
		a, b = ra, rb
	}
}

// errNotWalked: the commit reached a directory the parallel walk did not
// plan. Never: it plans everything before the first give-up.
var errNotWalked = errors.New("internal error: the parallel walk skipped a directory before its first give-up")

// commit is list's loop over d's entries, in the serial walk's order, with
// the results of d's jobs.
func (wk *walker) commit(d *pdir) (*node, error) {
	n := &node{rel: d.rel, name: d.name}
	if d.sterr != nil {
		return nil, d.sterr
	}
	if !d.planned {
		return nil, fmt.Errorf("%s: %w", d.rel, errNotWalked)
	}
	st := d.st
	if st == nil {
		st = &dirStats{}
	}
	for i, e := range d.ents {
		name := e.Name()
		if strings.EqualFold(name, ".git") {
			continue
		}
		p := join(d.rel, name)
		switch t := e.Type(); {
		case t&fs.ModeSymlink != 0:
			wk.skipped.Symlinks = append(wk.skipped.Symlinks, p)
		case t.IsDir():
			if d.ignDir[i] {
				wk.ignored[p] = true
				wk.skipped.Ignored++
				continue
			}
			k := d.kids[i]
			switch {
			case k.err != nil:
				return nil, k.err
			case k.unread:
				wk.skipped.Unreadable++
				continue
			case k.nested:
				continue
			}
			kn, err := wk.commit(k)
			if err != nil {
				return nil, err
			}
			n.kids = append(n.kids, kn)
			n.cand += kn.cand
		case t.IsRegular():
			if d.fate[i] == fateIgnored {
				wk.ignored[p] = false
				wk.skipped.Ignored++
				continue
			}
			n.files = append(n.files, name)
			if d.fate[i] == fateLater {
				n.later++
				continue
			}
			// d's descriptor is closed: every read was made by its stat job.
			if err := wk.file(p, nil, name, st.take(name)); err != nil {
				return nil, err
			}
		default:
			wk.skipped.Special++
		}
	}
	n.cand += len(n.files)
	return n, nil
}
