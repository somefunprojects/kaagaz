package ui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func emptySurface(t *testing.T, edit func(*Config)) (*Workspace, *surface) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir()) // on disk: the root's list is read from it
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"a.go": "package a\n", "b/c.go": "package b\n"}
	mem := map[string]string{}
	for _, d := range []string{".git", "b"} {
		if err := os.Mkdir(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(top, k), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
		mem[filepath.Join(top, k)] = v
	}
	w := emptyWorkspace(t, nil, func(c *Config) {
		m := newMemStore(mem)
		m.noWatch = true
		c.Root, c.Store = top, m
		if edit != nil {
			edit(c)
		}
	})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b/c.go"}, nil })
	s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{keep: true}, size: port.Point{X: 1100, Y: 900}, sidesOff: true}
	s.settle()
	return w, s
}

// onePane is embed's default layout: one side at a time.
func onePane(c *Config) { c.Layout = LayoutFile }

// pressHead presses piece p of the placeholder side's header.
func (s *surface) pressHead(p view.Piece) {
	r := s.w.lay.head[paneLeft]
	s.click(port.Point{X: r.Min.X + p.X + p.W/2, Y: r.Min.Y + r.Dy()/2}, 1)
	s.settle()
}

// Promises 1 and 3: the root is the one crumb, the list has its rows with
// the live keys, and a press on the root drops the root's files.
func TestEmptyStateRootCrumbAndList(t *testing.T) {
	w, s := emptySurface(t, onePane) // the cap shows while the review is not on screen
	l := w.lay.fileHeads[paneLeft]
	if l.Name.Text != filepath.Base(w.crumbRoot) || l.Button.Text != "Review" || l.Help.W == 0 {
		t.Fatalf("header: name %q, button %q, help %v", l.Name.Text, l.Button.Text, l.Help.W)
	}
	for _, want := range []string{"Open File", "Search in Files", "Review Changes", "Go to Definition", w.keyHint(CmdQuickOpen), w.keyHint(CmdSearch), "kgz open FILE · kgz tour FILE"} {
		if !s.shows(want) {
			t.Fatalf("empty state lacks %q: %q", want, s.c.texts)
		}
	}
	s.pressHead(l.Name)
	if !w.dropdown.open() || w.dropdown.dir != w.crumbRoot {
		t.Fatalf("root crumb press: dropdown %+v", w.dropdown)
	}
	if !slices.ContainsFunc(w.dropdown.rows, func(r dirRow) bool { return r.name == "a.go" }) {
		t.Fatalf("root list lacks a.go: %+v", w.dropdown.rows)
	}
	s.press(port.KeyEscape, 0)
	s.settle()
	if w.dropdown.open() || w.HasFile() {
		t.Fatal("esc left the list open, or a file opened")
	}
	// typing on the placeholder still edits nothing
	s.typ("nothing")
	s.press(port.KeyEnter, 0)
	s.settle()
	if txt := w.noFile.file.doc.Buf.Snapshot().Text().String(); txt != "" || w.HasFile() {
		t.Fatalf("placeholder took %q", txt)
	}
}

// Promise 2: the Review button does what the review key does.
func TestEmptyStateReviewButton(t *testing.T) {
	w, s := emptySurface(t, onePane) // the cap shows while the review is not on screen
	s.pressHead(w.lay.fileHeads[paneLeft].Button)
	v := w.reviewTab()
	if v == nil || w.sides[w.whereIs(v)].cur != v || w.kside != w.whereIs(v) {
		t.Fatalf("Review press did not show the review with the keys: %+v", w.TabsState())
	}
	s.settle()
	if !w.reviewShown() || w.reviewButton() != "" {
		t.Fatalf("with the review on screen the cap stays: shown %v, %q", w.reviewShown(), w.reviewButton())
	}
}

// Promise 3: the list goes when a file opens (quick open from the empty
// state, its key), and the first file takes the pane.
func TestEmptyStateQuickOpenOpensAFile(t *testing.T) {
	w, s := emptySurface(t, nil)
	w.Event(s.h, port.FocusEvent{Focused: true})
	if ok := w.Run(s.h, CmdQuickOpen); !ok || w.inp == nil {
		t.Fatalf("quick open did not open its box with no file: %v %v up %v target %v", ok, w.inp, w.emptyUp(), w.target())
	}
	s.typ("a.go")
	s.settle()
	s.press(port.KeyEnter, 0)
	s.settle()
	if !w.HasFile() || w.cur.path != "a.go" || s.shows("Open File") {
		t.Fatalf("after quick open: HasFile %v, texts %q", w.HasFile(), s.c.texts)
	}
}

// Neighbour: a workspace with tabs to put back (a Wake, a first attach)
// never paints the empty state, not for one frame.
func TestEmptyStateNeverBeforeReservedTabs(t *testing.T) {
	for range 20 {
		w := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, func(c *Config) { c.Reserve = []string{"a.go"} })
		s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{keep: true}, size: port.Point{X: 1100, Y: 900}, sidesOff: true}
		done := make(chan error, 1)
		go func() { done <- w.Load(context.Background(), "a.go") }()
		for end := time.Now().Add(10 * time.Second); !w.HasFile(); {
			if time.Now().After(end) {
				t.Fatal("a.go never landed")
			}
			s.frame()
			if s.shows("Open File") {
				t.Fatalf("the empty state painted while a tab was to be put back: %q kept %v", s.c.texts, w.kept)
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		// with no reserve but an Open under way: not painted either
		w2 := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, nil)
		s2 := &surface{t: t, w: w2, h: &testHost{}, c: &testCanvas{keep: true}, size: port.Point{X: 1100, Y: 900}, sidesOff: true}
		go func() { done <- w2.Load(context.Background(), "a.go") }()
		// a frame before the Load is asked shows it rightly, and then it is
		// held (emptyUp): only a first showing while busy breaks the promise
		shown := false
		for end := time.Now().Add(10 * time.Second); !w2.HasFile(); {
			if time.Now().After(end) {
				t.Fatal("a.go never landed")
			}
			busy := w2.flightsWant()
			s2.frame()
			if s2.shows("Open File") {
				if busy && !shown {
					t.Fatal("the empty state first painted while a file was on its way")
				}
				shown = true
			}
		}
		<-done
	}
}

// flightsWant reports whether a read that becomes a tab is under way.
func (w *Workspace) flightsWant() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, f := range w.flights {
		if f.want > 0 || len(f.tabs) > 0 {
			return true
		}
	}
	return false
}

// Neighbour: a key the host keeps is never shown; the row stays, its key
// column empty.
func TestEmptyStateHostKeyNotShown(t *testing.T) {
	search := StandaloneKeymap().Keys(CmdSearch)
	if len(search) == 0 {
		t.Skip("no search key")
	}
	k := KeyString(search[0])
	w, s := emptySurface(t, func(c *Config) { c.HostKeys = []port.Stroke{search[0]} })
	if s.shows(k) || w.liveKey(CmdSearch) != "" || !s.shows("Search in Files") {
		t.Fatalf("host's key %q shown: %q", k, s.c.texts)
	}
}

// Attack: a tiny pane clips the list, and a narrow one drops Review before
// the root name.
func TestEmptyStateTinyAndNarrow(t *testing.T) {
	w, s := emptySurface(t, nil)
	s.size = port.Point{X: 140, Y: 120}
	s.settle() // checkSides and the clip depth hold
	if l := w.lay.fileHeads[paneLeft]; l.Name.W == 0 || l.Button.W != 0 {
		t.Fatalf("narrow header: name %q, button %q", l.Name.Text, l.Button.Text)
	}
}

// The PNGs of the brief, when KGZ_EMPTY_SHOTS names a folder.
func TestEmptyStateShots(t *testing.T) {
	dir := os.Getenv("KGZ_EMPTY_SHOTS")
	if dir == "" {
		t.Skip("KGZ_EMPTY_SHOTS not set")
	}
	shot := func(w *Workspace, width float32, name string, before func()) {
		o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: width, Height: 600, Scale: 2, SystemFonts: true})
		if err != nil {
			t.Skip("no offscreen surface:", err)
		}
		defer o.Release()
		w.scale = -1 // the test shaper's lines are not this surface's: shaped anew
		o.Frame(time.Now())
		if before != nil {
			before()
		}
		for range 20 {
			o.Frame(time.Now())
			time.Sleep(10 * time.Millisecond)
		}
		img, _, err := o.Render()
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	w, _ := emptySurface(t, nil)
	shot(w, 1000, "empty-worktree.png", nil)
	one := func() *Workspace {
		w, s := emptySurface(t, nil)
		done := make(chan error, 1)
		go func() { done <- w.Load(context.Background(), "b/c.go") }()
		if err := s.pumpUntil(done); err != nil {
			t.Fatal(err)
		}
		return w
	}
	shot(one(), 1000, "one-file.png", nil)
	shot(one(), 400, "narrow.png", nil)
}

// What the mailbox's attack 7 promised and still holds: a command that
// acts on a document or moves the side refuses on the placeholder, opens
// no box and leaves the keys where they are.
func TestEmptyStatePlaceholderRefuses(t *testing.T) {
	w, s := emptySurface(t, nil)
	for _, id := range []string{CmdFind, CmdGoToLine, CmdTabSplit, CmdComment, CmdDefinition, CmdSave, CmdFilePane} {
		if w.Run(s.h, id) {
			t.Errorf("%s on the placeholder returned true", id)
		}
	}
	s.frame()
	if w.inp != nil || w.kside != paneLeft || w.Focus() != "file" || w.HasFile() {
		t.Fatalf("after refused commands: inp %v, kside %v, focus %q", w.inp, w.kside, w.Focus())
	}
	assertNoSide1FileTab(t, w, "after the refused commands")
}

// BIG 1 of the independent review, restated with a path the control takes (its
// zz_ec test asks for "a.go", which Show resolves against the process's
// folder): a late Show while the empty state shows keeps it on screen
// through the read; never the canvas alone.
func TestEmptyStateLateShowKeepsIt(t *testing.T) {
	var bs *ecBlockingStore
	w, s := emptySurface(t, func(c *Config) {
		bs = &ecBlockingStore{Store: c.Store, started: make(chan struct{}, 1), release: make(chan struct{})}
		c.Store = bs
	})
	ctl := NewControl(w, &wire.Hub{})
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: filepath.Join(w.cfg.Root, "a.go")}})
		done <- err
	}()
	select {
	case <-bs.started:
	case err := <-done:
		t.Fatalf("Show ended before reading: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Show never started reading a.go")
	}
	for range 5 {
		s.frame()
		if !s.shows("Open File") {
			t.Fatalf("mid-read frame without the empty state: %q", s.c.texts)
		}
	}
	close(bs.release)
	if err := s.pumpUntil(done); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if !w.HasFile() || s.shows("Open File") {
		t.Fatalf("after the Show: HasFile %v, texts %q", w.HasFile(), s.c.texts)
	}
}

// Attack 7's refusals while the empty state is not up (a tab on its way):
// review, quick open and search refuse too, and nothing moves.
func TestEmptyStateNotUpRefusesAll(t *testing.T) {
	w := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, func(c *Config) { c.Reserve = []string{"a.go"} })
	s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 900}, sidesOff: true}
	s.frame()
	for _, id := range []string{CmdReviewPane, CmdQuickOpen, CmdSearch, CmdFind, CmdTabSplit, CmdKeysList} {
		if w.Run(s.h, id) {
			t.Errorf("%s ran with a tab on its way", id)
		}
	}
	s.frame()
	if w.inp != nil || w.kside != paneLeft || w.Focus() != "file" || w.reviewTab() != nil && w.sides[w.whereIs(w.reviewTab())].cur == w.reviewTab() && w.kside != paneLeft {
		t.Fatalf("a refused command moved something: inp %v, kside %v, focus %q", w.inp, w.kside, w.Focus())
	}
}
