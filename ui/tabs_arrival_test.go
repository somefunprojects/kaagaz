package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// R82 "order fixed", made exact (be-flake): a request to open a file
// arrives when it takes its place in the order of opens (takePlace, under
// w.mu: Open on the UI goroutine, a control request in Control.Show before
// any I/O). Its file's tab goes at that place in the strip, however its
// read and the other reads land, and it becomes a tab whether or not a
// newer request is shown first (superseded = not shown, still a tab); esc
// cancels it, and only then is there no tab.

func placesTaken(w *Workspace) uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.order
}

func stripNames(w *Workspace) string {
	var out []string
	for _, t := range w.strip() {
		out = append(out, t.path)
	}
	return strings.Join(out, " ")
}

func manyFiles(n int) ([]string, map[string]string) {
	names := []string{"a.go"}
	files := map[string]string{"a.go": "package a\n"}
	for i := range n {
		p := fmt.Sprintf("p%02d/f.go", i)
		names = append(names, p)
		files[p] = fmt.Sprintf("file %d\n", i)
	}
	return names, files
}

// readsEntered waits until every name's read is in the store.
func (s *surface) readsEntered(g *gateStore, root string, names []string) {
	s.t.Helper()
	s.until("the reads to start", func() bool {
		for _, n := range names {
			if r, _ := g.count(filepath.Join(root, n)); r == 0 {
				return false
			}
		}
		return true
	})
}

// Opens whose reads land in the reverse of the order they were asked in:
// the strip is in the order asked, none is missing, the newest is shown.
func TestTabsArrivalOrderReadsLandReversed(t *testing.T) {
	names, files := manyFiles(12)
	w, g, s := gatedWorkspace(t, files)
	var gates []chan struct{}
	for _, n := range names[1:] {
		gates = append(gates, g.gate(filepath.Join(w.cfg.Root, n)))
	}
	for _, n := range names[1:] {
		if err := w.Open(s.h, n, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.readsEntered(g, w.cfg.Root, names[1:])
	for i := len(gates) - 1; i >= 0; i-- {
		close(gates[i])
		s.until("a read to land", func() bool { _, ok := w.tabs[names[i+1]]; return ok })
	}
	s.settle()
	if got := stripNames(w); got != strings.Join(names, " ") || w.cur.path != names[len(names)-1] {
		t.Fatalf("tabs %q, shown %s", got, w.cur.path)
	}
}

// Fifty control requests from fifty goroutines: a barrier releases them,
// each takes its place only after the one before it took its own, then all
// resolve, read and show at once, reads held and let go in a scrambled
// order. Every request ends (shown or superseded), every file is a tab, in
// the order the places were taken, and the last one asked is shown.
func TestTabsArrivalOrderConcurrentControlOpens(t *testing.T) {
	const n = 50
	names, files := manyFiles(n)
	w, g, s := gatedWorkspace(t, files)
	ctl := NewControl(w, wire.NewHub(nil))
	var gates []chan struct{}
	for _, nm := range names[1:] {
		gates = append(gates, g.gate(filepath.Join(w.cfg.Root, nm)))
	}
	start := make(chan struct{})
	turn := make([]chan struct{}, n+1)
	for i := range turn {
		turn[i] = make(chan struct{})
	}
	close(turn[0])
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			<-turn[i]
			before := placesTaken(w)
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, errs[i] = ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: names[i+1]}})
			}()
			for placesTaken(w) == before {
				select {
				case <-done:
				default:
					continue
				}
				break
			}
			close(turn[i+1])
			<-done
		}()
	}
	close(start)
	s.readsEntered(g, w.cfg.Root, names[1:])
	for i := range gates { // scrambled: 7 is coprime with 50
		close(gates[(i*7+3)%n])
	}
	ended := make(chan error, 1)
	go func() { wg.Wait(); ended <- nil }()
	_ = s.pumpUntil(ended)
	s.settle()
	for i, err := range errs {
		if err != nil && !strings.Contains(err.Error(), "not shown: another file was opened meanwhile") {
			t.Fatalf("request %d (%s): %v", i, names[i+1], err)
		}
	}
	if got := stripNames(w); got != strings.Join(names, " ") || w.cur.path != names[n] {
		t.Fatalf("tabs %q, shown %s", got, w.cur.path)
	}
}

// One file asked for twice among others, its second request's read joining
// the first: one tab, at the first request's place; the newest is shown.
func TestTabsArrivalSameFileTwice(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "x.go": "x\n", "b.go": "b\n"})
	gx := g.gate(filepath.Join(w.cfg.Root, "x.go"))
	for _, n := range []string{"x.go", "b.go", "x.go"} {
		if err := w.Open(s.h, n, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.until("b.go read", func() bool { _, ok := w.tabs["b.go"]; return ok })
	close(gx)
	s.settle()
	if got := stripNames(w); got != "a.go x.go b.go" || w.cur.path != "x.go" {
		t.Fatalf("tabs %q, shown %s", got, w.cur.path)
	}
}

// An open whose read is held while the person closes another tab, and one
// cancelled with esc: the held one lands at its place; the cancelled one
// is no tab.
func TestTabsArrivalOpenRacingCloseAndEsc(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "b\n", "c.go": "c\n", "d.go": "d\n"})
	s.open("b.go")
	gc := g.gate(filepath.Join(w.cfg.Root, "c.go"))
	if err := w.Open(s.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.readsEntered(g, w.cfg.Root, []string{"c.go"})
	s.key("cmd-W") // closes b.go, shown: a.go shows, which supersedes c.go's request
	s.frame()
	close(gc)
	s.settle()
	if got := stripNames(w); got != "a.go c.go" || w.cur.path != "a.go" {
		t.Fatalf("after a close raced the open: tabs %q, shown %s", got, w.cur.path)
	}
	gd := g.gate(filepath.Join(w.cfg.Root, "d.go"))
	if err := w.Open(s.h, "d.go", nil); err != nil {
		t.Fatal(err)
	}
	s.readsEntered(g, w.cfg.Root, []string{"d.go"})
	s.frame()
	s.key("esc")
	s.frame()
	close(gd)
	s.settle()
	if got := stripNames(w); got != "a.go c.go" {
		t.Fatalf("esc cancelled d.go's open: tabs %q", got)
	}
}

// Opens made while a frame is being drawn (from the frame's own OnChange,
// as a host reacting to it would) take their places in that order too.
func TestTabsArrivalOpensDuringFrame(t *testing.T) {
	names, files := manyFiles(6)
	w, _, s := gatedWorkspace(t, files)
	i := 1
	w.SetOnChange(func() {
		for ; i < len(names) && i%3 != 0; i++ {
			w.Open(s.h, names[i], nil)
		}
		if i < len(names) {
			w.Open(s.h, names[i], nil)
			i++
		}
	})
	s.until("all asked", func() bool { return i >= len(names) })
	w.SetOnChange(nil)
	s.settle()
	if got := stripNames(w); got != strings.Join(names, " ") || w.cur.path != names[len(names)-1] {
		t.Fatalf("tabs %q, shown %s", got, w.cur.path)
	}
}

// The manager's rulings (be-flake fix round), on R96's outcome: a host's
// request overtaken by a newer file shown before its own landed is a tab at
// its place in every phase (its check, its read, the file loaded already),
// ends ok in the background (never "superseded"), and a missing file is no
// tab; esc and Close still drop it. Opening is the control socket's and
// embed's way in.
func TestTabsSupersededHostOpeningByPhase(t *testing.T) {
	files := map[string]string{"a.go": "package a\n", "b.go": "b\n", "c.go": "c\n", "m.go": "m\n"}
	gated := func(t *testing.T) (*Workspace, *gateStore, *surface, func(string) chan struct{}) {
		w, g, s := gatedWorkspace(t, files)
		return w, g, s, func(n string) chan struct{} { return g.gate(filepath.Join(w.cfg.Root, n)) }
	}
	loadAsync := func(o *Opening) chan error {
		done := make(chan error, 1)
		go func() { done <- o.Load(context.Background()) }()
		return done
	}
	expect := func(t *testing.T, w *Workspace, s *surface, tabs string) {
		t.Helper()
		s.settle()
		s.landed()
		s.settle()
		if got := stripNames(w); got != tabs || w.cur.path != "c.go" {
			t.Fatalf("tabs %q, shown %s; want tabs %q, c.go shown", got, w.cur.path, tabs)
		}
	}
	background := func(t *testing.T, s *surface, o *Opening) {
		t.Helper()
		if err := o.Show(s.h, nil); err != nil || !o.Background() {
			t.Fatalf("Show: %v, background %v; want ok in the background", err, o.Background())
		}
	}
	t.Run("check", func(t *testing.T) { // overtaken before it named its file (a control request resolving)
		w, _, s, _ := gated(t)
		o := w.Place()
		s.open("c.go")
		if err := o.For("b.go"); err != nil {
			t.Fatal(err)
		}
		if err := s.pumpUntil(loadAsync(o)); err != nil {
			t.Fatalf("Load: %v", err)
		}
		background(t, s, o)
		expect(t, w, s, "a.go b.go c.go")
	})
	t.Run("read", func(t *testing.T) {
		w, g, s, gate := gated(t)
		gb := gate("b.go")
		o, _ := w.Want("b.go")
		done := loadAsync(o)
		s.readsEntered(g, w.cfg.Root, []string{"b.go"})
		showNow(s, "c.go")
		close(gb)
		if err := s.pumpUntil(done); err != nil {
			t.Fatalf("Load: %v", err)
		}
		background(t, s, o)
		expect(t, w, s, "a.go b.go c.go")
	})
	t.Run("loaded", func(t *testing.T) { // held by a multibuffer, read already
		w, g, s, gate := gated(t)
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		if st, _ := w.FileState("b.go"); st != "held" {
			t.Fatalf("setup: b.go %q", st)
		}
		gc := gate("c.go")
		o1, _ := w.Want("b.go")
		o2, _ := w.Want("c.go")
		d1, d2 := loadAsync(o1), loadAsync(o2)
		s.readsEntered(g, w.cfg.Root, []string{"c.go"})
		close(gc)
		if err := s.pumpUntil(d2); err != nil {
			t.Fatal(err)
		}
		if err := o2.Show(s.h, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.pumpUntil(d1); err != nil {
			t.Fatalf("Load: %v", err)
		}
		background(t, s, o1)
		expect(t, w, s, "a.go b.go c.go")
	})
	t.Run("missing", func(t *testing.T) {
		w, _, s, _ := gated(t)
		o := w.Place()
		s.open("c.go")
		o.For("gone.go")
		o.End()
		expect(t, w, s, "a.go c.go")
		if st, _ := w.FileState("gone.go"); st != "closed" {
			t.Fatalf("a missing file a superseded request named is %q", st)
		}
	})
	t.Run("esc", func(t *testing.T) {
		w, g, s, gate := gated(t)
		s.open("c.go")
		gb := gate("b.go")
		o, _ := w.Want("b.go")
		done := loadAsync(o)
		s.readsEntered(g, w.cfg.Root, []string{"b.go"})
		s.until("its note", func() bool { s.frame(); return strings.Contains(w.Message(), "opening b.go") })
		s.key("esc")
		if err := s.pumpUntil(done); !errors.Is(err, ErrCancelled) {
			t.Fatalf("Load: %v, want cancelled", err)
		}
		close(gb)
		expect(t, w, s, "a.go c.go")
	})
	t.Run("close", func(t *testing.T) { // a superseded read held when the window closes
		w, g, s, gate := gated(t)
		gate("b.go") // never opened
		o, _ := w.Want("b.go")
		done := loadAsync(o)
		s.readsEntered(g, w.cfg.Root, []string{"b.go"})
		showNow(s, "c.go")
		w.Close()
		if err := <-done; err == nil {
			t.Fatal("Load after Close: no error")
		}
		waitLoaders(t, w)
	})
}

// The person's follow to a file a multibuffer holds, with a newer host open
// still reading. R96 changes the outcome (promise 2: the person's opens are
// tabs too; promise 3: shown when it lands, nothing waits): b.go is shown
// and is a tab at its asked place; c.go, asked later, is shown over it when
// it lands.
func TestTabsSupersededFollowLoadedIsNoTab(t *testing.T) {
	w, g, s := zzStatGatedWorkspace(t, map[string]string{"a.go": "see b.go:1\n", "b.go": "b\n", "c.go": "c\n"})
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.open("a.go") // the keys back in the file pane
	sb := make(chan struct{})
	g.smu.Lock()
	g.sgate[filepath.Join(w.cfg.Root, "b.go")] = sb
	g.smu.Unlock()
	w.FileEditor().SelectRange(s.h, 5, 5)
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModAlt})
	<-g.inStat
	gc := g.gate(filepath.Join(w.cfg.Root, "c.go"))
	if err := w.Open(s.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.readsEntered(g.gateStore, w.cfg.Root, []string{"c.go"})
	close(sb) // the follow's check answers: b.go is loaded; c.go, newer, is pending
	for range 5 {
		s.frame()
	}
	close(gc)
	s.settle()
	s.landed()
	if st, _ := w.FileState("b.go"); st != "tab" || w.cur.path != "c.go" || !strings.HasSuffix(stripNames(w), "b.go c.go") {
		t.Fatalf("b.go %q, shown %s, strip %q; want a tab before c.go, c.go shown", st, w.cur.path, stripNames(w))
	}
}

// showNow opens name and waits until it is shown, not for every read.
func showNow(s *surface, name string) {
	s.t.Helper()
	if err := s.w.Open(s.h, name, nil); err != nil {
		s.t.Fatal(err)
	}
	s.until(name+" shown", func() bool { return s.w.cur.path == name })
}
