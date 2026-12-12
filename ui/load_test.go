package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// A file not open yet is read off the UI goroutine (workspace.go, "loading
// files"). Each test here is on the UI goroutine as the window is: the
// test goroutine runs the frames and events, and a store's Read that does
// not come back must not stop them.

// gateStore is a store whose Read of a gated file waits until the gate is
// opened (or the read's context ends, unless deaf), and counts reads.
type gateStore struct {
	filestore.Store
	mu      sync.Mutex
	gates   map[string]chan struct{}
	fail    map[string]error
	reads   map[string]int
	ended   map[string]int
	deaf    bool // ignores ctx, as a hung disk does
	entered chan string
}

func newGateStore(s filestore.Store) *gateStore {
	return &gateStore{Store: s, gates: map[string]chan struct{}{}, fail: map[string]error{}, reads: map[string]int{}, ended: map[string]int{}, entered: make(chan string, 16)}
}

func (g *gateStore) gate(name string) chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := make(chan struct{})
	g.gates[name] = c
	return c
}

func (g *gateStore) count(name string) (reads, ended int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reads[name], g.ended[name]
}

func (g *gateStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	g.mu.Lock()
	fail := g.fail[name]
	g.mu.Unlock()
	if errors.Is(fail, os.ErrNotExist) {
		return filestore.Identity{}, nil
	}
	return g.Store.Stat(ctx, name)
}

func (g *gateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	g.mu.Lock()
	g.reads[name]++
	gate, fail, deaf := g.gates[name], g.fail[name], g.deaf
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.ended[name]++
		g.mu.Unlock()
	}()
	select {
	case g.entered <- name:
	default:
	}
	if gate != nil {
		if deaf {
			<-gate
		} else {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, filestore.Identity{}, ctx.Err()
			}
		}
	}
	if fail != nil {
		return nil, filestore.Identity{}, fail
	}
	return g.Store.Read(ctx, name)
}

// gatedWorkspace is a workspace over files in memory behind a gateStore,
// at a real directory that has the same files (control requests resolve
// references on the local disk).
func gatedWorkspace(t *testing.T, files map[string]string) (*Workspace, *gateStore, *surface) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newMemStore(map[string]string{})
	m.noWatch = true
	for k, v := range files {
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
		m.set(p, v)
	}
	g := newGateStore(m)
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: g, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, g, newSurface(t, w)
}

func (g *gateStore) waitEntered(t *testing.T, name string) {
	t.Helper()
	for end := time.After(5 * time.Second); ; {
		select {
		case n := <-g.entered:
			if n == name {
				return
			}
		case <-end:
			t.Fatalf("the read of %s never started", name)
		}
	}
}

// load reads path as a host off the UI goroutine does (embed, control):
// Load on another goroutine, frames meanwhile.
func (s *surface) load(path string) {
	s.t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.w.Load(context.Background(), path) }()
	if err := s.pumpUntil(done); err != nil {
		s.t.Fatal(err)
	}
}

// pumpUntil draws frames until done yields.
func (s *surface) pumpUntil(done <-chan error) error {
	s.t.Helper()
	for end := time.Now().Add(10 * time.Second); ; {
		select {
		case err := <-done:
			s.frame()
			return err
		default:
		}
		if time.Now().After(end) {
			s.t.Fatal("the call off the UI goroutine never returned")
		}
		s.frame()
		time.Sleep(time.Millisecond)
	}
}

// landed draws frames until no file is being read or waited for.
func (s *surface) landed() {
	s.t.Helper()
	s.until("the reads to land", func() bool { return !s.w.Loading() })
}

// inTime fails the test if fn does not return in time: a call that blocks
// the UI goroutine on a read.
func inTime(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s blocked on the read", what)
	}
}

func lsel(w *Workspace) (int, int) {
	r := w.FileEditor().Selections().Main()
	return r.From(), r.To()
}

func TestLoadSlowReadKeepsTheWindowRunning(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "one\ntwo\nthree\n"})
	gate := g.gate(w.cfg.Root + "/b.go")
	inTime(t, "Open", func() {
		if err := w.Open(s.h, "b.go", &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Error(err)
		}
	})
	g.waitEntered(t, w.cfg.Root+"/b.go")
	if f := w.Summary().File; f != "a.go" || !strings.Contains(w.Message(), "opening b.go") || !w.Busy() {
		t.Fatalf("while b.go is read: shown %q, message %q, busy %v", f, w.Message(), w.Busy())
	}
	// the window paints and takes keys meanwhile; they go to the file shown
	d := s.driver()
	for range 10 {
		inTime(t, "a frame", s.frame)
		inTime(t, "a key", func() { d.Type("x") })
	}
	if got := w.Text(); got != "xxxxxxxxxxpackage a\n" || w.Summary().File != "a.go" {
		t.Fatalf("typed while b.go loads: %q in %s", got, w.Summary().File)
	}
	close(gate)
	s.landed()
	// R96 changes the outcome: the person typed in a.go after the open was
	// asked, so b.go lands as a tab with its "ready" line, a.go kept; the
	// ready key shows it with its lines
	if f := w.Summary().File; f != "a.go" || !strings.Contains(w.Message(), "b.go ready") {
		t.Fatalf("after the read: shown %q, said %q; want a.go kept, b.go ready", f, w.Message())
	}
	s.key("ctrl-alt-shift-O")
	if f := w.Summary().File; f != "b.go" || w.Text() != "one\ntwo\nthree\n" || w.Focus() != "file" {
		t.Fatalf("after the read: shown %q, text %q, focus %s", f, w.Text(), w.Focus())
	}
	if a, b := lsel(w); a != 4 || b != 7 {
		t.Fatalf("selection %d-%d, want line 2 (4-7): the jump lands after the read", a, b)
	}
	if strings.Contains(w.Message(), "opening") {
		t.Fatalf("message %q after the read", w.Message())
	}
	if !w.FileEditor().Focused() {
		t.Fatal("the file shown does not have the keys")
	}
}

func TestLoadTwoRequestsAreOneRead(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
	name := w.cfg.Root + "/b.go"
	gate := g.gate(name)
	w.Open(s.h, "b.go", nil)
	g.waitEntered(t, name)
	w.Open(s.h, "b.go", &wire.LineRange{From: 1, To: 1}) // again: joins, and is the one waited for
	loads := make(chan error, 2)
	for range 2 {
		go func() { loads <- w.Load(context.Background(), "b.go") }()
	}
	for range 5 {
		s.frame()
		time.Sleep(2 * time.Millisecond)
	}
	close(gate)
	for range 2 {
		if err := s.pumpUntil(loads); err != nil {
			t.Fatal(err)
		}
	}
	s.landed()
	if r, _ := g.count(name); r != 1 {
		t.Fatalf("%d reads of b.go for four requests, want 1", r)
	}
	if f := w.Summary().File; f != "b.go" || len(w.tabs) != 2 {
		t.Fatalf("shown %q, %d tabs", f, len(w.tabs))
	}
	if a, b := lsel(w); a != 0 || b != 3 {
		t.Fatalf("selection %d-%d: the later request's lines (1) were not the ones selected", a, b)
	}
}

// A newer open shows its file over an older one still reading: the older
// is superseded (never shown), but its read goes on and its file becomes a
// tab at its own place when it lands. Changed (be-flake, R82 "order
// fixed"): before tabs the superseded read was cancelled and installed
// nothing, so concurrent host opens lost tabs or not by timing. Close
// still ends such a read (TestLoadCloseWhileReading); esc cancels a pending
// one (TestTabsArrivalOpenRacingCloseAndEsc).
func TestLoadNewerOpenSupersedesKeepsTheTab(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n", "d.go": "ddd\n"})
	name := w.cfg.Root + "/b.go"
	gate := g.gate(name)
	w.Open(s.h, "b.go", nil)
	g.waitEntered(t, name)
	w.Open(s.h, "c.go", nil)
	s.until("c.go shown", func() bool { return w.Summary().File == "c.go" })
	if _, ok := w.tabs["b.go"]; ok {
		t.Fatal("b.go installed before its read ended")
	}
	if _, e := g.count(name); e != 0 {
		t.Fatal("the superseded read was cancelled")
	}
	close(gate)
	s.landed()
	waitLoaders(t, w)
	if f, got := w.Summary().File, stripNames(w); f != "c.go" || got != "a.go b.go c.go" {
		t.Fatalf("shown %q, tabs %q; want c.go shown (asked for last), b.go a tab at its place", f, got)
	}
	// a file shown by other means meanwhile supersedes too, and the same holds
	dname := w.cfg.Root + "/d.go"
	gd := g.gate(dname)
	w.Open(s.h, "d.go", nil)
	g.waitEntered(t, dname)
	w.Open(s.h, "a.go", nil) // open already: shown now
	close(gd)
	s.landed()
	waitLoaders(t, w)
	if f, got := w.Summary().File, stripNames(w); f != "a.go" || got != "a.go b.go c.go d.go" {
		t.Fatalf("shown %q, tabs %q; want a.go shown, d.go a tab", f, got)
	}
}

func waitLoaders(t *testing.T, w *Workspace) {
	t.Helper()
	inTime(t, "the read goroutines' end", w.loaders.Wait)
}

func TestLoadCloseWhileReading(t *testing.T) {
	for _, deaf := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancellable", true: "deaf store"}[deaf], func(t *testing.T) {
			w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
			g.deaf = deaf
			name := w.cfg.Root + "/b.go"
			gate := g.gate(name)
			w.Open(s.h, "b.go", nil)
			loaded := make(chan error, 1)
			go func() { loaded <- w.Load(context.Background(), "b.go") }()
			g.waitEntered(t, name)
			// The read started for Open; Close must come after Load joined
			// it too (else Load may start after Close and fail at once).
			s.until("Load to join the read", func() bool {
				w.mu.Lock()
				defer w.mu.Unlock()
				f := w.flights["b.go"]
				return f != nil && f.want == 2
			})
			s.frame()
			inTime(t, "Close", w.Close)
			if deaf {
				select {
				case err := <-loaded:
					t.Fatalf("Load returned %v before the deaf read ended", err)
				case <-time.After(20 * time.Millisecond):
				}
				close(gate)
			}
			select {
			case err := <-loaded:
				if err == nil {
					t.Fatal("Load of a file whose read Close stopped returned no error")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Load never returned after Close")
			}
			waitLoaders(t, w) // no goroutine left behind
			if _, ok := w.tabs["b.go"]; ok || w.names["b.go"] != nil {
				t.Fatal("a read that ended after Close installed a tab")
			}
			if !deaf {
				close(gate)
			}
			if err := w.Load(context.Background(), "b.go"); err == nil {
				t.Fatal("Load after Close started a read")
			}
		})
	}
}

func TestLoadErrorsAreSaid(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	g.mu.Lock()
	g.fail[w.cfg.Root+"/c.go"] = errors.New("disk on fire")
	g.mu.Unlock()
	if err := w.Open(s.h, "c.go", nil); err != nil {
		t.Fatalf("Open returned %v before the read", err)
	}
	s.landed()
	if m := w.Message(); !strings.Contains(m, "Failed to open c.go") || !strings.Contains(m, "disk on fire") || w.Summary().File != "a.go" {
		t.Fatalf("message %q, shown %s", m, w.Summary().File)
	}
	done := make(chan error, 1)
	go func() { done <- w.Load(context.Background(), "c.go") }()
	if err := s.pumpUntil(done); err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("Load: %v", err)
	}
	if err := w.Open(s.h, "../outside.go", nil); err == nil {
		t.Fatal("a path outside the workspace opened")
	}
	ctl := NewControl(w, wire.NewHub(nil))
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	if err := s.pumpUntil(sh); err == nil || !strings.Contains(err.Error(), "could not be opened") || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("control show: %v", err)
	}
}

// Control requests read on their own goroutine; the UI goroutine only
// shows the tab.
func TestLoadControlShowAndCommentReadOffTheUIGoroutine(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "one\ntwo\nthree\n", "c.go": "x\ny\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	name := w.cfg.Root + "/b.go"
	gate := g.gate(name)
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 3, To: 3}}})
		sh <- err
	}()
	g.waitEntered(t, name)
	for range 10 {
		inTime(t, "a frame", s.frame)
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-sh:
		t.Fatalf("show returned (%v) before the read", err)
	default:
	}
	if w.Summary().File != "a.go" {
		t.Fatal("the pane changed before the read")
	}
	close(gate)
	if err := s.pumpUntil(sh); err != nil {
		t.Fatal(err)
	}
	if f := w.Summary().File; f != "b.go" {
		t.Fatalf("shown %q", f)
	}
	if a, b := lsel(w); a != 8 || b != 13 {
		t.Fatalf("selection %d-%d, want line 3 (8-13)", a, b)
	}
	name = w.cfg.Root + "/c.go"
	gate = g.gate(name)
	cm := make(chan error, 1)
	go func() {
		_, err := ctl.Comment(context.Background(), wire.CommentRequest{Ref: wire.Ref{Path: "c.go", Lines: &wire.LineRange{From: 2, To: 2}}, Body: "why y"})
		cm <- err
	}()
	g.waitEntered(t, name)
	inTime(t, "a frame", s.frame)
	close(gate)
	if err := s.pumpUntil(cm); err != nil {
		t.Fatal(err)
	}
	if n := w.Summary().Drafts; n != 1 {
		t.Fatalf("%d drafts after the comment request", n)
	}
	if r, _ := g.count(name); r != 1 {
		t.Fatalf("%d reads of c.go", r)
	}
}

// The code view's excerpts of a file not open: read off the UI goroutine,
// "loading…" meanwhile, the composite built again when the read lands.
func TestLoadCodeViewBuildsAgainWhenTheFileLands(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	w := l.W
	g := newGateStore(w.cfg.Store)
	w.cfg.Store = g // before any frame: nothing reads it yet
	s := newSurface(t, w)
	s.settle()
	notes := filepath.Join(w.cfg.Root, filepath.FromSlash(demoagent.Notes))
	gate := g.gate(notes)
	if err := os.WriteFile(notes, []byte("# Notes from the agent\nmore notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
	// Changed (plain text retired): the code view is always on, so its read
	// of the notes starts in these frames and, gated, keeps Busy() true;
	// wait on the review's own load
	s.until("an item for the notes", func() bool { return !w.rv.loading && w.Summary().Total >= 1 })
	inTime(t, "a frame", s.frame)
	g.waitEntered(t, notes)
	for range 5 {
		inTime(t, "a frame", s.frame)
	}
	if dump := w.CodeDump(); !strings.Contains(dump, "loading") {
		t.Fatalf("while the notes are read the code view shows:\n%s", dump)
	}
	close(gate)
	s.landed()
	s.settle()
	if _, ok := w.tabs[demoagent.Notes]; !ok {
		t.Fatal("the notes were not opened for the code view")
	}
	if dump := w.CodeDump(); strings.Contains(dump, "loading") || !strings.Contains(dump, "more notes") {
		t.Fatalf("after the read the code view shows:\n%s", dump)
	}
	if r, _ := g.count(notes); r != 1 {
		t.Fatalf("%d reads of the notes", r)
	}
}
