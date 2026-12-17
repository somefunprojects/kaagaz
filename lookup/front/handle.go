package front

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// Mode is what an editor's lookups may use.
type Mode uint8

const (
	ModeGopls Mode = iota // gopls, started by the first question
	ModeIndex             // search only (refs and def refuse); gopls is never started
	ModeOff               // no lookups at all (the caller's to refuse; the front sees ErrOff)
)

// Status is gopls's state for an editor's worktree, as last changed.
type Status string

const (
	StatusOff       Status = "off"                     // the editor's mode is ModeIndex or ModeOff
	StatusStarting  Status = "starting"                // a question waits for gopls to start
	StatusLoading   Status = "loading"                 // the worktree was added to gopls; no question answered there since
	StatusReady     Status = "ready"                   // gopls holds the worktree as a folder and has answered there
	StatusStopped   Status = "stopped"                 // stopped by StopNow, or not running since the mode came back
	StatusIdle      Status = "stopped: idle"           // the worktree had no question for Options.Idle
	StatusCap       Status = "stopped: cap"            // stopped, or not started, to keep the cap (slots.go)
	StatusMemory    Status = "stopped: memory"         // over Options.MemLimit; the next question restarts it
	StatusElsewhere Status = "elsewhere"               // another process holds the repo's gopls (R49a)
	StatusFailed    Status = "failed"                  // gopls did not start, or exited under a question
	StatusDead      Status = "stopped: internal error" // the lookups service stopped on a panic for this process (R100); a new editor starts it fresh
)

// statusOf is the Status of a refused start.
func statusOf(err error) Status {
	switch {
	case errors.Is(err, lookup.ErrElsewhere):
		return StatusElsewhere
	}
	var re *lookup.RetryError
	if errors.As(err, &re) && strings.HasPrefix(re.Reason, busyReason) {
		return StatusCap
	}
	return StatusFailed
}

// Handle is one editor's use of a Front: its mode, its status, and the
// folders it asked in, dropped when it is released. A Handle is the
// editor's lookup.Answerer and overlay sink.
type Handle struct {
	fr     *Front
	root   string // the editor's worktree root (workspace ID.Root)
	notify func(Status)

	folders map[*folder]bool // asked in (Front.mu)

	mu       sync.Mutex // after Front.mu and repo.mu
	mode     Mode
	released bool
	stopGen  uint64 // raised by StopNow: a question begun before it is cut
	modeGen  uint64 // raised by every mode change
	last     Status
	modeStop bool // last is the "stopped" of a return to ModeGopls (ModeStopped)
	q        []Status
	sending  bool
	lost     []string               // files whose text another editor's close took out of gopls (Lost)
	loaded   atomic.Pointer[func()] // told when its worktree's load is swept (SetLoaded)
}

// SetLoaded gives h fn, run on its own goroutine each time the live gopls's load of h's worktree is swept (recheck) while h feeds; nil: none.
func (h *Handle) SetLoaded(fn func()) {
	defer safego.Catch("lookup/front: Handle.SetLoaded", h.caught(nil))
	h.loaded.Store(&fn)
}

var (
	_ lookup.Answerer    = (*Handle)(nil)
	_ lookup.Implementer = (*Handle)(nil) // else implementations would say "gopls off"
	_ lookup.Hoverer     = (*Handle)(nil)
)

// Handle returns an editor's handle on fr for the worktree root. notify,
// if not nil, gets every change of Status, in order, once per change, on a
// goroutine of the handle's that holds no lock (it may call the handle).
// Nothing is sent before the first change.
func (fr *Front) Handle(root string, mode Mode, notify func(Status)) *Handle {
	h := &Handle{fr: fr, root: root, notify: notify, mode: mode, folders: map[*folder]bool{}}
	withLock(&fr.mu, func() { fr.handles[h] = true })
	if mode != ModeGopls {
		h.push(StatusOff, false)
	}
	return h
}

// caught is the handler of an exported method's guard (defer
// safego.Catch(name, h.caught(&err)) first in each; guard_test.go): a panic
// in the lookups service's code marks it dead (die) and the method returns
// ErrDead (errp) or its zero values (R100).
func (h *Handle) caught(errp *error) func(what string, r any, stack []byte) {
	return func(what string, r any, stack []byte) {
		h.fr.die(what, r, stack)
		if errp != nil {
			*errp = h.fr.deadErr()
		}
	}
}

// Definition is the Front's, unless the mode keeps gopls off (ErrOff).
func (h *Handle) Definition(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (r0 lookup.Answer, err error) {
	defer safego.Catch("lookup/front: Handle.Definition", h.caught(&err))
	return h.fr.queryFor(ctx, h, at, snap, askDefinition, false)
}

// DefinitionAsIs is Definition sending gopls nothing (lookup.AsIs): only
// while it holds the worktree with snap's Go files as last sent.
func (h *Handle) DefinitionAsIs(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (r0 lookup.Answer, err error) {
	defer safego.Catch("lookup/front: Handle.DefinitionAsIs", h.caught(&err))
	return h.fr.queryFor(ctx, h, at, snap, askDefinition, true)
}

// Hover is DefinitionAsIs asking gopls's plain hover text, "" none
// (lookup.Hoverer): sends nothing, refuses unless gopls holds snap as sent,
// and refuses an answer another editor's unsaved text may have reached
// (Others: DefinitionAsIs's hits there are FedMoved).
func (h *Handle) Hover(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (text string, err error) {
	defer safego.Catch("lookup/front: Handle.Hover", h.caught(&err))
	return h.hover(ctx, at, snap, true)
}

// HoverSend is Hover after sending snap, as Definition does
// (lookup.HoverSender), but it never starts gopls and refuses "unsaved
// buffer" while any overlay is open (send).
func (h *Handle) HoverSend(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (text string, err error) {
	defer safego.Catch("lookup/front: Handle.HoverSend", h.caught(&err))
	return h.hover(ctx, at, snap, false)
}

func (h *Handle) hover(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, asIs bool) (text string, err error) {
	ans, err := h.fr.queryFor(ctx, h, at, snap, func(cl *goplsclient.Client, ctx context.Context, pos goplsclient.Position) (_ []goplsclient.Location, err error) {
		text, err = cl.Hover(ctx, pos)
		return nil, err
	}, asIs, !asIs)
	switch {
	case err != nil:
		return "", err
	case len(ans.Others) > 0:
		return "", &lookup.NotAsIs{Why: "other"}
	}
	return text, nil
}

// References is the Front's, unless the mode keeps gopls off (ErrOff).
func (h *Handle) References(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (r0 lookup.Answer, err error) {
	defer safego.Catch("lookup/front: Handle.References", h.caught(&err))
	return h.fr.queryFor(ctx, h, at, snap, askReferences, false)
}

// Implementations is the Front's, unless the mode keeps gopls off (ErrOff).
func (h *Handle) Implementations(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (r0 lookup.Answer, err error) {
	defer safego.Catch("lookup/front: Handle.Implementations", h.caught(&err))
	return h.fr.queryFor(ctx, h, at, snap, askImplementations, false)
}

// Open and Close are the Front's: overlays are kept whatever the mode, and
// the worktree is the handle's while it has any (Release forgets it).
func (h *Handle) Open(path string, version int64, text string) (err error) {
	defer safego.Catch("lookup/front: Handle.Open", h.caught(&err))
	return h.fr.open(path, version, text, h)
}

func (h *Handle) Close(path string) (err error) {
	defer safego.Catch("lookup/front: Handle.Close", h.caught(&err))
	return h.fr.close(path, h)
}

// Mode is the handle's mode.
func (h *Handle) Mode() Mode {
	defer safego.Catch("lookup/front: Handle.Mode", h.caught(nil))
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.mode
}

// SetMode changes the mode. Leaving ModeGopls drops the folders this
// editor alone asked in (and the gopls that holds no other); coming back
// starts nothing.
func (h *Handle) SetMode(m Mode) {
	defer safego.Catch("lookup/front: Handle.SetMode", h.caught(nil))
	var was Mode
	withLock(&h.mu, func() {
		was = h.mode
		h.mode = m
		if m != was {
			h.modeGen++
		}
	})
	switch {
	case m == was:
	case m != ModeGopls:
		for _, f := range h.fr.unuse(h) {
			h.fr.dropOrphan(f)
		}
		h.push(StatusOff, false)
	default:
		var f *folder
		withLock(&h.fr.mu, func() { f = h.fr.folders[h.root] })
		if f == nil {
			h.pushAs(StatusStopped, false, true)
			return
		}
		withLock(&f.r.mu, func() { // statuses change under it: none passes this one
			if f.in {
				var s Status
				withLock(&h.fr.mu, func() { s = f.status })
				if s != StatusLoading {
					s = StatusReady
				}
				h.push(s, false) // a running gopls holds the worktree (another editor's)
			} else {
				h.pushAs(StatusStopped, false, true)
			}
		})
	}
}

// ModeStopped: the status is the "stopped" a return to ModeGopls left, not
// StopNow's or another's (any later status clears it).
func (h *Handle) ModeStopped() bool {
	defer safego.Catch("lookup/front: Handle.ModeStopped", h.caught(nil))
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.modeStop
}

// Holds: a live gopls holds h's worktree, or a start is under way with a
// question of the worktree waiting and an editor in gopls mode using it (it
// loads it): an open has nothing to start. It takes repo.mu: never on the UI goroutine.
func (h *Handle) Holds() (held bool) {
	defer safego.Catch("lookup/front: Handle.Holds", h.caught(nil))
	var f *folder
	used := false
	withLock(&h.fr.mu, func() { f = h.fr.folders[h.root]; used = f != nil && f.users > 0 })
	if f != nil {
		withLock(&f.r.mu, func() { held = f.r.up != nil && f.inflight > 0 && used || f.r.cl != nil && f.in && !f.r.cl.Exited() })
	}
	return held
}

// gate refuses a question of h begun at stop generation gen once the mode
// keeps gopls off, the handle is released, or StopNow came since.
func (h *Handle) gate(gen uint64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.released:
		return lookup.ErrOff
	case h.mode != ModeGopls:
		return lookup.ErrIndexOnly
	case h.stopGen != gen:
		return &lookup.RetryError{Reason: string(StatusStopped)}
	}
	return nil
}

// StopNow stops the gopls of the editor's repository now (every worktree
// it holds; a start under way is cut). The next question starts it again.
func (h *Handle) StopNow() {
	defer safego.Catch("lookup/front: Handle.StopNow", h.caught(nil))
	withLock(&h.mu, func() { h.stopGen, h.modeStop = h.stopGen+1, false })
	var f *folder
	withLock(&h.fr.mu, func() {
		if f = h.fr.folders[h.root]; f == nil { // no record (forgotten after an empty start): its editors still hear the stop
			h.fr.setStatusLocked(&folder{root: h.root}, StatusStopped)
		}
	})
	if f != nil {
		h.fr.stopRepo(f.r, nil, StatusStopped, nil)
	}
}

// Release ends the handle (the editor closes or sleeps): no status is sent
// after it, and its unsaved texts leave gopls. It does not block.
func (h *Handle) Release() {
	defer safego.Catch("lookup/front: Handle.Release", h.caught(nil))
	withLock(&h.mu, func() { h.released, h.q = true, nil })
	// Its folders stay in their gopls, and the gopls runs on, until the
	// idle tick drops them (Options.Idle after their last question): an
	// editor that sleeps or closes and comes back within that time finds
	// its worktree loaded. A record no gopls holds goes now.
	for _, f := range h.fr.unuse(h) {
		h.fr.goBg(func() { h.fr.forget(f.r) })
	}
	withLock(&h.fr.mu, func() { delete(h.fr.handles, h) })
}

// offAt reports an editor on root whose mode keeps gopls off (Front.mu
// held): its folder, once no editor uses it, is dropped at once, not at
// idle.
func (fr *Front) offAt(root string) bool {
	for h := range fr.handles {
		if h.root != root {
			continue
		}
		var off bool
		withLock(&h.mu, func() { off = !h.released && h.mode != ModeGopls })
		if off {
			return true
		}
	}
	return false
}

// unuse forgets h's folders and returns those no handle uses now.
func (fr *Front) unuse(h *Handle) (orphans []*folder) {
	var had []*folder
	withLock(&fr.mu, func() {
		for f := range h.folders {
			had = append(had, f)
			if f.users--; f.users == 0 {
				f.orphan = true
				orphans = append(orphans, f)
			}
		}
		clear(h.folders)
	})
	for _, f := range had {
		fr.goBg(func() { fr.dropOverlays(f, h) })
	}
	return orphans
}

// dropOverlays takes h's unsaved texts out of f and its gopls (didClose)
// unless h is back in gopls mode: an editor that leaves gopls mode or is
// released feeds no gopls, even one other editors keep running.
func (fr *Front) dropOverlays(f *folder, h *Handle) {
	f.mu.Lock()
	defer f.mu.Unlock()
	begin, end := f.changing()
	defer end()
	if h.feeds() {
		return // gopls again: its feed owns them
	}
	cl := f.live()
	for p, o := range f.ov {
		if o.by != h {
			delete(o.fed, h) // h feeds nothing here now
			continue
		}
		delete(f.ov, p)
		o.lose(p, h)
		if cl != nil && o.sentTo == cl {
			begin()
			if err := cl.DidClose(fr.ctx, p); err != nil {
				fr.failed(f.r, cl, err)
			}
			f.unsend(p)
		}
	}
}

// Lost returns, once, the files (absolute) whose unsaved text this editor
// fed and gopls no longer holds: another editor's text of the file replaced
// it, then was closed. The feed sends each again.
func (h *Handle) Lost() (paths []string) {
	defer safego.Catch("lookup/front: Handle.Lost", h.caught(nil))
	h.mu.Lock()
	defer h.mu.Unlock()
	paths, h.lost = h.lost, nil
	return paths
}

// ModeNow is the mode and how many times it changed: a feed that saw
// another count resends everything (the texts were dropped meanwhile).
func (h *Handle) ModeNow() (Mode, uint64) {
	defer safego.Catch("lookup/front: Handle.ModeNow", h.caught(nil))
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.mode, h.modeGen
}

// Gopls is the gopls of the editor's repository now, nil none: an answer
// of one checked under another crossed a restart.
func (h *Handle) Gopls() (cl *goplsclient.Client) {
	defer safego.Catch("lookup/front: Handle.Gopls", h.caught(nil))
	var f *folder
	withLock(&h.fr.mu, func() { f = h.fr.folders[h.root] })
	if f != nil {
		withLock(&f.r.mu, func() { cl = f.r.cl })
	}
	return cl
}

// ErrNotFed: Open refused a text because the editor is not in gopls mode.
var ErrNotFed = errors.New("not fed: lookups are not in gopls mode")

// feeds: h may feed gopls (its mode is gopls and it is not released).
func (h *Handle) feeds() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.released && h.mode == ModeGopls
}

// forget deletes r's folder records that no editor holds and no gopls
// serves (their overlays with them), and r's once it has none and runs
// nothing. A Front asked directly (no handles) keeps its records.
func (fr *Front) forget(r *repo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fr.mu.Lock()
	defer fr.mu.Unlock()
	r.folders = slices.DeleteFunc(r.folders, func(f *folder) bool {
		gone := f.orphan && f.users == 0 && !f.in && f.inflight == 0
		if gone && fr.folders[f.root] == f {
			delete(fr.folders, f.root)
		}
		return gone
	})
	if len(r.folders) == 0 && r.cl == nil && r.up == nil && r.stopping == nil && fr.repos[r.common] == r {
		delete(fr.repos, r.common)
	}
}

// dropOrphan drops f in the background if no handle uses it (any more),
// and its gopls if that holds no folder and answers no query (one started
// for a question that never added its folder included).
func (fr *Front) dropOrphan(f *folder) {
	fr.goBg(func() {
		orphan := func() bool {
			fr.mu.Lock()
			defer fr.mu.Unlock()
			return f.orphan
		}
		fr.dropFolder(f, StatusStopped, false, orphan)
		r := f.r
		var cl *goplsclient.Client
		withLock(&r.mu, func() { cl = r.cl })
		if cl != nil && orphan() {
			fr.stopRepo(r, cl, StatusStopped, func() bool { return r.nloaded == 0 && r.inflight == 0 })
		}
		fr.forget(r)
	})
}

// queryFor is query for a handle: refused unless its mode is ModeGopls;
// the folder asked in is counted as the handle's.
func (fr *Front) queryFor(ctx context.Context, h *Handle, at lookup.Loc, snap *workspace.Snapshot, call ask, asIs bool, hover ...bool) (ans lookup.Answer, err error) {
	// A panic in the question is the lookups service's: it stops (die),
	// the asker gets ErrDead, the caller's goroutine goes on (R100).
	defer safego.Catch("lookup/front: a question", func(what string, r any, stack []byte) {
		fr.die(what, r, stack)
		ans, err = lookup.Answer{}, fr.deadErr()
	})
	var gen uint64
	withLock(&h.mu, func() { gen = h.stopGen })
	if err := h.gate(gen); err != nil {
		return lookup.Answer{}, err
	}
	return fr.query(ctx, at, snap, call, &asker{h: h, gen: gen, asIs: asIs, hover: len(hover) > 0 && hover[0]})
}

// asker is a question's handle and the stop generation it began at; the
// front checks it again before it waits or starts (acquire): a mode
// change, Release or StopNow that came after the question began wins.
type asker struct {
	h     *Handle
	gen   uint64
	asIs  bool // send gopls nothing (Front.asIs)
	hover bool // HoverSend: never starts gopls (acquireStep), refuses an overlay (send)
}

// use counts f as h's (h may be nil: a Front asked directly), only while
// h's mode is gopls: an editor in index or off mode is never a user of a
// folder (idle, cap, records). Under Front.mu, as unuse: a mode change or
// Release either sees the count or is seen here. false: f was forgotten
// since it was routed (route again).
func (fr *Front) use(h *Handle, f *folder) bool {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if fr.folders[f.root] != f {
		return false
	}
	if h == nil || h.folders[f] || !fr.handles[h] || h.Mode() != ModeGopls {
		return true
	}
	h.folders[f] = true
	f.users++
	f.orphan = false
	return true
}

// setStatus records f's status and tells the handles of its worktree that
// use gopls.
func (fr *Front) setStatus(f *folder, s Status) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.setStatusLocked(f, s)
}

// setStatusLocked is setStatus with Front.mu held.
func (fr *Front) setStatusLocked(f *folder, s Status) {
	f.status = s
	for h := range fr.handles {
		if h.root == f.root {
			h.push(s, true)
		}
	}
}

// push queues s unless it is the last one sent, or comes from a folder
// while the mode keeps gopls off; one goroutine sends.
func (h *Handle) push(s Status, folder bool) { h.pushAs(s, folder, false) }

// pushAs is push; modeBack marks SetMode's "stopped" (ModeStopped), which
// every later push clears, a repeated "stopped" too.
func (h *Handle) pushAs(s Status, folder, modeBack bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.modeStop = modeBack
	if h.released || s == h.last || folder && h.mode != ModeGopls {
		return
	}
	h.last = s // Status reads it, callback or none
	if h.notify == nil {
		return
	}
	h.q = append(h.q, s)
	if !h.sending {
		h.sending = true
		safego.Go("lookup/front: telling a status", h.fr.die, h.send)
	}
}

func (h *Handle) send() {
	for {
		var s Status
		more := false
		withLock(&h.mu, func() {
			if len(h.q) == 0 || h.released {
				h.sending = false
				return
			}
			s, more = h.q[0], true
			h.q = h.q[1:]
		})
		if !more {
			return
		}
		h.notify(s)
	}
}

// Doing is what gopls is doing for the editor's worktree, in editor
// speak, while a question of its waits ("" when it waits for nothing):
// "starting" (or "restarting: over memory limit" after a memory stop),
// what gopls said it does ($/progress: "loading packages", Since its
// begin), "loading packages" before the worktree is added, else
// "type-checking". A zero since: count from the question.
func (h *Handle) Doing() (what string, since time.Time) {
	defer safego.Catch("lookup/front: Handle.Doing", h.caught(nil))
	if !h.feeds() { // released, or gopls off for this editor
		return "", time.Time{}
	}
	var f *folder
	withLock(&h.fr.mu, func() { f = h.fr.folders[h.root] })
	if f == nil {
		return "starting", time.Time{}
	}
	r := f.r
	var cl *goplsclient.Client
	withLock(&r.mu, func() {
		switch {
		case r.cl == nil && r.memNext:
			what = "restarting: over memory limit"
		case r.cl == nil:
			what = "starting"
		case !f.in:
			what = "loading packages"
		default:
			cl, what = r.cl, "type-checking"
		}
	})
	if cl != nil {
		if w := cl.Working(); w != nil {
			return w.What, w.Since
		}
	}
	return what, time.Time{}
}

// HoverReady is "" while gopls holds h's worktree loaded, has answered
// there and no overlay is open (its folder's state, not h's last status);
// else the as-is refusal for that state. A rest walks only once it is ""
// (lookup.LookupHover). Locks: Front.mu alone (the folder), then f.mu and
// under it Front.mu, let go, then r.mu: f.mu first as send; never r.mu+Front.mu.
func (h *Handle) HoverReady() string {
	defer safego.Catch("lookup/front: Handle.HoverReady", h.caught(nil))
	var f *folder
	var st Status
	withLock(&h.fr.mu, func() { f = h.fr.folders[h.root] })
	if f != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		withLock(&h.fr.mu, func() { st = f.status })
	}
	switch {
	case !h.feeds():
		return lookup.ErrIndexOnly.Error()
	case st == StatusStarting || st == StatusLoading:
		return "gopls loading"
	case st != StatusReady || f.live() == nil: // stopped, failed, elsewhere; a closed or dead front
		return "gopls not running"
	case f.load.Load() != nil:
		return "gopls loading"
	case len(f.ov) > 0: // no didOpen at a load, no answer in an unsaved text (send)
		return "unsaved buffer"
	}
	return ""
}

// Status is the last status sent ("" before any).
func (h *Handle) Status() Status {
	defer safego.Catch("lookup/front: Handle.Status", h.caught(nil))
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}
