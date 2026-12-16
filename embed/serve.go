package embed

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/lookup/serve"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// ServeOptions are Serve's.
type ServeOptions struct {
	// Workspace is the host's id of this workspace, stated in the handshake;
	// the host sets the same id as KGZ_WORKSPACE in its terminals, and a kgz
	// that states another one is refused (R31(2)). The process's own
	// KGZ_WORKSPACE is never used: it is the launcher's.
	Workspace string
	// Peer names this editor in handshake errors ("" = "embedded editor").
	Peer string

	// Lookups is the lookups' mode (LookupGopls, the zero value;
	// LookupIndex; LookupOff); Editor.SetLookupMode changes it.
	Lookups LookupMode
	// LookupIdle: a worktree with no question this long is dropped from
	// its gopls, which exits when it holds none (0 = 15 min).
	// LookupCap: the most gopls processes of every kaagaz editor of this
	// user on the machine (0 = 3, < 0 = no cap); at the cap the least
	// recently asked one stops for the newcomer. LookupMemory: a gopls
	// whose footprint passes it (bytes; macOS) is stopped and restarted
	// warm by the next question (0 = off). Editors of one process share
	// one set: the last Serve's nonzero values hold.
	LookupIdle   time.Duration
	LookupCap    int
	LookupMemory uint64
	// LookupWalkFirst: true, go to definition waits for the walk, as before
	// 2026-12-08; false, it answers from the last walk and marks the place
	// Stale if the walk after finds otherwise.
	LookupWalkFirst bool
	// LookupNoStartOnOpen: opening a Go file does not start gopls (only a
	// lookup does); false, the zero value: a person's own open starts it.
	LookupNoStartOnOpen bool
}

// serveOptions is o as the lookups take it.
func (e *Editor) serveOptions(o ServeOptions) serve.Options {
	return serve.Options{
		Mode: e.lk.mode(o.Lookups), Idle: o.LookupIdle, Cap: o.LookupCap, MemLimit: o.LookupMemory, WalkFirst: o.LookupWalkFirst, NoStartOnOpen: o.LookupNoStartOnOpen,
		Status: func(s front.Status) { e.post(Event{Kind: EvLookups, Lookups: s}) },
	}
}

// Serve answers the control protocol (wire) on the streams l accepts, as
// the standalone dt window does on its socket: dt show, open, comment,
// review, and search, refs and def (lookup/serve, with R49a's one gopls per
// repo). The host supplies the transport (R27): a wire/sock listener whose
// path it sets as KGZ_SOCKET in its terminals, or its own.
//
// Call it before the first Open (the host's: a StateDir's session that
// reopens its tabs right after New, and so makes the workspace, does not
// count). l is served from once the editor has loaded (the Book, the
// root's spelling: what New starts) until Close or ctx, with or without a
// file open and with the pane shown or hidden: with no file open a dt open,
// show or comment opens its file as the first one, review text and the
// lookups answer, and a request that needs a file shown says so
// (lateControl). It returns at once. A dt request never takes the window's
// keyboard: it changes what the view shows (R46).
func (e *Editor) Serve(ctx context.Context, l wire.Listener, o ServeOptions) (err error) {
	defer safego.Catch("embed: Editor.Serve", e.caught(&err))
	srvCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(e.ctx, cancel) // Close ends the serving
	lookupsDone := make(chan struct{})
	var (
		lookupsOnce sync.Once
		bound       ui.SearchFunc
		sw          ui.SearchFunc
		ctl         *ui.Control
	)
	finishSearchWait := func(fn ui.SearchFunc) {
		lookupsOnce.Do(func() {
			bound = fn
			e.mu.Lock()
			e.lookupsBound = true
			e.searchWait = nil
			if fn == nil && e.ctl != nil && e.opts.Remote == nil {
				e.ctl.SetSearch(nil)
			}
			e.mu.Unlock()
			close(lookupsDone)
		})
	}

	e.mu.Lock()
	switch {
	case e.closed:
		err = ErrClosed
	case e.serving:
		err = errors.New("embed: Serve was called already")
	case e.hostOpened.Load():
		err = errors.New("embed: Serve must be called before the first Open")
	default:
		e.serving = true
		if e.opts.Remote == nil && !e.lookupsBound {
			sw = e.pendingSearch(srvCtx, lookupsDone, &bound)
			e.searchWait = sw
			ctl = e.ctl
		}
	}
	e.mu.Unlock()

	if err != nil {
		stop()
		cancel()
		l.Close()
		return err
	}
	if ctl != nil && sw != nil {
		ctl.SetSearch(sw)
	}
	if !e.spawn(func() {
		defer stop()
		defer cancel()
		defer finishSearchWait(nil)
		// Loaded: the root as the disk spells it (the handshake's worktree,
		// the lookups' root) and the marks (review text). Not a file open.
		if srvCtx.Err() != nil {
			l.Close()
			return
		}
		select {
		case <-e.ready:
		case <-srvCtx.Done():
			l.Close()
			return
		}
		if srvCtx.Err() != nil {
			l.Close()
			return
		}
		ctl := e.control() // made before ready (makeWorkspace)
		if ctl == nil {
			l.Close() // closed first, or no workspace could be made
			return
		}
		lc := lateControl{e: e, id: o.Workspace}
		var ed wire.Editor = lc
		if e.opts.Remote == nil {
			lk, h, bindLookups, stopLookups, err := serve.Late(e.real, l.Addr(), ctl.Unsaved, e.serveOptions(o))
			if err != nil {
				display.Logf("lookups off: %v", err)
				finishSearchWait(nil)
			} else if srvCtx.Err() != nil {
				stopLookups()
				l.Close()
				return
			} else {
				ed = lateLookups{lc, lk}
				bindLookups(ctl) // cmd-click, cmd-shift-F, quick open
				finishSearchWait(lk.Search)
				e.lk.attach(h)
				defer stopLookups() // does not block; gopls keeps the worktree until idle
			}
		} else {
			finishSearchWait(nil)
		}
		if err := wire.ServeListener(srvCtx, l, ed, wire.Options{Peer: cmpOr(o.Peer, "embedded editor"),
			OnPanic: e.ownPanicked, OnHostPanic: e.hostPanicked}); err != nil && srvCtx.Err() == nil {
			display.Logf("embed: control: %v", err)
		}
	}) {
		stop()
		cancel()
		finishSearchWait(nil)
		l.Close()
		return ErrClosed
	}
	return nil
}

// pendingSearch bridges cmd-shift-F / replace preview arriving after Serve was
// called but before serve.Late finishes binding the lookup service.
func (e *Editor) pendingSearch(serveCtx context.Context, done <-chan struct{}, bound *ui.SearchFunc) ui.SearchFunc {
	return func(ctx context.Context, r wire.SearchRequest) (wire.LookupResult, error) {
		select {
		case <-done:
		case <-ctx.Done():
			return wire.LookupResult{}, ctx.Err()
		case <-serveCtx.Done():
			return wire.LookupResult{}, errors.New("no lookup service")
		}
		if *bound == nil {
			return wire.LookupResult{}, errors.New("no lookup service")
		}
		return (*bound)(ctx, r)
	}
}

// lateLookups is lateControl with the lookup ops (the wire server finds
// them by asserting wire.Lookups).
type lateLookups struct {
	lateControl
	wire.Lookups
}

// lateControl is what Serve answers with (and the remote reverse RPC,
// remoteEditor): the workspace's control, made with no file open before
// ready (DECISIONS.md, "A workspace with no file"), but for the review
// asked with no file open: its text is made from the change set directly
// (reviewTextEarly: a hidden review does no work, R102, so the control's
// would say it is being built), and the review shown needs a file shown
// and says so (errNoFileYet).
type lateControl struct {
	e  *Editor
	id string // ServeOptions.Workspace
}

var (
	_ wire.Editor     = lateControl{}
	_ wire.Identified = lateControl{}
)

// Workspace implements wire.Identified: asked per stream, before its
// handshake (Serve serves from ready: the control is there).
func (lc lateControl) Workspace() wire.Workspace {
	var ws wire.Workspace
	if ctl := lc.e.control(); ctl != nil {
		ws = ctl.Workspace()
	}
	ws.ID = lc.id
	return ws
}

// ErrUIThread: Show or WritePNG was called on the host's UI/main thread,
// the view's UI goroutine, or inside a synchronous host callback (HostKey,
// OnFocus, OnFocusOut, OnHostPress). Both wait for the view's next frame
// (Show on disk I/O too) and must be called from another goroutine.
var ErrUIThread = errors.New("embed: Show and WritePNG must not be called on the UI thread")

// Show runs a control ShowRequest in-process (ShowTour, ShowFile, ShowRefs,
// ShowReview, ShowReviewPlaces, ShowReviewOrder), sharing the same path and
// returning the same ViewInfo and refusal errors as the control socket
// (Serve). When r.From.Program is empty, it defaults to "host".
//
// Show blocks on disk I/O, editor startup (waiting for the workspace), and the
// view's next frame: call it off the host's UI thread and never from a view or
// host callback (HostKey, OnFocus, OnFocusOut, OnHostPress). Calling it on the
// macOS main thread (even before Attach), the view's UI goroutine, or inside
// one of those callbacks returns ErrUIThread rather than hanging. On Linux,
// call Show off the toolkit's main thread; it is not detected there.
func (e *Editor) Show(ctx context.Context, r wire.ShowRequest) (info wire.ViewInfo, err error) {
	defer safego.Catch("embed: Editor.Show", e.caught(&err))
	if e.onUIThread() {
		return wire.ViewInfo{}, ErrUIThread
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if r.From.Program == "" {
		r.From.Program = "host"
	}
	return e.showControl(ctx, r)
}

// showControl is the one Show implementation shared by Editor.Show,
// lateControl.Show (Serve) and remoteEditor.Show.
func (e *Editor) showControl(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	if err := e.stopped(); err != nil {
		return wire.ViewInfo{}, err
	}
	ctl, err := e.readyControl(ctx)
	if err != nil {
		return wire.ViewInfo{}, err
	}
	if ws := e.cl.ws.Load(); r.Kind == wire.ShowReview && !r.AsText && ws != nil && !ws.HasFile() {
		if err := ui.CheckShow(r); err != nil { // the control's own first check
			return wire.ViewInfo{}, err
		}
		return wire.ViewInfo{}, errNoFileYet
	}
	return ctl.Show(ctx, r)
}

func (lc lateControl) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	return lc.e.showControl(ctx, r)
}

func (lc lateControl) Resolve(ctx context.Context, r wire.ResolveRequest) (wire.Resolution, error) {
	ctl, err := lc.e.readyControl(ctx)
	if err != nil {
		return wire.Resolution{}, err
	}
	return ctl.Resolve(ctx, r)
}

func (lc lateControl) Comment(ctx context.Context, r wire.CommentRequest) (wire.CommentInfo, error) {
	ctl, err := lc.e.readyControl(ctx)
	if err != nil {
		return wire.CommentInfo{}, err
	}
	return ctl.Comment(ctx, r)
}

func (lc lateControl) Files(ctx context.Context, r wire.FilesRequest) ([]wire.FileResult, error) {
	ctl, err := lc.e.readyControl(ctx)
	if err != nil {
		return nil, err
	}
	return ctl.Files(ctx, r)
}

func (lc lateControl) Subscribe(ctx context.Context, r wire.SubscribeRequest, fn func(wire.Event)) (func(), error) {
	return lc.e.hub.Subscribe(ctx, r, fn) // the control's own (Control.Subscribe)
}

func (lc lateControl) Ack(ctx context.Context, a wire.Ack) error { return lc.e.hub.Ack(ctx, a) }

func (lc lateControl) Taken(ctx context.Context, r wire.TakenRequest) error {
	return lc.e.hub.Taken(ctx, r)
}
