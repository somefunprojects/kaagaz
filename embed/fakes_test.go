package embed

import (
	"context"
	"crypto/sha256"
	"github.com/somefunprojects/kaagaz/ui"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func init() { strict.Store(true) }

// ---------------------------------------------------------------- a fake view

// fakeSurface stands for giosurface.View: one UI goroutine that runs the
// client's frames when woken (and on a tick, as a window does), and feeds it
// the events a test sends.
type fakeSurface struct {
	c    port.Client
	opts surfaceOptions
	in   chan func()
	wake chan struct{}
	quit chan struct{}
	done chan struct{}
	once sync.Once

	mu      sync.Mutex
	frame   [4]float32
	hidden  bool
	focused bool
	closes  int
	asked   atomic.Int32 // the view asked for the keyboard (RequestFocus) in a frame

	loopG atomic.Int64  // the UI goroutine's id
	mainG atomic.Uint64 // simulated host main thread's goroutine id (0: none)

	// hook, if set, runs at the start of every surface method, on the
	// caller's goroutine, after the lock check (R101): a test makes the
	// call wait for the UI goroutine as a native call that runs Gio does.
	hook atomic.Pointer[func(method string)]
}

type fakeMaker struct {
	mu   sync.Mutex
	made []*fakeSurface
	// onMake, if set, runs inside make, on Attach's goroutine, once the
	// surface's UI goroutine is running (R101: making the view may run it).
	onMake func(s *fakeSurface)
}

func (m *fakeMaker) make(c port.Client, o surfaceOptions) (surface, error) {
	s := &fakeSurface{c: c, opts: o, in: make(chan func()), wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
	if wk, ok := c.(port.Wakeable); ok {
		wk.SetWake(func() {
			select {
			case s.wake <- struct{}{}:
			default:
			}
		})
	}
	go s.loop()
	m.mu.Lock()
	m.made = append(m.made, s)
	onMake := m.onMake
	m.mu.Unlock()
	checkCallOut(clientEditor(c), "making the view")
	if onMake != nil {
		onMake(s)
	}
	return s, nil
}

// called is the start of every surface method: the R101 lock check, then
// the test's hook.
func (s *fakeSurface) called(method string) {
	checkCallOut(clientEditor(s.c), "surface."+method)
	if h := s.hook.Load(); h != nil {
		(*h)(method)
	}
}

func (m *fakeMaker) last() *fakeSurface {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.made) == 0 {
		return nil
	}
	return m.made[len(m.made)-1]
}

type fakeHost struct {
	clip  string
	asked *atomic.Int32 // RequestFocus calls in frames, if set
}

func (h *fakeHost) Invalidate()             {}
func (h *fakeHost) InvalidateAt(time.Time)  {}
func (h *fakeHost) WriteClipboard(s string) { h.clip = s }
func (h *fakeHost) RequestPaste()           {}
func (h *fakeHost) SetCursor(port.Cursor)   {}
func (h *fakeHost) RequestFocus() {
	if h.asked != nil {
		h.asked.Add(1)
	}
}

func (s *fakeSurface) draw(h *fakeHost) {
	if s.c == nil {
		return
	}
	cv := &testCanvas{}
	s.c.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, cv, testShaper{W: 8})
}

func (s *fakeSurface) loop() {
	s.loopG.Store(goid())
	defer close(s.done)
	h := &fakeHost{asked: &s.asked}
	tick := time.NewTicker(3 * time.Millisecond)
	defer tick.Stop()
	frame := func() { s.draw(h) }
	for {
		select {
		case <-s.quit:
			return
		case fn := <-s.in:
			fn()
		case <-s.wake:
			frame()
		case <-tick.C:
			frame()
		}
	}
}

// on runs fn on the UI goroutine and waits for it.
func (s *fakeSurface) on(fn func(c port.Client, h port.Host)) bool {
	ok := make(chan struct{})
	select {
	case s.in <- func() { fn(s.c, &fakeHost{}); close(ok) }:
		<-ok
		return true
	case <-s.done:
		return false
	}
}

// runFrame runs one frame synchronously on the UI goroutine.
func (s *fakeSurface) runFrame() bool {
	return s.on(func(port.Client, port.Host) {
		s.draw(&fakeHost{asked: &s.asked})
	})
}

func (s *fakeSurface) event(e port.Event) {
	s.on(func(c port.Client, h port.Host) { c.Event(h, e) })
}

// key presses k with m and lets it go, as a person pressing once (the
// held-key rule, ui's heldKeyEvent, needs the key-up a keyboard sends; a
// held key is raw events).
func (s *fakeSurface) key(k port.Key, m port.Mods) { s.stroke(port.KeyEvent{Key: k, Mods: m}) }

func (s *fakeSurface) stroke(e port.Stroke) {
	s.event(e)
	s.event(port.KeyRelease{Key: e.Key, Rune: e.Rune})
}

func (s *fakeSurface) chord(r rune, m port.Mods) {
	s.stroke(port.KeyEvent{Key: port.KeyRune, Rune: r, Mods: m | port.ModCmd})
}

// spec presses the key spelled as the key strip spells it ("ctrl-alt-C").
func (s *fakeSurface) spec(spec string) {
	k, ok := ui.ParseKey(spec)
	if !ok {
		panic("cannot read the key " + spec)
	}
	s.stroke(port.KeyEvent{Key: k.Key, Rune: k.Rune, Mods: k.Mods})
}

// typeText inserts text as committed keyboard text arrives.
func (s *fakeSurface) typeText(text string) {
	s.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		a, b := ti.Selection()
		ti.ReplaceText(min(a, b), max(a, b), text)
	})
}

func (s *fakeSurface) SetFrame(x, y, w, h float32) {
	s.called("SetFrame")
	s.mu.Lock()
	s.frame = [4]float32{x, y, w, h}
	s.mu.Unlock()
}
func (s *fakeSurface) SetHidden(b bool) {
	s.called("SetHidden")
	s.mu.Lock()
	s.hidden = b
	s.mu.Unlock()
}
func (s *fakeSurface) SetScale(float32) { s.called("SetScale") }
func (s *fakeSurface) OnMainThread() bool {
	m := s.mainG.Load()
	return m != 0 && m == uint64(goid())
}
func (s *fakeSurface) setFocus(f bool) {
	s.mu.Lock()
	was := s.focused
	s.focused = f
	s.mu.Unlock()
	if was != f {
		go s.event(port.FocusEvent{Focused: f}) // never block the caller (the contract)
	}
}
func (s *fakeSurface) Focus()   { s.called("Focus"); s.setFocus(true) }
func (s *fakeSurface) Restore() { s.called("Restore"); s.setFocus(true) }
func (s *fakeSurface) Blur()    { s.called("Blur"); s.setFocus(false) }
func (s *fakeSurface) Focused() bool {
	s.called("Focused")
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.focused
}
func (s *fakeSurface) Close() {
	s.called("Close")
	s.mu.Lock()
	s.closes++
	s.mu.Unlock()
	s.once.Do(func() { close(s.quit) })
}
func (s *fakeSurface) Done() <-chan struct{} { return s.done }
func (s *fakeSurface) Err() error            { s.called("Err"); return nil }

// ---------------------------------------------------------------- headless drawing

type testShaper struct{ W float32 }

func (f testShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f testShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	l := &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{})}
	x := float32(0)
	for i, r := range s {
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(utf8.RuneLen(r)), X: x, Adv: f.W})
		x += f.W
	}
	l.Width = x
	return l
}

type testCanvas struct{}

func (*testCanvas) Fill(port.Rect, port.Color)                                {}
func (*testCanvas) FillPath([]port.Point, port.Color)                         {}
func (*testCanvas) Glyphs(*port.ShapedLine, int, int, port.Point, port.Color) {}
func (*testCanvas) PushClip(port.Rect)                                        {}
func (*testCanvas) PushTransform(port.Affine)                                 {}
func (*testCanvas) Pop()                                                      {}

// ---------------------------------------------------------------- a store in memory

// memStore is a filestore.Store over a map: files that are not on this
// machine's disk. noWatch makes Watch refuse (a store that cannot notice).
type memStore struct {
	mu      sync.Mutex
	files   map[string][]byte
	ver     map[string]int64
	n       int64
	noWatch bool
	watch   map[string][]func(filestore.Identity)
}

func newMemStore(files map[string]string) *memStore {
	m := &memStore{files: map[string][]byte{}, ver: map[string]int64{}, watch: map[string][]func(filestore.Identity){}}
	for k, v := range files {
		m.files[k] = []byte(v)
		m.n++
		m.ver[k] = m.n
	}
	return m
}

func (m *memStore) id(name string, hashed bool) filestore.Identity {
	b, ok := m.files[name]
	if !ok {
		return filestore.Identity{}
	}
	id := filestore.Identity{Exists: true, Size: int64(len(b)), ModTime: time.Unix(0, m.ver[name]), Mode: 0o644,
		Kind: filestore.Regular, Ino: uint64(m.ver[name]), Nlink: 1}
	if hashed {
		id.Hash, id.Hashed = sha256.Sum256(b), true
	}
	return id
}

func (m *memStore) Read(_ context.Context, name string) ([]byte, filestore.Identity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]byte(nil), m.files[name]...), m.id(name, true), nil
}

func (m *memStore) Stat(_ context.Context, name string) (filestore.Identity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.id(name, false), nil
}

func (m *memStore) Replace(_ context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, _ filestore.Options) (filestore.Result, error) {
	m.mu.Lock()
	cur, ok := m.files[name]
	if (expect.Absent && ok) || (!expect.Absent && (!ok || sha256.Sum256(cur) != expect.Hash)) {
		now := m.id(name, true)
		m.mu.Unlock()
		return filestore.Result{}, &filestore.ChangedError{Name: name, Now: now}
	}
	if sha256.Sum256(content) != h {
		m.mu.Unlock()
		return filestore.Result{}, &filestore.RefusedError{Name: name, Kind: filestore.ErrContentMismatch}
	}
	m.files[name] = append([]byte(nil), content...)
	m.n++
	m.ver[name] = m.n
	now := m.id(name, true)
	m.mu.Unlock()
	return filestore.Result{Now: now, How: filestore.Renamed, Durable: true}, nil
}

// set changes a file from outside the editor (an agent's edit).
func (m *memStore) set(name, text string) {
	m.mu.Lock()
	m.files[name] = []byte(text)
	m.n++
	m.ver[name] = m.n
	id := m.id(name, false)
	fns := append([]func(filestore.Identity){}, m.watch[name]...)
	m.mu.Unlock()
	for _, fn := range fns {
		go fn(id)
	}
}

func (m *memStore) get(name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return string(m.files[name])
}

func (m *memStore) RemoveLeftovers(context.Context, string) error { return nil }

func (m *memStore) Watch(name string, fn func(filestore.Identity)) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.noWatch {
		return nil, filestore.ErrNoWatch
	}
	m.watch[name] = append(m.watch[name], fn)
	i := len(m.watch[name]) - 1
	return func() {
		m.mu.Lock()
		m.watch[name][i] = func(filestore.Identity) {}
		m.mu.Unlock()
	}, nil
}

// ---------------------------------------------------------------- a fake host

type host struct {
	t      *testing.T
	ed     atomic.Pointer[Editor] // the lock check's (R101), once made
	mu     sync.Mutex
	events []Event
	// deliver
	batches []Batch
	answer  func(n int, b Batch) (Reach, error)
}

func (h *host) onEvent(ev Event) {
	checkCallOut(h.ed.Load(), "OnEvent")
	h.mu.Lock()
	h.events = append(h.events, ev)
	h.mu.Unlock()
}

func (h *host) deliver(_ context.Context, b Batch) (Reach, error) {
	checkCallOut(h.ed.Load(), "Deliver")
	h.mu.Lock()
	h.batches = append(h.batches, b)
	n, ans := len(h.batches), h.answer
	h.mu.Unlock()
	if ans == nil {
		return HandedOver, nil
	}
	return ans(n, b)
}

func (h *host) delivered() []Batch {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Batch(nil), h.batches...)
}

func (h *host) seen(k EventKind) []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Event
	for _, e := range h.events {
		if e.Kind == k {
			out = append(out, e)
		}
	}
	return out
}

func (h *host) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.events)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	waitForUpTo(t, what, 15*time.Second, cond)
}

// waitForUpTo is waitFor with its own hang guard: for a wait whose work
// grows with the machine's load and promises no time.
func waitForUpTo(t *testing.T, what string, guard time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(guard)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
		time.Sleep(3 * time.Millisecond)
	}
}
