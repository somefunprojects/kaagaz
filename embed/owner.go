package embed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// One owner per StateDir for the process (DECISIONS.md, "One owner per
// StateDir"). The Editors that use a StateDir are its tenants, one after
// another, each holding a ticket (holder). The owner outlives them: it
// holds `lock`, an os.Root of the folder (a write through it never
// reaches a folder made later at that path, which is another owner), the
// comments journal's one descriptor and size counter, and one serial
// queue on which every write into StateDir is made (session.json, the
// journal's appends and rewrites, New's sweeps and opens) and New's reads.
//
// The promise, per file in StateDir: nothing of an older Editor lands
// after anything a newer one wrote or read.
//   - Done seals the old ticket (a New need not come). A queued job of a
//     sealed ticket is dropped, and the ticket is looked at again
//     immediately before each job's final step (the rename, the append):
//     a job past that look when Done closes may still land ("maybe kept"
//     in Err), before anything that comes after it on the queue.
//   - A New takes a fresh ticket at once. It reads only once every older
//     ticket is sealed (or let go) and no job is under way: on the host's
//     thread it does not wait for a job under way (a disk stuck in the
//     kernel); it says "not kept yet" and reads off the thread when the
//     queue gets there (handWait at most).
//   - `lock` is let go when the queue is idle and no ticket is unsealed.
//
// The review marks (marks.json) are not on this queue: their writer is
// the file's (reviewdoc), and a change queued there is the next
// Editor's to read. It writes through a handle of this owner's folder
// (OpenRootFileStore), so never into a folder made later at its path.
// A second process is fenced by `lock` and the
// journal's flock only (unix; not elsewhere: lock_other.go).

// errSealed: the job's Editor let go of StateDir (Done, or its release)
// before the job's final step: nothing of it was written.
var errSealed = errors.New("not written: this editor had let go of the state (Done)")

// errNotYet: every older Editor has let go (Done), but a write of one is
// still under way (a disk stuck in the kernel): this one reads after it.
var errNotYet = fmt.Errorf("%w: the state is not kept yet, an earlier editor's write to it is still under way", errHanding)

// owners: the StateDir owners of this process, by stateKey (holders' lock).
var owners = map[string]*stateOwner{}

type stateOwner struct {
	key    string
	dir    string // the folder as resolved when the owner was made
	root   *os.Root
	unlock func() // `lock`

	// under holders' lock
	tenants  []*holder // tickets not let go (sealed ones too)
	q        []*stateJob
	running  *stateJob // the job under way (its ticket was unsealed when it began)
	working  bool      // the queue's goroutine is running
	retired  bool
	changed  chan struct{} // closed and remade when a ticket or the queue changes
	journals map[string]*comments.FileJournal
}

type stateJob struct {
	h    *holder
	what string
	fn   func(live func() bool) error
	err  error
	done chan struct{}
}

// stateJobHook, if set, runs in a job just before its final step (after
// the ticket was found unsealed), with the owner's folder and what the
// job writes (tests: a call parked there, or stuck in the kernel).
var stateJobHook atomic.Pointer[func(dir, what string)]

func (o *stateOwner) finalStep(what string) {
	if h := stateJobHook.Load(); h != nil {
		(*h)(o.dir, what)
	}
}

// openOwner makes dir's owner: its os.Root and its `lock` (ErrLocked: an
// Editor of another process has it). Holders' lock held.
func openOwner(dir, key string) (*stateOwner, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	f, err := root.OpenFile("lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		root.Close()
		return nil, err
	}
	unlock, err := comments.LockFile(f)
	if err != nil {
		f.Close()
		root.Close()
		return nil, err
	}
	return &stateOwner{key: key, dir: dir, root: root, unlock: unlock, changed: make(chan struct{}), journals: map[string]*comments.FileJournal{}}, nil
}

// broadcast wakes whoever waits on the owner's tickets or queue.
func (o *stateOwner) broadcast() {
	close(o.changed)
	o.changed = make(chan struct{})
}

// retireIfIdle lets go of `lock`, the journals and the folder once no job
// is queued or under way and every ticket is sealed. Holders' lock held.
func (o *stateOwner) retireIfIdle() {
	if o.retired || o.running != nil || len(o.q) > 0 {
		return
	}
	for _, t := range o.tenants {
		if !t.sealed {
			return
		}
	}
	o.retired = true
	if owners[o.key] == o {
		delete(owners, o.key)
	}
	for _, j := range o.journals {
		j.Close()
	}
	o.journals = nil
	o.unlock()
	o.root.Close()
	o.broadcast()
}

// register gives e a ticket on dir's owner (making it, with `lock`, if
// there is none). ErrLocked: an Editor that is not closing has it, here
// or in another process.
func (e *Editor) register(dir string) (*holder, error) {
	key := stateKey(dir) // by identity: any spelling of the folder is one StateDir
	holders.Lock()
	defer holders.Unlock()
	o := owners[key]
	if o == nil {
		var err error
		if o, err = openOwner(dir, key); err != nil {
			return nil, err
		}
		owners[key] = o
	}
	for _, t := range o.tenants {
		if !t.sealed && !t.closing {
			o.retireIfIdle()
			return nil, comments.ErrLocked
		}
	}
	h := &holder{released: make(chan struct{}), closing: e.isClosed(), o: o, key: key, dir: dir, report: e.panicked}
	o.tenants = append(o.tenants, h)
	holders.m[key], e.hold = h, h
	return h, nil
}

// await waits until h may read StateDir: every older ticket sealed or let
// go (at most wait), then no job under way (at most queueWait: 0 on the
// host's thread, which never waits on another Editor's write).
// errHanding when either runs out; ctx's error if it ends first.
func (h *holder) await(ctx context.Context, wait, queueWait time.Duration) error {
	start := time.Now()
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		holders.Lock()
		o := h.o
		older := false
		for _, u := range o.tenants {
			if u != h && !u.sealed {
				older = true
			}
		}
		idle, sealed, ch := o.running == nil, h.sealed, o.changed
		holders.Unlock()
		switch {
		case sealed:
			return errHanding
		case !older && idle:
			return nil
		case !older && time.Since(start) >= queueWait:
			return errNotYet
		case older && time.Since(start) >= wait:
			return errHanding
		}
		if !older {
			t.Reset(max(queueWait-time.Since(start), 0))
		}
		select {
		case <-ch:
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// take takes dir for e: a ticket, then its turn (await, wait each). The
// returned func lets go of it (session.release).
func (e *Editor) take(dir string, wait time.Duration) (func(), error) {
	h, err := e.register(dir)
	if err != nil {
		return nil, err
	}
	if err := h.await(e.ctx, wait, wait); err != nil {
		h.leave()
		return nil, err
	}
	return h.leave, nil
}

// seal ends h: none of its jobs starts from now, and one under way is
// looked at again before its final step. Holders' lock held.
func (h *holder) sealLocked() {
	if h.o == nil || h.sealed {
		return
	}
	h.sealed = true
	if holders.m[h.key] == h {
		delete(holders.m, h.key)
	}
	h.o.broadcast()
	h.o.retireIfIdle()
}

func (h *holder) seal() {
	if h == nil {
		return
	}
	holders.Lock()
	defer holders.Unlock()
	h.sealLocked()
}

// leave seals h and lets go of it (once).
func (h *holder) leave() {
	holders.Lock()
	defer holders.Unlock()
	h.sealLocked()
	if h.left {
		return
	}
	h.left = true
	o := h.o
	for i, t := range o.tenants {
		if t == h {
			o.tenants = append(o.tenants[:i:i], o.tenants[i+1:]...)
			break
		}
	}
	close(h.released)
	o.broadcast()
}

// live reports whether h is not sealed: looked at immediately before a
// job's final step.
func (h *holder) live() bool {
	holders.Lock()
	defer holders.Unlock()
	return !h.sealed
}

// land is the ticket's last look before a job's final step (a rename, an
// append): false once h is sealed; else the write is counted as past that
// look until the returned done runs (deferred: a panic in the step
// uncounts it too). Done's Err says "maybe kept" for each file with a
// write counted at Done (sealAndSay, pastLook). Look and count are one
// step under holders' lock: none slips between them and the seal.
func (h *holder) land(what string) (done func(), ok bool) {
	holders.Lock()
	defer holders.Unlock()
	if h.sealed {
		return nil, false
	}
	if h.past == nil {
		h.past = map[string]int{}
	}
	h.past[what]++
	return func() {
		holders.Lock()
		defer holders.Unlock()
		if h.past[what]--; h.past[what] == 0 {
			delete(h.past, what)
		}
	}, true
}

// pastLook is the files with a write past its last look (land), sorted.
func (h *holder) pastLook() []string {
	if h == nil {
		return nil
	}
	holders.Lock()
	defer holders.Unlock()
	return slices.Sorted(maps.Keys(h.past))
}

// do runs fn on h's owner's queue and waits for it. errSealed, without
// running it, once h is sealed. A panic in fn is reported (R100) and is
// the job's error; the queue goes on.
func (h *holder) do(what string, fn func(live func() bool) error) error {
	o := h.o
	holders.Lock()
	if h.sealed || o.retired {
		holders.Unlock()
		return errSealed
	}
	j := &stateJob{h: h, what: what, fn: fn, done: make(chan struct{})}
	o.q = append(o.q, j)
	if !o.working {
		o.working = true
		safego.Go("embed: StateDir's queue", safego.Unowned, o.work) // every job guarded (run)
	}
	holders.Unlock()
	<-j.done
	return j.err
}

// onQueue runs fn on h's queue as a read or open of New's; a panic in it
// is raised again on the caller's goroutine (New's error, R100), and
// errSealed if h was sealed first.
func (h *holder) onQueue(what string, fn func()) error {
	var p any
	err := h.do(what, func(func() bool) error {
		defer func() { p = recover() }()
		fn()
		return nil
	})
	if p != nil {
		panic(p)
	}
	return err
}

func (o *stateOwner) work() {
	for {
		holders.Lock()
		var j *stateJob
		for len(o.q) > 0 && j == nil {
			j, o.q = o.q[0], o.q[1:]
			if j.h.sealed {
				j.err = errSealed
				close(j.done)
				j = nil
			}
		}
		if j == nil {
			o.working = false
			o.broadcast()
			o.retireIfIdle()
			holders.Unlock()
			return
		}
		o.running = j
		holders.Unlock()
		j.err = o.run(j)
		holders.Lock()
		o.running = nil
		o.broadcast()
		holders.Unlock()
		close(j.done)
	}
}

// run runs one job; a panic is reported to its Editor and is the job's
// error (a report that panics again, strict tests, too): the queue goes on.
func (o *stateOwner) run(j *stateJob) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("embed: internal error in a StateDir write (%s): %v", j.what, p)
		}
	}()
	safego.Run("embed: a StateDir write ("+j.what+")", func(what string, r any, stack []byte) {
		err = fmt.Errorf("embed: internal error in a StateDir write (%s): %v", j.what, r)
		if j.h.report != nil {
			j.h.report(what, r, stack)
		}
	}, func() { err = j.fn(j.h.live) })
	return err
}

// ---------------------------------------------------------------- session.json

// replaceSession replaces session.json with data through the owner's
// root: a temporary file, synced; the ticket looked at; renamed; the
// folder synced. A write that does not rename (an error, a panic) leaves
// no temporary file.
func (o *stateOwner) replaceSession(h *holder, data []byte) (err error) {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	tmp := "session.json.tmp" + hex.EncodeToString(raw[:])
	f, err := o.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed { // an error or a panic before the rename
			o.root.Remove(tmp)
		}
	}()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	landed, ok := h.land("session.json")
	if !ok {
		return errSealed
	}
	defer landed()
	o.finalStep("session.json")
	if err := o.root.Rename(tmp, "session.json"); err != nil {
		return err
	}
	renamed = true
	return o.syncDir(".")
}

func (o *stateOwner) syncDir(rel string) error {
	d, err := o.root.Open(rel)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// sweepSession removes what a write of the session left when it did not
// finish (a crash). On the queue: no write of the session is under way.
func (o *stateOwner) sweepSession() {
	stale, err := fs.Glob(o.root.FS(), "session.json.tmp*")
	if err != nil {
		return
	}
	for _, f := range stale {
		o.root.Remove(f)
	}
}

// ---------------------------------------------------------------- the journal

// journal is h's view of the journal at name (under StateDir), opened on
// the owner's root if it is not open yet: one descriptor and one size
// counter for the process, whichever Editor appends. On the queue.
func (h *holder) journal(name string) (*stateJournal, error) {
	o := h.o
	fsys := rootFS{o, h.dir}
	key, err := fsys.rel(name) // by its name in the folder: any spelling of StateDir is one journal
	if err != nil {
		return nil, err
	}
	holders.Lock()
	fj := o.journals[key]
	holders.Unlock()
	if fj == nil {
		if fj, err = comments.OpenFileJournal(name, comments.FileOptions{FS: fsys}); err != nil {
			return nil, err
		}
		holders.Lock()
		o.journals[key] = fj
		holders.Unlock()
	}
	sj := &stateJournal{h: h, fj: fj}
	sj.direct.Store(true) // the Book is opened on the queue (openJournal): its Load and Uncertain records go straight
	return sj, nil
}

// stateJournal is one Editor's Journal over its owner's FileJournal:
// each call a job on the queue, refused once the Editor is sealed.
type stateJournal struct {
	h      *holder
	fj     *comments.FileJournal
	direct atomic.Bool // on the queue already (the open): no job
	closed atomic.Bool
}

func (s *stateJournal) Load() (recs [][]byte, rep comments.JournalReport, err error) {
	if s.closed.Load() {
		return nil, rep, comments.ErrClosed
	}
	if s.direct.Load() {
		return s.fj.Load()
	}
	err = s.h.do("comments.jsonl", func(func() bool) error {
		var lerr error
		recs, rep, lerr = s.fj.Load()
		return lerr
	})
	return recs, rep, err
}

func (s *stateJournal) Append(rec []byte) error {
	if s.closed.Load() {
		return comments.ErrClosed
	}
	if s.direct.Load() {
		return s.fj.Append(rec)
	}
	return s.h.do("comments.jsonl", func(func() bool) error {
		landed, ok := s.h.land("comments.jsonl")
		if !ok {
			return errSealed
		}
		defer landed()
		s.h.o.finalStep("comments.jsonl")
		return s.fj.Append(rec) // write, fsync and its undo: one step, nothing between
	})
}

// Rewrite (Book.Compact; no caller in the editor today) is a job as an
// append is.
func (s *stateJournal) Rewrite(recs [][]byte) error {
	if s.closed.Load() {
		return comments.ErrClosed
	}
	if s.direct.Load() {
		return s.fj.Rewrite(recs)
	}
	return s.h.do("comments.jsonl", func(func() bool) error {
		landed, ok := s.h.land("comments.jsonl")
		if !ok {
			return errSealed
		}
		defer landed()
		s.h.o.finalStep("comments.jsonl")
		return s.fj.Rewrite(recs)
	})
}

// Close ends this Editor's use; the file stays open for the next one
// (the owner closes it when it retires).
func (s *stateJournal) Close() error {
	s.closed.Store(true)
	return nil
}

// rootFS is comments.FS on the owner's root: names are absolute, under
// base, the folder as the tenant spells it (the owner's is the first
// tenant's spelling: another case, a link, is the same folder).
type rootFS struct {
	o    *stateOwner
	base string
}

func (r rootFS) rel(name string) (string, error) {
	rel, err := filepath.Rel(r.base, name)
	if err != nil || !filepath.IsLocal(rel) && rel != "." {
		return "", fmt.Errorf("embed: %s is not under the state folder %s", name, r.base)
	}
	return rel, nil
}

func (r rootFS) MkdirAll(dir string, perm os.FileMode) error {
	rel, err := r.rel(dir)
	if err != nil {
		return err
	}
	return r.o.root.MkdirAll(rel, perm)
}

func (r rootFS) Stat(name string) (os.FileInfo, error) {
	rel, err := r.rel(name)
	if err != nil {
		return nil, err
	}
	return r.o.root.Stat(rel)
}

func (r rootFS) Lock(name string) (func(), error) {
	rel, err := r.rel(name)
	if err != nil {
		return nil, err
	}
	f, err := r.o.root.OpenFile(rel, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	unlock, err := comments.LockFile(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return unlock, nil
}

func (r rootFS) OpenAppend(name string, create, excl bool) (comments.File, error) {
	rel, err := r.rel(name)
	if err != nil {
		return nil, err
	}
	flag := os.O_RDWR | os.O_APPEND
	if create {
		flag |= os.O_CREATE
	}
	if excl {
		flag |= os.O_EXCL
	}
	f, err := r.o.root.OpenFile(rel, flag, 0o600)
	if err != nil {
		return nil, err // never a typed nil in the interface
	}
	return f, nil
}

func (r rootFS) ReadFile(name string) ([]byte, error) {
	rel, err := r.rel(name)
	if err != nil {
		return nil, err
	}
	return r.o.root.ReadFile(rel)
}

func (r rootFS) Rename(from, to string) error {
	rf, err := r.rel(from)
	if err != nil {
		return err
	}
	rt, err := r.rel(to)
	if err != nil {
		return err
	}
	return r.o.root.Rename(rf, rt)
}

func (r rootFS) Remove(name string) error {
	rel, err := r.rel(name)
	if err != nil {
		return err
	}
	return r.o.root.Remove(rel)
}

func (r rootFS) Glob(pattern string) ([]string, error) {
	rel, err := r.rel(pattern)
	if err != nil {
		return nil, err
	}
	m, err := fs.Glob(r.o.root.FS(), filepath.ToSlash(rel))
	if err != nil {
		return nil, err
	}
	for i := range m {
		m[i] = filepath.Join(r.base, filepath.FromSlash(m[i]))
	}
	return m, nil
}

func (r rootFS) SyncDir(dir string) error {
	rel, err := r.rel(dir)
	if err != nil {
		return err
	}
	return r.o.syncDir(rel)
}
