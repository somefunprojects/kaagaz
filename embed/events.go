package embed

import (
	"sync"

	"github.com/somefunprojects/kaagaz/internal/safego"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// EventKind says what changed.
type EventKind uint8

const (
	EvOpened     EventKind = iota + 1 // Path is open and Lines selected
	EvOpenFailed                      // Path could not be opened: Err says why
	EvDirty                           // State.Dirty, State.Unsaved or the files Unsaved lists changed
	EvSelection                       // State.Selection (or the file shown) changed
	EvComments                        // the comment counts changed
	EvDelivery                        // State.Last changed, or an older batch moved or changed its reason (Editor.BatchStates): a batch moved on its way
	EvFocus                           // State.Focused or State.Pane changed
	EvNote                            // State.Note changed: the editor's one-line message
	EvLook                            // a look was set (SetLook, Options.Look): Contrast lists its issues
	EvFonts                           // the look's font files met the view's shaper: Fonts lists those refused
	EvLookups                         // gopls's status for this editor changed: Lookups (Serve only)
	EvReviewDue                       // State.ReviewDue changed
	// EvStopped: the editor stopped on a panic, its own or in a host
	// callback (R100; fault.go). Sent once, the last event: Err is
	// ErrStopped wrapping the *PanicError, with its stack. Editor.Err says
	// the same from then on.
	EvStopped
	// EvHostPanic: a host callback with no result (OnEvent, OpenElsewhere,
	// OnCloseOutcome, HostKey, OnFocus, OnFocusOut, OnHostPress) panicked;
	// the editor went on. Sent once, for the first: Err is ErrHostPanic
	// wrapping the *PanicError, with its stack. Editor.Err does not say it.
	EvHostPanic
	// EvServiceDown: a shared service (Service: "lookups", "git object
	// reads", "X11 focus tracking", "the key hook") stopped on a panic and
	// is gone for the process; its features are absent and the editor runs
	// on. Sent once per service: Err is ErrServiceDown wrapping the
	// *PanicError. A new Editor starts the service fresh.
	EvServiceDown
)

func (k EventKind) String() string {
	switch k {
	case EvOpened:
		return "opened"
	case EvOpenFailed:
		return "open-failed"
	case EvDirty:
		return "dirty"
	case EvSelection:
		return "selection"
	case EvComments:
		return "comments"
	case EvDelivery:
		return "delivery"
	case EvFocus:
		return "focus"
	case EvNote:
		return "note"
	case EvLook:
		return "look"
	case EvFonts:
		return "fonts"
	case EvLookups:
		return "lookups"
	case EvReviewDue:
		return "review-due"
	case EvStopped:
		return "stopped"
	case EvHostPanic:
		return "host-panic"
	case EvServiceDown:
		return "service-down"
	}
	return "unknown"
}

// Event is one change. State is the whole state at that moment (state, not
// a log: a host that misses one loses nothing).
type Event struct {
	Kind  EventKind
	State State
	// For EvOpened and EvOpenFailed: what was asked.
	Path  string
	Lines Lines
	// For EvOpenFailed: why. For EvStopped: ErrStopped wrapping the
	// *PanicError. For EvDelivery: the error that left State.Last held,
	// refused or uncertain, as Deliver returned it (Editor.BatchErr); nil
	// if the batch has none.
	Err error
	// For EvOpened: the file is open in its tab but not shown, because
	// the person used the file shown meanwhile (Open's doc: a stalled Open
	// that lands late does not take the pane). The strip says how to show
	// it. False for a late Open of the file already in front: it stays as
	// it is, not moved to Lines, and does not take the keyboard.
	Background bool
	// For EvLook: the look's colour pairs below the contrast asked of
	// them (view.Theme.Check), empty if none. Reported, never fixed.
	Contrast []view.ContrastIssue
	// For EvFonts: the faces of the look handed over as bytes
	// (view.Theme.CodeFont, InterfaceFont) that the backend refused, each
	// with its reason; empty if it took them all. A refused face is drawn
	// in the default face of its role. Sent at the first frame after a
	// look with font files is set, as the files are loaded then.
	Fonts []view.FontIssue
	// For EvServiceDown: the service that stopped.
	Service string
	// For EvLookups: gopls's status for this editor's worktree (off,
	// starting, ready, stopped, stopped: idle, stopped: cap, stopped:
	// memory, elsewhere, failed). Editor.LookupStatus is the latest.
	Lookups LookupStatus
}

// Delivery is where a batch is on its way (comments.DeliveryState: held,
// sending, queued, delivered, handed-over, uncertain, done, failed,
// rejected, withdrawn).
type Delivery = comments.DeliveryState

// BatchState is one sealed batch as it stands.
type BatchState struct {
	ID       string
	Seq      int
	Comments int
	Delivery Delivery
	Detail   string // why it is in this state, for display
}

// ButtonState is where the comment button is (State.CommentButton).
type ButtonState struct {
	Line int
	X, Y float32
}

// State is the editor's state.
type State struct {
	Path      string // the file in the file pane; "" before the first Open
	Dirty     bool   // some open file (this one or another) has edits not saved
	Unsaved   int    // how many open files have edits not saved (Editor.Unsaved names them)
	Selection Lines  // the main selection's lines in it (From == To for a caret)
	Focused   bool   // the view has the keyboard
	Pane      string // "file", "review", "comment" or "find" (the find box): where the keys go inside
	// CaretIn names the text views inside that hold the caret, as they
	// report it ("file", "review", "comment", "find", "none"); Pane is where the
	// editor means the keys to go. They differ only by a fault.
	CaretIn string
	// CommentButton is the gutter's comment button (ruling R47.7) as the
	// last frame painted it: the line it is on (from 1; 0 when none shows)
	// and a point on it, in the view's points. For hosts and tests that
	// drive the view by pointer.
	CommentButton ButtonState

	Drafts   int // comments not sent yet
	Sent     int // comments sent and not resolved
	Comments int // all comments
	Batches  int
	Last     BatchState // the newest batch; zero if none

	Note string // the editor's transient one-line message ("not sent: ...")

	// ReviewDue: the review is not on the screen (LayoutFile with the file
	// side shown, another tab in front of it) and a change or a reload
	// waits for it: what it would show is older than the tree. A review not
	// shown does no work (no git, no build); it loads when shown (Run
	// CmdReviewPane, or the person's key). A host may mark its review
	// button with it.
	ReviewDue bool
}

// dispatcher runs the host's callbacks (OnEvent, OpenElsewhere) one at a
// time, in order, on one goroutine of its own, so that a slow host never
// stalls the editor and a host may call back into the Editor from them.
// A panic in one is reported once (EvHostPanic, R100) and the loop goes
// on.
type dispatcher struct {
	e      *Editor
	mu     sync.Mutex
	cond   *sync.Cond
	q      []func()
	closed bool
	gone   chan struct{}
	// decided reports whether Close has decided (the Editor's closing);
	// lateStarts counts the callbacks the dispatcher committed to start
	// (under mu) with it already true: R105's "no OnEvent starts after
	// Close has decided" is that it stays 0.
	decided    func() bool
	lateStarts uint64
}

func newDispatcher(e *Editor) *dispatcher {
	d := &dispatcher{e: e, gone: make(chan struct{})}
	d.cond = sync.NewCond(&d.mu)
	safego.Go("embed: the events goroutine", e.panicked, d.loop)
	return d
}

func (d *dispatcher) post(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.q = append(d.q, fn)
	d.cond.Signal()
}

func (d *dispatcher) loop() {
	defer close(d.gone)
	for {
		d.mu.Lock()
		for len(d.q) == 0 && !d.closed {
			d.cond.Wait()
		}
		if d.closed {
			d.q = nil
			d.mu.Unlock()
			return
		}
		fn := d.q[0]
		d.q[0] = nil
		d.q = d.q[1:]
		d.mu.Unlock()
		// One taken before close() that has not started does not start
		// (R105); one already started runs to its end, which nothing
		// waits for (Close's work and Done never wait on a host callback).
		d.mu.Lock()
		closed := d.closed
		if !closed && d.decided != nil && d.decided() {
			d.lateStarts++ // committed after the decision: R105 says never
		}
		d.mu.Unlock()
		if closed {
			return
		}
		safego.Run("embed: the events goroutine", d.e.panicked, fn) // the host's own calls in fn are guarded (guardHost)
	}
}

// drop forgets what is queued (the stop: no event from before it is told
// after EvStopped); the one the loop has taken may still run.
func (d *dispatcher) drop() {
	d.mu.Lock()
	d.q = nil
	d.mu.Unlock()
}

// close drops what is queued: after it returns, no queued callback runs
// except the one the loop had already taken (it may be running).
// closeWith is close, with decide run under the dispatcher's lock: the
// editor's decision to close (closing) and the dispatcher's stop are one
// step for a callback about to start (R105: none starts after it).
func (d *dispatcher) closeWith(decide func()) {
	d.mu.Lock()
	decide()
	d.closed = true
	d.q = nil
	d.cond.Signal()
	d.mu.Unlock()
}

// startedAfterDecision is how many callbacks started after Close decided
// (R105: none).
func (d *dispatcher) startedAfterDecision() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lateStarts
}

func (d *dispatcher) close() {
	d.mu.Lock()
	d.closed = true
	d.q = nil
	d.cond.Signal()
	d.mu.Unlock()
}

// post sends ev to OnEvent, with the current state if ev has none.
func (e *Editor) post(ev Event) {
	if e.opts.OnEvent == nil || e.fault.Load() != nil { // stopped: EvStopped was the last (stop)
		return
	}
	if ev.State == (State{}) {
		ev.State = e.cl.state()
	}
	fn := e.opts.OnEvent
	e.ev.post(func() { safego.Host("OnEvent", e.hostPanicked, func() { fn(ev) }) })
}
