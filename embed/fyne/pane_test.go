package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
)

// fakeEditor records what the pane asks of the editor's view. Its focus
// follows Focus and Blur as the native view's would, through the pane's
// OnFocus (called by the test with deliver, as the main loop would later).
type fakeEditor struct {
	parent    uintptr
	attaches  int
	frame     [4]float32
	frames    int
	hidden    bool
	focused   bool
	focusOps  []string
	closed    bool
	discarded bool
	scales    []float32
	onFrame   func() // called inside SetFrame (a view that runs host code)
}

func (f *fakeEditor) Attach(p uintptr) error { f.parent = p; f.attaches++; return nil }
func (f *fakeEditor) SetFrame(x, y, w, h float32) {
	f.frame = [4]float32{x, y, w, h}
	f.frames++
	if f.onFrame != nil {
		f.onFrame()
	}
}
func (f *fakeEditor) SetScale(s float32) { f.scales = append(f.scales, s) }
func (f *fakeEditor) SetHidden(h bool) {
	f.hidden = h
	if h {
		f.focused = false
	}
}
func (f *fakeEditor) Focus()        { f.focusOps = append(f.focusOps, "focus"); f.focused = !f.hidden }
func (f *fakeEditor) Restore()      { f.focusOps = append(f.focusOps, "restore"); f.focused = !f.hidden }
func (f *fakeEditor) Blur()         { f.focusOps = append(f.focusOps, "blur"); f.focused = false }
func (f *fakeEditor) Close() error  { f.closed = true; return nil }
func (f *fakeEditor) CloseDiscard() { f.closed, f.discarded = true, true }

type fakeNative struct {
	h     uintptr
	k     float32 // points per unit
	key   bool
	isX11 bool
	win   fyne.Window
	// ptr: the pointer in the frame's space, when ptrOK
	ptrX, ptrY float32
	ptrOK      bool
}

func (n *fakeNative) handle() uintptr { return n.h }
func (n *fakeNative) contentWidth() float32 {
	return n.win.Canvas().Size().Width * n.k
}
func (n *fakeNative) isKey() bool { return n.key }
func (n *fakeNative) x11() bool   { return n.isX11 }
func (n *fakeNative) pointer() (float32, float32, bool) {
	return n.ptrX, n.ptrY, n.ptrOK
}

type rig struct {
	t    *testing.T
	win  fyne.Window
	p    *Pane
	ed   *fakeEditor
	nat  *fakeNative
	left *widget.Entry
	q    *[]func() // what the pane queued for after the current event (p.later)
}

// newRig: a 600x400 window, an entry on the left, the pane on the right.
func newRig(t *testing.T, wrap func(*Pane) fyne.CanvasObject) *rig {
	test.NewTempApp(t)
	r := &rig{t: t, ed: &fakeEditor{}, left: widget.NewEntry()}
	r.win = test.NewTempWindow(t, nil)
	r.nat = &fakeNative{h: 0x1234, k: 2, key: true, win: r.win}
	r.p = newPane(r.win, r.nat, Options{}, nil, nil, nil)
	r.p.ed = r.ed
	r.q = new([]func())
	r.p.later = func(f func()) { *r.q = append(*r.q, f) }
	var right fyne.CanvasObject = r.p
	if wrap != nil {
		right = wrap(r.p)
	}
	split := container.NewHSplit(r.left, right)
	r.win.SetContent(split)
	r.win.Resize(fyne.NewSize(600, 400))
	r.sync()
	return r
}

// sync runs what the pane queued, then its sync, as the main loop would.
func (r *rig) sync() { settle(r.q); r.p.sync(); settle(r.q) }

// deliver runs what the pane queued and sends the view's focus state to
// the pane, as OnFocus does.
func (r *rig) deliver() { settle(r.q); r.p.viewFocus(r.ed.focused, asked(r.ed.focused)); settle(r.q) }

// asked is the cause of a report that follows what the pane asked of the
// view (Focus: a host call; Blur: a loss).
func asked(has bool) embed.FocusCause {
	if has {
		return embed.FocusHost
	}
	return embed.FocusLost
}

func (r *rig) wantFrame(label string) {
	r.t.Helper()
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(r.p)
	sz := r.p.Size()
	want := [4]float32{pos.X * 2, pos.Y * 2, sz.Width * 2, sz.Height * 2}
	if r.ed.frame != want || r.ed.hidden {
		r.t.Fatalf("%s: frame %v hidden %v, want %v shown", label, r.ed.frame, r.ed.hidden, want)
	}
}

func TestPlacesViewOverPane(t *testing.T) {
	r := newRig(t, nil)
	if r.ed.attaches != 1 || r.ed.parent != 0x1234 {
		t.Fatalf("attach: %d to %#x", r.ed.attaches, r.ed.parent)
	}
	r.wantFrame("start")
	if r.ed.frame[0] == 0 || r.ed.frame[2] == 0 {
		t.Fatalf("frame %v: not the right half", r.ed.frame)
	}
	r.win.Resize(fyne.NewSize(900, 500))
	r.sync()
	r.wantFrame("resized")
	n := r.ed.frames
	r.sync()
	if r.ed.frames != n {
		t.Fatal("an unchanged frame was set again")
	}
	r.sync()
	if r.ed.attaches != 1 {
		t.Fatal("attached twice")
	}
}

func TestWaitsForTheWindowHandle(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	nat := &fakeNative{k: 1, key: true, win: win}
	ed := &fakeEditor{}
	p := newPane(win, nat, Options{}, nil, nil, nil)
	p.ed = ed
	win.SetContent(p)
	p.sync()
	if ed.attaches != 0 {
		t.Fatal("attached without a window")
	}
	nat.h = 7
	p.sync()
	if ed.attaches != 1 || ed.parent != 7 {
		t.Fatalf("attach %d parent %d", ed.attaches, ed.parent)
	}
}

func TestHiddenWhenPaneOrAncestorHidden(t *testing.T) {
	var box *fyne.Container
	r := newRig(t, func(p *Pane) fyne.CanvasObject { box = container.NewStack(p); return box })
	r.p.Hide()
	if !r.ed.hidden {
		t.Fatal("pane hidden, view shown")
	}
	r.p.Show()
	r.wantFrame("pane shown")
	box.Hide()
	r.sync()
	if !r.ed.hidden {
		t.Fatal("ancestor hidden, view shown")
	}
	box.Show()
	r.sync()
	r.wantFrame("ancestor shown")
	r.win.SetContent(widget.NewLabel("other"))
	r.sync()
	if !r.ed.hidden {
		t.Fatal("pane removed, view shown")
	}
}

func TestHiddenInUnselectedTab(t *testing.T) {
	var tabs *container.AppTabs
	r := newRig(t, func(p *Pane) fyne.CanvasObject {
		tabs = container.NewAppTabs(container.NewTabItem("editor", p), container.NewTabItem("other", widget.NewLabel("x")))
		return tabs
	})
	r.wantFrame("editor tab")
	tabs.SelectIndex(1)
	r.sync()
	if !r.ed.hidden {
		t.Fatal("tab not selected, view shown")
	}
	tabs.SelectIndex(0)
	r.sync()
	r.wantFrame("editor tab again")
}

func TestCutToScroll(t *testing.T) {
	var sc *container.Scroll
	r := newRig(t, func(p *Pane) fyne.CanvasObject {
		p.opts.MinSize = fyne.NewSize(200, 1000)
		sc = container.NewVScroll(p)
		return sc
	})
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(sc)
	want := [4]float32{pos.X * 2, pos.Y * 2, sc.Size().Width * 2, sc.Size().Height * 2}
	if r.ed.frame != want || r.ed.hidden {
		t.Fatalf("frame %v hidden %v, want %v (the scroll's viewport)", r.ed.frame, r.ed.hidden, want)
	}
}

func TestModalDialogHidesAndFocusComesBack(t *testing.T) {
	r := newRig(t, nil)
	r.win.Canvas().Focus(r.p) // Tab into the pane
	r.deliver()
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Fatalf("pane focus: view %v canvas %v", r.ed.focused, r.win.Canvas().Focused())
	}
	d := dialog.NewInformation("hello", "a dialog over the editor", r.win)
	d.Show()
	r.sync()
	r.deliver()
	if !r.ed.hidden || r.ed.focused {
		t.Fatalf("dialog up: hidden %v focused %v", r.ed.hidden, r.ed.focused)
	}
	d.Hide()
	r.sync()
	r.deliver()
	if r.ed.hidden || !r.ed.focused {
		t.Fatalf("dialog gone: hidden %v focused %v (ops %v)", r.ed.hidden, r.ed.focused, r.ed.focusOps)
	}
}

func TestPopUpHidesOnlyWhenOver(t *testing.T) {
	r := newRig(t, nil)
	far := widget.NewPopUp(widget.NewLabel("left"), r.win.Canvas())
	far.ShowAtPosition(fyne.NewPos(5, 5))
	r.sync()
	if r.ed.hidden {
		t.Fatal("a pop-up away from the editor hid it")
	}
	far.Hide()
	ppos := fyne.CurrentApp().Driver().AbsolutePositionForObject(r.p)
	over := widget.NewPopUp(widget.NewLabel("over"), r.win.Canvas())
	over.ShowAtPosition(ppos.AddXY(20, 20))
	r.sync()
	if !r.ed.hidden {
		t.Fatal("a pop-up over the editor left it shown")
	}
	over.Hide()
	r.sync()
	if r.ed.hidden {
		t.Fatal("still hidden after the pop-up went")
	}
	m := widget.NewPopUpMenu(fyne.NewMenu("", fyne.NewMenuItem("a", nil)), r.win.Canvas())
	m.ShowAtPosition(ppos.AddXY(10, 10))
	r.sync()
	if !r.ed.hidden {
		t.Fatal("a menu over the editor left it shown")
	}
	m.Hide()
	r.sync()
	if r.ed.hidden {
		t.Fatal("still hidden after the menu went")
	}
}

func TestFocusBothWays(t *testing.T) {
	r := newRig(t, nil)
	c := r.win.Canvas()
	// The entry has Fyne's focus; a click into the view takes it.
	c.Focus(r.left)
	r.ed.focused = true // AppKit: the view became first responder
	r.deliver()
	if c.Focused() != fyne.Focusable(r.p) {
		t.Fatalf("click into view: canvas focus %v", c.Focused())
	}
	// A click on the entry: Fyne focuses it, the view lets go.
	c.Focus(r.left)
	r.deliver()
	if r.ed.focused {
		t.Fatal("entry focused, view kept the keyboard")
	}
	// Fyne's Tab into the pane.
	c.FocusNext()
	r.deliver()
	if c.Focused() != fyne.Focusable(r.p) || !r.ed.focused {
		t.Fatalf("Tab into pane: canvas %v view %v", c.Focused(), r.ed.focused)
	}
	// ctrl-tab out: the view already let go; the next focusable gets it.
	r.ed.focused = false
	r.p.focusOut(false)
	r.deliver()
	if c.Focused() != fyne.Focusable(r.left) || r.ed.focused {
		t.Fatalf("ctrl-tab out: canvas %v view %v", c.Focused(), r.ed.focused)
	}
	// ctrl-shift-tab from the entry is Fyne's own; back into the pane.
	c.FocusPrevious()
	r.deliver()
	if c.Focused() != fyne.Focusable(r.p) || !r.ed.focused {
		t.Fatalf("back: canvas %v view %v", c.Focused(), r.ed.focused)
	}
	// A click on Fyne outside any focusable: nothing has Fyne's focus.
	r.ed.focused = false
	r.deliver()
	if c.Focused() != nil {
		t.Fatalf("click outside: canvas %v", c.Focused())
	}
	// The window resigning key changes nothing.
	c.Focus(r.p)
	r.deliver()
	r.nat.key = false
	r.ed.focused = false
	r.deliver()
	if c.Focused() != fyne.Focusable(r.p) {
		t.Fatal("window resigned key: Fyne focus dropped")
	}
}

func TestCtrlTabWithNoOtherFocusable(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	ed := &fakeEditor{}
	p := newPane(win, &fakeNative{h: 1, k: 1, key: true, win: win}, Options{}, nil, nil, nil)
	p.ed = ed
	win.SetContent(container.NewBorder(widget.NewLabel("title"), nil, nil, nil, p))
	win.Resize(fyne.NewSize(400, 300))
	p.sync()
	win.Canvas().Focus(p)
	p.viewFocus(ed.focused, asked(ed.focused))
	ed.focused = false
	p.focusOut(false)
	if !ed.focused {
		t.Fatalf("ctrl-tab with nothing else: view lost the keyboard (ops %v)", ed.focusOps)
	}
}

func TestHostKeysAndOverrides(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	var asked int
	var out []bool
	p := newPane(win, &fakeNative{win: win}, Options{Shortcuts: []fyne.KeyboardShortcut{&customShortcut{fyne.KeyT, fyne.KeyModifierSuper}}},
		func(k embed.KeyPress) bool { asked++; return k.Code == 53 },
		func(b bool) { out = append(out, b) }, nil)
	p.ed = &fakeEditor{}
	if !p.onHostKey(embed.KeyPress{Code: 17, Chars: "t", Mods: embed.ModCmd}) || asked != 0 {
		t.Fatal("shortcut not taken before the host's HostKey")
	}
	if !p.onHostKey(embed.KeyPress{Code: 53}) || p.onHostKey(embed.KeyPress{Code: 0, Chars: "a"}) || asked != 2 {
		t.Fatal("host's HostKey not asked")
	}
	p.focusOut(true)
	if len(out) != 1 || !out[0] {
		t.Fatalf("host's OnFocusOut: %v", out)
	}
}

func TestClose(t *testing.T) {
	r := newRig(t, nil)
	r.p.Close()
	r.p.CloseDiscard() // the first call decides
	if !r.ed.closed || r.ed.discarded {
		t.Fatal("editor not closed, or closed without saving")
	}
	n := r.ed.frames
	r.win.Resize(fyne.NewSize(300, 300))
	r.sync()
	if r.ed.frames != n {
		t.Fatal("placed after Close")
	}
}
