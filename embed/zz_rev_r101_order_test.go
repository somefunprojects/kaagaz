package embed

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// Reviewer (R101): the order promise across the window R101 opened
// in Attach (the view is made with no lock held, and calls made meanwhile
// are replayed from state afterwards).

// r101Wish is the view's Focus wish after calls, by giosurface.View's
// rules: Focus and Restore make it, Blur and SetHidden(true) drop it
// ("hiding it ... drops a Focus not yet applied"); a wish kept while
// hidden is applied when the view is shown.
func r101Wish(calls []string) bool {
	wish := false
	for _, c := range calls {
		switch c {
		case "Focus", "Restore":
			wish = true
		case "Blur", "SetHidden(true)":
			wish = false
		}
	}
	return wish
}

// TestZZRevR101FocusThenHideWhileAttaching: the host asks Focus and then
// SetHidden(true) while Attach is making the view (the pane is hidden
// right after it was focused, as a tab switch does). In the order asked
// the hide drops the Focus; the view must not be left wanting the
// keyboard, which it would take the moment the pane is shown again.
func TestZZRevR101FocusThenHideWhileAttaching(t *testing.T) {
	h := &host{t: t}
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t), OnEvent: h.onEvent, Deliver: h.deliver}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	h.ed.Store(ed)
	t.Cleanup(func() {
		ed.CloseDiscard()
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
	})
	ed.SetFrame(10, 20, 300, 200)
	var mu sync.Mutex
	var got []string
	m.mu.Lock()
	m.onMake = func(s *fakeSurface) {
		hook := func(method string) {
			if goid() == s.loopG.Load() || method == "Focused" || method == "Err" {
				return
			}
			mu.Lock()
			got = append(got, method)
			mu.Unlock()
		}
		s.hook.Store(&hook)
		// The host, on another goroutine, while the view is being made
		// (Attach holds no lock now).
		done := make(chan struct{})
		go func() {
			defer close(done)
			ed.Focus()
			ed.SetHidden(true)
		}()
		<-done
	}
	m.mu.Unlock()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	calls := append([]string(nil), got...)
	mu.Unlock()
	// SetHidden's argument as the view received it (one SetHidden reaches
	// the view here: the hook sees no arguments).
	sf := m.last()
	sf.mu.Lock()
	hidden := sf.hidden
	sf.mu.Unlock()
	for i, c := range calls {
		if c == "SetHidden" {
			if hidden {
				calls[i] = "SetHidden(true)"
			} else {
				calls[i] = "SetHidden(false)"
			}
		}
	}
	asked := []string{"Focus", "SetHidden(true)"}
	if r101Wish(calls) != r101Wish(asked) {
		t.Errorf("asked %v while Attach made the view; the view received %v: it is left wanting the keyboard (%v), which the order asked does not (%v), and takes it when shown",
			strings.Join(asked, " "), strings.Join(calls, " "), r101Wish(calls), r101Wish(asked))
	}
}

// TestZZRevR101CloseNotStrandedByAPanickingCall: while one caller is
// inside a view call, another goroutine's Close is queued behind it. If
// that call panics (the caller recovers: a host that guards its UI
// thread), the queued Close must still reach the view: no caller is left
// to make it (toSurface takes nothing once Close began), so the view
// would stay in the window, drawing, after Done.
func TestZZRevR101CloseNotStrandedByAPanickingCall(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), CloseWait: 300 * time.Millisecond})
	r.open("a.go", Lines{})
	inside, closed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	hook := func(m string) {
		if goid() == r.sf.loopG.Load() || m != "Blur" {
			return
		}
		once.Do(func() {
			close(inside)
			<-closed
			panic("r101: the view's Blur panicked")
		})
	}
	r.sf.hook.Store(&hook)
	blurred := make(chan any, 1)
	go func() {
		defer func() { blurred <- recover() }()
		r.ed.Blur()
	}()
	<-inside
	go func() {
		r.ed.CloseDiscard()
		close(closed)
	}()
	if p := <-blurred; p == nil {
		t.Fatal("the hook's panic did not reach the caller")
	}
	r.sf.unpark()
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
	select {
	case <-r.sf.Done():
	case <-time.After(2 * time.Second):
		r.sf.mu.Lock()
		n := r.sf.closes
		r.sf.mu.Unlock()
		t.Errorf("Done, and the view was closed %d times: the Close queued behind the panicking Blur was never made", n)
		r.sf.Close() // let the rig's cleanup end
	}
}

// TestZZRevR101FocusThenHideBeforeAttach: the same order asked before
// Attach (the pane focused, then hidden, before its window had a native
// handle): Attach's replay applies the hide first and the Focus after it.
// The class of the case above; this one predates R101.
func TestZZRevR101FocusThenHideBeforeAttach(t *testing.T) {
	h := &host{t: t}
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t), OnEvent: h.onEvent, Deliver: h.deliver}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	h.ed.Store(ed)
	t.Cleanup(func() {
		ed.CloseDiscard()
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
	})
	ed.SetFrame(10, 20, 300, 200)
	ed.Focus()
	ed.SetHidden(true)
	var mu sync.Mutex
	var got []string
	m.mu.Lock()
	m.onMake = func(s *fakeSurface) {
		hook := func(method string) {
			if goid() == s.loopG.Load() || method == "Focused" || method == "Err" {
				return
			}
			if method == "SetHidden" {
				method = "SetHidden(true)" // the only SetHidden asked
			}
			mu.Lock()
			got = append(got, method)
			mu.Unlock()
		}
		s.hook.Store(&hook)
	}
	m.mu.Unlock()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	calls := append([]string(nil), got...)
	mu.Unlock()
	asked := []string{"Focus", "SetHidden(true)"}
	if r101Wish(calls) != r101Wish(asked) {
		t.Errorf("asked %v before Attach; the view received %v: it is left wanting the keyboard, which the order asked does not",
			strings.Join(asked, " "), strings.Join(calls, " "))
	}
}
