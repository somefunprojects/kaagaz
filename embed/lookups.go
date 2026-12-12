package embed

import (
	"context"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
)

// LookupMode is what the editor's lookups may use (ServeOptions.Lookups).
type LookupMode = front.Mode

const (
	LookupGopls = front.ModeGopls // gopls, started by the first question in the worktree (never at Open)
	LookupIndex = front.ModeIndex // search only: refs and definitions refuse; gopls is never started
	LookupOff   = front.ModeOff   // no lookups at all
)

// LookupStatus is gopls's state for the editor's worktree (EvLookups).
type LookupStatus = front.Status

// lookupCtl is the Editor's hold on Serve's lookups: the mode asked before
// they exist, then the handle.
type lookupCtl struct {
	mu            sync.Mutex
	set           bool
	want          LookupMode
	h             *front.Handle
	remoteSending bool
	remoteDirty   bool
	remoteMode    LookupMode
}

// mode is the mode to start with: SetLookupMode's, else ServeOptions'.
func (c *lookupCtl) mode(o LookupMode) LookupMode {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.set {
		c.want = o
	}
	return c.want
}

// attach hands over the handle (nil when the root cannot be read), with any mode
// set meanwhile.
func (c *lookupCtl) attach(h *front.Handle) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.h = h
	if h != nil {
		h.SetMode(c.want)
	}
}

func lookupModeString(m LookupMode) string {
	switch m {
	case LookupIndex:
		return remote.LookupModeIndex
	case LookupOff:
		return remote.LookupModeOff
	default:
		return remote.LookupModeGopls
	}
}

func (e *Editor) attachRemoteHooks(rc *remote.Client) {
	rc.SetEditor(remoteEditor{e: e})
	unsub := rc.AddLookupStatusListener(func(st string) {
		e.post(Event{Kind: EvLookups, Lookups: LookupStatus(st)})
	})
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		unsub()
		return
	}
	e.unsubRemoteLookups = unsub
	e.mu.Unlock()
}

// SetLookupMode changes the lookups' mode at once: LookupIndex and
// LookupOff drop this editor's worktree from its gopls (which exits when no
// editor holds a worktree in it); LookupGopls starts nothing until the
// next question. Before Serve has made the lookups it sets their first
// mode.
func (e *Editor) SetLookupMode(m LookupMode) {
	defer safego.Catch("embed: Editor.SetLookupMode", e.caught(nil))
	e.lk.mu.Lock()
	e.lk.set, e.lk.want = true, m
	h := e.lk.h
	if rc := e.opts.Remote; rc != nil {
		e.lk.remoteMode = m
		e.lk.remoteDirty = true
		start := !e.lk.remoteSending
		if start {
			e.lk.remoteSending = true
		}
		e.lk.mu.Unlock()
		if start {
			if !e.spawn(func() { e.drainRemoteLookupMode(rc) }) {
				e.lk.mu.Lock()
				e.lk.remoteSending = false
				e.lk.mu.Unlock()
			}
		}
		return
	}
	e.lk.mu.Unlock()
	if h != nil {
		h.SetMode(m)
	}
}

func (e *Editor) drainRemoteLookupMode(rc *remote.Client) {
	for {
		e.lk.mu.Lock()
		if !e.lk.remoteDirty || e.ctx.Err() != nil {
			e.lk.remoteSending = false
			e.lk.mu.Unlock()
			return
		}
		m := e.lk.remoteMode
		e.lk.remoteDirty = false
		e.lk.mu.Unlock()

		ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
		_ = rc.SetLookupMode(ctx, lookupModeString(m))
		cancel()
	}
}

// StopLookups stops the gopls of the editor's repository now (every
// worktree it holds); the next question starts it again. By-name index
// answers go on meanwhile. Nothing happens before Serve's first question.
func (e *Editor) StopLookups() {
	defer safego.Catch("embed: Editor.StopLookups", e.caught(nil))
	if rc := e.opts.Remote; rc != nil {
		e.spawn(func() {
			ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
			defer cancel()
			_ = rc.StopLookups(ctx)
		})
		return
	}
	e.lk.mu.Lock()
	h := e.lk.h
	e.lk.mu.Unlock()
	if h != nil {
		h.StopNow()
	}
}

// LookupStatus is gopls's latest status for the editor's worktree (""
// before any question).
func (e *Editor) LookupStatus() LookupStatus {
	defer safego.Catch("embed: Editor.LookupStatus", e.caught(nil))
	if rc := e.opts.Remote; rc != nil {
		return LookupStatus(rc.LookupStatus())
	}
	e.lk.mu.Lock()
	h := e.lk.h
	e.lk.mu.Unlock()
	if h == nil {
		return ""
	}
	return h.Status()
}
