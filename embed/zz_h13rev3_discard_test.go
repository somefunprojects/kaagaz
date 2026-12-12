package embed

import (
	"context"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func newH13Rev3Run(t *testing.T) *h13Run {
	t.Helper()
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	return &h13Run{
		t:            t,
		st:           &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir:          t.TempDir(),
		words:        map[string][]string{},
		discarded:    map[string]bool{},
		discardedAt:  map[string]uint64{},
		landed:       map[string]string{},
		unsavedSince: map[string]bool{},
		ghostTook:    map[string]map[string]bool{},
		ghostAsked:   map[string]map[string]bool{},
		rng:          h13Rev3DiscardRNG(),
	}
}

// h13Rev3DiscardRNG returns an rng whose first Intn(4) == 2 (ui.ChooseDiscardAll).
func h13Rev3DiscardRNG() *rand.Rand {
	for seed := int64(1); ; seed++ {
		if rand.New(rand.NewSource(seed)).Intn(4) == 2 {
			return rand.New(rand.NewSource(seed))
		}
	}
}

func h13Rev3ShortInputWait(t *testing.T, d time.Duration) {
	t.Helper()
	prev := inputWait.Swap(int64(d))
	t.Cleanup(func() { inputWait.Store(prev) })
}

type h13Rev3HookStore struct {
	*h13Store
	onRead func(ctx context.Context, name string)
}

func (s *h13Rev3HookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.onRead != nil {
		s.onRead(ctx, name)
	}
	return s.h13Store.Read(ctx, name)
}

type h13Rev3FrameClient struct {
	port.Client
	onFrame func()
}

func (c *h13Rev3FrameClient) Frame(h port.Host, fi port.FrameInfo, cv port.Canvas, sh port.Shaper) {
	c.Client.Frame(h, fi, cv, sh)
	if c.onFrame != nil {
		c.onFrame()
	}
}

// TestZZH13Rev3SaveLandsBeforeDiscardAllCloseRefused shows that when a.go has a
// save in flight that lands after closeR95 takes `before` and before
// ChooseDiscardAll runs, DiscardDocs skips the now-clean a.go (leaving its
// legitimate SaveSaved status intact). When b.go's discard reload triggers
// CloseRefused, HEAD's closeR95 blindly calls discardedBehind("a.go", before, b)
// on a file that was saved and never discarded, setting unsavedSince["a.go"]=true
// so check() false-fails (H) on a correct editor.
func TestZZH13Rev3SaveLandsBeforeDiscardAllCloseRefused(t *testing.T) {
	h13Rev3ShortInputWait(t, 250*time.Millisecond)
	m := newH13Rev3Run(t)
	var bReads atomic.Int32
	var armed atomic.Bool
	m.store = &h13Rev3HookStore{
		h13Store: m.st,
		onRead: func(_ context.Context, name string) {
			if armed.Load() && strings.HasSuffix(name, "/b.go") && bReads.Add(1) == 2 {
				time.Sleep(450 * time.Millisecond)
			}
		},
	}
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutHook = nil
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}
	// a.go has a word in a hung save; b.go has an unsaved word.
	if err := m.step(h13Op{"type", "a.go"}); err != nil {
		t.Fatalf("type a.go: %v", err)
	}
	if err := m.step(h13Op{"hang", "a.go"}); err != nil {
		t.Fatalf("hang a.go: %v", err)
	}
	if err := m.step(h13Op{"save", "a.go"}); err != nil {
		t.Fatalf("save a.go: %v", err)
	}
	for end := time.Now().Add(2 * time.Second); m.st.now.Load() == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if m.st.now.Load() == 0 {
		t.Fatal("setup: a.go save did not hang")
	}
	if err := m.step(h13Op{"type", "b.go"}); err != nil {
		t.Fatalf("type b.go: %v", err)
	}

	// Once RequestClose opens the modal (so `before` already holds a.go),
	// release a.go's save so a.go saves cleanly before ChooseDiscardAll runs.
	var released atomic.Bool
	var origClient port.Client
	m.sf.on(func(c port.Client, _ port.Host) {
		origClient = c
		m.sf.c = &h13Rev3FrameClient{
			Client: origClient,
			onFrame: func() {
				ws := m.ed.cl.ws.Load()
				if ws == nil || !ws.CloseModalOpen() || !released.CompareAndSwap(false, true) {
					return
				}
				m.sf.c = origClient
				m.st.release()
				for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
					if d := ws.DocumentOf("a.go"); d != nil && d.CloseState().Kept == view.KeptClean && !d.Busy() {
						break
					}
					time.Sleep(time.Millisecond)
				}
			},
		}
	})
	defer m.sf.on(func(port.Client, port.Host) { m.sf.c = origClient })

	armed.Store(true)
	var looks atomic.Int32
	shutHook = func() {
		if looks.Add(1) != 1 {
			return
		}
		for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			loaded := false
			for _, f := range m.ed.cl.ws.Load().CloseStates() {
				loaded = loaded || f.Path == "b.go" && f.State.Kept != view.KeptDiscarded
			}
			if loaded {
				break
			}
		}
		m.sf.event(port.FocusEvent{Focused: true})
	}
	m.rng = h13Rev3DiscardRNG()
	if err := m.step(h13Op{"close", "b.go"}); err != nil {
		t.Fatalf("correct editor failed step(close) after a.go saved before ChooseDiscardAll: %v", err)
	}
}

// TestZZH13Rev3GhostAfterDiscardAllCloseRefusedFailsBufferEqualsDisk shows that
// "buffer equals disk" in closeR95's CloseRefused branch fails on a correct
// editor when the retired hung save lands on disk as a ghost (R106 residual):
// R106 (ii) forbids auto-loading a retired save's ghost bytes into the buffer,
// so the editor rightly keeps the reloaded disk text and asks ghostWhy while
// disk holds the ghost.
func TestZZH13Rev3GhostAfterDiscardAllCloseRefusedFailsBufferEqualsDisk(t *testing.T) {
	h13Rev3ShortInputWait(t, 250*time.Millisecond)
	m := newH13Rev3Run(t)
	var aReads atomic.Int32
	var armed atomic.Bool
	m.store = &h13Rev3HookStore{
		h13Store: m.st,
		onRead: func(_ context.Context, name string) {
			if armed.Load() && strings.HasSuffix(name, "/a.go") && aReads.Add(1) == 2 {
				// Release the retired hung save so its ghost bytes land on disk
				// before the follow-up look finishes, and slow the look past inputWait.
				m.st.release()
				time.Sleep(450 * time.Millisecond)
			}
		},
	}
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutHook = nil
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}
	if err := m.step(h13Op{"type", "a.go"}); err != nil {
		t.Fatalf("type a.go: %v", err)
	}
	if err := m.step(h13Op{"hang", "a.go"}); err != nil {
		t.Fatalf("hang a.go: %v", err)
	}
	if err := m.step(h13Op{"save", "a.go"}); err != nil {
		t.Fatalf("save a.go: %v", err)
	}
	for end := time.Now().Add(2 * time.Second); m.st.now.Load() == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if m.st.now.Load() == 0 {
		t.Fatal("setup: a.go save did not hang")
	}

	armed.Store(true)
	var looks atomic.Int32
	shutHook = func() {
		if looks.Add(1) != 1 {
			return
		}
		for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			loaded := false
			for _, f := range m.ed.cl.ws.Load().CloseStates() {
				loaded = loaded || f.Path == "a.go" && f.State.Kept != view.KeptDiscarded
			}
			if loaded {
				break
			}
		}
		m.sf.event(port.FocusEvent{Focused: true})
	}
	m.rng = h13Rev3DiscardRNG()
	if err := m.step(h13Op{"close", "a.go"}); err != nil {
		t.Fatalf("correct editor obeying R106 ghost refusal failed closeR95 buffer==disk assertion: %v", err)
	}
}

// TestZZH13Rev3EditAfterModalCloseRefusedFailsCleanAndNotDirty shows that
// "buffer equals disk, nothing Dirty" in closeR95's CloseRefused branch fails
// on a correct editor when the person types a new edit after Discard all closed
// the modal and before decideAs shuts the gate: decideAs rightly refuses the
// close with ErrUnsaved -> CloseRefused, and the buffer holds the new edit.
func TestZZH13Rev3EditAfterModalCloseRefusedFailsCleanAndNotDirty(t *testing.T) {
	m := newH13Rev3Run(t)
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutHook = nil
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}
	if err := m.step(h13Op{"type", "a.go"}); err != nil {
		t.Fatalf("type a.go: %v", err)
	}

	var typed atomic.Bool
	shutHook = func() {
		if typed.CompareAndSwap(false, true) {
			m.sf.typeText("// new edit after discard\n")
		}
	}
	m.rng = h13Rev3DiscardRNG()
	if err := m.step(h13Op{"close", "a.go"}); err != nil {
		t.Fatalf("correct editor keeping edit typed after modal closed failed closeR95: %v", err)
	}
}

// TestZZH13Rev3OracleMissesNonSeed117CloseRefusedAfterDiscardAll shows that
// HEAD weakens the h13 oracle compared to editor: when a Discard all close
// fails to close and returns CloseRefused for a reason unrelated to seed 117
// (here, a.go has no hung save and no slow discard reload; the close gate is
// held past inputWait so decideAs returns plain ErrInputStuck), editor caught
// it as (A) while HEAD drops before without checking o.Why and passes green.
func TestZZH13Rev3OracleMissesNonSeed117CloseRefusedAfterDiscardAll(t *testing.T) {
	h13Rev3ShortInputWait(t, 200*time.Millisecond)
	m := newH13Rev3Run(t)
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutHook = nil
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}
	if err := m.step(h13Op{"type", "a.go"}); err != nil {
		t.Fatalf("type a.go: %v", err)
	}
	var mu sync.Mutex
	var told []CloseOutcome
	was := m.ed.opts.OnCloseOutcome
	m.ed.opts.OnCloseOutcome = func(o CloseOutcome) {
		mu.Lock()
		told = append(told, o)
		mu.Unlock()
		was(o)
	}

	var held atomic.Bool
	leftGate := make(chan struct{})
	shutHook = func() {
		if held.CompareAndSwap(false, true) && m.ed.cl.enter() {
			go func() {
				defer close(leftGate)
				time.Sleep(350 * time.Millisecond)
				m.ed.cl.leave()
			}()
		}
	}
	defer func() {
		if held.Load() {
			<-leftGate
		}
	}()
	m.rng = h13Rev3DiscardRNG()
	err := m.step(h13Op{"close", "a.go"})
	mu.Lock()
	got := append([]CloseOutcome(nil), told...)
	mu.Unlock()
	refused := false
	for _, o := range got {
		if o.Kind == CloseRefused {
			refused = true
		}
	}
	if !refused {
		t.Fatalf("setup: expected CloseRefused, got %+v (err=%v)", got, err)
	}
	if err == nil {
		t.Fatalf("h13 oracle at HEAD passed green on CloseRefused unrelated to seed 117 (%+v); editor failed (A)", got)
	}
}

// TestZZH13Rev3RecloseWhileSlowReadStillRunningRefusesAgain shows that
// TestZZH13S117RecloseAfterRefusal only passes because step 588's m.settle()
// already waited out the remaining 500ms of the 2.5s slow read, slow.armed was
// cleared, and the second closeR95 took the plain Editor.Close() fast path.
// Re-closing immediately via RequestClose while the discard reload's look is
// still slow refuses again with CloseRefused.
func TestZZH13Rev3RecloseWhileSlowReadStillRunningRefusesAgain(t *testing.T) {
	h13Rev3ShortInputWait(t, 200*time.Millisecond)
	m := newH13Rev3Run(t)
	releaseRead := make(chan struct{})
	var aReads atomic.Int32
	var armed atomic.Bool
	m.store = &h13Rev3HookStore{
		h13Store: m.st,
		onRead: func(_ context.Context, name string) {
			if armed.Load() && strings.HasSuffix(name, "/a.go") && aReads.Add(1) == 2 {
				<-releaseRead
			}
		},
	}
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutHook = nil
		close(releaseRead)
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}
	if err := m.step(h13Op{"type", "a.go"}); err != nil {
		t.Fatalf("type a.go: %v", err)
	}
	if err := m.step(h13Op{"hang", "a.go"}); err != nil {
		t.Fatalf("hang a.go: %v", err)
	}
	if err := m.step(h13Op{"save", "a.go"}); err != nil {
		t.Fatalf("save a.go: %v", err)
	}
	for end := time.Now().Add(2 * time.Second); m.st.now.Load() == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if m.st.now.Load() == 0 {
		t.Fatal("setup: a.go save did not hang")
	}

	armed.Store(true)
	var looks atomic.Int32
	shutHook = func() {
		if looks.Add(1) != 1 {
			return
		}
		for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			loaded := false
			for _, f := range m.ed.cl.ws.Load().CloseStates() {
				loaded = loaded || f.Path == "a.go" && f.State.Kept != view.KeptDiscarded
			}
			if loaded {
				break
			}
		}
		m.sf.event(port.FocusEvent{Focused: true})
	}

	// First RequestClose + Discard all -> refused while waiting on a.go's own discard look.
	m.ed.RequestClose()
	if !m.waitModal(true) {
		t.Fatal("setup: first RequestClose did not open modal")
	}
	m.onWS(func(ws *ui.Workspace, _ port.Host) { ws.TestAnswerCloseModal(ui.ChooseDiscardAll) })
	select {
	case o1 := <-m.outcomes:
		if o1.Kind != CloseRefused {
			t.Fatalf("setup: expected first close to be CloseRefused, got %+v", o1)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("setup: timed out waiting for first close outcome")
	}

	// Close again immediately via RequestClose (no settle, read still running).
	m.ed.RequestClose()
	select {
	case o2 := <-m.outcomes:
		if o2.Kind != Closed {
			t.Fatalf("closing again via RequestClose after refusal did not close: %+v", o2)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for second RequestClose outcome")
	}
}
