package embed

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

const sample = "package a\n\nfunc One() int {\n\treturn 1\n}\n\nfunc Two() int {\n\treturn 2\n}\n"

type rig struct {
	t  *testing.T
	ed *Editor
	h  *host
	m  *fakeMaker
	sf *fakeSurface
}

func newRig(t *testing.T, o Options) *rig {
	t.Helper()
	r := &rig{t: t, h: &host{t: t}, m: &fakeMaker{}}
	if o.Deliver == nil {
		o.Deliver = r.h.deliver
	}
	o.OnEvent = r.h.onEvent
	checkHostCallbacks(&o, &r.h.ed) // R101
	ed, err := newEditor(o, r.m.make)
	if err != nil {
		t.Fatal(err)
	}
	r.h.ed.Store(ed)
	r.ed = ed
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	r.sf = r.m.last()
	t.Cleanup(func() {
		r95Close(ed) // R95: Close refuses with files not clean; a test's end saves, then drops what is left
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
		reportLockFaults(t) // R101
	})
	return r
}

// closeOK is Close for a test that expects it to close: any error fails
// t. Since R105 Close never says "busy, try again", so a test has no
// reason to ignore its error (front-allowed for the reviewer files).
func closeOK(t testing.TB, ed *Editor) {
	t.Helper()
	if err := ed.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func localRoot(t *testing.T) string {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package a\n\nvar B = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (r *rig) open(path string, l Lines) {
	r.t.Helper()
	n, nf := len(r.h.seen(EvOpened)), len(r.h.seen(EvOpenFailed))
	if err := r.ed.Open(path, l); err != nil {
		r.t.Fatal(err)
	}
	waitFor(r.t, "EvOpened "+path, func() bool {
		if f := r.h.seen(EvOpenFailed)[nf:]; len(f) > 0 {
			r.t.Fatalf("open failed: %v", f[0].Err)
		}
		// an older Open still reading may report its own EvOpened (R96)
		for _, ev := range r.h.seen(EvOpened)[n:] {
			if ev.Path == path || filepath.IsAbs(path) {
				return true
			}
		}
		return false
	})
}

// text is the file pane's text, read on the UI goroutine.
func (r *rig) text() string {
	var s string
	r.sf.on(func(port.Client, port.Host) { s = r.ed.cl.ws.Load().Text() })
	return s
}

func (r *rig) state(what string, cond func(State) bool) State {
	r.t.Helper()
	var s State
	waitFor(r.t, what, func() bool { s = r.ed.State(); return cond(s) })
	return s
}

// comment selects lines (with the API, as the host's "comment this" would
// after Reveal) and types a comment on them.
func (r *rig) comment(path string, l Lines, body string) {
	r.t.Helper()
	if err := r.ed.Reveal(path, l); err != nil {
		r.t.Fatal(err)
	}
	r.state("the selection", func(s State) bool { return s.Selection == l })
	r.settle() // Changed (R84: a host's selection counts once painted)
	// counted once at rest: a send sealed off the UI goroutine reaches
	// State a frame later, and a count taken before it counted a comment
	// already in Deliver as a draft (G84ListedCloseTimeout, 2 of 18)
	drafts := r.ed.State().Drafts
	r.sf.spec("ctrl-alt-C") // comment.add in the embedded keymap: ctrl-alt-C (cmd-K is the host's)
	r.typeOK(body)
	r.sf.key(port.KeyEnter, 0)
	r.state("the draft", func(s State) bool { return s.Drafts == drafts+1 })
}

// saw waits for an event of kind k (events come on the Editor's goroutine).
func (r *rig) saw(k EventKind) {
	r.t.Helper()
	waitFor(r.t, "an event "+k.String(), func() bool { return len(r.h.seen(k)) > 0 })
}

func (r *rig) typeOK(s string) { r.sf.typeText(s) }

// ---------------------------------------------------------------- tests

func TestOpenEditSaveLocal(t *testing.T) {
	root := localRoot(t)
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{From: 3, To: 5})
	s := r.state("selection 3-5", func(s State) bool { return s.Selection == Lines{3, 5} })
	if s.Path != "a.go" || s.Dirty {
		t.Fatalf("state %+v", s)
	}
	if !r.sf.Focused() {
		t.Fatal("Open did not give the view the keyboard")
	}
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// x\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.saw(EvDirty)
	r.sf.chord('S', 0)
	r.state("saved", func(s State) bool { return !s.Dirty })
	data, _ := os.ReadFile(filepath.Join(r.ed.root, "a.go"))
	if !strings.HasPrefix(string(data), "// x\npackage a") {
		t.Fatalf("disk holds %q", data)
	}
	// a second file, at a range (Control.Show)
	r.open(filepath.Join(r.ed.root, "b.go"), Lines{From: 3, To: 3})
	r.state("b.go selected", func(s State) bool { return s.Path == "b.go" && s.Selection == Lines{3, 3} })
	if err := r.ed.Open("../outside.go", Lines{}); err == nil {
		t.Fatal("a path outside the root was taken")
	}
	r.ed.Open("missing.go", Lines{})
	waitFor(t, "EvOpenFailed", func() bool { return len(r.h.seen(EvOpenFailed)) == 1 })
}

func TestOpenEditSaveMemStore(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package a\n"})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 7, To: 9})
	r.state("selection 7-9", func(s State) bool { return s.Selection == Lines{7, 9} })
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// y\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.chord('S', 0)
	r.state("saved", func(s State) bool { return !s.Dirty })
	if got := st.get("/mem/ws/a.go"); got != "// y\n"+sample {
		t.Fatalf("store holds %q", got)
	}
	// the file shown, at another range: fine
	r.open("a.go", Lines{From: 2, To: 2})
	r.state("selection 2", func(s State) bool { return s.Selection == Lines{2, 2} })
	// a second file through the host store (ui.Workspace.Open reads it)
	r.ed.Open("b.go", Lines{})
	r.state("b.go shown", func(s State) bool { return s.Path == "b.go" })
	if f := r.h.seen(EvOpenFailed); len(f) > 0 {
		t.Fatalf("b.go refused: %v", f[0].Err)
	}
	// back to a.go: its tab is reused
	r.open("a.go", Lines{From: 1, To: 1})
	r.state("a.go again", func(s State) bool { return s.Path == "a.go" && s.Selection == Lines{1, 1} })
}

func TestCommentSendReachesDeliverOnce(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), SessionTitle: "terminal 2"})
	r.h.answer = func(int, Batch) (Reach, error) { return HandedOverWait, nil }
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{3, 5}, "name this better")
	r.saw(EvComments)
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	s := r.state("handed over", func(s State) bool { return s.Last.Delivery == comments.HandedOver })
	if s.Drafts != 0 || s.Sent != 1 || s.Batches != 1 || s.Last.Comments != 1 {
		t.Fatalf("state %+v", s)
	}
	time.Sleep(50 * time.Millisecond)
	bs := r.h.delivered()
	if len(bs) != 1 {
		t.Fatalf("%d deliveries, want 1", len(bs))
	}
	b := bs[0]
	if len(b.Items) != 1 || b.Items[0].Path != "a.go" || b.Items[0].Lines != (Lines{3, 5}) || b.Items[0].Body != "name this better" {
		t.Fatalf("batch %+v", b)
	}
	if !strings.Contains(b.Items[0].Quote, "func One() int {") || !strings.Contains(b.Text, "name this better") || !strings.Contains(b.Text, "a.go") {
		t.Fatalf("batch text %q, quote %q", b.Text, b.Items[0].Quote)
	}
	if b.ID != s.Last.ID || b.Seq != 1 {
		t.Fatalf("batch id %q seq %d, state %+v", b.ID, b.Seq, s.Last)
	}
	r.saw(EvDelivery)

	// After HandedOverWait the next batch waits until the host says Ready.
	r.comment("a.go", Lines{7, 7}, "and this")
	r.ed.Send()
	r.state("the second batch held", func(s State) bool { return s.Batches == 2 && s.Last.Delivery == comments.Held })
	time.Sleep(50 * time.Millisecond)
	if n := len(r.h.delivered()); n != 1 {
		t.Fatalf("%d deliveries before Ready, want 1", n)
	}
	r.ed.Ready()
	r.state("the second handed over", func(s State) bool { return s.Last.Delivery == comments.HandedOver })
	if n := len(r.h.delivered()); n != 2 {
		t.Fatalf("%d deliveries, want 2", n)
	}
}

func TestDeliveryIsShownHonestly(t *testing.T) {
	for _, c := range []struct {
		name string
		ans  func(n int, b Batch) (Reach, error)
		want comments.DeliveryState
	}{
		{"broken link", func(int, Batch) (Reach, error) { return 0, errors.New("link broke mid-write") }, comments.Uncertain},
		{"refused", func(int, Batch) (Reach, error) { return 0, ErrRefused }, comments.Rejected},
		{"queued", func(int, Batch) (Reach, error) { return Queued, nil }, comments.Queued},
		{"started", func(int, Batch) (Reach, error) { return Started, nil }, comments.Delivered},
		{"unset reach claims least", func(int, Batch) (Reach, error) { return 0, nil }, comments.HandedOver},
		{"panic", func(int, Batch) (Reach, error) { panic("host bug") }, comments.Uncertain},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t)})
			r.h.answer = c.ans
			r.open("a.go", Lines{})
			r.comment("a.go", Lines{4, 4}, "why 1")
			r.ed.Send()
			r.state(string(c.want), func(s State) bool { return s.Last.Delivery == c.want })
			time.Sleep(60 * time.Millisecond)
			if n := len(r.h.delivered()); n != 1 {
				t.Fatalf("%d deliveries, want 1 (never resent on its own)", n)
			}
		})
	}
}

func TestNotSentIsHeldUntilReady(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			return 0, ErrNotSent
		}
		return Started, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	r.ed.Send()
	s := r.state("held", func(s State) bool { return s.Last.Delivery == comments.Held && len(r.h.delivered()) == 1 })
	if s.Last.Detail == "" {
		t.Fatal("a held batch says nothing of why")
	}
	time.Sleep(60 * time.Millisecond)
	if n := len(r.h.delivered()); n != 1 {
		t.Fatalf("%d deliveries before Ready", n)
	}
	r.ed.Ready()
	r.state("delivered", func(s State) bool { return s.Last.Delivery == comments.Delivered })
}

func TestNoDeliverSaysSo(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), Deliver: nil})
	r.ed.opts.Deliver = nil // newRig fills it; this host has nowhere to send
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	r.ed.Send()
	s := r.state("a note", func(s State) bool { return strings.Contains(s.Note, "not sent") })
	if s.Batches != 0 || s.Drafts != 1 {
		t.Fatalf("state %+v", s)
	}
}

func TestRevealKeepsHostFocusAndSelectionEvents(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	if err := r.ed.Reveal("a.go", Lines{3, 3}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "EvOpened", func() bool { return len(r.h.seen(EvOpened)) == 1 })
	r.state("selection", func(s State) bool { return s.Selection == Lines{3, 3} })
	time.Sleep(20 * time.Millisecond)
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("Reveal took the keyboard")
	}
	n := len(r.h.seen(EvSelection))
	r.ed.Reveal("a.go", Lines{7, 9})
	r.state("selection 7-9", func(s State) bool { return s.Selection == Lines{7, 9} })
	waitFor(t, "EvSelection", func() bool { return len(r.h.seen(EvSelection)) > n })
	r.sf.key(port.KeyDown, 0)
	r.state("caret moved", func(s State) bool { return s.Selection.From == s.Selection.To })

	r.ed.Focus()
	r.state("focused", func(s State) bool { return s.Focused })
	if !r.ed.Focused() {
		t.Fatal("no focus")
	}
	r.saw(EvFocus)
	r.ed.Blur()
	r.state("blurred", func(s State) bool { return !s.Focused })
}

func TestFrameAndHiddenBeforeAndAfterAttach(t *testing.T) {
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t)}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ed.SetFrame(10, 20, 300, 400)
	ed.SetHidden(true)
	ed.Focus()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	sf := m.last()
	sf.mu.Lock()
	f, hid := sf.frame, sf.hidden
	sf.mu.Unlock()
	if f != [4]float32{10, 20, 300, 400} || !hid || !sf.Focused() {
		t.Fatalf("frame %v hidden %v focused %v", f, hid, sf.Focused())
	}
	if err := ed.Attach(1); !errors.Is(err, ErrAttached) {
		t.Fatalf("second Attach: %v", err)
	}
	ed.SetHidden(false)
	ed.SetFrame(0, 0, 50, 60)
	sf.mu.Lock()
	f, hid = sf.frame, sf.hidden
	sf.mu.Unlock()
	if f != [4]float32{0, 0, 50, 60} || hid {
		t.Fatalf("frame %v hidden %v", f, hid)
	}
	if sf.opts.Parent != 1 {
		t.Fatalf("parent %v", sf.opts.Parent)
	}
	if _, err := newEditor(Options{Root: "rel"}, m.make); err == nil {
		t.Fatal("a relative root was taken")
	}
}

// The view's callbacks reach the native view as the host gave them.
func TestViewCallbacksArePassedOn(t *testing.T) {
	m := &fakeMaker{}
	var focus, out, key, press int
	ed, err := newEditor(Options{Root: localRoot(t),
		OnFocus:     func(bool, FocusCause) { focus++ },
		OnFocusOut:  func(bool) { out++ },
		HostKey:     func(KeyPress) bool { key++; return true },
		OnHostPress: func() { press++ },
	}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	o := m.last().opts
	if o.OnFocus == nil || o.OnFocusOut == nil || o.HostKey == nil || o.OnHostPress == nil {
		t.Fatalf("callbacks not passed on: %+v", o)
	}
	o.OnFocus(true, FocusPress)
	o.OnFocusOut(false)
	o.HostKey(KeyPress{Code: 53})
	o.OnHostPress()
	if focus != 1 || out != 1 || key != 1 || press != 1 {
		t.Fatalf("focus %d out %d key %d press %d", focus, out, key, press)
	}
}

func TestExternalChangeLocalIsNoticed(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	if err := os.WriteFile(filepath.Join(r.ed.root, "a.go"), []byte(sample+"// agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.ed.FileChanged("a.go") // a hint; the poll would see it too
	// The text lands in the buffer before the merge that brought it ends,
	// and a flight counts as not clean (State.Dirty is what Close would
	// refuse, embed.go): what the outside change must never do is leave the
	// text unsaved. So: wait for the merge to end with the agent's text in
	// the buffer, and at no moment on the way may the file be Unsaved.
	unsaved := func() bool {
		for _, f := range r.ed.cl.ws.Load().CloseStates() {
			if f.State.Unsaved() {
				return true
			}
		}
		return false
	}
	waitFor(t, "the agent's edit, merged and ended", func() bool {
		if unsaved() {
			t.Fatal("an outside change made the buffer dirty (its text unsaved)")
		}
		return strings.HasSuffix(r.text(), "// agent\n") && !r.ed.State().Dirty
	})
	if unsaved() || r.ed.State().Dirty {
		t.Fatal("an outside change made the buffer dirty")
	}
}

func TestExternalChangeStoreWithoutWatch(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	st.noWatch = true
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	st.set("/mem/ws/a.go", sample+"// agent\n")
	time.Sleep(50 * time.Millisecond)
	if strings.Contains(r.text(), "// agent") {
		t.Fatal("a store that cannot watch was noticed without FileChanged (test is wrong)")
	}
	r.ed.FileChanged("/mem/ws/a.go")
	waitFor(t, "the agent's edit", func() bool { return strings.HasSuffix(r.text(), "// agent\n") })
}

func TestExternalChangeStoreWatch(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	st.set("/mem/ws/a.go", sample+"// agent\n")
	waitFor(t, "the agent's edit", func() bool { return strings.HasSuffix(r.text(), "// agent\n") })
}

func TestCloseIsIdempotentAndStopsCallbacks(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	for i := range 2 { // the second Close finds it closed: nil, nothing more
		if err := r.ed.Close(); err != nil {
			t.Fatalf("Close %d: %v", i+1, err)
		}
	}
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
	if r.sf.closes == 0 {
		t.Fatal("the view was not closed")
	}
	<-r.ed.ev.gone // a callback already under way when Close decided may end after Done (doc.go)
	n := r.h.count()
	if err := r.ed.Open("a.go", Lines{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Open after Close: %v", err)
	}
	if err := r.ed.Send(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Send after Close: %v", err)
	}
	r.ed.Ready()
	r.ed.Focus()
	r.ed.SetFrame(1, 2, 3, 4)
	time.Sleep(50 * time.Millisecond)
	if r.h.count() != n {
		t.Fatal("callbacks after Close")
	}
	if r.ed.Focused() {
		t.Fatal("focused after Close")
	}
}

func TestCloseFromCallback(t *testing.T) {
	m := &fakeMaker{}
	var ed *Editor
	closed := make(chan struct{})
	ed, err := newEditor(Options{Root: localRoot(t), OnEvent: func(ev Event) {
		if ev.Kind == EvOpened {
			closeOK(t, ed)
			close(closed)
		}
	}}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	ed.Attach(1)
	ed.Open("a.go", Lines{})
	select {
	case <-closed:
	case <-time.After(15 * time.Second):
		t.Fatal("no EvOpened")
	}
	select {
	case <-ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close from a callback did not finish")
	}
}

func TestCloseBeforeAnything(t *testing.T) {
	ed, err := newEditor(Options{Root: localRoot(t)}, (&fakeMaker{}).make)
	if err != nil {
		t.Fatal(err)
	}
	closeOK(t, ed)
	<-ed.Done()
	if err := ed.Attach(1); !errors.Is(err, ErrClosed) {
		t.Fatalf("Attach after Close: %v", err)
	}
}

func TestUIIsTheWorkspace(t *testing.T) {
	// embed adds no window of its own: the content is ui.Workspace.
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	var ws *ui.Workspace = r.ed.cl.ws.Load()
	if ws == nil {
		t.Fatal("no workspace")
	}
}

// embed never imports Fyne: hosts on any toolkit can link it, and the main
// module stays free of Fyne. (Gio comes in with the native view, by design.)
func TestNoToolkitImports(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.Contains(p, "fyne") {
			t.Errorf("embed depends on %s", p)
		}
	}
}
