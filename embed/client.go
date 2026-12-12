package embed

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/closegate"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	goidpkg "github.com/somefunprojects/kaagaz/internal/goid"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// client is the port.Client the view draws: the workspace once New's load
// has made it (with no file open: makeWorkspace), a plain background
// before. Its port.Client methods run on the view's UI goroutine; that
// goroutine is the only one that touches the workspace (package ui's
// rule), so everything embed does to the workspace is a job in the
// workspace's one queue (ui.Workspace.Post), run at its next frame with
// the workspace's own (a file landing), in the order posted. Jobs asked
// before the workspace wait here and are posted, in order, at install.
type clientJob struct {
	fn     func(h port.Host, ws *ui.Workspace)
	onDrop func()
}

type client struct {
	e    *Editor
	ws   atomic.Pointer[ui.Workspace]
	wake atomic.Pointer[func()]
	// waking: a wake is on its way to the view (wakeUp)
	waking atomic.Bool

	mu          sync.Mutex
	hasWake     bool        // true while a non-nil wake callback is set
	hidden      bool        // mirrors Editor.SetHidden
	jobs        []clientJob // asked before install; posted to the workspace then
	dropped     bool
	cur         State    // the last state observed (also read by State())
	unsavedList []string // files with unsaved edits (ws.Dirty), as last observed
	// list and causes: every batch's state and the error that left it
	// held, refused or uncertain, as last observed (Editor.BatchStates,
	// Editor.BatchErr)
	list   []BatchState
	causes map[string]error

	// gate is the editor's one close gate (R98, closegate.Gate), also the
	// workspace's (ui.Config.Gate): the person's input, the jobs of embed
	// and of the workspace, every document's flights and the multi-file
	// applies pass it. Its state (gate.Load): 0 open, 1 a Close or Sleep
	// looks (input passes, counted), 2 decided (asleep), gateClosed after
	// Close (dropped).
	gate   gateRef
	busy   gateBusy   // the deliveries under way in it (busy.Load, tests)
	gateMu sync.Mutex // the gate's lock (closegate.NewWith): its moves and every admission

	// The view's calls into the workspace under way (in, out), and whether
	// they are refused: Close's work has begun, which does not wait for the
	// view's end (retire).
	calls   atomic.Int64
	retired atomic.Bool

	// uiG is the goroutine that runs Frame (the view's UI goroutine); uiMu/uiIn
	// tracks goroutines currently inside Event or Frame (onUI).
	uiG  atomic.Uint64
	uiMu sync.Mutex
	uiIn map[uint64]int

	// lost is set (not a count: any) by input dropped for want of a
	// workspace or on its blank pane, until sayLost says so. Atomic: the
	// text input may come on the main thread.
	lost atomic.Int64

	// UI goroutine only
	focused bool
	fontGen int           // the font load last reported (EvFonts)
	early   bool          // the person pressed, typed or scrolled before there was a file: a session's kept keys yield (reopen)
	met     *ui.Workspace // the workspace last told whether the view has the keyboard (meet)
}

var (
	_ port.Client   = (*client)(nil)
	_ port.Wakeable = (*client)(nil)
)

// install makes ws the content and posts it the jobs asked before it, in
// their order. Called with e.mu held, before any other goroutine can see
// ws (so the calls on it here are the UI goroutine's, which it has not
// met yet). Post calls nothing of the host or the view (R101).
func (c *client) install(ws *ui.Workspace) {
	ws.SetWake(c.wakeUp) // its posts come from any goroutine, the host's UI thread included
	// The workspace says when what a host shows moved (end of an event, a
	// frame or a hook call, on the UI goroutine): no diffing every frame.
	ws.SetOnChange(func() { c.observe(ws) })
	c.mu.Lock()
	c.syncFrameLiveLocked(ws)
	ws.SetCapture(c.e.capture.Load())
	c.ws.Store(ws)
	jobs := c.jobs
	c.jobs = nil
	for _, j := range jobs {
		c.post(ws, j)
	}
	c.mu.Unlock()
	c.wakeUp()
}

// post gives j to ws's queue. At its turn it runs unless the editor
// stopped on a panic or Close decided meanwhile, each looked at per job
// (R100, R98): then it is dropped as drop does.
func (c *client) post(ws *ui.Workspace, j clientJob) {
	drop := func() {
		if j.onDrop != nil {
			j.onDrop()
		}
	}
	ws.Post(func(h port.Host) {
		if c.e.fault.Load() != nil || c.retired.Load() {
			drop()
			return
		}
		safego.Run("embed: a job on the view's goroutine", c.e.panicked, func() { j.fn(h, ws) })
	}, drop)
}

// queue is do that says whether it took fn: false once the client has
// dropped (the editor stopped or closed). Taken, fn runs on the UI
// goroutine or is dropped with the rest. It never blocks and calls nothing
// of the view or the host.
func (c *client) queue(fn func(h port.Host, ws *ui.Workspace)) bool {
	return c.doOrDrop(fn, nil)
}

// do runs fn on the UI goroutine at the workspace's next frame (once
// there is a workspace). It never blocks.
func (c *client) do(fn func(h port.Host, ws *ui.Workspace)) {
	c.doOrDrop(fn, nil)
}

// doOrDrop is do, calling onDrop if the client has already dropped or fn
// is dropped before it runs on the UI goroutine; false if dropped already.
func (c *client) doOrDrop(fn func(h port.Host, ws *ui.Workspace), onDrop func()) bool {
	j := clientJob{fn: fn, onDrop: onDrop}
	c.mu.Lock()
	if c.dropped {
		c.mu.Unlock()
		if onDrop != nil {
			onDrop()
		}
		return false
	}
	ws := c.ws.Load()
	if ws == nil {
		c.jobs = append(c.jobs, j)
		c.mu.Unlock()
		c.wakeUp()
		return true
	}
	c.mu.Unlock() // after install's posts (ws was read under mu): in order with them
	c.post(ws, j)
	return true
}

// drop forgets the jobs not posted yet and takes no more (closing),
// invoking any onDrop callbacks for jobs that never ran. Jobs posted to
// the workspace are dropped by its Close, or by post's look at their turn.
func (c *client) drop() {
	c.mu.Lock()
	jobs := c.jobs
	c.jobs, c.dropped = nil, true
	c.mu.Unlock()
	for _, j := range jobs {
		if j.onDrop != nil {
			j.onDrop()
		}
	}
}

// meet tells a workspace the view has not told yet whether the view has
// the keyboard: a FocusEvent that came before it (the view focused before
// New's load made it) reached no one, and its editors would keep no
// caret, or one without the keys, until another came. Inside the gate
// (Event's own, or Frame's admission). It reports whether it told.
func (c *client) meet(h port.Host, ws *ui.Workspace) bool {
	if c.met == ws {
		return false
	}
	c.met = ws
	ws.Event(h, port.FocusEvent{Focused: c.focused})
	return true
}

// blank reports whether ws drops what is typed, pasted or run now: no
// file, and the empty state not up (ui: emptyTakes, Run, the text router).
func blank(ws *ui.Workspace) bool { return !ws.HasFile() && ws.DropsText() && !ws.EmptyShown() }

const keysDropped = "keys dropped"

// sayLost says that input was dropped (nothing replays it), after a Frame
// that leaves a file or the empty state up: nothing more is dropped then.
// Not from Event: a view takes its text input once for a batch of input and
// draws after it. A note in the strip (a load's warning or error) is kept,
// first. A pane blank again later says it again.
func (c *client) sayLost(ws *ui.Workspace) {
	if c.decided() || c.lost.Load() == 0 || blank(ws) {
		return
	}
	c.lost.Store(0)
	c.do(func(_ port.Host, ws *ui.Workspace) {
		line := ws.LastingNote()
		switch {
		case line == "":
			line = keysDropped
		case !strings.HasSuffix(line, keysDropped):
			line += "; " + keysDropped
		}
		ws.Say(line)
	})
}

// wakeUp asks the view for a frame without blocking the caller, who may be
// the host's UI thread inside a host callback: the view's wake runs on a
// goroutine of its own, never the caller's. A view's wake may need that
// thread (Gio's Window.Invalidate on the macOS main thread deadlocks), so
// calling it here would hang the host (a Fyne check's OnChanged calling
// SetCapture did). Wakes asked while one is pending fold into it.
func (c *client) wakeUp() {
	fn := c.wake.Load()
	if fn == nil || *fn == nil || !c.waking.CompareAndSwap(false, true) {
		return
	}
	safego.Go("embed: the view's wake", c.e.panicked, func() {
		c.waking.Store(false) // a wake asked from here on gets a call of its own
		(*fn)()
	})
}

func (c *client) syncFrameLiveLocked(ws *ui.Workspace) {
	if ws != nil {
		ws.SetFrameLive(c.hasWake && !c.hidden)
	}
}

func (c *client) setHidden(hidden bool) {
	c.mu.Lock()
	c.hidden = hidden
	c.syncFrameLiveLocked(c.ws.Load())
	c.mu.Unlock()
}

// SetWake implements port.Wakeable.
func (c *client) SetWake(fn func()) {
	c.wake.Store(&fn) // the workspace has c.wakeUp (install), which calls fn
	c.mu.Lock()
	c.hasWake = fn != nil
	c.syncFrameLiveLocked(c.ws.Load())
	c.mu.Unlock()
}

// The gate's moves and the admission of every delivery are atomic to
// each other (closegate.Gate). So a Close or Sleep that refuses never shuts the
// gate (nothing is dropped, held or replayed: a replayed input method's
// edit would carry stale offsets), and one that decides lets nothing in
// after its look: no input, no frame job, no flight, no apply (R98).

// gateRef is the client's handle on the gate; Load and Store read and set
// its state (tests).
type gateRef struct{ g *closegate.Gate }

func (r gateRef) Load() int32 { return int32(r.g.State()) }

// Store sets the state: only 0 (open again), for tests that decided by
// hand.
func (r gateRef) Store(v int32) {
	if v != 0 {
		panic("embed: gate.Store only opens the gate")
	}
	r.g.Reset()
}

// gateBusy counts the deliveries under way in the gate (tests).
type gateBusy struct{ g *closegate.Gate }

func (b gateBusy) Load() int32 { return int32(b.g.InFlight()) }

// enter lets input in (then leave after it), unless a Close or Sleep has
// decided.
func (c *client) enter() bool { return c.gate.g.Enter() }

func (c *client) leave() { c.gate.g.Leave() }

// look begins a Close's or Sleep's look: false if a delivery is under way
// (input, a frame's jobs, a flight starting, a multi-file apply holding
// it), or a close decided.
func (c *client) look() (uint64, bool) { return c.gate.g.Look() }

// lookOrWait is look; when it refuses, moved is closed at the gate's next
// move that may change that (closegate.Gate.LookOrWait): taken with the
// refused look, so input that ends before the caller waits is not missed.
func (c *client) lookOrWait() (uint64, bool, <-chan struct{}) { return c.gate.g.LookOrWait() }

// gateClosed is the gate once Close began: everything is dropped for good.
const gateClosed = 3

// unlook ends a look that refused: the gate opens unless Close shut it.
func (c *client) unlook() { c.gate.g.Unlook() }

// shutHook, set by a test, runs in shut before its decision.
var shutHook func()

// shut ends a look that found nothing to lose: if no delivery came in
// during it and none is under way, every delivery is dropped from now
// (true); otherwise the gate opens again (false) and nothing was ever
// refused entry. Once Close began, true: dropped already.
func (c *client) shut(n uint64) bool {
	if shutHook != nil {
		shutHook()
	}
	return c.gate.g.Decide(n)
}

// shutForClose shuts the gate for good (Close).
func (c *client) shutForClose() { c.gate.g.CloseForGood() }

// in admits one of the view's calls into the workspace (then out after
// it), unless the client is retired.
func (c *client) in() bool {
	c.calls.Add(1)
	if c.retired.Load() {
		c.calls.Add(-1)
		return false
	}
	return true
}

func (c *client) out() { c.calls.Add(-1) }

// decided: Close has decided (stopAdmitting). Every entry into the
// workspace looks again at each of its steps, not only at the door: a
// decision made while an earlier step ran (a job, the event) stops the
// next.
func (c *client) decided() bool { return c.retired.Load() }

// stopAdmitting refuses the view's calls (Event, Frame, the input
// method's) from now, and the jobs not yet run: Close's decision. It
// waits for nothing (retire waits out a call under way).
func (c *client) stopAdmitting() { c.retired.Store(true) }

// retire refuses the view's calls from now and waits out those under way:
// Close's work, which does not wait for the view to end (its teardown may
// need the main thread, where the host may be making the next editor).
func (c *client) retire() {
	c.stopAdmitting()
	for c.calls.Load() > 0 {
		time.Sleep(time.Millisecond)
	}
}

// The view's calls into the client (Event, Frame, the text input) are the
// editor's entry points on the view's goroutine (and, for the input
// method, the main thread): each catches its own panic, which stops the
// editor (fault.go), so the view goes on and draws the stopped line. The
// jobs run inside Event and Frame (run) are caught there too. Deferred
// first, the catch runs after every unlock and leave of the call.

// enterUI marks goroutine g as running inside Event when it is not already
// recorded as uiG.
func (c *client) enterUI(g uint64) func() {
	c.uiMu.Lock()
	if c.uiIn == nil {
		c.uiIn = map[uint64]int{}
	}
	c.uiIn[g]++
	c.uiMu.Unlock()
	return func() {
		c.uiMu.Lock()
		if c.uiIn[g]--; c.uiIn[g] <= 0 {
			delete(c.uiIn, g)
		}
		c.uiMu.Unlock()
	}
}

// onUI reports whether g is the view's UI goroutine or inside Event.
func (c *client) onUI(g uint64) bool {
	if c.uiG.Load() == g {
		return true
	}
	c.uiMu.Lock()
	n := c.uiIn[g]
	c.uiMu.Unlock()
	return n > 0
}

// Event implements port.Client.
func (c *client) Event(h port.Host, e port.Event) {
	defer safego.Catch("embed: the view's event", c.e.panicked)
	if !c.in() {
		return
	}
	defer c.out()
	if g := goidpkg.ID(); c.uiG.Load() != g {
		defer c.enterUI(g)()
	}
	defer diskguard.UI("Event")() // the host's UI thread waits: no file system call (R102)
	defer work.Call()()           // what it does, the host's jobs with it, counted for tests (R102)
	if c.e.fault.Load() != nil {
		return // stopped: no input reaches the workspace
	}
	if !c.enter() {
		return
	}
	defer c.leave()
	moved := false
	if f, ok := e.(port.FocusEvent); ok {
		moved = c.focused != f.Focused
		c.focused = f.Focused
	}
	ws := c.ws.Load()
	told := false
	if ws != nil {
		told = c.meet(h, ws) // a FocusEvent: meet told the new workspace already
	}
	if c.decided() {
		return // Close decided meanwhile: the event does not reach the workspace
	}
	if ws == nil || !ws.HasFile() {
		switch e := e.(type) {
		case port.Stroke, port.ScrollEvent, port.PasteEvent:
			c.early = true
		case port.PointerEvent:
			c.early = c.early || e.Kind == port.PointerPress
		}
	}
	switch e := e.(type) { // dropped: for sayLost
	case port.Stroke: // KeyNone: only the modifiers moved
		if e.Key != port.KeyNone && (ws == nil || blank(ws)) {
			c.lost.Store(1)
		}
	case port.PasteEvent:
		if ws == nil || blank(ws) {
			c.lost.Store(1)
		}
	}
	if ws != nil {
		if _, focus := e.(port.FocusEvent); !focus || !told {
			ws.Event(h, e) // its end calls OnChange (observe) if anything moved
		}
		if c.decided() {
			return // decided during the event: nothing more of the workspace's
		}
		c.e.poke() // a caret or scroll moved, perhaps: the session keeps it
		if moved {
			// State.Focused is the view's keyboard, which the workspace
			// does not report when it thought it had it already.
			c.observe(ws)
		}
	} else if moved { // no workspace yet: State.Focused is the view's all the same
		c.mu.Lock()
		c.cur.Focused = c.focused
		now := c.cur
		c.mu.Unlock()
		c.e.post(Event{Kind: EvFocus, State: now})
	}
}

// Frame implements port.Client.
func (c *client) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	defer safego.Catch("embed: the view's frame", c.e.panicked)
	if !c.in() {
		return
	}
	defer c.out()
	if g := goidpkg.ID(); c.uiG.Load() != g {
		if port.Offscreen(h) {
			defer c.enterUI(g)() // a picture's frame, on its caller's goroutine: not the view's
		} else {
			c.uiG.Store(g)
		}
	}
	defer diskguard.UI("Frame")() // as Event (R102)
	defer work.Call()()
	if c.e.fault.Load() != nil {
		drawStopped(f, cv, s)
		return
	}
	if c.decided() {
		return // Close decided: the frame (and the jobs inside the workspace) does not run
	}
	ws := c.ws.Load()
	if ws == nil {
		// New's load under way: the look's canvas (Editor.Look), as the
		// workspace with no file paints it
		cv.Fill(port.R(0, 0, f.Size.X, f.Size.Y), c.e.canvasBeforeWorkspace())
		return
	}
	if c.met != ws && c.enter() { // R98: told only while the gate admits input
		c.meet(h, ws)
		c.leave()
	}
	ws.Frame(h, f, cv, s) // as Event; its first step runs the jobs, embed's with the workspace's
	c.sayLost(ws)
}

// TextInput implements port.Client. Its edits pass the input gate.
func (c *client) TextInput() (in port.TextInputClient) {
	defer safego.Catch("embed: the view's text input", func(what string, r any, stack []byte) {
		in = noInput{}
		c.e.panicked(what, r, stack)
	})
	if c.e.fault.Load() != nil {
		return noInput{}
	}
	if ws := c.ws.Load(); ws != nil {
		return gatedInput{ws.TextInput(), c}
	}
	return earlyInput{c: c}
}

// gatedInput is the workspace's text input with every call that changes
// state (ReplaceText, SetSelection, SetMarkedRange) behind the input gate;
// the reads (Len, TextForRange, Selection, MarkedRange, CaretGeom) pass it
// (they change nothing). None passes a retired client (in, out). Every call
// is guarded (a panic stops the editor and the call answers as noInput
// does), and once the editor stopped every call is noInput's: the view may
// hold this value from before the stop.
type gatedInput struct {
	in port.TextInputClient
	c  *client
}

// live is false once the editor stopped.
func (g gatedInput) live() bool { return g.c.e.fault.Load() == nil }

func (g gatedInput) ReplaceText(start, end int, text string) {
	defer safego.Catch("embed: the text input's ReplaceText", g.c.e.panicked)
	if !g.c.in() {
		return
	}
	defer g.c.out()
	if !g.live() || !g.c.enter() {
		return
	}
	defer g.c.leave()
	if text != "" && blank(g.c.ws.Load()) {
		g.c.lost.Store(1)
	}
	g.in.ReplaceText(start, end, text)
}

// SetSelection moves the selection: state, gated as edits are (nothing
// changes once Close began).
func (g gatedInput) SetSelection(start, end int) {
	defer safego.Catch("embed: the text input's SetSelection", g.c.e.panicked)
	if !g.c.in() {
		return
	}
	defer g.c.out()
	if !g.live() || !g.c.enter() {
		return
	}
	defer g.c.leave()
	g.in.SetSelection(start, end)
}

func (g gatedInput) SetMarkedRange(start, end int) {
	defer safego.Catch("embed: the text input's SetMarkedRange", g.c.e.panicked)
	if !g.c.in() {
		return
	}
	defer g.c.out()
	if !g.live() || !g.c.enter() {
		return
	}
	defer g.c.leave()
	g.in.SetMarkedRange(start, end)
}

func (g gatedInput) Len() (n int) {
	defer safego.Catch("embed: the text input's Len", g.c.e.panicked)
	if !g.c.in() {
		return 0
	}
	defer g.c.out()
	if !g.live() {
		return 0
	}
	return g.in.Len()
}

func (g gatedInput) TextForRange(start, end int) (t string) {
	defer safego.Catch("embed: the text input's TextForRange", g.c.e.panicked)
	if !g.c.in() {
		return ""
	}
	defer g.c.out()
	if !g.live() {
		return ""
	}
	return g.in.TextForRange(start, end)
}

func (g gatedInput) Selection() (start, end int) {
	defer safego.Catch("embed: the text input's Selection", g.c.e.panicked)
	if !g.c.in() {
		return 0, 0
	}
	defer g.c.out()
	if !g.live() {
		return 0, 0
	}
	return g.in.Selection()
}

func (g gatedInput) MarkedRange() (start, end int, ok bool) {
	defer safego.Catch("embed: the text input's MarkedRange", g.c.e.panicked)
	if !g.c.in() {
		return 0, 0, false
	}
	defer g.c.out()
	if !g.live() {
		return 0, 0, false
	}
	return g.in.MarkedRange()
}

func (g gatedInput) CaretGeom() (cg port.CaretGeom, ok bool) {
	defer safego.Catch("embed: the text input's CaretGeom", g.c.e.panicked)
	if !g.c.in() {
		return port.CaretGeom{}, false
	}
	defer g.c.out()
	if !g.live() {
		return port.CaretGeom{}, false
	}
	return g.in.CaretGeom()
}

func (c *client) state() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

// observeDeliveriesHook, if set by a test, runs in observe right after
// ws.Deliveries() returns.
var observeDeliveriesHook atomic.Pointer[func()]

// observe reads the workspace's state (UI goroutine, from its OnChange)
// and reports what changed.
func (c *client) observe(ws *ui.Workspace) {
	c.e.poke()
	s := State{Focused: c.focused, Pane: ws.Focus(), CaretIn: ws.CaretIn(), Note: ws.Message(), ReviewDue: ws.ReviewDue()}
	if l, at, _, ok := ws.CommentButton(); ok {
		s.CommentButton = ButtonState{Line: l, X: at.X, Y: at.Y}
	}
	sum := ws.Summary()
	s.Path, s.Drafts, s.Sent, s.Comments, s.Batches = sum.File, sum.Drafts, sum.Sent, sum.Comments, sum.Batches
	unsaved := ws.Dirty()
	s.Dirty, s.Unsaved = len(unsaved) > 0, len(unsaved)
	text := ws.Document().Buf.Snapshot().Text()
	if r := ws.FileEditor().Selections().Main(); ws.HasFile() && r.To() <= text.Len() { // no file: no selection
		s.Selection = Lines{From: text.OffsetToPoint(r.From()).Line + 1, To: text.OffsetToPoint(r.To()).Line + 1}
	}
	var cause error // what the port said of the newest batch (Event.Err of EvDelivery)
	var list []BatchState
	causes := map[string]error{}
	if sum.Batches > 0 {
		bs := c.e.bk().Batches()
		s.Last = lastBatch(bs)
		// Every batch, as the Book has it, with the outbox's word over it
		// (why a held batch waits is only there) and the port's error.
		byID := map[comments.BatchID]agentport.Delivery{}
		for _, d := range ws.Deliveries() {
			byID[d.Batch] = d
		}
		if h := observeDeliveriesHook.Load(); h != nil {
			(*h)()
		}
		for _, b := range bs {
			x := BatchState{ID: string(b.ID), Seq: b.Seq, Comments: len(b.Items), Delivery: b.Delivery, Detail: b.Detail}
			if d, ok := byID[b.ID]; ok {
				x.Delivery, x.Detail = d.State, d.Detail
				if d.Cause != nil {
					causes[x.ID] = d.Cause
				}
			}
			list = append(list, x)
		}
		slices.SortFunc(list, func(a, b BatchState) int { return a.Seq - b.Seq })
		// The outbox's word wins: why a held batch waits is only there,
		// and so is a state the Book could not write yet. Taken from the
		// same Deliveries snapshot as list and causes so Last, BatchErr
		// and EvDelivery.Err always agree on one moment.
		if d, ok := byID[comments.BatchID(s.Last.ID)]; ok {
			s.Last.Delivery, s.Last.Detail = d.State, d.Detail
		}
		cause = causes[s.Last.ID]
	}
	c.mu.Lock()
	was, wasUnsaved := c.cur, c.unsavedList
	c.cur, c.unsavedList = s, unsaved
	wasList := c.list
	c.list, c.causes = list, causes
	c.mu.Unlock()
	dirtyMoved := !slices.Equal(wasUnsaved, unsaved)
	if issues, gen := ws.FontIssues(); gen != c.fontGen { // the look's font files met the shaper
		c.fontGen = gen
		c.e.post(Event{Kind: EvFonts, State: s, Fonts: issues})
	}
	listMoved := !slices.Equal(wasList, list)
	if was == s && !dirtyMoved && !listMoved {
		return
	}
	emit := func(k EventKind) { c.e.post(Event{Kind: k, State: s}) }
	if was.Dirty != s.Dirty || was.Unsaved != s.Unsaved || dirtyMoved {
		emit(EvDirty)
	}
	if was.Selection != s.Selection || was.Path != s.Path {
		emit(EvSelection)
	}
	if was.Drafts != s.Drafts || was.Sent != s.Sent || was.Comments != s.Comments || was.Batches != s.Batches {
		emit(EvComments)
	}
	if was.Last != s.Last || listMoved { // the newest batch, or an older one moved or changed its reason
		c.e.post(Event{Kind: EvDelivery, State: s, Err: cause})
	}
	if was.Focused != s.Focused || was.Pane != s.Pane {
		emit(EvFocus)
	}
	if was.Note != s.Note {
		emit(EvNote)
	}
	if was.ReviewDue != s.ReviewDue {
		emit(EvReviewDue)
	}
}

// batchCause is the error of batch id as observe last read it (nil: none).
func (c *client) batchCause(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.causes[id]
}

// batchStates is every batch as observe last read it, oldest first.
func (c *client) batchStates() []BatchState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.list)
}

// lastBatch is the newest batch's state; zero if none.
func lastBatch(bs []comments.Batch) BatchState {
	if len(bs) == 0 {
		return BatchState{}
	}
	b := bs[len(bs)-1]
	for _, x := range bs {
		if x.Seq > b.Seq {
			b = x
		}
	}
	return BatchState{ID: string(b.ID), Seq: b.Seq, Comments: len(b.Items), Delivery: b.Delivery, Detail: b.Detail}
}

// fromBook puts the Book's counts in State while no file is open (the
// workspace's Summary counts the same comments, List and ListBase, by
// state, once one is; observe runs at a view's frames, and a host with no
// view has none): a host never reads 0 drafts while the Book holds some.
func (c *client) fromBook(b *comments.Book) {
	var s State
	for _, v := range slices.Concat(b.List(""), b.ListBase("")) {
		s.Comments++
		switch v.State {
		case comments.Open:
			s.Drafts++
		case comments.Sent:
			s.Sent++
		}
	}
	bs := b.Batches()
	s.Batches, s.Last = len(bs), lastBatch(bs)
	c.mu.Lock()
	if ws := c.ws.Load(); ws != nil && ws.HasFile() {
		c.mu.Unlock()
		return // observe has the workspace's
	}
	was := c.cur
	c.cur.Drafts, c.cur.Sent, c.cur.Comments, c.cur.Batches, c.cur.Last = s.Drafts, s.Sent, s.Comments, s.Batches, s.Last
	c.list = nil
	for _, x := range bs {
		c.list = append(c.list, BatchState{ID: string(x.ID), Seq: x.Seq, Comments: len(x.Items), Delivery: x.Delivery, Detail: x.Detail})
	}
	slices.SortFunc(c.list, func(a, b BatchState) int { return a.Seq - b.Seq })
	now := c.cur
	c.mu.Unlock()
	if was.Drafts != now.Drafts || was.Sent != now.Sent || was.Comments != now.Comments || was.Batches != now.Batches {
		c.e.post(Event{Kind: EvComments, State: now})
	}
	if was.Last != now.Last {
		c.e.post(Event{Kind: EvDelivery, State: now})
	}
}

// unsaved lists the files with unsaved edits as last observed.
func (c *client) unsaved() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.unsavedList)
}

// noInput is the input-method client of a stopped editor: an empty text
// that takes nothing.
type noInput struct{}

func (noInput) Len() int                          { return 0 }
func (noInput) TextForRange(int, int) string      { return "" }
func (noInput) Selection() (int, int)             { return 0, 0 }
func (noInput) SetSelection(int, int)             {}
func (noInput) MarkedRange() (int, int, bool)     { return 0, 0, false }
func (noInput) SetMarkedRange(int, int)           {}
func (noInput) ReplaceText(int, int, string)      {}
func (noInput) CaretGeom() (port.CaretGeom, bool) { return port.CaretGeom{}, false }

// earlyInput is noInput before there is a workspace, noting that text typed
// into it was dropped (client.lost). One the view still holds once the
// workspace is in drops as before: its offsets are in the empty text, so
// passing them on would type at the wrong place.
type earlyInput struct {
	noInput
	c *client
}

func (in earlyInput) ReplaceText(_, _ int, text string) {
	if text != "" {
		in.c.lost.Store(1)
	}
}
