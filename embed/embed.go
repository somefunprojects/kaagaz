package embed

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/closegate"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	goidpkg "github.com/somefunprojects/kaagaz/internal/goid"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// Lines is a 1-based, inclusive range of lines. The zero value means none:
// open the file without selecting anything.
type Lines struct{ From, To int }

// IsZero reports whether l names no lines.
func (l Lines) IsZero() bool { return l.From <= 0 }

// Ref is a place the editor asks the host to show elsewhere.
type Ref struct {
	// Path is workspace-relative (slash-separated) when it names a file of
	// the workspace; otherwise as the text spelled it (relative or
	// absolute), unchecked.
	Path  string
	Lines Lines // zero: the whole file
	Label string
}

// Font is the editor's text font. The zero value is Go Mono at 14.
type Font struct {
	Family string  // e.g. "Go Mono", "Menlo" (Menlo needs SystemFonts)
	Size   float32 // logical px per em; all other text follows it (R78)
}

// Options is what the host supplies. Root is required; everything else has
// a default.
type Options struct {
	// Root names the workspace (absolute). Paths under it are taken as the
	// host spells them: through Root as given, or through any spelling of
	// the same directory on this machine (symlinks, /tmp and /private/tmp,
	// letter case). With Store nil it is a directory
	// on this machine, read and written through filestore.Local, which also
	// notices outside changes by itself (it polls). With Store set, the
	// store's names are Root joined with the slash path, and nothing is
	// read from the local disk.
	Root  string
	Store filestore.Store
	// Remote connects the editor to a workspace on another machine over a
	// remote.Client. When set, Store is taken from Remote.Store(), directory
	// listings use Remote.ReadDir, link status is shown in the workspace,
	// and local disk probes on Root are skipped; StateDir remains local.
	Remote *remote.Client
	// Base is what the review compares against: the commit the session's
	// worktree was created from (R25). "" means the commit HEAD names when
	// New is called (the empty tree only if the repository shows no
	// history), read from the refs in 2 s at most; the claim says so. No
	// commit, checkout or reset moves it later. If HEAD cannot be resolved
	// then (an orphan branch included), there is no review.
	// The review needs Root to be a git work tree on this machine.
	Base string

	// Book is where comments and batches are kept. nil means an in-memory
	// Book that dies with the Editor: whether comments outlive the pane is
	// the host's call (comments.OpenWorkspace gives a per-user sidecar; it
	// takes a lock, so dt and the pane cannot both hold one workspace's
	// sidecar). A Book given here is the host's to close.
	Book *comments.Book

	// StateDir keeps the session across restarts (absolute; outside Root;
	// made if missing): a new Editor with the same StateDir and Root
	// reopens the tabs (their order, the one shown, each caret and
	// scroll), the review marks and, with Book nil, the comments (dt's
	// files: session.go). A file gone since is not reopened; one changed
	// opens at the nearest line. Nothing kept that cannot be read stops
	// the editor: it opens without it and State.Note says so in one line.
	// One Editor at a time has a StateDir: a second keeps nothing (memory
	// only) and says so. Unsaved edits are not kept (Close and Sleep).
	// "" keeps nothing, anywhere.
	StateDir string

	// Deliver takes a sealed batch to the agent session (see Batch, Reach).
	// nil means there is nowhere to send: the send action says so and
	// nothing is sealed. It should return when ctx is done; the editor
	// stops waiting for it then all the same (the batch is uncertain, the
	// late answer dropped: doc.go, "Threading").
	Deliver func(ctx context.Context, b Batch) (Reach, error)
	// SessionTitle names where batches go, for display ("terminal 2").
	SessionTitle string
	// AgentRoot is the directory the agent resolves the batch's paths
	// against, named in the text. "" means Root.
	AgentRoot string

	// OpenElsewhere asks the host to show a place in its own UI: the
	// person followed a PATH:LINE reference in the file (alt-enter) that is
	// not a file of this workspace, or asked for elsewhere
	// (alt-shift-enter). nil: such a reference says there is nowhere else
	// to open it. Runs on OnEvent's goroutine, in order with the events.
	OpenElsewhere func(Ref)
	// OnEvent receives the editor's state as it changes.
	OnEvent func(Event)

	Font        Font
	SystemFonts bool // load system fonts too: CJK, emoji, Menlo

	// Look is the editor's look (Editor.SetLook); nil is note 14's dark
	// look. Its contrast issues arrive as the first EvLook.
	Look *view.Theme
	// Layout divides the view; the zero value is LayoutFile, a side column.
	Layout Layout
	// TabMarks draws every ordinary tab in every code view; false (the zero
	// value) none (R123; a tab in blanks shown as the change keeps its arrow).
	// Toggle Tab Marks flips it until the Editor is closed; nothing keeps it.
	TabMarks bool

	// OnCloseOutcome is told how a RequestClose or RequestSleep ended (and
	// each Save all in the close modal that left files unsaved), on a
	// goroutine of its own.
	OnCloseOutcome func(CloseOutcome)

	// CloseWait bounds Done's wait for the end of the editor's work at
	// Close (the outbox: past it, Err says what was not sent), and each of
	// SaveAll's saves (a store that does not answer: that file's result is
	// FileTimedOut). Close's own writes into StateDir are waited for up to
	// 2 s past it: Done comes at the latest CloseWait + 2 s after Close,
	// and from Done no write of this Editor's starts in StateDir (Done
	// says in Err what was not kept, or "maybe kept"; see Done).
	// Zero means 2 s.
	CloseWait time.Duration

	// HostKey sees every key-down aimed at the view first; true means the
	// host takes it. It runs on the main thread and must return quickly.
	HostKey func(KeyPress) bool
	// Shortcuts lists the keys HostKey takes, for the editor's key strip:
	// a binding of the editor's on one of them is not offered there (or is
	// offered by its other key, if it has one). HostKey still decides what
	// the host takes; a key it takes that is not listed may be offered in
	// vain. The Fyne adapter fills this from its own Shortcuts. They are
	// the reserved keys: no command of the editor's is bound to one of them
	// (Keymap, Editor.Unbound), unless capture is on (Editor.SetCapture).
	Shortcuts []Shortcut
	// Keymap is the commands' keys (keymap.go); the zero value is the VS
	// Code preset. Editor.Commands lists the keys live.
	Keymap Keymap
	// OnFocusOut: the user tabbed out of the editor with ctrl-tab
	// (backward: ctrl-shift-tab). Main thread.
	OnFocusOut func(backward bool)
	// OnFocus: the view gained or lost the keyboard (a click into it or
	// out of it, Focus, Blur, the window becoming key or not), and why
	// (FocusCause; a loss is FocusLost). Main thread, from the main loop,
	// never inside a call the host is making; it must return quickly. A
	// toolkit adapter uses it to keep its own focus in step (embed/fyne:
	// by the cause it decides whether the view's keyboard is the person's
	// newest act, R46).
	OnFocus func(focused bool, cause FocusCause)
	// OnHostPress: the person pressed a mouse button in the host's window
	// outside the view (on the host's own widgets, focusable or not,
	// focused already or not). Main thread, from the same loop as OnFocus
	// and in order with it: a press that brings the window back is told
	// before the view's FocusReactivate that follows it (R46). embed/fyne
	// uses it to let such a press beat the view's retake.
	OnHostPress func()
}

// Errors.
var (
	ErrClosed   = errors.New("embed: the editor is closed")
	ErrAttached = errors.New("embed: already attached")
	// ErrUnsaved: Close or Sleep refused: these files are not clean
	// (Unsaved names them). Nothing was done.
	ErrUnsaved = errors.New("embed: edits could not be saved")
	// ErrUnsent: Close took the Editor's own Book with comments not sent, or
	// whose delivery is uncertain; said even when Close gave up waiting.
	ErrUnsent = errors.New("embed: comments not sent are gone with the editor")
	// ErrInputStuck: Close, Sleep (wrapped in ErrNotAsleep), SaveAll or
	// DiscardAll waited 2 s for input under way (a key, a click, an input
	// method's edit) to be taken in, and it was not: nothing was done.
	// Input is normally taken in within a moment; one this slow is stuck,
	// and asking again may meet it still (R105).
	ErrInputStuck = errors.New("embed: input under way did not end in time")
	// ErrNoFileOpen: Send with no file open yet (an Open or the session's
	// reopen still under way included): there is no workspace to send
	// from. Nothing was done; send again once EvOpened came.
	ErrNoFileOpen = errors.New("embed: no file is open")
)

// errNoFileYet is a dt request that needs a file shown (the review in its
// pane) when none is open: answered at once, never waited out.
var errNoFileYet = wire.Errorf(wire.CodeBusy, "no file is open in the editor yet (kgz open FILE opens one)")

// strict makes panics inside the workspace propagate (tests). Read when a
// workspace is made and when a show panics, on the jobs' goroutines: an
// atomic, so a test may change it while they run.
var strict atomic.Bool

// Editor is one editor pane: the workspace (file, comments, composer,
// send) inside one native view. Every method may be called from any
// goroutine, the host's UI thread included, and none blocks on I/O or on
// the editor's own goroutines.
type Editor struct {
	opts  Options
	root  string // Options.Root, cleaned: how the store is addressed (a Remote's, a host Store's names)
	given string // Options.Root, cleaned: the host's own spelling
	// real is the root as the disk spells it (comments.Canonical: links
	// resolved, each name as its directory lists it), which the workspace
	// names files by; root itself with a host Store or a Remote. Finding it
	// lists every directory above the root (a wide temp or home directory),
	// so with a local store it is found off the host's thread (R102),
	// before ready: read it once rooted is closed (realRoot).
	real string
	// realCanon: real is comments.Canonical's answer (not the fallback to
	// root): the workspace's file identity takes it as spelled
	// (ui.Config.RootCanonical) and does not list its ancestors again.
	realCanon bool
	rooted    chan struct{}
	local     bool // files are on this machine's disk (filestore.Local)
	store     filestore.Store
	// book is the Book: the host's (Options.Book), StateDir's or one in
	// memory. While the host's is still held by an Editor closing before
	// this one, an in-memory stand-in (standIn), replaced once the host's
	// comes (adoptBook): then written under mu; read it with bk.
	book    *comments.Book
	ownBook bool // the Book is ours to close (mu once ready)
	marks   reviewdoc.Store
	// marksLost: Close's flush of the marks store gave up (reviewdoc.Behind).
	marksLost error
	marksAt   string // StateDir's marks.json, set in New (mu); "" without StateDir
	// doneBy bounds Close's own StateDir writes and Done alike (set at
	// Close, mu); doneClosed: sealAndSay ran (at the release of StateDir,
	// or at doneBy if first), Close's work writes no more into StateDir;
	// sessionKept, journalClosed: those writes are done;
	// lateNotKept: what letGoState found not written (mu).
	doneBy                                 time.Time
	doneClosed, sessionKept, journalClosed bool
	sealOnce                               sync.Once // sealAndSay
	// boxDecided, marksFlushed: Close's work decided the comment box's
	// fate and flushed the marks; bookGone: the host's Book let go
	// (releaseBook) (mu).
	boxDecided, marksFlushed, bookGone bool
	// torn is closed once the part of Close's work that may wait on host
	// code (the workspace's end, an Open's Store call) is over (mu).
	torn        chan struct{}
	lateNotKept string
	keptBook    bool                       // the own Book is StateDir's journal: comments outlive the Editor
	state       *session                   // StateDir's session; nil: memory only
	reserve     []string                   // the tabs read at New, in order (ui.Config.Reserve)
	asleep      bool                       // Sleep closed it (mu)
	closing     atomic.Bool                // closed, for the host's callbacks: they never take mu
	fault       atomic.Pointer[PanicError] // the panic the editor stopped on (fault.go); nil while it runs
	hostFault   atomic.Pointer[PanicError] // the first panic in a host callback with no result (fault.go)
	// look is the last look taken (Editor.Look, look.go), resolved; nil:
	// none. lookMu orders a SetLook's job, its store and its EvLook with
	// another's (bookkeeping only: held across client.queue and post, which
	// call nothing of the view or the host).
	look   atomic.Pointer[view.Theme]
	lookMu sync.Mutex
	asks   []*closeAsk // close requests not answered yet (closing.go; asksMu)
	downMu sync.Mutex
	down   map[string]bool // the shared services told stopped (serviceDown; downMu)
	// cbMu/cbIn tracks goroutines currently inside a synchronous host callback
	// (HostKey, OnFocus, OnFocusOut, OnHostPress) so Show can refuse rather
	// than deadlock if called from one.
	cbMu sync.Mutex
	cbIn map[uint64]int
	// panics after the first of each kind: counted, not reported (fault.go)
	stopPanics, hostPanics atomic.Int64
	notKept                error // Close's write of the session failed (mu)
	draftLost              error // the comment being typed could not be kept at Close (mu)
	// ready is closed once loadState has set marks, state and reserve
	// (in New, or after an Editor of ours let go of StateDir) and loadBook
	// the root's spelling (real) and the Book (bookNow may set it before:
	// bk): read them after it.
	ready    chan struct{}
	hold     *holder // our hold on StateDir (holders' lock)
	bookHold *holder // our hold on the host's Book (bookHolders; mu)
	// unbook lets go of the host's Book; set before ready is closed, run
	// at the end of Close's work, when the outbox writes to it no more.
	unbook func()
	// standIn: the Book is a stand-in for the host's (mu), which a closing
	// Editor still holds; bookWhy says so, for the person's line and send.
	standIn bool
	bookWhy string
	// hostBook: the host's Book, once claimed while a stand-in serves (mu).
	hostBook  *comments.Book
	hp        *hostPort
	cl        *client
	ev        *dispatcher
	lk        lookupCtl // Serve's lookups: mode, stop-now (lookups.go)
	mkSurface surfaceMaker

	keys       ui.Keymap   // the host's keymap (Options.Keymap, Shortcuts left out)
	standalone ui.Keymap   // the keymap live while capture is on
	unbound    []string    // commands keys leaves without a key
	retired    []string    // the host's bindings of commands that are gone
	capture    atomic.Bool // SetCapture
	hostOpened atomic.Bool // the host called Open or Reveal (Serve is refused from then; a session's reopen does not count)
	// shotHold counts the host's calls whose change is not asked of the
	// workspace yet, or (an Open) not shown yet: WritePNG takes no picture
	// while one is under way (shot.go).
	shotHold atomic.Int64

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup        // Open goroutines and disk checks
	opens  atomic.Uint64         // Open calls so far (order)
	order  sync.Mutex            // Opens take their places in one order, with or without a workspace
	early  map[uint64]*earlyOpen // Opens made before the workspace, pending: their places, taken when it is made (order)
	wsErr  error                 // the workspace could not be made (makeWorkspace); set before ready

	mu sync.Mutex
	sf surface
	// sfq: the calls asked of the view, in the order asked under mu, made
	// by callSurface with no lock held (R101); sfBusy: a goroutine is
	// making them.
	sfq            []viewCall
	sfBusy         bool
	attached       bool
	frame          [4]float32
	frameSet       bool
	scale          float32
	hidden         bool
	wantFocus      bool
	restore        bool // wantFocus is Restore's
	closed         bool
	modalDone      bool          // closed by a joined close-modal request
	modalSleepable bool          // no non-file sleep blockers when modalDone closed the editor
	ctl            *ui.Control   // workspace control (for Serve and Remote reverse RPCs), set before ready
	serving        bool          // Serve was called
	searchWait     ui.SearchFunc // pending SearchFunc installed until Serve binds lookups
	lookupsBound   bool          // true once Serve has bound lookups or finished trying
	hub            *wire.Hub     // the control's (made with it)
	reopening      atomic.Bool   // the session's reopen is still trying its tabs (tests wait on it)
	done           chan struct{}
	// released is closed when Close's work has let go of StateDir: its
	// writes there are over (Done waits for it, bounded: doneBy).
	released chan struct{}
	dropped  []string // the files whose text CloseDiscard dropped (Unsaved after Done)
	// after Done, of the Editor's own Book: comments never sent, and those
	// whose batch may have reached the agent (what ErrUnsent says), once
	unsent, uncertain int
	// unsentWhy says why each such batch did not go or may have, and
	// unsentCauses are the errors the host's Deliver gave for them
	// (countUnsent): Err's ErrUnsent carries both.
	unsentWhy    []string
	unsentCauses []error
	counted      bool

	// base is Options.Base when the host supplied one (autoBase == false), or
	// the in-memory session-start HEAD pinned at New (baseRef "HEAD", or noBase
	// when unreadable) used only when HEAD is on the default branch with no
	// upstream (R25a). For remote editors disconnected at New, base and baseRef
	// may be pinned lazily on the first default-branch review load under mu.
	base, baseRef, noBase string
	autoBase              bool
	pinnedLate            bool   // remote was offline at New; default-branch pin taken at first connect (mu)
	unsubRemote           func() // unsubscribes remote.Client state listener (mu)
	unsubRemoteLookups    func() // unsubscribes remote.Client lookup status listener (mu)
	clearRemoteUnsaved    func() // compare-and-clears remote.Client unsaved hook (mu)
}

// New makes an Editor. It opens no file and no view: Open shows a file,
// Attach places the view in the host's window.
//
// A panic while making it (a damaged repository's re-raised panic from
// review/gitobj reading HEAD, say) is New's error, a *PanicError, never
// the host's crash (R100).
func New(o Options) (ed *Editor, err error) {
	defer safego.Catch("embed: New", func(what string, r any, stack []byte) {
		if strict.Load() {
			panic(r)
		}
		display.Logf("internal error in %s: %v\n%s", what, r, display.Lines(stack))
		ed, err = nil, &PanicError{What: what, Value: r, Stack: stack}
	})
	return newEditor(o, defaultSurface)
}

func newEditor(o Options, mk surfaceMaker) (*Editor, error) {
	// A shared service a panic stopped starts fresh with a new editor
	// (R100, front's ruling): git object reads here, lookups at Serve.
	gitobj.Revive()
	if o.Remote != nil && o.Root == "" {
		o.Root = o.Remote.Root()
	}
	if o.Remote != nil {
		if o.Root == "" || !strings.HasPrefix(o.Root, "/") {
			return nil, fmt.Errorf("embed: Options.Root must be a POSIX absolute path, not %q", o.Root)
		}
	} else if o.Root == "" || !filepath.IsAbs(o.Root) {
		return nil, fmt.Errorf("embed: Options.Root must be an absolute path, not %q", o.Root)
	}
	keys, err := resolveKeys(o)
	if err != nil {
		return nil, err
	}
	if nilInterface(o.Store) {
		o.Store = nil // a nil pointer in the interface is the nil it means: no Store (R100)
	}
	rootClean := filepath.Clean(o.Root)
	store := o.Store
	if o.Remote != nil {
		rootClean = path.Clean(o.Root)
		store = o.Remote.Store()
	}
	e := &Editor{opts: o, root: rootClean, store: store, mkSurface: mk, done: make(chan struct{}), released: make(chan struct{}),
		keys: keys, standalone: ui.StandaloneKeymap(), unbound: keys.Unbound(), retired: keys.Retired(), base: o.Base}
	e.given, e.rooted = e.root, make(chan struct{})
	if e.store == nil {
		// The workspace resolves local paths after symlinks: it is given the
		// root as the disk spells it (/var is /private/var on macOS), found
		// off the host's thread (loadBook).
		e.local = true
		e.store = filestore.Local{Poll: 300 * time.Millisecond, OnPanic: e.ownPanicked} // its watch's panic stops this editor (R100)
	} else {
		e.real = e.root
		close(e.rooted)
	}
	switch e.store.(type) {
	case filestore.Local, *filestore.Local: // where there is a review
		if o.Base == "" {
			e.autoBase = true
			// Pin session-start HEAD in memory at New (pre-R25a mechanism, kept
			// solely for the default-branch-with-no-upstream fallback; R25a).
			at := e.root
			if r, err := changeset.RealPath(e.root); err == nil {
				at = r
			}
			id, err := changeset.HeadID(context.Background(), at)
			if err != nil {
				e.noBase = "HEAD could not be resolved to a commit when the editor was made; open the editor again once it can"
			}
			e.base, e.baseRef = id, "HEAD"
		}
	default:
		if o.Remote != nil && o.Base == "" {
			e.autoBase = true
			if st := o.Remote.Status().State; st == remote.StateConnected || st == remote.StateConnecting {
				pinCtx, pinCancel := context.WithTimeout(context.Background(), 2*time.Second)
				resp, rerr := o.Remote.ReviewHead(pinCtx)
				pinCancel()
				if rerr == nil {
					switch {
					case resp.NotRepo:
						e.noBase = "this folder is not in a git work tree"
					case resp.Err != "":
						e.noBase = "HEAD could not be resolved to a commit when the editor was made; open the editor again once it can"
						e.baseRef = "HEAD"
					case resp.Head != "":
						e.base, e.baseRef = resp.Head, "HEAD"
					}
				}
			}
		}
	}
	if o.Store != nil && o.Remote == nil {
		// After the look at its type above: the host's store, every call
		// guarded (fault.go).
		e.store = hostStore{s: o.Store, e: e}
	}
	dir, notes, err := stateDir(o, e.root, e.local)
	if err != nil {
		return nil, err
	}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	// One live Editor per host's Book (ErrBookInUse). One letting go of it
	// (Close, Sleep) is not waited for here: a stand-in keeps the comments
	// meanwhile and the files open at once (awaitBook).
	bookWait := false
	if o.Book != nil {
		unbook, err := e.claimBook(o.Book, 0)
		switch {
		case errors.Is(err, errHanding):
			bookWait = true
		case err != nil:
			e.cancel()
			return nil, err
		}
		e.unbook = unbook
	}
	e.ev = newDispatcher(e)
	e.ev.mu.Lock()
	e.ev.decided = e.closing.Load // R105: counted if a callback starts after it
	e.ev.mu.Unlock()
	live.Store(e, struct{}{}) // shared code's panics reach it (fault.go); gone at Done
	e.hp = newHostPort(e)
	e.cl = &client{e: e}
	g := closegate.NewWith(&e.cl.gateMu)
	e.cl.gate, e.cl.busy = gateRef{g}, gateBusy{g}
	e.ready = make(chan struct{})
	e.hub = wire.NewHub(nil)
	if o.Look != nil {
		e.SetLook(*o.Look) // queued until the first Open makes the workspace
	}
	// The host's Book still held by an Editor closing before this one
	// does not hold the files up: a stand-in in memory keeps the drafts
	// meanwhile and the Book is adopted when it is let go (awaitBook).
	if bookWait {
		e.standIn = true
		e.bookWhy = "comments held in memory until the previous editor closes"
		notes = append(notes, e.bookWhy)
	}
	var unlock func()
	if dir != "" {
		// where the marks are written (marksFate: a Close before load is
		// done still says marks of this file not yet on disk)
		e.mu.Lock()
		e.marksAt = filepath.Join(dir, "marks.json")
		e.mu.Unlock()
	}
	// An Editor of ours letting go of StateDir (Close, Sleep) is waited
	// for, briefly here, then off the host's thread (its view's end may
	// need that thread).
	// A ticket on StateDir's owner at once (owner.go); its turn to read
	// comes when every older Editor is sealed (Done) or let go, and no
	// write of theirs is under way: an Editor closing is waited for
	// briefly here, a write under way not at all (a disk stuck in the
	// kernel: "not kept yet", read off the host's thread when it answers).
	if dir != "" {
		var h *holder
		if h, err = e.register(dir); err == nil {
			unlock = h.leave
			if err = h.await(e.ctx, handNow, 0); err != nil && !errors.Is(err, errHanding) {
				h.leave()
			}
		}
		if errors.Is(err, errHanding) {
			if errors.Is(err, errNotYet) { // said now; the tabs and comments come when the disk answers
				e.say([]string{"state on hold: earlier editor's disk write pending"})
			}
			if o.Remote != nil {
				e.attachRemoteHooks(o.Remote)
			}
			e.spawn(func() {
				err := h.await(e.ctx, handWait, handWait)
				if err != nil {
					h.leave()
				}
				tabs, active, notes, journal := e.loadState(dir, h.leave, err, notes)
				e.loadBook(tabs, active, notes, journal)
				if bookWait {
					e.awaitBook(o.Book)
				}
			})
			return e, nil
		}
	}
	// StateDir's session, marks and (bookNow) comments now: a second
	// Editor knows at once that it keeps nothing, State counts the drafts;
	// the root's spelling as the disk lists it, and what is named by it,
	// off the host's thread (R102).
	tabs, active, notes, journal := e.loadState(dir, unlock, err, notes)
	e.spawn(func() {
		e.loadBook(tabs, active, notes, journal)
		if bookWait {
			e.awaitBook(o.Book)
		}
	})
	if o.Remote != nil {
		e.attachRemoteHooks(o.Remote)
	}
	return e, nil
}

// loadState takes StateDir's session (the tabs to reopen) and its review
// marks, or keeps them in memory, and the comments when that needs no
// listing (bookNow), and says what could not be kept. It reads a few of
// StateDir's own files, each refused unless a regular file (a stalled one
// is not waited for), so New calls it on the host's thread; loadBook
// follows, off it. It reports whether loadBook opens the comments.
func (e *Editor) loadState(dir string, unlock func(), err error, notes []string) ([]ui.TabState, int, []string, bool) {
	var tabs []ui.TabState
	active := -1
	later := false
	read := func() {
		if dir != "" {
			var more []string
			e.state, tabs, active, more = e.openState(dir, unlock, err)
			notes = append(notes, more...)
		}
		e.marks = reviewdoc.NewMemStore()
		if e.state != nil {
			var root *os.Root
			if tk := e.state.tk; tk != nil && tk.o != nil {
				root, _ = tk.o.root.OpenRoot(".") // the owner's folder; nil: by path
			}
			m, note := openMarksIn(filepath.Join(e.state.dir, "marks.json"), root)
			e.marks = m
			if note != "" {
				notes = append(notes, note)
			}
		}
		for _, t := range tabs {
			e.reserve = append(e.reserve, t.Path)
		}
		notes, later = e.bookNow(notes)
	}
	holders.Lock()
	h := e.hold
	holders.Unlock()
	if dir != "" && err == nil && h != nil {
		// on the owner's queue: behind every write of an older Editor
		// (owner.go); it moves a damaged marks.json aside, opens the journal
		if qerr := h.onQueue("reading the state", read); qerr != nil {
			h.leave() // sealed meanwhile (closed): memory only
			e.state, tabs, active, later = nil, nil, -1, false
			e.reserve = nil
			e.marks = reviewdoc.NewMemStore()
			notes, _ = e.bookNow(append(notes, fmt.Sprintf("state not kept (%v)", qerr)))
		}
	} else {
		read()
	}
	e.say(notes)
	return tabs, active, notes, later
}

// bookNow takes in the comments' Book at once (State counts them from New
// on: a host never reads 0 drafts while the Book holds some), unless that
// is StateDir's journal of a root on this machine: its name is the root's
// spelling as the disk lists it, which lists every directory above the
// root, so loadBook opens it off the host's thread (later). The host's
// Book and one in memory need no disk; a host Store's or a Remote's root
// names its journal by its text.
func (e *Editor) bookNow(notes []string) ([]string, bool) {
	st := e.state
	if e.opts.Book == nil && st != nil {
		if e.local {
			// named by the root's spelling with its links followed (RealPath:
			// no listing), which is the disk's but for another case of a name:
			// if that journal is there, it is this root's, read now
			loc := comments.PerUser{Dir: filepath.Join(st.dir, "comments")}
			if real, err := changeset.RealPath(e.root); err == nil {
				if name, err := loc.SidecarOf(real); err == nil {
					if fi, err := diskguard.Lstat(name); err == nil && fi.Mode().IsRegular() {
						return e.takeBook(e.openJournal(sidecarAt(name), &notes), notes), false
					}
				}
			}
			return notes, true // none yet, or the host spells it in another case: loadBook
		}
		return e.takeBook(e.openJournal(remoteLocator{dir: filepath.Join(st.dir, "comments")}, &notes), notes), false
	}
	book := e.opts.Book
	if e.standIn || book == nil {
		book, _ = comments.OpenBook(&comments.MemJournal{}, comments.Options{}) // a MemJournal always loads
		e.ownBook = true
	}
	return e.takeBook(book, notes), false
}

// sidecarAt is a Locator of one sidecar, already named.
type sidecarAt string

func (s sidecarAt) Sidecar(string) (string, error) { return string(s), nil }

// openJournal opens StateDir's comments journal (read whole), or a Book
// in memory if it cannot be (the note says why). On the owner's queue
// (loadState's or loadBook's job): the journal is the owner's, one
// descriptor for the process; each append of the Book is a job of ours.
func (e *Editor) openJournal(loc comments.Locator, notes *[]string) *comments.Book {
	b, err := e.stateBook(loc)
	if err != nil {
		*notes = append(*notes, fmt.Sprintf("comments kept in memory only (%v)", err))
		b, _ = comments.OpenBook(&comments.MemJournal{}, comments.Options{}) // a MemJournal always loads
		e.ownBook = true
		return b
	}
	e.ownBook, e.keptBook = true, true
	if r := b.Report(); len(r.Skipped) > 0 || r.TornBytes > 0 {
		*notes = append(*notes, fmt.Sprintf("comments file damaged: %d records unreadable, %d torn bytes cut, rest kept", len(r.Skipped), r.TornBytes))
	}
	return b
}

// stateBook is the Book over StateDir's journal named by loc (no legacy
// sidecar to move: StateDir's locators have none).
func (e *Editor) stateBook(loc comments.Locator) (*comments.Book, error) {
	name, err := loc.Sidecar(e.realRoot())
	if err != nil {
		return nil, err
	}
	j, err := e.state.tk.journal(name)
	if err != nil {
		return nil, err
	}
	b, err := comments.OpenBook(j, comments.Options{})
	j.direct.Store(false) // from now each call is a job of ours
	if err != nil {
		j.Close()
		return nil, err
	}
	return b, nil
}

// takeBook makes book the Editor's and State's source of the counts.
func (e *Editor) takeBook(book *comments.Book, notes []string) []string {
	e.mu.Lock()
	e.book = book
	e.mu.Unlock()
	if n := book.TooLong(); n > 0 {
		notes = append(notes, fmt.Sprintf("%d draft(s) over the %s limit: shorten to send", n, comments.SizeName(book.MaxBody())))
	}
	e.cl.fromBook(book)
	return notes
}

// loadBook finds the root's spelling as the disk lists it (then closes
// rooted) and, if loadState left it (journal), opens StateDir's comments
// journal, makes the workspace with no file open (makeWorkspace), then
// closes ready. Never on the host's thread: the spelling lists every
// directory above the root.
func (e *Editor) loadBook(tabs []ui.TabState, active int, notes []string, journal bool) {
	defer close(e.ready)
	said := len(notes)
	if e.local {
		real, err := comments.Canonical(e.root)
		if err != nil {
			real = e.root // its files cannot be read either: each open says so
			notes = append(notes, fmt.Sprintf("workspace folder unresolved (%v)", err))
		}
		e.real, e.realCanon = real, err == nil
		close(e.rooted)
	}
	if e.state != nil {
		// on the owner's queue: the sweep and the journal's open (its folders,
		// its stale temporary files, a torn end cut) behind every older write
		var book *comments.Book
		if err := e.state.tk.onQueue("opening the comments", func() {
			e.state.sweep()
			if journal {
				book = e.openJournal(comments.PerUser{Dir: filepath.Join(e.state.dir, "comments")}, &notes)
			}
		}); err != nil && journal {
			notes = append(notes, fmt.Sprintf("comments kept in memory only (%v)", err))
		}
		if journal {
			if book == nil {
				book, _ = comments.OpenBook(&comments.MemJournal{}, comments.Options{}) // a MemJournal always loads
				e.mu.Lock()
				e.ownBook = true
				e.mu.Unlock()
			}
			notes = e.takeBook(book, notes)
		}
	}
	if len(notes) > said {
		e.say(notes) // loadState's notes with these: one line
	}
	e.makeWorkspace() // with no file open, before ready: every Open, dt request and job finds it
	if e.state != nil {
		e.reopening.Store(true) // before ready: the reopen is under way from here (tests wait on it)
		if len(tabs) == 0 {
			if !e.cl.doOrDrop(func(_ port.Host, ws *ui.Workspace) {
				e.state.putSides(ws)
				if !e.cl.early {
					ws.PutKeysSide(e.state.keysSide())
				}
				e.state.focusPut()
				e.reopening.Store(false)
			}, func() {
				e.reopening.Store(false)
			}) {
				e.reopening.Store(false)
			}
		} else if !e.spawn(func() { e.reopen(tabs, active) }) {
			e.reopening.Store(false)
		}
	}
}

// ---------------------------------------------------------------- calls in

// Open shows path (workspace-relative or absolute under Root) in the file
// pane with lines selected, and gives the view the keyboard. It returns at
// once; the outcome arrives as EvOpened or EvOpenFailed. The range is
// applied at the view's next frame, so EvOpened needs an attached view.
//
// R96 ("the order of opens" in ui): one read per path (a second Open of a
// file being read joins it, and the newest Open's lines apply); every Open
// becomes a tab, in the order called; a file is shown when it lands unless
// something asked later is already on screen (a later Open, the person's
// own open, a tab clicked, a jump); a late file never takes the screen or
// the keys from what the person is using: if they typed, pasted or moved
// the keys to another tab since the Open was called, it ends with EvOpened
// whose Background is true, its file open in a tab but not shown, and the
// strip tells the person how to show it; if that file is already in front,
// Background is false, the view is not moved to lines and the keys stay
// where they are. No Open waits for another, and a
// failed or hung one holds none back.
//
// Every Open that returns nil ends with exactly one outcome: EvOpened
// (shown, or Background), or EvOpenFailed (its Path and Lines; the read
// failed, or the person cancelled it with esc on its note: Err matches
// ui.ErrCancelled), or the Editor's Close, which is the outcome of every
// Open still pending: no event comes after Close begins (R73), and no
// Open's goroutine outlives it. An Open after Close returns ErrClosed.
// Meanwhile the view's strip says "opening PATH…", and the note goes
// however the Open ends.
//
// Any file of the workspace opens, through Store when one is given; a file
// already open is shown again with its unsaved edits.
func (e *Editor) Open(path string, lines Lines) (err error) {
	defer safego.Catch("embed: Editor.Open", e.caught(&err))
	return e.show(path, lines, true)
}

// Reveal is Open without taking the keyboard from the host.
func (e *Editor) Reveal(path string, lines Lines) (err error) {
	defer safego.Catch("embed: Editor.Reveal", e.caught(&err))
	return e.show(path, lines, false)
}

func (e *Editor) show(path string, lines Lines, focus bool) error {
	defer diskguard.UI("Editor.Open")() // the host's UI thread: no file system call (R102)
	e.hostOpened.Store(true)
	if err := e.refuse(); err != nil {
		return err
	}
	// Only the path's text is looked at here: a name that needs the file
	// system (an absolute path outside the root's spellings, which may be
	// the root through a link; the file's own name, fileid) is decided on
	// the open's goroutine, never on the host's thread (R102: a listing of
	// a wide directory, a stalled mount). A path that is outside by its
	// text alone is refused now.
	rel, err := e.relText(path)
	if err != nil {
		return err
	}
	// The open is asked now, on the caller's goroutine, before any I/O
	// (open asks the store whether the file exists): its tab's place and
	// what counts as asked later follow the order of the calls, however the
	// names, checks and reads finish (ui's "the order of opens"; with a
	// workspace, the person's own opens are in the same order).
	n, o := e.place()
	e.shotHold.Add(1) // until the file is shown or the Open has failed (WritePNG)
	if !e.spawn(func() {
		defer e.shotHold.Add(-1)
		e.resolveOpen(path, rel, lines, focus, n, o)
	}) {
		e.shotHold.Add(-1)
		e.withdraw(n, o)
		return ErrClosed
	}
	return nil
}

// resolveOpen names Open n's file (off the host's thread: rel, then the
// workspace's own name, Opening.For) and opens it. A path that is not
// inside the workspace once resolved ends the Open with EvOpenFailed.
func (e *Editor) resolveOpen(path, rel string, lines Lines, focus bool, n uint64, o *ui.Opening) {
	var err error
	if rel == "" {
		rel, err = e.rel(path)
	}
	if err == nil {
		if o != nil {
			err = o.For(rel)
		} else {
			e.order.Lock()
			if eo := e.early[n]; eo != nil {
				eo.rel = rel
			}
			e.order.Unlock()
		}
	}
	if err != nil {
		defer e.withdraw(n, o)
		if e.ctx.Err() == nil {
			p := rel
			if p == "" {
				p = path
			}
			e.post(Event{Kind: EvOpenFailed, Path: p, Lines: lines, Err: err})
		}
		return
	}
	e.open(rel, lines, focus, n, o)
}

type earlyOpen struct {
	rel string
	o   *ui.Opening
}

// place asks an Open: in the workspace, or, before there is one (New's
// load is under way: the Book, an older editor's StateDir), in early,
// whose Opens are asked of the workspace (in the order they were called)
// when it is made.
func (e *Editor) place() (uint64, *ui.Opening) {
	e.order.Lock()
	defer e.order.Unlock()
	n := e.opens.Add(1)
	if ws := e.cl.ws.Load(); ws != nil {
		return n, ws.Place()
	}
	if e.early == nil {
		e.early = map[uint64]*earlyOpen{}
	}
	e.early[n] = &earlyOpen{}
	return n, nil
}

// placeEarly asks the Opens made before ws of it, in the order they were
// called. e.order held.
func (e *Editor) placeEarly(ws *ui.Workspace) {
	ns := make([]uint64, 0, len(e.early))
	for n := range e.early {
		ns = append(ns, n)
	}
	slices.Sort(ns)
	for _, n := range ns {
		if e.early[n].o == nil {
			e.early[n].o = ws.Place()
		}
	}
}

// claim takes Open n's place out of early: its Opening, nil if it has none
// (no workspace yet, or n is not early).
func (e *Editor) claim(n uint64) *ui.Opening {
	e.order.Lock()
	defer e.order.Unlock()
	eo := e.early[n]
	delete(e.early, n)
	if eo == nil {
		return nil
	}
	return eo.o
}

// withdraw ends Open n's request, which shows nothing.
func (e *Editor) withdraw(n uint64, o *ui.Opening) {
	if o == nil {
		o = e.claim(n)
	}
	if o != nil {
		o.End()
	}
}

// rel is the workspace's name for p, or an error if p is outside Root. p
// is workspace-relative, or absolute under Root in any spelling: Root as
// the host gave it, the canonical root, or (files on this disk) a path
// that resolves under it through symlinks. A path is first taken as
// spelled, so a symlink inside the workspace keeps its own name.
func (e *Editor) rel(p string) (string, error) {
	r, err := e.relText(p)
	if err != nil || r != "" {
		return r, err
	}
	p = filepath.Clean(p)
	select {
	case <-e.rooted: // the root as the disk spells it (loadBook)
	case <-e.ctx.Done():
		return "", ErrClosed
	}
	if c, err := canonicalPath(p); err == nil {
		if r, ok := under(e.real, c); ok {
			return r, nil
		}
	}
	return "", fmt.Errorf("embed: %s is not inside the workspace %s", p, e.given)
}

// relText is rel by the path's text alone (no file system, R102): the
// name, or "" and no error for an absolute path outside the root's
// spellings, which only the file system can place (a link to the root);
// rel does that. A relative path is the root's and cannot leave it.
func (e *Editor) relText(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("embed: %q is not a usable path", p)
	}
	if !e.local {
		r, ok := posixpath.Rel(e.root, p, false)
		if !ok && e.given != e.root {
			r, ok = posixpath.Rel(e.given, p, false)
		}
		if !ok {
			return "", fmt.Errorf("embed: %s is not inside the workspace %s", p, e.given)
		}
		return r, nil
	}
	abs := filepath.IsAbs(p)
	if !abs {
		p = filepath.Join(e.root, filepath.FromSlash(p))
	}
	p = filepath.Clean(p)
	for _, root := range []string{e.given, e.realRoot()} {
		if r, ok := under(root, p); ok {
			return r, nil
		}
	}
	if !abs {
		return "", fmt.Errorf("embed: %s is not inside the workspace %s", p, e.given)
	}
	return "", nil
}

// storePath joins e.root and workspace-relative rel for e.store calls. For
// non-local/remote workspaces it preserves ".." segments without calling
// filepath.Join / filepath.Clean so the remote server evaluates symlinks
// before "..".
func (e *Editor) storePath(rel string) string {
	if !e.local {
		return posixpath.Join(e.root, rel)
	}
	return filepath.Join(e.root, filepath.FromSlash(rel))
}

// realRoot is the root as the disk spells it once loadBook has found it,
// and until then the host's spelling of the same folder. It never waits.
func (e *Editor) realRoot() string {
	select {
	case <-e.rooted:
		return e.real
	default:
		return e.root
	}
}

// under is p's slash path below root, if p is below root.
func under(root, p string) (string, bool) {
	r, err := filepath.Rel(root, p)
	if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(r), true
}

// canonicalPath spells p as the disk does (comments.Canonical) as far as
// it exists; the part that does not exist yet is kept as given.
func canonicalPath(p string) (string, error) {
	rest := ""
	for cur := p; ; {
		if _, err := diskguard.Lstat(cur); err == nil {
			c, err := comments.Canonical(cur)
			if err != nil {
				return "", err
			}
			return filepath.Join(c, rest), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// open runs on its own goroutine: making the workspace reads the store.
// Every way it ends reports one outcome (fail or EvOpened), unless the
// Editor closed, and ends o (its "opening…" note goes).
func (e *Editor) open(rel string, lines Lines, focus bool, n uint64, o *ui.Opening) {
	defer func() { e.withdraw(n, o) }() // nothing if it was shown
	fail := func(err error) {
		e.post(Event{Kind: EvOpenFailed, Path: rel, Lines: lines, Err: err})
	}
	// The workspace would open a missing file as a new, empty one: Open
	// shows files that exist. The check is this request's I/O: Close, and
	// the end of the request (the person's esc), cancel it.
	sctx, cancelStat := context.WithCancel(e.ctx)
	defer cancelStat()
	if o != nil {
		defer context.AfterFunc(o.Context(), cancelStat)()
	}
	switch id, err := e.store.Stat(sctx, e.storePath(rel)); {
	case e.ctx.Err() != nil:
		return // closed meanwhile
	case o != nil && o.Err() != nil:
		fail(o.Err()) // cancelled while it was checked
		return
	case err != nil:
		fail(err)
		return
	case !id.Exists:
		fail(fmt.Errorf("embed: %s: %w", rel, os.ErrNotExist))
		return
	}
	ws, err := e.workspace()
	switch {
	case err != nil:
		fail(err)
		return
	case ws == nil:
		return // closed meanwhile
	}
	if o == nil { // Open was called before the workspace was made
		if o = e.claim(n); o == nil {
			o = ws.Place() // cannot happen: early Opens have places once ws is there
		}
		if err := o.For(rel); err != nil {
			fail(err)
			return
		}
	}
	// The read, here off the UI goroutine (one read however many ask; the
	// tab is installed on the UI goroutine at this Open's place). No wait
	// for any other request.
	if err := o.Load(e.ctx); err != nil {
		if e.ctx.Err() == nil {
			fail(err)
		}
		return
	}
	var lr *wire.LineRange
	if !lines.IsZero() {
		lr = &wire.LineRange{From: lines.From, To: max(lines.To, lines.From)}
	}
	done := make(chan struct{})
	e.cl.do(func(h port.Host, ws *ui.Workspace) {
		// The tab Load opened, shown now or a tab only (Background). Its
		// OnChange has updated State before EvOpened. Exactly one outcome,
		// a panic included.
		defer close(done)
		err := safego.Call("embed: showing an opened file", func() error { return o.Show(quietHost{h}, lr) })
		var pe *safego.Error
		switch {
		case errors.As(err, &pe):
			fail(err)
			display.Logf("embed: %v\n%s", err, display.Lines(pe.Stack))
			if strict.Load() {
				panic(pe.Val)
			}
		case err != nil:
			fail(err)
		default:
			if focus && !o.Background() {
				e.Focus()
			}
			e.post(Event{Kind: EvOpened, Path: rel, Lines: lines, Background: o.Background() && !o.Kept()})
		}
	})
	select { // o ends (the deferred withdraw) only after Show, or at Close
	case <-done:
	case <-e.ctx.Done():
	}
}

// spawn runs fn on a goroutine Close waits for, unless closed (false).
func (e *Editor) spawn(fn func()) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return false
	}
	e.wg.Add(1)
	safego.Go("embed: an Editor goroutine", e.panicked, func() {
		defer e.wg.Done()
		fn()
	})
	return true
}

// workspace is the workspace, once New's load has made it (makeWorkspace):
// nil, nil if the Editor closed first; the error if it could not be made.
func (e *Editor) workspace() (*ui.Workspace, error) {
	select {
	case <-e.ready:
	case <-e.ctx.Done():
		return nil, nil
	}
	if ws := e.cl.ws.Load(); ws != nil {
		return ws, nil
	}
	return nil, e.wsErr
}

// makeWorkspace makes the workspace with no file open (ui.NewEmpty) and
// installs it: at the end of New's load (loadBook), off the host's thread,
// before ready. The Opens asked before it take their places in it, in
// the order they were called. A Close that came first closes it here.
func (e *Editor) makeWorkspace() {
	if e.ctx.Err() != nil {
		return
	}
	font := port.FontSpec{Family: cmpOr(e.opts.Font.Family, "Go Mono"), Weight: 400, Size: e.opts.Font.Size}
	if font.Size <= 0 {
		font.Size = 14
	}
	base, baseRef := e.pinnedBase()
	cfg := ui.Config{
		Root: e.real, RootCanonical: e.realCanon, Base: base, BaseRef: baseRef, NoBase: e.noBase, AutoBase: e.autoBase, Store: e.store, Font: font,
		Book: e.bk(), BookPending: e.pendingWhy(), Marks: e.marks, Port: e.hp, Strict: strict.Load(),
		OnPanic: e.wsPanicked, // ui's own guard reports into the stop (R100)
		OnServiceDown: func(service, what string, r any, stack []byte) { // the review's load: report and run
			e.serviceDown(service, &PanicError{What: what, Value: r, Stack: stack})
		},
		Layout: e.opts.Layout.ui(), TabMarks: e.opts.TabMarks, HostKeys: hostKeys(e.opts.Shortcuts), Keys: &e.keys,
		Reserve: e.reserve, HostSaysOpen: true, SaveWait: cmp.Or(e.opts.CloseWait, 2*time.Second), // each save of a close bounded as CloseWait says
		Gate: e.cl.gate.g, // one close gate: the view's input and the workspace's deliveries (R98)
	}
	if rc := e.opts.Remote; rc != nil {
		cfg.Remote = true
		cfg.ReviewLoad = e.loadRemoteReview
		cfg.ReviewMoved = rc.ReviewMoved
		cfg.Blame = rc.Blame
		cfg.ReviewBase = e.resolveRemoteBase
		cfg.ReadDir = func(ctx context.Context, dir string) ([]ui.DirEntry, error) {
			es, err := rc.ReadDir(ctx, dir)
			if err != nil {
				return nil, err
			}
			out := make([]ui.DirEntry, len(es))
			for i, e := range es {
				out[i] = ui.DirEntry{Name: e.Name, Dir: e.Dir}
			}
			return out, nil
		}
	}
	if fn := e.opts.OpenElsewhere; fn != nil {
		cfg.OpenElsewhere = func(r wire.Ref) { // UI goroutine: hop to the events' goroutine
			ref := Ref{Path: r.Path, Label: r.Label}
			if r.Lines != nil {
				ref.Lines = Lines{From: r.Lines.From, To: r.Lines.To}
			}
			e.ev.post(func() { safego.Host("OpenElsewhere", e.hostPanicked, func() { fn(ref) }) })
		}
	}
	ws, err := ui.NewEmpty(cfg)
	if err != nil {
		e.wsErr = err // read after ready
		return
	}
	var unsubRemote func()
	var clearRemoteUnsaved func()
	var ctl *ui.Control
	if rc := e.opts.Remote; rc != nil {
		ctl = ui.NewControl(ws, e.hub)
		ws.SetPaths(func(ctx context.Context, fresh bool) ([]string, error) {
			ps, err := rc.Paths(ctx, fresh)
			var ls *remote.ListShortError
			if errors.As(err, &ls) {
				return ps, &ui.ListShort{Why: ls.Why}
			}
			return ps, err
		})
		ws.SetSymbols(func(ctx context.Context, query string, limit int) (ui.WorkspaceSymbols, error) {
			resp, err := rc.Symbols(ctx, query, limit)
			if err != nil {
				return ui.WorkspaceSymbols{}, err
			}
			syms := make([]ui.WorkspaceSymbol, len(resp.Symbols))
			for i, s := range resp.Symbols {
				syms[i] = ui.WorkspaceSymbol{
					Name:      s.Name,
					Kind:      s.Kind,
					Container: s.Container,
					Pkg:       s.Pkg,
					Path:      s.Path,
					Line:      s.Line,
					Col:       s.Col,
					Test:      s.Test,
				}
			}
			return ui.WorkspaceSymbols{
				Symbols:   syms,
				Total:     resp.Total,
				Truncated: resp.Truncated,
				Changed:   resp.Changed,
				Short:     resp.Short,
				Notes:     resp.Notes,
			}, nil
		})
		ctl.SetSearch(rc.Search)
		ctl.SetDef(func(ctx context.Context, r ui.DefRequest) (wire.LookupResult, error) {
			kind := remote.LookupKindDef
			switch r.Kind {
			case ui.LookRefs:
				kind = remote.LookupKindRefs
			case ui.LookImpl:
				kind = remote.LookupKindImpl
			}
			return rc.At(ctx, kind, r.Path, r.Line, r.Col, r.Name)
		})
		ctl.SetRename(func(ctx context.Context, r ui.RenameRequest) (ui.RenameResult, error) {
			resp, err := rc.Rename(ctx, r.Path, r.Line, r.Col, r.NewName)
			if err != nil {
				return ui.RenameResult{}, err
			}
			out := make([]ui.RenameFileEdit, 0, len(resp.Files))
			for _, fe := range resp.Files {
				rfe := ui.RenameFileEdit{
					Path:     fe.Path,
					FromOpen: fe.FromOpen,
					FedRev:   fe.FedRev,
					Edits:    make([]ui.RenameTextEdit, len(fe.Edits)),
				}
				if !fe.FromOpen {
					h, herr := remote.DecodeHash(fe.DiskHash)
					if herr != nil {
						return ui.RenameResult{}, fmt.Errorf("remote rename: invalid disk hash for %s", fe.Path)
					}
					rfe.DiskHash = h
				}
				for i, e := range fe.Edits {
					rfe.Edits[i] = ui.RenameTextEdit{Start: e.Start, End: e.End, NewText: e.NewText}
				}
				out = append(out, rfe)
			}
			return ui.RenameResult{Files: out}, nil
		})
		clearRemoteUnsaved = rc.SetUnsaved(func() []remote.DirtyOverlay {
			unsaved := ctl.Unsaved()
			out := make([]remote.DirtyOverlay, 0, len(unsaved))
			for _, u := range unsaved {
				snap := u.Text
				if snap == nil {
					continue
				}
				if snap.Text().Len() > remote.MaxOverlayBytes {
					out = append(out, remote.DirtyOverlay{
						Path:  u.Path,
						Rev:   int64(snap.Rev()),
						Large: true,
					})
					continue
				}
				out = append(out, remote.DirtyOverlay{
					Path: u.Path,
					Rev:  int64(snap.Rev()),
					Text: snap.Text().String(),
				})
			}
			return out
		})
		ws.SetLinkStatus(rc.Status().StatusLine())
		unsubRemote = rc.AddStateListener(func(st remote.LinkStatus) {
			ws.SetLinkStatus(st.StatusLine())
		})
	}
	// The workspace's control, made here whether or not Serve was called:
	// Serve takes it after ready.
	if ctl == nil {
		ctl = ui.NewControl(ws, e.hub)
	}
	// The early Opens take their places as the workspace appears. The
	// locks are let go by defer: a panic in the calls below leaves no
	// later call hanging on them.
	closed := func() bool {
		e.order.Lock()
		defer e.order.Unlock()
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.closed {
			return true
		}
		e.unsubRemote = unsubRemote
		e.clearRemoteUnsaved = clearRemoteUnsaved
		e.ctl = ctl
		if !e.lookupsBound && e.searchWait != nil {
			ctl.SetSearch(e.searchWait)
		}
		e.placeEarly(ws)
		e.cl.install(ws)
		return false
	}()
	if closed {
		if unsubRemote != nil {
			unsubRemote()
		}
		if clearRemoteUnsaved != nil {
			clearRemoteUnsaved()
		}
		ws.Close()
	}
}

func (e *Editor) control() *ui.Control {
	e.mu.Lock()
	ctl := e.ctl
	e.mu.Unlock()
	return ctl
}

// enterHostCB marks the calling goroutine as running inside a synchronous host
// callback (HostKey, OnFocus, OnFocusOut, OnHostPress) until the returned
// function runs.
func (e *Editor) enterHostCB() func() {
	g := goidpkg.ID()
	e.cbMu.Lock()
	if e.cbIn == nil {
		e.cbIn = map[uint64]int{}
	}
	e.cbIn[g]++
	e.cbMu.Unlock()
	return func() {
		e.cbMu.Lock()
		if e.cbIn[g]--; e.cbIn[g] <= 0 {
			delete(e.cbIn, g)
		}
		e.cbMu.Unlock()
	}
}

func (e *Editor) inHostCB(g uint64) bool {
	e.cbMu.Lock()
	n := e.cbIn[g]
	e.cbMu.Unlock()
	return n > 0
}

// onUIThread reports whether the caller is on the host's main thread (macOS
// main thread even before Attach, or as reported by the attached surface), on
// the view's UI goroutine, or inside a synchronous host callback. No lock is
// held while calling the surface (R101).
func (e *Editor) onUIThread() bool {
	if onMainThread() {
		return true
	}
	e.mu.Lock()
	sf := e.sf
	e.mu.Unlock()
	if sf != nil {
		if m, ok := sf.(interface{ OnMainThread() bool }); ok && m.OnMainThread() {
			return true
		}
	}
	g := goidpkg.ID()
	if e.cl != nil && e.cl.onUI(g) {
		return true
	}
	return e.inHostCB(g)
}

// remoteEditor relays reverse control RPCs (Show, Resolve, Comment) from
// Options.Remote to this Editor's ui.Control, lazily creating the workspace if
// a remote dt command arrives before the host calls Editor.Open.
type remoteEditor struct {
	e *Editor
}

var _ wire.Editor = remoteEditor{}

// readyControl is the workspace's control once New's load has made it:
// waited for off the host's thread (a dt request's goroutine, the remote's
// reverse RPC), never past ctx or Close.
func (e *Editor) readyControl(ctx context.Context) (*ui.Control, error) {
	if e.isClosed() {
		return nil, wire.Errorf(wire.CodeClosed, "the editor is closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-e.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.ctx.Done():
	}
	if ctl := e.control(); ctl != nil && !e.isClosed() {
		return ctl, nil
	}
	return nil, wire.Errorf(wire.CodeClosed, "the editor is closed")
}

func (re remoteEditor) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	return lateControl{e: re.e}.Show(ctx, r) // before a workspace: Serve's rules, one place
}

func (e *Editor) pinnedBase() (string, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.base, e.baseRef
}

func (e *Editor) pinnedLateBase() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pinnedLate
}

func (e *Editor) setPinnedBaseLate(id string) {
	e.mu.Lock()
	if e.base == "" && id != "" {
		e.base, e.baseRef, e.pinnedLate = id, "HEAD", true
	}
	e.mu.Unlock()
}

func (e *Editor) resolveRemoteBase(ctx context.Context, sessionHead string) (string, error) {
	if sessionHead == "" {
		sessionHead, _ = e.pinnedBase()
	}
	resp, err := e.opts.Remote.ReviewBase(ctx, sessionHead)
	if err != nil {
		return "", err
	}
	if resp.NotRepo || resp.Err != "" {
		return "", nil
	}
	if sessionHead == "" && resp.Base != "" {
		e.setPinnedBaseLate(resp.Base)
	}
	return resp.Base, nil
}

func (e *Editor) loadRemoteReview(ctx context.Context, base string, opts changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
	pinned, pinnedRef := e.pinnedBase()
	if e.autoBase && base == "" {
		cs, facts, kind, err := e.opts.Remote.LoadReviewWithSession(ctx, "", pinned, opts)
		if err == nil && cs != nil && cs.Base.ID != "" {
			if pinned == "" {
				e.setPinnedBaseLate(cs.Base.ID)
			}
			if e.pinnedLateBase() && kind.IsSessionPin() {
				cs.Base.Spec, cs.Base.ByName, cs.Base.Time = "pinned on connect (offline at start)", true, 0 // a pin states no age
			}
		}
		return cs, facts, err
	}
	if base == "" && pinned != "" {
		base = pinned
	}
	cs, facts, err := e.opts.Remote.LoadReview(ctx, base, opts)
	if err == nil && cs != nil && pinnedRef != "" {
		cs.Base.Spec, cs.Base.ByName = pinnedRef, true
	}
	return cs, facts, err
}

// reviewTextEarly removed: Control.Show(Kind: ShowReview, AsText: true) serves one-shot review text.

func (re remoteEditor) Resolve(ctx context.Context, r wire.ResolveRequest) (wire.Resolution, error) {
	return lateControl{e: re.e}.Resolve(ctx, r)
}

func (re remoteEditor) Comment(ctx context.Context, r wire.CommentRequest) (wire.CommentInfo, error) {
	return lateControl{e: re.e}.Comment(ctx, r)
}

func (re remoteEditor) Files(context.Context, wire.FilesRequest) ([]wire.FileResult, error) {
	return nil, wire.Errorf(wire.CodeUnsupported, "remote files control is not supported")
}

func (re remoteEditor) Subscribe(context.Context, wire.SubscribeRequest, func(wire.Event)) (func(), error) {
	return nil, wire.Errorf(wire.CodeUnsupported, "remote subscribe is not supported")
}

func (re remoteEditor) Ack(context.Context, wire.Ack) error {
	return wire.Errorf(wire.CodeUnsupported, "remote ack is not supported")
}

func (re remoteEditor) Taken(context.Context, wire.TakenRequest) error {
	return wire.Errorf(wire.CodeUnsupported, "remote taken is not supported")
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// remoteLocator places the comments journal in the local StateDir using a hash
// of the remote POSIX root without calling comments.Canonical on local disk.
type remoteLocator struct{ dir string }

func (l remoteLocator) Sidecar(root string) (string, error) {
	clean := path.Clean(root)
	sum := sha256.Sum256([]byte(clean))
	base := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, path.Base(clean))
	return filepath.Join(l.dir, hex.EncodeToString(sum[:8])+"-"+base, "comments.jsonl"), nil
}

// quietHost is the window's host without RequestFocus: the workspace gives
// focus to its panes itself.
type quietHost struct{ port.Host }

func (quietHost) RequestFocus() {}

// nopHost is a host for calls made with no view (closing).
type nopHost struct{}

func (nopHost) Invalidate()            {}
func (nopHost) InvalidateAt(time.Time) {}
func (nopHost) WriteClipboard(string)  {}
func (nopHost) RequestPaste()          {}
func (nopHost) SetCursor(port.Cursor)  {}
func (nopHost) RequestFocus()          {}

// FileChanged tells the editor that path changed outside it (an agent's
// edit). It is a hint: the store notices changes by itself if it can watch
// (filestore.Local polls; a host store whose Watch returns ErrNoWatch does
// not, and relies on this call). The file is read again now; a change that
// meets unsaved edits is brought into the buffer, the person's text winning
// where they meet (R40(a)). Every
// file the editor has open is looked at; one it has not opened is read
// when it is opened.
func (e *Editor) FileChanged(path string) (err error) {
	defer safego.Catch("embed: Editor.FileChanged", e.caught(&err))
	defer diskguard.UI("Editor.FileChanged")() // the host's UI thread: no file system call (R102)
	rel, err := e.relText(path)
	if err != nil {
		return err
	}
	if err := e.refuse(); err != nil {
		return err
	}
	check := func(rel string) {
		e.cl.do(func(_ port.Host, ws *ui.Workspace) {
			ws.CheckDisk(rel) // reads off the UI goroutine; a file not open is ignored
		})
	}
	if rel != "" {
		check(rel)
		return nil
	}
	// a spelling only the file system can place (a link to the root): off
	// the host's thread (R102); one outside the workspace is not open
	e.shotHold.Add(1) // until the check is asked (WritePNG)
	if !e.spawn(func() {
		defer e.shotHold.Add(-1)
		if rel, err := e.rel(path); err == nil {
			check(rel)
		}
	}) {
		e.shotHold.Add(-1)
		return ErrClosed
	}
	return nil
}

// Send seals the draft comments into one batch and sends it, as cmd-enter
// does in the editor (an open comment box is added first). Open files are
// saved first. The batch's way is reported through EvDelivery. With no
// file open (none yet: an Open or the session's reopen still under way
// counts as none) it is ErrNoFileOpen, at once: a Send runs against the
// workspace there is when it is called, or the host is told it did not.
func (e *Editor) Send() (err error) {
	defer safego.Catch("embed: Editor.Send", e.caught(&err))
	defer diskguard.UI("Editor.Send")() // the host's UI thread: no file system call (R102)
	if err := e.refuse(); err != nil {
		return err
	}
	if ws := e.cl.ws.Load(); ws == nil || !ws.HasFile() {
		return ErrNoFileOpen // never queued for a file that may not come, or may come as another
	}
	e.cl.do(func(_ port.Host, ws *ui.Workspace) { ws.Send() })
	return nil
}

// Ready tells the editor that the host's session is idle and its route can
// take a batch: the batch answered HandedOverWait was taken (the person
// said so: pasted and entered, confirmed), a route that answered
// ErrNotSent or ErrBusy is back, and the turn of every batch whose Deliver
// has returned Queued or Started (and not ended with Turn) is over: those
// show done. Ready while a Deliver is still running says nothing of that
// batch. Batches held go out.
func (e *Editor) Ready() {
	defer safego.Catch("embed: Editor.Ready", e.caught(nil))
	e.hp.ready()
}

// Turn reports the agent's turn on a batch the host answered Queued or
// Started (batchID is Batch.ID): it began, or it ended and how. detail is
// shown with the state. It may come before that batch's Deliver has
// returned: it is kept and applied when it does. A report that does not
// fit the batch's state (a batch handed over, already ended, a start after
// the end) is ignored; the first end reported wins.
func (e *Editor) Turn(batchID string, t Turn, detail string) (err error) {
	defer safego.Catch("embed: Editor.Turn", e.caught(&err))
	if err := e.refuse(); err != nil {
		return err
	}
	if t < TurnStarted || t > TurnLost {
		return fmt.Errorf("embed: Turn(%q, %d): not a Turn", batchID, t)
	}
	e.hp.turn(batchID, t, detail)
	return nil
}

// Unsaved lists the files whose close state is not clean (unsaved, a save
// in doubt, or anything running on them), workspace-relative and sorted,
// read from the documents themselves (ui.Workspace.CloseStates): what
// Close and Sleep refuse on, and what a host asks the person about. After
// a CloseDiscard's Done it lists the files whose text it dropped.
func (e *Editor) Unsaved() []string {
	defer safego.Catch("embed: Editor.Unsaved", e.caught(nil))
	e.mu.Lock()
	closed, dropped := e.closed, e.dropped
	e.mu.Unlock()
	if closed {
		select {
		case <-e.done:
			return slices.Clone(dropped)
		default:
		}
	}
	return e.unsavedNow()
}

func union(a, b []string) []string {
	u := append(slices.Clone(a), b...)
	slices.Sort(u)
	return slices.Compact(u)
}

// ---------------------------------------------------------------- the view

// Attach makes the native view inside the host window parent (an NSWindow*
// on macOS, an X11 window id on Linux) and applies the frame, scale,
// visibility and focus asked for so far.
//
// No lock is held while the view is made or called (R101): on macOS a call
// on the main thread can run Gio, which waits for the view's goroutine,
// and that goroutine takes e.mu (the client's observe, a job's Focus).
func (e *Editor) Attach(parent uintptr) (err error) {
	defer safego.Catch("embed: Editor.Attach", e.caught(&err))
	e.mu.Lock()
	switch {
	case e.closed:
		e.mu.Unlock()
		return ErrClosed
	case e.attached:
		e.mu.Unlock()
		return ErrAttached
	case e.fault.Load() != nil:
		e.mu.Unlock()
		return e.stopped()
	}
	e.attached = true // taken: an Attach meanwhile is refused
	e.mu.Unlock()
	made := false
	defer func() {
		if !made { // the maker panicked: as if it had failed
			e.mu.Lock()
			e.attached = false
			e.mu.Unlock()
		}
	}()
	var hostKey func(KeyPress) bool
	if e.opts.HostKey != nil {
		hostKey = e.hostKey
	}
	so := surfaceOptions{
		Parent: parent, SystemFonts: e.opts.SystemFonts,
		HostKey: hostKey, OnFocusOut: e.opts.OnFocusOut, OnFocus: e.opts.OnFocus,
		OnHostPress: e.opts.OnHostPress,
		OnPanic:     e.ownPanicked,
	}
	// R73: once Close began the view's remaining events call no host
	// callback (the surface ends after Close returns). A panic in one
	// is the host's: reported once, the editor goes on (R100), on the main
	// thread too.
	if fn := so.OnFocusOut; fn != nil {
		so.OnFocusOut = func(back bool) {
			if !e.closing.Load() {
				defer e.enterHostCB()()
				safego.Host("OnFocusOut", e.hostPanicked, func() { fn(back) })
			}
		}
	}
	if fn := so.OnFocus; fn != nil {
		so.OnFocus = func(f bool, c FocusCause) {
			if !e.closing.Load() {
				defer e.enterHostCB()()
				safego.Host("OnFocus", e.hostPanicked, func() { fn(f, c) })
			}
		}
	}
	if fn := so.OnHostPress; fn != nil {
		so.OnHostPress = func() {
			if !e.closing.Load() {
				defer e.enterHostCB()()
				safego.Host("OnHostPress", e.hostPanicked, fn)
			}
		}
	}
	sf, err := e.mkSurface(e.cl, so)
	made = true
	e.mu.Lock()
	if err != nil {
		e.attached = false
		e.mu.Unlock()
		return err
	}
	e.sf = sf
	if e.closed {
		// Close began while the view was made: it saw no view. The view
		// closes now, and Close's work waits for its end (finish).
		e.sfq = append(e.sfq, viewCall{fn: e.closeView})
		e.mu.Unlock()
		e.callSurface()
		return ErrClosed
	}
	// What was asked before, as it stands now; a call made from here on
	// is queued after these.
	if e.frameSet {
		f := e.frame
		e.toSurface(viewFrame, func(sf surface) { sf.SetFrame(f[0], f[1], f[2], f[3]) })
	}
	if sc := e.scale; sc > 0 {
		e.toSurface(viewScale, func(sf surface) { sf.SetScale(sc) })
	}
	hidden := e.hidden
	e.toSurface(viewOther, func(sf surface) { sf.SetHidden(hidden) })
	switch {
	case e.wantFocus && e.restore:
		e.toSurface(viewOther, surface.Restore)
	case e.wantFocus:
		e.toSurface(viewOther, surface.Focus)
	}
	e.mu.Unlock()
	e.callSurface()
	return nil
}

// viewCall is one call asked of the view; kind says which calls merge
// with one queued just before them (the view keeps only the last frame
// and scale).
type viewCall struct {
	kind viewKind
	fn   func(surface)
}

type viewKind uint8

const (
	viewOther viewKind = iota
	viewFrame
	viewScale
)

// toSurface queues a call for the view, unless there is none yet or Close
// began: callSurface makes it. A frame (or a scale) asked right after a
// frame (a scale) still queued takes its place: a run of placements while
// the view is busy is one call. No call ever moves past another (a frame
// asked before a show is made before it). mu held.
func (e *Editor) toSurface(kind viewKind, fn func(surface)) {
	if e.sf == nil || e.closed {
		return
	}
	if n := len(e.sfq); kind != viewOther && n > 0 && e.sfq[n-1].kind == kind {
		e.sfq[n-1].fn = fn
		return
	}
	e.sfq = append(e.sfq, viewCall{kind, fn})
}

// callSurface makes the view's queued calls with no lock held (R101), in
// the order they were queued (the order of mu). A caller that finds
// another goroutine making them returns at once: that goroutine makes its
// call too, after those queued before it. So no caller holds a lock while
// the view runs on its thread (macOS's main thread, waiting for the view's
// goroutine, which takes e.mu).
//
// The caller that makes the calls makes two rounds at most: what was
// queued when it began (its own call among them), then what was asked
// meanwhile. What is asked after that is made by a goroutine of the
// Editor's, so a caller (the host's main thread) is never held by other
// goroutines' calls for longer than one of its own.
//
// Every queued call is made, whatever an earlier one did: a call that
// panics is recovered, the rest (the view's Close among them) are still
// made, and the first panic is raised again to the caller that made it
// once its rounds are over.
func (e *Editor) callSurface() {
	e.mu.Lock()
	if e.sfBusy {
		e.mu.Unlock()
		return
	}
	e.sfBusy = true
	e.mu.Unlock()
	var first *viewPanic
	owns := true // sfBusy is this caller's
	for range 2 {
		if !e.surfaceRound(&first) {
			owns = false // let go with the queue empty
			break
		}
	}
	if owns {
		e.mu.Lock()
		if len(e.sfq) > 0 {
			e.mu.Unlock()
			// sfBusy stays set: the goroutine owns the queue now. Not in
			// e.wg: nothing of Close's work, nor the release of StateDir
			// and the Book, waits on the view's calls, queued or under
			// way (they may wait for the view's thread: the host's main
			// thread, where it may be making the next editor). They touch
			// the view alone; the client lets the view in no more.
			safego.Go("embed: the view calls' queue", e.panicked, e.drainSurface)
		} else {
			e.sfBusy = false
			e.mu.Unlock()
		}
	}
	if first != nil {
		panic(first.val)
	}
}

// drainSurface makes the view's calls asked while a caller made its
// rounds, until none is left; a goroutine of its own (callSurface). A
// call that panics is logged; the rest are made.
func (e *Editor) drainSurface() {
	for {
		var first *viewPanic
		more := e.surfaceRound(&first)
		if first != nil { // the view's code (the editor's own): it stops, reported once (R100)
			e.ownPanicked("embed: a call into the editor's view", first.val, first.stack)
		}
		if !more {
			return
		}
	}
}

// surfaceRound makes the calls queued now. false: there were none, and
// sfBusy is let go.
func (e *Editor) surfaceRound(first **viewPanic) bool {
	e.mu.Lock()
	q, sf := e.sfq, e.sf
	e.sfq = nil
	if len(q) == 0 {
		e.sfBusy = false
		e.mu.Unlock()
		return false
	}
	e.mu.Unlock()
	for _, c := range q {
		if p := makeViewCall(c.fn, sf); p != nil && *first == nil {
			*first = p
		}
	}
	return true
}

// closeView is the view's Close as Close queues it. Close's work does not
// wait for the view's end (finish): a panic here goes on to whoever made
// the call, and changes nothing for Close.
func (e *Editor) closeView(sf surface) { sf.Close() }

// viewPanic is a view call's panic, kept to be raised again (or logged).
type viewPanic struct {
	val   any
	stack []byte
}

// recovered runs fn and returns its panic, if any. (It calls fn itself,
// not through internal/safego, so that R101's scan reads the call.)
func recovered(fn func()) (p any) {
	defer func() { p = recover() }()
	fn()
	return nil
}

// makeViewCall makes one view call and returns its panic, if any (as
// recovered, for R101's scan).
func makeViewCall(fn func(surface), sf surface) (p *viewPanic) {
	defer func() {
		if r := recover(); r != nil {
			p = &viewPanic{val: r, stack: debug.Stack()}
		}
	}()
	fn(sf)
	return nil
}

// SetFrame places the view: points, top-left origin, in the window's
// content coordinates.
func (e *Editor) SetFrame(x, y, w, h float32) {
	defer safego.Catch("embed: Editor.SetFrame", e.caught(nil))
	defer diskguard.UI("Editor.SetFrame")() // the host's UI thread: no file system call (R102)
	e.mu.Lock()
	e.frame, e.frameSet = [4]float32{x, y, w, h}, true
	e.toSurface(viewFrame, func(sf surface) { sf.SetFrame(x, y, w, h) })
	e.mu.Unlock()
	e.callSurface()
}

// SetScale gives the view the host's pixels per point (0: the platform's
// own). On Linux the view's text is sized in dp with Gio's scale (Xft.dpi)
// unless the host says otherwise; a toolkit with its own scale (Fyne)
// passes it so that the editor's text matches the host's. macOS ignores
// it (giosurface.View.SetScale).
func (e *Editor) SetScale(scale float32) {
	defer safego.Catch("embed: Editor.SetScale", e.caught(nil))
	defer diskguard.UI("Editor.SetScale")() // the host's UI thread: no file system call (R102)
	e.mu.Lock()
	e.scale = scale
	e.toSurface(viewScale, func(sf surface) { sf.SetScale(scale) })
	e.mu.Unlock()
	e.callSurface()
}

// SetHidden hides or shows the view. Hiding it drops a Focus or Restore
// not applied yet, as the view does (giosurface.View.SetHidden): a view
// attached later does not take the keyboard for it.
func (e *Editor) SetHidden(hidden bool) {
	defer safego.Catch("embed: Editor.SetHidden", e.caught(nil))
	defer diskguard.UI("Editor.SetHidden")() // the host's UI thread: no file system call (R102)
	e.mu.Lock()
	e.hidden = hidden
	if hidden {
		e.wantFocus, e.restore = false, false
	}
	e.toSurface(viewOther, func(sf surface) { sf.SetHidden(hidden) })
	e.mu.Unlock()
	e.cl.setHidden(hidden)
	e.callSurface()
}

// Focus gives the view the keyboard (now, or when it is attached).
func (e *Editor) Focus() {
	defer safego.Catch("embed: Editor.Focus", e.caught(nil))
	defer diskguard.UI("Editor.Focus")() // the host's UI thread: no file system call (R102)
	e.mu.Lock()
	e.wantFocus, e.restore = true, false
	e.toSurface(viewOther, surface.Focus)
	e.mu.Unlock()
	e.callSurface()
}

// Restore gives the view the keyboard back for the host's toolkit as the
// host's window becomes active again (it restores its own focus to the
// view: Fyne's FocusGained on the window's return). Not the host's own act:
// OnFocus reports the take as FocusReactivate, so a press the person made
// on the host side to come back wins over it (giosurface.View.Restore).
func (e *Editor) Restore() {
	defer safego.Catch("embed: Editor.Restore", e.caught(nil))
	defer diskguard.UI("Editor.Restore")() // the host's UI thread: no file system call (R102)
	e.mu.Lock()
	if !e.wantFocus {
		e.restore = true
	}
	e.wantFocus = true
	e.toSurface(viewOther, surface.Restore)
	e.mu.Unlock()
	e.callSurface()
}

// Blur takes the keyboard from the view (the host's widget wants it).
func (e *Editor) Blur() {
	defer safego.Catch("embed: Editor.Blur", e.caught(nil))
	defer diskguard.UI("Editor.Blur")() // the host's UI thread: no file system call (R102)
	e.mu.Lock()
	e.wantFocus, e.restore = false, false
	e.toSurface(viewOther, surface.Blur)
	e.mu.Unlock()
	e.callSurface()
}

// Focused reports whether the view has the keyboard.
func (e *Editor) Focused() bool {
	defer safego.Catch("embed: Editor.Focused", e.caught(nil))
	e.mu.Lock()
	sf, live := e.sf, e.sf != nil && !e.closed
	e.mu.Unlock()
	return live && sf.Focused() && !e.isClosed()
}

// State is the editor's state as of its last frame or event, but for
// Dirty and Unsaved, which are read from the documents now, as Unsaved and
// Close read them: a host never reads Dirty false while Close would refuse
// (a change on disk, a save's end or failure, seen before the next frame
// has observed it). After Close, the last observed.
func (e *Editor) State() State {
	defer safego.Catch("embed: Editor.State", e.caught(nil))
	s := e.cl.state()
	if !e.isClosed() {
		u := e.unsavedNow()
		s.Dirty, s.Unsaved = len(u) > 0, len(u)
	}
	return s
}

// ---------------------------------------------------------------- closing

func (e *Editor) isClosed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closed
}

// refuse is what a call that would change the editor returns when it
// cannot: ErrClosed, or the stop (ErrStopped).
func (e *Editor) refuse() error {
	if e.isClosed() {
		return ErrClosed
	}
	return e.stopped()
}

// close ends the editor once Close, Sleep or CloseDiscard has decided:
// nothing is saved (R95); drop names what CloseDiscard drops.
func (e *Editor) close(drop []string) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.doneBy = time.Now().Add(closeWait(e.opts.CloseWait) + releaseWait) // one bound for Close's own StateDir writes and Done
	// the host's callbacks (Attach) see it without e.mu; set with the
	// dispatcher's stop, under its lock: no OnEvent starts after it
	e.ev.closeWith(func() { e.closing.Store(true) })
	e.cl.shutForClose()  // R73: no input is handled from now (the view ends later)
	e.cl.stopAdmitting() // nor a frame or a job: after the decision nothing touches the workspace
	e.dropped = drop
	sf := e.sf
	if sf != nil {
		e.sfq = append(e.sfq, viewCall{fn: e.closeView}) // after the calls asked before Close, the last
	}
	unsubLookups := e.unsubRemoteLookups
	e.unsubRemoteLookups = nil
	clearUnsaved := e.clearRemoteUnsaved
	e.clearRemoteUnsaved = nil
	e.mu.Unlock()
	// Each step is taken whatever an earlier one did, and Close's work and
	// Done's waiter start whatever panicked: Done always closes. The first
	// panic goes on to the caller after (an exported method's recover, R100,
	// ends it there).
	var first any
	for _, step := range []func(){
		func() {
			if unsubLookups != nil {
				unsubLookups()
			}
		},
		func() {
			if clearUnsaved != nil {
				clearUnsaved()
			}
		},
		func() {
			if rc := e.opts.Remote; rc != nil {
				rc.ClearEditor(remoteEditor{e: e})
			}
		},
		e.letGo,       // a New made from now on waits for our release of StateDir
		e.letGoBook,   // and of the host's Book
		e.ev.close,    // no host callback from now
		e.hp.close,    // nor a batch's event
		e.cancel,      // the Editor's goroutines and I/O end
		e.callSurface, // the view's Close, with no lock held (R101)
	} {
		if p := recovered(step); p != nil && first == nil {
			first = p
		}
	}
	finished := make(chan struct{})
	safego.Go("embed: Close's work", e.panicked, func() { e.finish(finished) })
	safego.Go("embed: Close's waiter", e.panicked, func() {
		defer close(e.done)
		defer live.Delete(e)
		// a panic is recorded before Done closes (R100)
		safego.Run("embed: Close's waiter", e.panicked, func() { e.awaitDone(finished) })
	})
	if first != nil {
		// Close's work and Done's waiter are under way: the editor has
		// closed, whatever the view did. The panic is logged, not raised
		// to the caller: Close's answer (and a close request's outcome)
		// is what happened. With strict (tests) it goes on.
		display.Logf("embed: a step of Close panicked (the editor closed all the same): %v", first)
		if strict.Load() {
			panic(first)
		}
	}
}

// awaitDone is Close's waiter: it returns when Done may close. Done is
// closed in one place (its caller, the only close of e.done:
// TestDoneHasOneCloseSite), and only after every step that decides what
// Err says: Close's work with its deferred steps (letGoState, releaseBook)
// and their panics recorded (finished), or doneBy; then sealAndSay, once,
// which waits for a run of it already under way (letGoState's).
func (e *Editor) awaitDone(finished chan struct{}) {
	// Done never comes while Close's own writes into StateDir are
	// under way (the session, the journal's close, the marks' flush,
	// the lock): a host may reuse or remove StateDir once Done closes.
	// They are waited for until doneBy (CloseWait + releaseWait, the
	// bound Close's work writes under too). Close's work waits on
	// nothing of the host's on its way there (R105): not the view (the
	// hand-over rule: finish retires the client and goes on), not a
	// Deliver or a host Store (the workspace's end and the Editor's
	// goroutines are waited for only until teardownBy), not a host
	// callback. Past doneBy, Done closes with Close's work still
	// under way; it lets go of StateDir when it ends.
	e.mu.Lock()
	by := e.doneBy
	e.mu.Unlock()
	r := time.NewTimer(time.Until(by))
	defer r.Stop()
	select {
	case <-finished: // and StateDir let go (once loaded: letGoState may wait for load)
		select {
		case <-e.released:
		case <-r.C:
		}
	case <-r.C: // Close's work still under way: it lets go of StateDir when it ends
	}
	e.sealAndSay() // done already (letGoState), under way (waited for), or now
}

// releaseWait bounds how long past CloseWait Done waits for Close's work
// to have let go of StateDir (its writes there over): the marks' flush
// bound and a second for the session and the journal.
const releaseWait = reviewdoc.FlushWait + time.Second

// teardownWait bounds, past CloseWait, Close's wait for what may hang on
// host code (the workspace's end: a Deliver, a Store's Watch cancel; the
// Editor's goroutines: a Store's Read): Close's own writes and the release
// of StateDir go on after it (R105), well inside releaseWait.
const teardownWait = releaseWait / 4

// finish is Close's work. Its own writes into StateDir (the session, the
// journal's close, the marks' flush) never wait on host code past
// teardownBy; it may hang on a disk that does not answer, or on a view
// stuck in a call, and Close's waiter lets go of StateDir at doneBy all
// the same. A panic anywhere in it ends it (R100): what it did not write
// is said in Err and StateDir and the Book are let go all the same (the
// deferred letGoState, releaseBook).
func (e *Editor) finish(finished chan struct{}) {
	defer close(finished)
	// Every step, the deferred ones included, under one guard: a panic in
	// any (releaseBook's too) is recorded before finished closes (R100).
	safego.Run("embed: Close's work", e.panicked, e.finishSteps)
}

// finishSteps is finish without its close of finished.
func (e *Editor) finishSteps() {
	// The host's Book is let go once the workspace's end is over (its
	// outbox writes to the Book until then), off Close's path: StateDir
	// does not wait for it. Before that end began (a panic first), at once.
	var torn chan struct{}
	defer func() {
		if torn != nil {
			select {
			case <-torn:
			default: // still under way (a held save): when it ends
				safego.Go("embed: Close's release of the Book", e.panicked, func() {
					<-torn
					e.releaseBook()
				})
				return
			}
		}
		e.releaseBook() // before Done, as a rule: a New after Done claims it at once
	}()
	defer e.letGoState()
	// A panic in the work is recorded (Err: ErrStopped) here, before the
	// deferred release of StateDir and close of finished let Done close
	// (R100): nothing that lets Done close runs ahead of the fault.
	safego.Run("embed: Close's work", e.panicked, func() { e.finishWork(&torn) })
}

// finishWork is finish's work; torn is set to the teardown's end once it
// began.
func (e *Editor) finishWork(torn *chan struct{}) {
	// The view's end is not waited for: no hand-over of StateDir or the
	// Book waits on the old view's teardown, which on macOS needs the main
	// thread, where the host may be making the next editor on the same
	// StateDir (New's wait for it held that thread 1 s at every swap). The
	// client lets the view in no more, and a call of its under way
	// (Event, Frame, an input method's) is waited out: such a call never
	// waits for the main thread (Gio submits a frame after client.Frame
	// returns), so neither does this. From here the workspace is ours
	// alone; the view's Close, queued at close, ends it when its thread
	// gets to it, a view made by an Attach under way included.
	if h := closeWorkHook.Load(); h != nil {
		(*h)(e)
	}
	e.cl.retire()
	<-e.ready // load ends soon once closed (e.ctx); a workspace made in it is installed or closed
	e.cl.drop()
	ws := e.cl.ws.Load()
	// Each step guarded: a panic in one (a stopped editor's workspace, say)
	// still lets the others run (R100).
	safego.Run("embed: Close's write of the session", e.panicked, func() {
		if ws != nil {
			ws.SetOnChange(nil)
		}
		if e.ownWrite() { // nothing written into StateDir once it is let go
			e.keptErr(e.state.final(ws)) // before the saves: they show each file in turn
			e.mu.Lock()
			e.sessionKept = true
			e.mu.Unlock()
		}
	})
	// What may wait on host code runs on a goroutine of its own, waited
	// for until teardownBy: the workspace's end (it keeps the comment being
	// typed, then may wait for a Deliver or a Store's Watch cancel), the
	// unsubscribe, the Editor's goroutines (an Open's Store read).
	tornCh := make(chan struct{})
	*torn = tornCh
	e.mu.Lock()
	e.torn = tornCh // letGoState: a host call still out when StateDir is let go
	e.mu.Unlock()
	safego.Go("embed: Close's teardown", e.panicked, func() {
		defer close(tornCh)
		if ws != nil {
			safego.Run("embed: Close's end of the workspace", e.panicked, func() {
				ws.Close()
				e.boxFate(false)
				e.mu.Lock()
				e.boxDecided = true
				e.mu.Unlock()
			})
		}
		e.mu.Lock()
		unsub := e.unsubRemote
		e.unsubRemote = nil
		e.mu.Unlock()
		if unsub != nil {
			safego.Run("embed: Close's unsubscribe", e.panicked, unsub)
		}
		e.wg.Wait()
	})
	e.mu.Lock()
	by := e.doneBy.Add(-releaseWait + teardownWait)
	e.mu.Unlock()
	tt := time.NewTimer(max(time.Until(by), 0))
	select {
	case <-tornCh:
	case <-tt.C:
	}
	tt.Stop()
	safego.Run("embed: Close's last take of the drafts", e.panicked, e.lastTake)
	e.mu.Lock()
	own := e.ownBook
	e.mu.Unlock()
	if own {
		e.countUnsent()
		e.bk().Close()
		e.mu.Lock()
		e.journalClosed = true
		e.mu.Unlock()
	}
	// The review marks are written behind the marks (Stage 0): on disk
	// before StateDir is let go (the deferred letGoState; a New after
	// Sleep reads them), until doneBy, Done's own bound; what is not
	// written is said in Err (the writer goes on: a write already in the OS
	// may land later, embed DECISIONS).
	if b, ok := e.marks.(reviewdoc.Behind); ok && e.ownWrite() { // past Done: marksFate looked, no write started
		e.mu.Lock()
		by := e.doneBy
		e.mu.Unlock()
		if err := b.Flush(max(time.Until(by), 0)); err != nil {
			e.setMarksLost(err)
		}
	}
	e.mu.Lock()
	e.marksFlushed = true
	e.mu.Unlock()
}

// closeWorkHook, if set by a test, runs first in Close's work, before
// load is waited for (a panic there: StateDir let go once loaded).
var closeWorkHook atomic.Pointer[func(*Editor)]

// closeWait is Options.CloseWait, 2 s when not set.
func closeWait(w time.Duration) time.Duration {
	if w <= 0 {
		return 2 * time.Second
	}
	return w
}

// ownWrite reports whether Close's work may still write into StateDir:
// not once it is let go (letGoState said what was not written).
func (e *Editor) ownWrite() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.doneClosed
}

// letGoState lets go of StateDir at the end of Close's work (a panic in
// it included): it seals and says what Close's work did not write
// (sealAndSay), releases the lock (a New waiting for it goes on) and closes
// released. Before ready nothing of StateDir is ours to let go yet (load
// sets it, and ends soon once closed): it is let go once ready. It runs
// once: its one caller is finish's, and finish's is close's, which runs
// once (TestCloseWorkAndLetGoHaveOneCallSite).
func (e *Editor) letGoState() {
	select {
	case <-e.ready:
	default:
		safego.Go("embed: letting go of StateDir once loaded", e.panicked, func() {
			<-e.ready
			e.letGoState()
		})
		return
	}
	defer close(e.released)
	e.sealAndSay()
	safego.Run("embed: Close's release of StateDir", e.panicked, e.state.release)
}

// sealAndSay runs once, when StateDir is let go or as Done closes with
// Close's work still under way (doneBy), whichever is first: it stops
// Close's work writing into StateDir and says in Err every write of its own
// not done (the session, the comments journal's close, the marks, the
// comment box's typing, what was not sent) and a host Store call still out
// (its outcome unknown: what it was keeping may not be kept).
func (e *Editor) sealAndSay() { e.sealOnce.Do(e.sealAndSayOnce) }

// sealAndSayOnce is sealAndSay's one run: a second caller (Close's waiter
// at doneBy while letGoState's run is under way) waits for it (sync.Once),
// so Done never closes before what Err says is decided.
func (e *Editor) sealAndSayOnce() {
	loaded := false
	select {
	case <-e.ready: // e.state is set (load)
		loaded = true
	default:
	}
	// Our ticket on StateDir's owner sealed: no write of ours starts from
	// now, and one under way is looked at again before its rename or
	// append (owner.go); a newer Editor reads after it.
	holders.Lock()
	h := e.hold
	holders.Unlock()
	h.seal()
	past := map[string]bool{} // files with a write past its last look: maybe kept (owner.go, land)
	for _, f := range h.pastLook() {
		past[f] = true
	}
	e.mu.Lock()
	e.doneClosed = true
	hasState := e.marksAt != "" // StateDir asked for; load not done: not written either
	if loaded {
		hasState = e.state != nil
	}
	var not []string
	var st *session
	if loaded {
		st = e.state
	}
	switch {
	case !hasState, st != nil && st.finalKept.Load():
	case past["session.json"]:
		not = append(not, "session.json maybe kept: a write of it was under way at Done (it lands before anything a newer editor reads)")
	case !e.sessionKept:
		not = append(not, "session.json not written before Done (Close's work did not reach it)")
	}
	switch {
	case past["comments.jsonl"]:
		not = append(not, "comments.jsonl maybe kept: a comment's write to it was under way at Done (it lands before anything a newer editor reads; the others were written when made)")
	case e.ownBook && e.keptBook && !e.journalClosed:
		not = append(not, "the comments journal not closed before Done (each comment was written when made)")
	}
	if e.torn != nil {
		select {
		case <-e.torn:
		default: // its outcome is unknown: what it was keeping may not be kept
			not = append(not, "a call to the host's Store (an Open's read, the workspace's end) was still out at Done: what it was keeping may not be in StateDir")
		}
	}
	if len(not) > 0 {
		e.lateNotKept = strings.Join(not, "; ")
	}
	boxDone, marksDone := e.boxDecided, e.marksFlushed
	e.mu.Unlock()
	if !boxDone {
		safego.Run("embed: the comment box's fate", e.panicked, func() { e.boxFate(true) })
	}
	safego.Run("embed: the unsent count", e.panicked, e.countUnsent) // once: Close's work may have counted
	if !marksDone {
		safego.Run("embed: the marks' fate", e.panicked, e.marksFate)
	}
}

// releaseBook lets go of the host's Book once the workspace's end is over
// (its outbox writes to the Book no more). A claim that comes after
// (awaitBook) is let go at once.
func (e *Editor) releaseBook() {
	e.mu.Lock()
	unbook := e.unbook
	e.unbook, e.bookGone = nil, true
	e.mu.Unlock()
	if unbook != nil {
		safego.Run("embed: Close's release of the Book", e.panicked, unbook)
	}
}

// marksFate records, when StateDir is let go before Close's work has
// flushed the review marks, whether some are not yet in marks.json: a
// look (Flush with no wait), so Err at Done says ErrMarksNotWritten.
func (e *Editor) marksFate() {
	var b reviewdoc.Behind
	select {
	case <-e.ready: // e.marks is set (load)
		b, _ = e.marks.(reviewdoc.Behind)
	default:
		// load not done: no mark of ours yet, but the file's writer may
		// hold an earlier Editor's (Sleep, then New, then Close); a look
		// at it touches no disk
		e.mu.Lock()
		at := e.marksAt
		e.mu.Unlock()
		if at != "" {
			b = reviewdoc.OpenResolvedFileStore(at)
		}
	}
	if b == nil {
		return
	}
	// a look: no write started after Done (a change queued is the file's,
	// written by its writer for the next Editor to read)
	look := b.Failure
	if u, ok := b.(interface{ Unwritten() error }); ok {
		look = u.Unwritten
	}
	if err := look(); err != nil {
		e.setMarksLost(err)
	}
}

func (e *Editor) setMarksLost(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.marksLost == nil {
		e.marksLost = err
	}
}

// boxFate records, once, what became of the comment box's typing at Close:
// not kept (the Book refused it: ws.NotKept), or, when Close gave up
// waiting (late) with the box still open, not known to be kept. Never a
// Done whose Err is silent about words that were not kept.
func (e *Editor) boxFate(late bool) {
	ws := e.cl.ws.Load()
	if ws == nil {
		return
	}
	err := ws.NotKept()
	if _, typing := ws.UnsavedNow(); err == nil && late && typing {
		err = errors.New("the comment being typed was not yet kept when Close gave up waiting: whether it was is unknown")
	}
	if err != nil {
		e.mu.Lock()
		if e.draftLost == nil {
			e.draftLost = err
		}
		e.mu.Unlock()
	}
}

// countUnsent records, once, what the Editor's own Book holds that never
// reached the agent, and what may have (Sending, Uncertain): never a draft.
func (e *Editor) countUnsent() {
	if e.bk() == nil {
		return // no Book yet (StateDir's journal not read): nothing was written
	}
	e.mu.Lock()
	own := e.ownBook
	e.mu.Unlock()
	if !own || e.keptBook {
		return // the host's Book, or StateDir's, keeps it all
	}
	n, u := len(e.bk().Draft()), 0
	var whys []string
	var causes []error
	ws := e.cl.ws.Load()
	var byID map[comments.BatchID]agentport.Delivery
	if ws != nil {
		ds := ws.Deliveries()
		byID = make(map[comments.BatchID]agentport.Delivery, len(ds))
		for _, d := range ds {
			byID[d.Batch] = d
		}
	}
	for _, b := range e.bk().Batches() {
		// One moment: when the outbox has the batch, its state goes with its
		// text and cause (the Book may already be newer than the snapshot).
		state := b.Delivery
		if d, ok := byID[b.ID]; ok {
			state = d.State
		}
		switch state {
		case comments.Sealed, comments.Held:
			n += len(b.Items)
		case comments.Sending, comments.Uncertain:
			u += len(b.Items)
		default:
			continue
		}
		// Why each one did not go (or may have): the outbox's word, else
		// what the Book recorded; and the error the host's Deliver gave.
		why := b.Detail
		if d, ok := byID[b.ID]; ok {
			why = d.Detail
			if d.Cause != nil {
				causes = append(causes, d.Cause)
			}
		}
		if why != "" {
			whys = append(whys, fmt.Sprintf("batch %d %s: %s", b.Seq, state, display.SafeLine(why)))
		}
	}
	e.mu.Lock()
	if !e.counted {
		e.unsent, e.uncertain, e.counted = n, u, true
		e.unsentWhy, e.unsentCauses = whys, causes
	}
	e.mu.Unlock()
}

// unsentError is Err's ErrUnsent: its text names why each batch did not go
// (or may have gone), and errors.Is / As reach ErrUnsent and the errors the
// host's Deliver returned for them (ErrNotSent, ErrBusy, a wrapped cause...).
type unsentError struct {
	msg    string
	causes []error
}

func (u *unsentError) Error() string { return u.msg }
func (u *unsentError) Unwrap() []error {
	return append([]error{ErrUnsent}, u.causes...)
}

// BatchStates is every batch the Book holds, oldest first, as the editor
// last observed it: state and why (Detail), the same as State.Last for the
// newest. A host that wants to know why an older batch is held reads it
// here (text) or with BatchErr (the error). Like State, it never waits.
func (e *Editor) BatchStates() (out []BatchState) {
	defer safego.Catch("embed: Editor.BatchStates", e.caught(nil))
	return e.cl.batchStates()
}

// BatchErr is the error that left batch batchID (Batch.ID; any batch the
// Book holds, not only State.Last) held, refused or uncertain, as the host's Deliver returned it, or what the editor made
// of it: errors.Is finds ErrNotSent, ErrBusy, ErrRefused (or agentport's
// ErrUncertain), and errors.Unwrap / errors.As reach what the host wrapped.
// nil when the batch has no such error: delivered, waiting behind another,
// or sent by an earlier run (State.Last.Detail is the text of the reason
// and the Book keeps it across a restart; this error does not).
// EvDelivery's Event.Err is this for State.Last.
func (e *Editor) BatchErr(batchID string) (err error) {
	defer safego.Catch("embed: Editor.BatchErr", e.caught(&err))
	return e.cl.batchCause(batchID) // as last observed: never waits on the outbox
}

// ErrDraftNotKept: Close found typing in the comment box it could not keep
// as a draft (its text is in the log).
var ErrDraftNotKept = errors.New("embed: the comment being typed was not kept")

// ErrMarksNotWritten: Close (or Sleep) gave up waiting for the review
// marks to be written to StateDir's marks.json (reviewdoc.FlushWait), or
// the last write failed; Err says how many changes and why. They are
// written if the disk answers while the process runs.
var ErrMarksNotWritten = reviewdoc.ErrMarksNotWritten

// ErrNotKept: Close (or Sleep) could not write the session to StateDir.
var ErrNotKept = errors.New("embed: the session could not be written to StateDir")

// keptErr records the last session write's failure for Err.
func (e *Editor) keptErr(err error) {
	if err != nil {
		e.mu.Lock()
		e.notKept = err
		e.mu.Unlock()
	}
}

// ErrNotAsleep: Sleep found what closing would not keep (it names it); the
// Editor is as it was.
var ErrNotAsleep = errors.New("embed: not put to sleep")

// Sleep is Close for a host that hides the editor and will wake it with
// New and the same Options (a New made as soon as Sleep returns gets the
// whole state: it waits for this Editor to let go of StateDir). If
// closing would keep everything, it closes (the session written to
// StateDir, no file polled, no view drawn; gopls keeps the worktree until
// LookupIdle; Done and Err as for Close) and returns nil. Otherwise it
// changes nothing and returns ErrNotAsleep naming what would be lost: files with unsaved edits,
// comments a Book keeps in memory only (no StateDir, the second Editor
// on one, a host's Book over a MemJournal) or typing in the comment box
// they would hold, a session StateDir could not be written to, or input
// being taken in that instant (try again). It never saves or discards
// edits itself. It reads the documents themselves, not the last frame,
// and watches the view's input meanwhile, so no edit is made between its
// look and its close. Sleep after Sleep is nil;
// after Close, ErrClosed.
func (e *Editor) Sleep() (err error) {
	defer safego.Catch("embed: Editor.Sleep", e.caught(&err))
	e.mu.Lock()
	closed, asleep := e.closed, e.asleep
	e.mu.Unlock()
	switch {
	case asleep:
		return nil
	case closed:
		return ErrClosed
	}
	return e.decide(true)
}

// atRisk is what closing now would not keep, read from the documents and
// the Book themselves: files with unsaved edits, typing in the comment
// box, comments the Book keeps in memory only (drafts and batches not
// delivered: ErrUnsent's), and a StateDir the session could not be
// written to.
func (e *Editor) atRisk() []string { return e.atRiskFor(nil) }

// atRiskFor is atRisk; drops as notCleanFor.
func (e *Editor) atRiskFor(drops []ui.Drop) []string {
	why := e.notCleanFor(drops)
	typing := false
	if ws := e.cl.ws.Load(); ws != nil {
		_, typing = ws.UnsavedNow()
	}
	book := e.bk() // the host's or one in memory from New on; StateDir's once read
	if book == nil {
		return why // no Book and no workspace yet: nothing typed
	}
	if !book.Durable() {
		n := len(book.Draft())
		for _, b := range book.Batches() {
			switch b.Delivery {
			case comments.Sealed, comments.Held, comments.Sending, comments.Uncertain:
				n += len(b.Items)
			}
		}
		if typing {
			why = append(why, "a comment being written")
		}
		if n > 0 {
			why = append(why, fmt.Sprintf("%d comments kept in memory only", n))
		}
	}
	if err := e.state.failed(); err != nil {
		e.poke() // tried again; Sleep again once it is written
		why = append(why, fmt.Sprintf("the session could not be written (%v)", err))
	}
	return why
}

// Closing reports whether Close, Sleep or CloseDiscard has decided to
// close the editor: from then no input, frame, job or host callback of the
// editor's starts (Done comes later, once Close's work is over). An
// adapter that calls the host for the editor checks it (embed/fyne's
// Pane: its callbacks stop at the decision, not at Done).
func (e *Editor) Closing() bool {
	defer safego.Catch("embed: Editor.Closing", e.caught(nil))
	return e.closing.Load()
}

// Done is closed once Close has finished its work, its writes into
// StateDir included (session.json, the comments journal, the review marks),
// and at the latest CloseWait + 2 s after Close; Err says then what was not
// written. What Done promises of StateDir (DECISIONS.md, "One owner per
// StateDir"): from Done no write of this Editor's starts there, and a New
// on the same StateDir owns it at once, without waiting for this one. Per
// file (session.json, the comments journal and its drafts, lock), nothing
// of this Editor lands after anything a newer Editor wrote or read; a write
// already under way at Done may still land, before that ("maybe kept" in
// Err). Not promised: StateDir byte-still after Done. The review marks are
// the file's, not this Editor's: a change queued is written for the next
// one to read (no new write is started for it at Done). On a disk stuck in
// the kernel the newer Editor says its state is not kept yet and reads it
// once the disk answers, rather than race the stuck call. A folder removed
// and made again at that path is another StateDir: a late write of this
// Editor never lands in it (the marks' writer included: it writes through
// the folder's handle).
// Another process is held off by the lock files only (unix). The
// view may still be ending then (on macOS when the main thread gets to its
// Close): Close's work does not wait for it, nor for a Deliver or a host
// callback, and nothing of the view reaches the editor after that work
// began.
func (e *Editor) Done() <-chan struct{} {
	defer safego.Catch("embed: Editor.Done", e.caught(nil))
	return e.done
}

// Err is the view's error, if it ended on one, and after Done what Close
// could not keep of the comments and the session (ErrUnsent,
// ErrDraftNotKept, ErrNotKept). Files are never saved at close (R95):
// Close refuses while any is not clean.
func (e *Editor) Err() (err error) {
	defer safego.Catch("embed: Editor.Err", e.caught(&err))
	e.mu.Lock()
	sf := e.sf
	e.mu.Unlock()
	err = e.stopped() // first: the stop, with the panic's stack (fault.go)
	if sf != nil {
		err = errors.Join(err, sf.Err()) // no lock held (R101)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.unsent+e.uncertain > 0 { // whichever close: discarding is of file text, never of comments
		msg := fmt.Sprintf("%s: %d never sent, %d uncertain (they may have reached the agent)", ErrUnsent, e.unsent, e.uncertain)
		if len(e.unsentWhy) > 0 {
			msg += "; " + strings.Join(e.unsentWhy, "; ")
		}
		err = errors.Join(err, &unsentError{msg: msg, causes: e.unsentCauses})
	}
	if e.draftLost != nil { // whichever close: the person's words, never discarded on purpose
		err = errors.Join(err, fmt.Errorf("%w: %v", ErrDraftNotKept, e.draftLost))
	}
	if e.notKept != nil {
		err = errors.Join(err, fmt.Errorf("%w: %v", ErrNotKept, e.notKept))
	}
	if e.lateNotKept != "" {
		err = errors.Join(err, fmt.Errorf("%w: %s", ErrNotKept, e.lateNotKept))
	}
	if e.marksLost != nil {
		err = errors.Join(err, e.marksLost)
	}
	return err
}

// nilInterface reports whether v is nil or holds a nil pointer, map,
// slice, func, channel or interface (a host's `var s *MyStore`).
func nilInterface(v any) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	}
	return false
}
