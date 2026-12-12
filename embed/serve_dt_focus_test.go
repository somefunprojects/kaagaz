package embed

import (
	"context"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// orderedFocusSurface wraps fakeSurface so a test can order the asynchronous
// FocusEvent goroutines spawned by Focus and Blur deterministically without
// sleeps or scheduler luck.
type orderedFocusSurface struct {
	*fakeSurface
	gateFocus func(send func())
	gateBlur  func(send func())
}

func (s *orderedFocusSurface) Focus() {
	s.called("Focus")
	s.mu.Lock()
	was := s.focused
	s.focused = true
	s.mu.Unlock()
	if !was {
		send := func() { s.event(port.FocusEvent{Focused: true}) }
		if s.gateFocus != nil {
			go s.gateFocus(send)
		} else {
			go send()
		}
	}
}

func (s *orderedFocusSurface) Blur() {
	s.called("Blur")
	s.mu.Lock()
	was := s.focused
	s.focused = false
	s.mu.Unlock()
	if was {
		send := func() { s.event(port.FocusEvent{Focused: false}) }
		if s.gateBlur != nil {
			go s.gateBlur(send)
		} else {
			go send()
		}
	}
}

func newOrderedFocusRig(t *testing.T, root string, gateFocus, gateBlur func(send func())) *rig {
	t.Helper()
	r := &rig{t: t, h: &host{t: t}, m: &fakeMaker{}}
	o := Options{Root: root, Deliver: r.h.deliver, OnEvent: r.h.onEvent}
	checkHostCallbacks(&o, &r.h.ed)
	mk := func(c port.Client, so surfaceOptions) (surface, error) {
		sf, err := r.m.make(c, so)
		if err != nil {
			return nil, err
		}
		return &orderedFocusSurface{
			fakeSurface: sf.(*fakeSurface),
			gateFocus:   gateFocus,
			gateBlur:    gateBlur,
		}, nil
	}
	ed, err := newEditor(o, mk)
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
		r95Close(ed)
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
		reportLockFaults(t)
	})
	return r
}

func initGitRoot(t *testing.T) string {
	t.Helper()
	root := localRoot(t)
	if git, err := exec.LookPath("git"); err == nil {
		if out, err := testgit.CommandPath(git, root, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
	}
	return root
}

// TestServeDtFocusFixedOrder proves with deterministic channel ordering (no
// sleeps or luck) why TestServeAnswersDt can fail at serve_test.go:77:
//
//  1. Candidate (b), test premise: r.open waits only for EvOpened, while
//     Open's e.Focus() -> fakeSurface.Focus() spawns its FocusEvent{true}
//     delivery asynchronously. Calling Blur() and waiting for !State().Focused
//     passes immediately on the stale initial State{Focused: false} while
//     Open's FocusEvent{true} is still in flight; if Blur's FocusEvent{false}
//     lands before Open's FocusEvent{true}, State().Focused ends up true even
//     though sf.Focused() is false and sf.asked is 0.
//  2. Fixed premise + candidate (c) check: once the test waits for
//     State().Focused == true after r.open before calling Blur(), dt show
//     (ShowFile, tab switch, ShowReview), Reveal, and subsequent frames never
//     call RequestFocus, never focus the surface, and keep State().Focused false.
func TestServeDtFocusFixedOrder(t *testing.T) {
	t.Run("stale_blurred_wait_fails_on_open_focus", func(t *testing.T) {
		openFocusEntered := make(chan struct{})
		releaseOpenFocus := make(chan struct{})
		openFocusDelivered := make(chan struct{})
		blurDelivered := make(chan struct{})
		var enterOnce, delivOnce, blurOnce sync.Once

		root := initGitRoot(t)
		r := newOrderedFocusRig(t, root,
			func(send func()) {
				enterOnce.Do(func() { close(openFocusEntered) })
				<-releaseOpenFocus
				send()
				delivOnce.Do(func() { close(openFocusDelivered) })
			},
			func(send func()) {
				send()
				blurOnce.Do(func() { close(blurDelivered) })
			},
		)
		l := inproc.Listen("dt-focus-order-stale")
		ctx := context.Background()
		if err := r.ed.Serve(ctx, l, ServeOptions{Workspace: "ws-1"}); err != nil {
			t.Fatal(err)
		}

		r.open("a.go", Lines{})
		<-openFocusEntered

		// Open's e.Focus() already ran on the surface, but its FocusEvent{true}
		// is still in flight so State().Focused is still false.
		if !r.sf.Focused() {
			t.Fatal("premise: sf.Focused() false right after r.open")
		}
		if r.ed.State().Focused {
			t.Fatal("premise: State().Focused already true before Open FocusEvent delivered")
		}

		r.ed.Blur()
		<-blurDelivered

		// The original test's wait passes immediately on stale State{Focused: false}
		// even though Open's FocusEvent{true} has not yet landed.
		r.state("blurred", func(s State) bool { return !s.Focused })

		// Open's in-flight FocusEvent{true} now lands after Blur's FocusEvent{false}.
		close(releaseOpenFocus)
		<-openFocusDelivered

		asked := r.sf.asked.Load()
		c2, err := dial(t, l, "ws-1", 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		v, err := c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 3, To: 3}}})
		if err != nil || v.Path != "b.go" {
			t.Fatalf("Show: %+v %v", v, err)
		}
		r.state("b.go shown", func(s State) bool { return s.Path == "b.go" && s.Selection == Lines{3, 3} })
		r.sf.on(func(port.Client, port.Host) {}) // frame after Show

		// Candidate (b) produces the exact serve_test.go:76 failure:
		// sf.Focused() is false and asked is unchanged, yet State().Focused is true.
		if r.sf.Focused() {
			t.Fatalf("unexpected sf.Focused() == true after Blur")
		}
		if got := r.sf.asked.Load(); got != asked {
			t.Fatalf("unexpected RequestFocus delta: got %d, want %d", got, asked)
		}
		if !r.ed.State().Focused {
			t.Fatal("expected stale blurred wait + reordered Open FocusEvent to leave State().Focused true")
		}
	})

	t.Run("wait_focused_before_blur_holds_across_show", func(t *testing.T) {
		openFocusEntered := make(chan struct{})
		releaseOpenFocus := make(chan struct{})
		openFocusDelivered := make(chan struct{})
		blurDelivered := make(chan struct{})
		var enterOnce, delivOnce, blurOnce sync.Once

		root := initGitRoot(t)
		r := newOrderedFocusRig(t, root,
			func(send func()) {
				enterOnce.Do(func() { close(openFocusEntered) })
				<-releaseOpenFocus
				send()
				delivOnce.Do(func() { close(openFocusDelivered) })
			},
			func(send func()) {
				send()
				blurOnce.Do(func() { close(blurDelivered) })
			},
		)
		l := inproc.Listen("dt-focus-order-fixed")
		ctx := context.Background()
		if err := r.ed.Serve(ctx, l, ServeOptions{Workspace: "ws-1"}); err != nil {
			t.Fatal(err)
		}

		r.open("a.go", Lines{})
		<-openFocusEntered
		if r.ed.State().Focused {
			t.Fatal("premise: State().Focused already true before Open FocusEvent delivered")
		}

		// Allow Open's FocusEvent{true} to deliver and wait until State().Focused
		// observes it before calling Blur.
		close(releaseOpenFocus)
		r.state("focused", func(s State) bool { return s.Focused })
		<-openFocusDelivered // the event's send has returned too (State may show it a moment before)

		r.ed.Blur()
		r.state("blurred", func(s State) bool { return !s.Focused })
		<-blurDelivered // the event's send has returned too (State may show it a moment before)

		asked := r.sf.asked.Load()
		c2, err := dial(t, l, "ws-1", 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}

		checkBlurred := func(step string) {
			t.Helper()
			if r.sf.Focused() || r.ed.Focused() || r.ed.State().Focused || r.sf.asked.Load() != asked {
				t.Fatalf("%s took the window's keyboard: sf=%v ed=%v state=%v asked=%d->%d",
					step, r.sf.Focused(), r.ed.Focused(), r.ed.State().Focused, asked, r.sf.asked.Load())
			}
		}

		// 1. Show another file (b.go line 3) + frames after Show.
		v, err := c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 3, To: 3}}})
		if err != nil || v.Path != "b.go" {
			t.Fatalf("Show b.go: %+v %v", v, err)
		}
		r.state("b.go shown", func(s State) bool { return s.Path == "b.go" && s.Selection == Lines{3, 3} })
		r.sf.on(func(port.Client, port.Host) {})
		r.sf.on(func(port.Client, port.Host) {})
		checkBlurred("dt show b.go")

		// 2. Tab switch back to a.go via dt show + frames.
		v, err = c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 2, To: 2}}})
		if err != nil || v.Path != "a.go" {
			t.Fatalf("Show a.go: %+v %v", v, err)
		}
		r.state("a.go shown", func(s State) bool { return s.Path == "a.go" && s.Selection == Lines{2, 2} })
		r.sf.on(func(port.Client, port.Host) {})
		checkBlurred("dt show a.go tab switch")

		// 3. ShowReview + frames.
		if _, err := c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview}); err != nil {
			t.Fatalf("ShowReview: %v", err)
		}
		r.state("review shown", func(s State) bool { return s.Pane == "review" })
		r.sf.on(func(port.Client, port.Host) {})
		checkBlurred("dt show review")

		// 4. Editor.Reveal + frames.
		if err := r.ed.Reveal("a.go", Lines{4, 4}); err != nil {
			t.Fatalf("Reveal: %v", err)
		}
		r.state("a.go revealed", func(s State) bool { return s.Path == "a.go" && s.Selection == Lines{4, 4} })
		r.sf.on(func(port.Client, port.Host) {})
		checkBlurred("Reveal")
	})
}
