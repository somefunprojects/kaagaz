// Package fyneembed puts the kaagaz editor (package embed) in a Fyne
// window: a widget the host lays out like any other, over which the
// editor's native view is kept.
//
//	p, err := fyneembed.New(win, embed.Options{Root: dir, Deliver: send}, fyneembed.Options{
//		Shortcuts: []fyne.KeyboardShortcut{newTab, closeTab}, // the host keeps these
//	})
//	split := container.NewHSplit(terminal, p)
//	p.Editor().Open("main.go", embed.Lines{From: 10, To: 20})
//	...
//	win.SetCloseIntercept(p.Editor().RequestClose) // never saves on its own (R95): asks the person
//	// quit in embed.Options.OnCloseOutcome, once it says the editor closed
//
// The pane places the view over its own area (Fyne units to window points,
// scroll containers, hidden or removed, window resized), keeps Fyne's focus
// and the view's keyboard in step (focus.go), hands the host's shortcuts
// back to Fyne, and hides the view while a Fyne overlay would be drawn
// under it (overlay.go). See embed/README.md for what a host owns.
//
// This is its own Go module, so the kaagaz module never imports Fyne.
package fyneembed

import (
	"errors"
	"fmt"
	"image/color"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/resizetrace"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/view"
)

// Errors New returns for what it needs and was not given.
var (
	ErrNoWindow = errors.New("fyneembed: New needs the window the pane is shown in (it was nil)")
	ErrNoApp    = errors.New("fyneembed: New needs a Fyne app (fyne.CurrentApp is nil: make one first)")
)

// guard runs the pane's own code that it scheduled itself (fyne.Do from
// its callbacks and its sync goroutine) or that Fyne's settings call: a
// panic in it stops the editor, reported once (embed.Editor.Fail:
// EvStopped, Err), never the host's process (R100). The pane goes on
// placing the view (which shows the stopped line) and Close still closes.
func (p *Pane) guard(what string, fn func()) {
	safego.Run("fyneembed: "+what, p.panicked, fn)
}

func (p *Pane) panicked(what string, r any, stack []byte) {
	p.fail(&embed.PanicError{What: what, Value: r, Stack: stack})
}

// fail hands a caught panic to the editor (embed.Editor.Fail), or logs it
// for a pane without one (tests' fakes).
func (p *Pane) fail(pe *embed.PanicError) {
	if p.emb != nil {
		p.emb.Fail(pe)
		return
	}
	display.Logf("%v\n%s", pe, display.Lines(pe.Stack))
}

// caught is the handler of an exported method's guard (defer
// safego.Catch(name, p.caught(&err)) first in each; guard_test.go): the
// editor stops and the method returns embed.ErrStopped (errp) or the zero
// values.
func (p *Pane) caught(errp *error) func(what string, r any, stack []byte) {
	return func(what string, r any, stack []byte) {
		pe := &embed.PanicError{What: what, Value: r, Stack: stack}
		p.fail(pe)
		if errp != nil {
			*errp = fmt.Errorf("%w: %w", embed.ErrStopped, pe)
		}
	}
}

// hostPanicked is the host-call wrapper's handler (safego.Host, around
// every call into the host's code: the callbacks the host gave New, the
// canvas's typed-key handlers, the app's theme): the host's bug, told once
// as one (embed.Editor.Fail with Host: EvHostPanic), and the pane and the
// editor go on (R100).
func (p *Pane) hostPanicked(what string, r any, stack []byte) {
	p.fail(&embed.PanicError{What: what, Value: r, Stack: stack, Host: true})
}

// nilWindow is true for a nil window, or a nil pointer in the interface.
func nilWindow(w fyne.Window) bool {
	if w == nil {
		return true
	}
	v := reflect.ValueOf(w)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	}
	return false
}

// Options is the Fyne side's part; embed.Options is the editor's.
type Options struct {
	// Shortcuts the host keeps while the editor has the keyboard: they go
	// to Fyne (the window's main menu, then canvas.AddShortcut handlers)
	// instead of the editor. Fyne offers no list of the shortcuts a canvas
	// has, so the host names them; fyne.ShortcutCopy and friends match
	// Cmd-C and so on. Fyne itself gives a shortcut typed in a focused
	// fyne.Shortcutable (an Entry, a terminal) to that widget only, never
	// to the canvas: a host shortcut meant to work from such a widget must
	// be added to it as well (cmd/miniharness/shortcuts.go).
	Shortcuts []fyne.KeyboardShortcut
	// MinSize is the widget's minimum size (default 200 x 120).
	MinSize fyne.Size
	// Sync is how often the pane checks its place and the overlays
	// between Fyne layouts (default 50 ms). Fyne reports neither an
	// overlay coming up nor an ancestor being hidden.
	Sync time.Duration
}

// editor is what the pane uses of *embed.Editor (tests put a fake here).
type editor interface {
	Attach(parent uintptr) error
	SetFrame(x, y, w, h float32)
	SetHidden(hidden bool)
	SetScale(scale float32)
	Focus()
	Restore()
	Blur()
	Close() error
	CloseDiscard()
}

// native is the host window as the pane needs it. Main thread.
type native interface {
	handle() uintptr       // NSWindow* or X11 window id, 0 if none (not shown yet, closed)
	contentWidth() float32 // the content view's width in points (X11: pixels), 0 if unknown
	isKey() bool           // the window is the key window (X11: has the keyboard, or a child of it has)
	// x11 is true where the view is an X11 child window: its points are
	// the window's pixels, so the pane gives it Fyne's scale (SetScale);
	// and the view taking the keyboard makes GLFW, and so Fyne, see the
	// window lose focus (FocusLost).
	x11() bool
}

// Pane is the editor as a Fyne widget. Its methods are for Fyne's main
// thread, except Editor, Close and CloseDiscard, which may be called from
// anywhere.
type Pane struct {
	widget.BaseWidget

	win  fyne.Window
	nat  native
	ed   editor
	emb  *embed.Editor
	opts Options
	keys shortcuts

	hostKey   func(embed.KeyPress) bool
	hostOut   func(backward bool)
	hostFocus func(bool, embed.FocusCause)

	// setLook is Editor.SetLook while the pane follows Fyne's theme; look
	// is the look last given (main thread). themeSettings is the Fyne
	// Settings instance where p is registered in themeHub so stopPane can
	// unregister it (Fyne has no RemoveListener).
	setLook       func(view.Theme) []view.ContrastIssue
	look          view.Theme
	themeSettings fyne.Settings

	marker *canvas.Rectangle // found in the tree => the pane is shown
	// bg is what Fyne shows where the view is not (yet) drawn: a resize, a
	// hidden view, the view's edge. It is the canvas colour the view paints
	// with (Editor.Look), painted at New, at every EvLook and at Refresh
	// (bgColor; DECISIONS.md, "The pane's background"). Main thread.
	bg *canvas.Rectangle
	// lookReady: New has set emb (bgColor reads emb only after it; an
	// EvLook of New's own Look can be handled before New returns).
	lookReady atomic.Bool

	stop     chan struct{}
	stopOnce sync.Once // closes stop: Close from several goroutines at once
	// later runs f on the main thread after the current event (fyne.Do;
	// tests replace it: Fyne's test driver runs fyne.Do at once).
	later func(func())

	// main thread
	attached  bool
	attachErr error
	frame     rect
	frameSet  bool
	scale     float32
	shown     bool
	shownSet  bool
	covered   bool
	viewHas   bool
	viewAsked bool           // viewHas, or what the view was last asked (focusEnv)
	releases  uint           // how many times the pane let go of Fyne's focus (actRelease; onPaneLost)
	lastFocus fyne.Focusable // Fyne's focused object at the last sync
	// For viewWins (R46): away is the window last seen not key; hostTook is
	// "the person pressed on the host side of the window" (hostPress, the
	// native layer's report, ordered with the view's focus reports) since
	// the window was last seen going away and since the view's keyboard
	// last won, or the pane asked Blur in the key window (Fyne's focus
	// moved off the pane since: a retake heard now is for an older Restore).
	away     bool
	hostTook bool
	// kept: Fyne's focus is the pane through the window's loss of focus,
	// so Fyne's next FocusGained in the key window is the window's return
	// (focusEnv.paneKept), which ends it. It holds only while Fyne's focus
	// is the pane: every look (noteWindow) that finds Fyne's focus
	// elsewhere ends it (a return that reached an overlay, not the pane,
	// rev3), and a look that finds the window not key with Fyne's focus
	// on the pane sets it. On X11 the window also loses Fyne's keyboard
	// while it stays key (the view took the X focus), which no look sees:
	// a FocusLost that settles on the pane with no key-window gain since
	// sets it too.
	kept bool
	// gains counts Fyne's FocusGained on the pane in the key window (for
	// the FocusLost settle: a gain before it means focus came back, or the
	// window's return was already seen).
	gains uint
	// claiming: the pane is moving Fyne's focus to itself (actClaim) after
	// the view took the keyboard; its FocusGained asks the view nothing.
	claiming bool
	closed   bool
	// Placement in the host's layout pass (place; DECISIONS.md, "Resize"):
	// syncing (how deep) and placing say sync or place is running: place
	// does not run inside either, and sync and do (every pane path that
	// calls the view but Close) do not run inside place but after it (a
	// host callback can lay the window out again, or Show or Hide the
	// pane, from inside SetFrame); queued says a deferred sync is waiting (one at a time,
	// whatever the number of layouts); ptPerUnit is the points per unit
	// the last sync placed with.
	syncing   int
	placing   bool
	queued    bool
	ptPerUnit float32
}

// New makes the editor (embed.New with eo) and the widget that shows it in
// win. eo's HostKey, OnFocus and OnFocusOut are the pane's: a HostKey given
// is asked after Options.Shortcuts, an OnFocus given is called after the
// pane's own handling, and an OnFocusOut given replaces the pane's (Fyne's
// next or previous focusable) for a host with its own focus model.
//
// With eo.Look nil the editor follows the app's Fyne theme (ThemeFromFyne),
// again whenever the theme or the variant changes; its contrast issues
// reach eo.OnEvent as EvLook. A host that gives eo.Look keeps the look to
// itself (Editor().SetLook). eo.Layout's default, LayoutFile, is the side
// column a pane usually is.
func New(win fyne.Window, eo embed.Options, o Options) (pane *Pane, err error) {
	defer safego.Catch("fyneembed: New", func(what string, r any, stack []byte) {
		pe := &embed.PanicError{What: what, Value: r, Stack: stack}
		display.Logf("%v\n%s", pe, display.Lines(stack))
		pane, err = nil, pe
	})
	switch {
	case nilWindow(win):
		return nil, ErrNoWindow
	case fyne.CurrentApp() == nil:
		return nil, ErrNoApp
	}
	p := newPane(win, newNative(win), o, eo.HostKey, eo.OnFocusOut, eo.OnFocus)
	hostPress := eo.OnHostPress
	eo.HostKey = p.onHostKey
	eo.Shortcuts = append(embedShortcuts(o.Shortcuts), eo.Shortcuts...) // the key strip leaves them out
	// Both through fyne.Do, in the order the view reports them: a press on
	// the host side reaches the pane before a focus report that follows it.
	// R73: once the pane closes none of them reaches the host (checked as
	// they run: a report queued before the close is dropped too).
	eo.OnFocus = func(has bool, c embed.FocusCause) {
		fyne.Do(func() {
			if !p.stopped() {
				p.guard("the view's focus", func() { p.viewFocus(has, c) })
			}
		})
	}
	eo.OnHostPress = func() {
		fyne.Do(func() {
			if p.stopped() {
				return
			}
			p.guard("a press on the host's side", p.hostPress)
			if hostPress != nil {
				safego.Host("OnHostPress", p.hostPanicked, hostPress)
			}
		})
	}
	eo.OnFocusOut = func(backward bool) {
		fyne.Do(func() {
			if !p.stopped() {
				p.guard("ctrl-tab out of the view", func() { p.focusOut(backward) })
			}
		})
	}
	// Every look the editor takes (New's, a host's later SetLook, the
	// followed theme's) is told by EvLook: the background follows it at the
	// next turn of Fyne's main loop. The host's OnEvent still gets every
	// event, after this.
	hostEvent := eo.OnEvent
	eo.OnEvent = func(ev embed.Event) {
		if ev.Kind == embed.EvLook {
			fyne.Do(func() {
				// Not before New has set emb (stopped reads it): New's own
				// Look is posted while embed.New runs, and New paints it.
				if p.lookReady.Load() && !p.stopped() {
					p.guard("the look's background", p.repaintBg)
				}
			})
		}
		if hostEvent != nil {
			hostEvent(ev)
		}
	}
	follow := eo.Look == nil
	if follow {
		// The app's theme is the host's code: a panic in it is New's error.
		l, pe := currentLookChecked()
		if pe != nil {
			return nil, fmt.Errorf("fyneembed: the app's theme could not be read: %w", pe)
		}
		p.look = l
		eo.Look = &l
	}
	ed, err := embed.New(eo)
	if err != nil {
		return nil, err
	}
	p.ed, p.emb = ed, ed
	p.lookReady.Store(true)
	p.bg.FillColor = p.bgColor() // before the widget is shown: its first frame
	if follow {
		p.followTheme(ed.SetLook)
	}
	p.watchStop()
	p.startSync()
	return p, nil
}

// stopHub: the live panes, and the apps whose Lifecycle's OnStopped is
// set. Fyne's app.Quit and OS signals end the app without a word to the
// editor (the host must RequestClose first: INTEGRATE §11); when the app
// stops, the pane says through Fyne's error log which files still had
// unsaved edits. Fyne keeps one OnStopped per app: a host that sets its
// own after a pane was made replaces this one.
var stopHub = struct {
	mu    sync.Mutex
	panes map[*Pane]struct{}
	apps  map[fyne.App]bool
}{panes: map[*Pane]struct{}{}, apps: map[fyne.App]bool{}}

func (p *Pane) watchStop() {
	a := fyne.CurrentApp()
	stopHub.mu.Lock()
	stopHub.panes[p] = struct{}{}
	set := !stopHub.apps[a]
	stopHub.apps[a] = true
	stopHub.mu.Unlock()
	if set {
		a.Lifecycle().SetOnStopped(func() {
			safego.Run("fyneembed: the app's stop", nil, logUnsavedAtStop)
		})
	}
}

func (p *Pane) unwatchStop() {
	stopHub.mu.Lock()
	delete(stopHub.panes, p)
	stopHub.mu.Unlock()
}

// unsavedAtStop is a pane's files with unsaved edits as the app stops (a
// variable for tests: a headless pane has no view to type in).
var unsavedAtStop = func(p *Pane) []string {
	if p.emb == nil {
		return nil
	}
	return p.emb.Unsaved()
}

// logUnsavedAtStop says, once the app has stopped, which files of the live
// panes still had unsaved edits (they are only in the editor, now gone).
func logUnsavedAtStop() {
	stopHub.mu.Lock()
	live := make([]*Pane, 0, len(stopHub.panes))
	for p := range stopHub.panes {
		live = append(live, p)
	}
	stopHub.mu.Unlock()
	var files []string
	for _, p := range live {
		files = append(files, unsavedAtStop(p)...)
	}
	if len(files) == 0 {
		return
	}
	sort.Strings(files)
	fyne.LogError(fmt.Sprintf("fyneembed: %d files had unsaved edits when the app stopped: %s", len(files), strings.Join(files, ", ")), nil)
}

// themeHub registers at most one Fyne Settings listener per fyne.Settings
// instance (Fyne has no RemoveListener) and fans changes out to live panes.
// stopPane removes the pane from this map so closed/slept panes and their
// embedded editors are garbage-collected.
var themeHub = struct {
	mu    sync.Mutex
	panes map[fyne.Settings]map[*Pane]struct{}
}{
	panes: make(map[fyne.Settings]map[*Pane]struct{}),
}

// followTheme gives the editor Fyne's look again whenever the app's
// settings change it (theme, variant).
func (p *Pane) followTheme(set func(view.Theme) []view.ContrastIssue) {
	p.setLook = set
	s := fyne.CurrentApp().Settings()
	themeHub.mu.Lock()
	m := themeHub.panes[s]
	register := m == nil
	if register {
		m = make(map[*Pane]struct{})
		themeHub.panes[s] = m
	}
	m[p] = struct{}{}
	p.themeSettings = s
	themeHub.mu.Unlock()
	if register {
		s.AddListener(func(fyne.Settings) {
			themeHub.mu.Lock()
			live := make([]*Pane, 0, len(themeHub.panes[s]))
			for pane := range themeHub.panes[s] {
				live = append(live, pane)
			}
			themeHub.mu.Unlock()
			for _, pane := range live {
				pane := pane
				fyne.Do(func() { pane.guard("the theme change", pane.themeChanged) })
			}
		})
	}
}

func (p *Pane) unfollowTheme() {
	themeHub.mu.Lock()
	if s := p.themeSettings; s != nil {
		if m := themeHub.panes[s]; m != nil {
			delete(m, p)
		}
		p.themeSettings = nil
	}
	themeHub.mu.Unlock()
}

// findLiveWindow returns the live driver window owned by the current Fyne app
// that matches w (either by identity or by shared non-nil Canvas, so host
// wrappers around fyne.Window still match), or nil once closed/destroyed.
func findLiveWindow(w fyne.Window) fyne.Window {
	if w == nil {
		return nil
	}
	wc := w.Canvas()
	if wc == nil {
		return nil
	}
	a := fyne.CurrentApp()
	if a == nil {
		return nil
	}
	d := a.Driver()
	if d == nil {
		return nil
	}
	for _, open := range d.AllWindows() {
		if open == w || (open != nil && open.Canvas() == wc) {
			return open
		}
	}
	return nil
}

// windowAlive reports whether w is still an open window owned by the current
// Fyne app driver. Calling RunNative on a closed/destroyed window during app
// quit can crash in GLFW/AppKit.
func windowAlive(w fyne.Window) bool {
	return findLiveWindow(w) != nil
}

// themeChanged: main thread. Stopped from the editor's decision, as every
// pane callback (stopped), not only from the pane's own stop.
func (p *Pane) themeChanged() {
	if p.stopped() {
		return
	}
	if p.setLook == nil {
		return
	}
	l, pe := currentLookChecked()
	if pe != nil {
		p.fail(pe) // the host's theme panicked: reported as the host's, the look stays (R100)
		return
	}
	if l != p.look {
		p.look = l
		p.setLook(l)
		p.repaintBg() // in the same turn as Fyne's own repaint of the theme
	}
}

func newPane(win fyne.Window, nat native, o Options, hostKey func(embed.KeyPress) bool, out func(bool), onFocus func(bool, embed.FocusCause)) *Pane {
	if o.MinSize.IsZero() {
		o.MinSize = fyne.NewSize(200, 120)
	}
	if o.Sync <= 0 {
		o.Sync = 50 * time.Millisecond
	}
	p := &Pane{
		win: win, nat: nat, opts: o, keys: append(shortcuts(nil), o.Shortcuts...),
		hostKey: hostKey, hostOut: out, hostFocus: onFocus,
		marker: canvas.NewRectangle(color.Transparent),
		bg:     canvas.NewRectangle(color.Transparent),
		stop:   make(chan struct{}),
		later:  fyne.Do,
	}
	p.bg.FillColor = p.bgColor() // no editor yet: the Fyne theme's background; New paints the Look's
	p.ExtendBaseWidget(p)
	return p
}

// stopped reports whether Close (or Sleep) stopped the pane. Any goroutine.
func (p *Pane) stopped() bool {
	select {
	case <-p.stop:
		return true
	default:
	}
	// R73 from the editor's decision, not its Done: a Sleep or Close
	// called on the Editor itself (not through the pane) stops the pane's
	// host callbacks as soon as it decided.
	return p.emb != nil && p.emb.Closing()
}

// Editor is the editor: open files, send, state.
func (p *Pane) Editor() *embed.Editor {
	defer safego.Catch("fyneembed: Pane.Editor", p.caught(nil))
	return p.emb
}

// Close closes the editor and stops the pane's work; the widget stays a
// placeholder. The editor never saves on its own (R95): while any file is
// not clean it refuses (embed.ErrUnsaved, naming them) and nothing
// changes; read Editor().Unsaved(), ask the person, call SaveAll or
// DiscardAll, then Close (or CloseDiscard). Safe from any goroutine, more
// than once. Wait for Editor().Done() off the main thread if the process
// is about to exit.
func (p *Pane) Close() (err error) {
	defer safego.Catch("fyneembed: Pane.Close", p.caught(&err))
	if p.stopped() {
		return nil
	}
	if p.ed != nil {
		if err := p.ed.Close(); err != nil {
			return err
		}
	}
	p.stopPane()
	return nil
}

// Sleep is embed.Editor.Sleep for a hidden pane: with unsaved edits it
// returns ErrNotAsleep and nothing changes; otherwise the editor closes
// (its session kept in Options.StateDir) and the pane's work stops, as
// Close. Wake it with a new Pane and the same Options.
func (p *Pane) Sleep() (err error) {
	defer safego.Catch("fyneembed: Pane.Sleep", p.caught(&err))
	if err := p.emb.Sleep(); err != nil {
		return err
	}
	p.stopPane() // the editor is asleep already: this stops the pane's own work
	return nil
}

// CloseDiscard closes, dropping unsaved edits (embed.Editor.CloseDiscard):
// for a host whose person chose not to keep them.
func (p *Pane) CloseDiscard() {
	defer safego.Catch("fyneembed: Pane.CloseDiscard", p.caught(nil))
	if p.stopped() {
		return
	}
	if p.ed != nil {
		p.ed.CloseDiscard()
	}
	p.stopPane()
}

// stopPane stops the pane's own work once its editor has closed. Any
// goroutine, any number of times.
func (p *Pane) stopPane() {
	first := false
	p.stopOnce.Do(func() {
		close(p.stop)
		p.unfollowTheme()
		p.unwatchStop()
		first = true
	})
	if first {
		fyne.Do(func() {
			p.guard("the look's background", p.repaintBg) // the last look the editor took, if its EvLook came too late
			p.closed = true
			p.setLook = nil
		})
	}
}

// startSync checks the pane's place and the overlays every Options.Sync:
// Fyne reports neither an overlay coming up nor an ancestor being hidden.
func (p *Pane) startSync() {
	var done <-chan struct{}
	if p.emb != nil {
		done = p.emb.Done()
	}
	safego.Go("fyneembed: the pane's sync", p.panicked, func() {
		t := time.NewTicker(p.opts.Sync)
		defer t.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-done:
				p.stopPane()
				return
			case <-t.C:
				fyne.Do(func() { p.guard("the pane's sync", p.sync) })
			}
		}
	})
}

// ---------------------------------------------------------------- placement

// sync attaches the view once the window has a native handle, places it and
// shows or hides it. Main thread.
func (p *Pane) sync() {
	if p.stopped() || p.closed || p.ed == nil || p.win == nil || p.win.Canvas() == nil {
		return
	}
	if p.placing {
		// Called from inside place's SetFrame (a host callback, Show or
		// Hide): no view call inside a view call; after it instead.
		p.queueSync()
		return
	}
	p.syncing++
	defer func() { p.syncing-- }()
	p.noteWindow()
	if !p.attached && p.attachErr == nil {
		if h := p.nat.handle(); h != 0 {
			p.attachErr = p.ed.Attach(h)
			p.attached = p.attachErr == nil
			if p.attachErr != nil {
				fyne.LogError("fyneembed: the editor's view could not join the window", p.attachErr)
			}
		}
	}
	l := p.layout()
	p.ptPerUnit = l.ptPerUnit
	if p.nat.x11() && l.ptPerUnit != p.scale {
		p.scale = l.ptPerUnit
		p.ed.SetScale(l.ptPerUnit)
	}
	pl := place(l)
	if pl.shown && (!p.frameSet || !pl.frame.near(p.frame, 0.25)) {
		p.frame, p.frameSet = pl.frame, true
		resizetrace.Mark("setframe", float64(pl.frame.X), float64(pl.frame.Y), float64(pl.frame.W), float64(pl.frame.H))
		p.ed.SetFrame(pl.frame.X, pl.frame.Y, pl.frame.W, pl.frame.H)
	}
	p.covered = pl.covered
	if !p.shownSet || pl.shown != p.shown {
		p.shown, p.shownSet = pl.shown, true
		tracef("sync shown=%v", pl.shown)
		p.ed.SetHidden(!pl.shown)
		if !pl.shown {
			p.viewHas, p.viewAsked = false, false // SetHidden(true) gives the keyboard back
		}
		p.do(onShown(pl.shown, p.env()))
	}
	// Fyne's focus moved since the last sync, maybe without a word to the
	// pane (an overlay's focus manager took it or gave it back).
	if f := p.win.Canvas().Focused(); f != p.lastFocus {
		p.lastFocus = f
		tracef("sync fyne focus moved to %T env %v", f, p.env())
		p.do(onFyneFocusMoved(p.env()))
	}
}

// layout reads where the pane is. Main thread.
// place moves the view to where the pane is now, in the host's layout pass
// (Layout, Move), so that the view moves in the same main-loop turn as the
// host paints it: on macOS a window-edge drag runs in AppKit's live-resize
// loop, where no fyne.Do runs until the mouse is up. It only re-places a
// view that is attached and shown: attaching, showing, hiding, covering,
// the scale and the focus stay with sync, which still runs after the pass
// (queueSync) and corrects what an ancestor's later move changed. Main
// thread; no lock is held (R101); one look at the tree per call, the same
// as sync's, and no Gio frame is asked for (R102).
func (p *Pane) place() {
	if p.syncing > 0 || p.placing || !p.attached || !p.shown || p.closed || p.ed == nil || p.stopped() ||
		p.win == nil || p.win.Canvas() == nil {
		return
	}
	p.placing = true
	defer func() { p.placing = false }()
	l := p.layout()
	// Points per unit not as the last sync saw them: the window and the
	// canvas are between two sizes (Window.Resize sizes the canvas before
	// the native window), or the scale changed (sync's SetScale first).
	if d := l.ptPerUnit - p.ptPerUnit; d > 0.005*p.ptPerUnit || d < -0.005*p.ptPerUnit {
		return
	}
	pl := place(l)
	if !pl.shown || pl.frame.near(p.frame, 0.25) {
		return // hidden, covered or empty: sync's; or nothing moved
	}
	p.frame = pl.frame
	resizetrace.Mark("place", float64(pl.frame.X), float64(pl.frame.Y), float64(pl.frame.W), float64(pl.frame.H))
	p.ed.SetFrame(pl.frame.X, pl.frame.Y, pl.frame.W, pl.frame.H)
}

// queueSync has sync run after the current event, once however many
// layouts asked for it meanwhile.
func (p *Pane) queueSync() {
	if p.queued {
		return
	}
	p.queued = true
	p.later(func() {
		p.queued = false
		resizetrace.Mark("sync_run")
		p.guard("the pane's sync", p.sync)
	})
}

func (p *Pane) layout() layout {
	c := p.win.Canvas()
	d := fyne.CurrentApp().Driver()
	cs := c.Size()
	l := layout{ptPerUnit: 1}
	if w := p.nat.contentWidth(); w > 0 && cs.Width > 0 {
		l.ptPerUnit = w / cs.Width
	}
	// The marker sits at (1, 1) in the pane: found at (0, 0) means not
	// found (Fyne's walk skips hidden objects and their children).
	mp := d.AbsolutePositionForObject(p.marker)
	if mp.IsZero() || !p.Visible() {
		return l
	}
	l.found = true
	l.area = rectOf(mp.SubtractXY(1, 1), p.Size())
	l.clip = scrollClip(c.Content(), p, rect{0, 0, cs.Width, cs.Height}, d)
	l.covers = overlayCovers(c, d)
	return l
}

// Show implements fyne.Widget.
func (p *Pane) Show() {
	defer safego.Catch("fyneembed: Pane.Show", p.caught(nil))
	p.BaseWidget.Show()
	p.sync()
}

// Move implements fyne.Widget: a move with no new size has no Layout.
func (p *Pane) Move(pos fyne.Position) {
	defer safego.Catch("fyneembed: Pane.Move", p.caught(nil))
	moved := pos != p.Position()
	p.BaseWidget.Move(pos)
	if moved {
		p.guard("the pane's placement", p.place)
		p.queueSync()
	}
}

// Hide implements fyne.Widget.
func (p *Pane) Hide() {
	defer safego.Catch("fyneembed: Pane.Hide", p.caught(nil))
	p.BaseWidget.Hide()
	p.sync()
}

// ---------------------------------------------------------------- focus

func (p *Pane) env() focusEnv {
	c := p.win.Canvas()
	return focusEnv{
		windowKey: p.nat.isKey(),
		paneFocus: c.Focused() == fyne.Focusable(p),
		shown:     p.shown,
		viewHas:   p.viewHas,
		viewAsked: p.viewAsked,
		overlay:   c.Overlays().Top() != nil,
	}
}

func (p *Pane) do(acts []act) {
	if p.placing && len(acts) > 0 {
		// Inside place's SetFrame: the acts call the view, so after it.
		p.later(func() { p.guard("the pane's acts", func() { p.do(acts) }) })
		return
	}
	c := p.win.Canvas()
	if len(acts) > 0 {
		tracef("do %v", acts)
	}
	for _, a := range acts {
		switch a {
		case actFocusView:
			// A host act (the host's code or a key moved Fyne's focus): it
			// is newer than any press the person made on the host side, so
			// a retake the view reports for an earlier Restore no longer
			// loses to that press (R46: the table's "last press" is the
			// newest host-side act, ordered by event).
			p.viewAsked, p.hostTook = true, false
			p.ed.Focus()
		case actRestoreView:
			p.viewAsked = true
			p.ed.Restore()
		case actBlurView:
			// In the key window, a host-side act too: a retake heard after it
			// answers an earlier Restore and loses (viewWins). While away it
			// is not: the view's retake on return is then an Open's.
			p.viewAsked = false
			p.hostTook = p.hostTook || p.nat.isKey()
			p.ed.Blur()
		case actDismiss:
			dismissOverlays(c)
		case actClaim:
			p.claiming = true
			c.Focus(p)
			p.claiming = false
		case actRelease:
			if c.Focused() == fyne.Focusable(p) {
				c.Unfocus() // calls FocusLost
				p.releases++
			}
		case actNext:
			c.FocusNext()
		case actPrev:
			c.FocusPrevious()
		}
	}
}

// viewFocus: OnFocus of the view (queued to the main loop), with its
// cause (R46). Whether the view's keyboard is the person's or the host's
// newest act is decided by the cause alone and the host-side acts the pane
// has seen since the window was last activated (viewWins, focus.go), never
// by the clock or by state Fyne keeps:
//
//   - a press in the view, a host call (Editor.Open, Editor.Focus, the
//     pane's own Focus for Tab or a shortcut) and a key always win: the
//     pane claims Fyne's focus and ends a press Fyne holds a Tapped for,
//     so that tap cannot move the keyboard later (R45, heldtap.go);
//   - the view's retake as its window becomes active again wins unless
//     the person pressed on the host side of the window since it went
//     away (they came back by clicking the terminal, focused already or
//     not; hostPress, reported by the native layer before the retake):
//     then the view
//     gives the keyboard up again and the pane does not claim. Either way
//     Fyne's press stays held: a click on the terminal or an entry still
//     gets its Tapped, which focuses it.
func (p *Pane) viewFocus(has bool, cause embed.FocusCause) {
	if p.stopped() {
		return
	}
	p.noteWindow()
	p.viewHas, p.viewAsked = has, has
	if has {
		if !viewWins(cause, p.hostTook) {
			tracef("viewFocus %v: the person pressed on the host side since the window went away (Fyne's focus %T): the view gives the keyboard back", cause, p.win.Canvas().Focused())
			p.do([]act{actBlurView})
			if p.hostFocus != nil {
				safego.Host("OnFocus", p.hostPanicked, func() { p.hostFocus(has, cause) })
			}
			return
		}
		p.hostTook = false // the view's keyboard is the newest act
		if endsHeldPress(cause) {
			if cleared, ok := endHeldPress(p.win); !ok {
				tracef("viewFocus: Fyne's held press cannot be reached (%T)", p.win)
			} else if cleared {
				tracef("viewFocus: ended a press Fyne held a tap for")
			}
		}
	}
	tracef("viewFocus %v %v env %v fyne %T", has, cause, p.env(), p.win.Canvas().Focused())
	p.do(onViewFocus(has, p.env()))
	if p.hostFocus != nil {
		safego.Host("OnFocus", p.hostPanicked, func() { p.hostFocus(has, cause) })
	}
}

// noteWindow: a look at the window and Fyne's focus (kept). The window
// going away resets what the person did on the host side; the presses that count against the view's retake are those made
// since (the press that brings the window back included, whether the pane
// hears of it before or after it sees the window key). Main thread (sync,
// FocusLost, viewFocus, hostPress).
func (p *Pane) noteWindow() {
	pane := p.win.Canvas().Focused() == fyne.Focusable(p)
	if !pane {
		p.kept = false
	}
	if p.nat.isKey() {
		p.away = false
		return
	}
	if pane {
		p.kept = true
	}
	if !p.away {
		p.away, p.hostTook = true, false
	}
}

// hostPress: the native layer saw the person press a mouse button in the
// host's window outside the view (embed.Options.OnHostPress), whether or
// not Fyne's focus moves for it (a press on the widget that already has
// it moves nothing). It comes in order with the view's focus reports: a
// press that brought the window back is heard before the view's retake.
// Main thread.
func (p *Pane) hostPress() {
	if p.stopped() {
		return
	}
	p.noteWindow()
	p.hostTook = true
	tracef("hostPress env %v", p.env())
}

// focusOut: ctrl-tab in the view (queued to the main loop).
func (p *Pane) focusOut(backward bool) {
	if p.stopped() {
		return
	}
	p.viewHas, p.viewAsked = false, false // the view gave the keyboard to the content view
	if p.hostOut != nil {
		safego.Host("OnFocusOut", p.hostPanicked, func() { p.hostOut(backward) })
		return
	}
	p.do(onFocusOut(backward))
	p.do(afterFocusOut(p.env()))
}

// onHostKey is embed's HostKey: main thread, during key delivery. It reads
// only what New fixed. While the host captures the keys for the editor
// (embed.Editor.SetCapture) Options.Shortcuts are the editor's; a HostKey
// the host gave is still asked, told so by k.Capturing.
func (p *Pane) onHostKey(k embed.KeyPress) bool {
	if p.stopped() {
		return false // R73: closed, no host call
	}
	if !k.Capturing && p.keys.match(k) {
		return true
	}
	taken := false
	if p.hostKey != nil {
		safego.Host("HostKey", p.hostPanicked, func() { taken = p.hostKey(k) })
	}
	return taken
}

// FocusGained implements fyne.Focusable: Fyne's focus came to the pane.
func (p *Pane) FocusGained() {
	defer safego.Catch("fyneembed: Pane.FocusGained", p.caught(nil))
	if !p.stopped() {
		e := p.env()
		e.paneKept = e.windowKey && p.kept
		if e.windowKey {
			p.kept = false
			p.gains++
		}
		p.noteWindow()
		e.hostGain = !p.claiming
		tracef("FocusGained env %v", e)
		p.do(onPaneGained(e))
	}
}

// FocusLost implements fyne.Focusable.
func (p *Pane) FocusLost() {
	defer safego.Catch("fyneembed: Pane.FocusLost", p.caught(nil))
	if p.stopped() {
		return
	}
	// Fyne calls FocusLost both when its focus moves to another widget
	// and when the window loses focus (on X11 also each time the view
	// takes the keyboard). It calls it before it changes its focused
	// object, so the two look alike here, and the window's state does not
	// tell them apart (focus can move while the window is inactive):
	// decide once Fyne's focus has settled. Still the pane: the window's
	// focus moved, and that changes nothing (focus.go).
	// A release by the pane between this FocusLost and the decision (the
	// release's own, or one that came after an earlier FocusLost: the
	// window's, raised on X11 as the view took the keyboard) makes the move
	// off the pane the pane's own.
	n, g := p.releases, p.gains
	p.noteWindow()
	tracef("FocusLost env %v", p.env())
	p.later(func() {
		defer safego.Catch("fyneembed: FocusLost's decision", p.panicked)
		if !p.stopped() {
			released := p.releases != n
			p.noteWindow()
			e := p.env()
			p.kept = p.kept || e.paneFocus && p.gains == g
			tracef("FocusLost settled env %v fyne %T released %v", e, p.win.Canvas().Focused(), released)
			p.do(onPaneLost(e, released))
		}
	})
}

// TypedRune implements fyne.Focusable. Keys reach the pane through Fyne
// only when the view does not take them: ones the host took with HostKey
// that are no shortcut, or keys while the view is not attached. They go to
// the canvas's own handler, as if nothing were focused.
func (p *Pane) TypedRune(r rune) {
	defer safego.Catch("fyneembed: Pane.TypedRune", p.caught(nil))
	// The canvas's handler is the host's: a panic in it is the host's (R100).
	safego.Host("the canvas's OnTypedRune", p.hostPanicked, func() {
		if fn := p.win.Canvas().OnTypedRune(); fn != nil {
			fn(r)
		}
	})
}

// TypedKey implements fyne.Focusable (see TypedRune).
func (p *Pane) TypedKey(k *fyne.KeyEvent) {
	defer safego.Catch("fyneembed: Pane.TypedKey", p.caught(nil))
	safego.Host("the canvas's OnTypedKey", p.hostPanicked, func() {
		if fn := p.win.Canvas().OnTypedKey(); fn != nil {
			fn(k)
		}
	})
}

// ---------------------------------------------------------------- renderer

// CreateRenderer implements fyne.Widget.
func (p *Pane) CreateRenderer() fyne.WidgetRenderer {
	defer safego.Catch("fyneembed: Pane.CreateRenderer", p.caught(nil))
	p.repaintBg() // a SetLook since New whose EvLook has not come yet: the first frame has it
	return &paneRenderer{p}
}

type paneRenderer struct{ p *Pane }

func (r *paneRenderer) Layout(size fyne.Size) {
	defer safego.Catch("fyneembed: paneRenderer.Layout", r.p.caught(nil))
	r.p.bg.Resize(size)
	r.p.repaintBg() // as in CreateRenderer: no frame waits for an EvLook
	r.p.marker.Move(fyne.NewPos(1, 1))
	r.p.marker.Resize(fyne.NewSize(1, 1))
	if resizetrace.On() {
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(r.p)
		resizetrace.Mark("layout", float64(pos.X), float64(pos.Y), float64(size.Width), float64(size.Height))
	}
	// Now, so the view moves as the host paints; and again after the pass
	// (ancestors may still move in it), with what only sync does.
	r.p.guard("the pane's placement", r.p.place)
	r.p.queueSync()
}

func (r *paneRenderer) MinSize() fyne.Size {
	defer safego.Catch("fyneembed: paneRenderer.MinSize", r.p.caught(nil))
	return r.p.opts.MinSize
}

func (r *paneRenderer) Refresh() {
	defer safego.Catch("fyneembed: paneRenderer.Refresh", r.p.caught(nil))
	r.p.bg.FillColor = r.p.bgColor()
	r.p.bg.Refresh()
}

// repaintBg paints the background again if the editor's look changed its
// colour (EvLook, a followed theme change, CreateRenderer and Layout, so
// a SetLook before the pane is shown or laid out is in its first frame).
// Main thread.
func (p *Pane) repaintBg() {
	if !p.lookReady.Load() {
		return
	}
	if c := p.bgColor(); c != p.bg.FillColor {
		p.bg.FillColor = c
		p.bg.Refresh()
	}
}

// bgColor is the pane's background: the canvas of the last look the
// editor took (Editor.Look, resolved: a Look whose Canvas is 0 gives the
// default canvas of its variant, as the view paints it; a translucent one
// is painted as given, as the view does). With no editor (before New has
// made it, tests' fakes) or no look set, the Fyne theme's background (the
// theme is the host's code; the colour is kept if it panics). Main thread.
func (p *Pane) bgColor() (col color.Color) {
	if p.lookReady.Load() && p.emb != nil {
		if l, ok := p.emb.Look(); ok {
			c := l.Canvas
			return color.NRGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
		}
	}
	col = p.bg.FillColor
	safego.Host("the app's theme", p.hostPanicked, func() { col = theme.Color(theme.ColorNameBackground) })
	return col
}

func (r *paneRenderer) Objects() []fyne.CanvasObject {
	defer safego.Catch("fyneembed: paneRenderer.Objects", r.p.caught(nil))
	return []fyne.CanvasObject{r.p.bg, r.p.marker}
}

func (r *paneRenderer) Destroy() {
	defer safego.Catch("fyneembed: paneRenderer.Destroy", r.p.caught(nil))
}
