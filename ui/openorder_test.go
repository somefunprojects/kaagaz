package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// Load waits for a frame to install the tab; called on the goroutine that
// runs the frames it would wait forever. It fails at once instead.
func TestLoadOnTheUIGoroutineFailsFast(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
	s.frame() // this goroutine is the UI goroutine now
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	if err := w.Load(ctx, "b.go"); !errors.Is(err, ErrOnUIGoroutine) {
		t.Fatalf("Load on the UI goroutine: %v after %v, want ErrOnUIGoroutine", err, time.Since(start))
	}
	o, err := w.Want("b.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Load(ctx); !errors.Is(err, ErrOnUIGoroutine) {
		t.Fatalf("Opening.Load on the UI goroutine: %v", err)
	}
	// off it, it works
	s.load("b.go")
}

// A request reusing a view ID shows that view's file; it reads only that
// file, not the path it named.
func TestControlShowReusedIDReadsOnlyWhatItShows(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	show := func(path string) (wire.ViewInfo, error) {
		type res struct {
			v   wire.ViewInfo
			err error
		}
		ch := make(chan error, 1)
		var got res
		go func() {
			v, err := ctl.Show(context.Background(), wire.ShowRequest{ID: "v", Kind: wire.ShowFile, Ref: wire.Ref{Path: path}})
			got = res{v, err}
			ch <- err
		}()
		_ = s.pumpUntil(ch)
		return got.v, got.err
	}
	if _, err := show("a.go"); err != nil {
		t.Fatal(err)
	}
	v, err := show("b.go")
	if err != nil || v.Path != "a.go" {
		t.Fatalf("reused ID: %+v, %v; want a.go shown", v, err)
	}
	if r, _ := g.count(w.cfg.Root + "/b.go"); r != 0 {
		t.Fatalf("b.go read %d times for a request that shows a.go", r)
	}
	if f := w.Summary().File; f != "a.go" {
		t.Fatalf("shown %q", f)
	}
}

// A control open says "opening…" in the strip while its file is read, as
// the keys' opens do, and the note goes when it lands.
func TestControlShowSaysOpening(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	name := w.cfg.Root + "/b.go"
	gate := g.gate(name)
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go"}})
		sh <- err
	}()
	g.waitEntered(t, name)
	s.until("the opening note", func() bool { return strings.Contains(w.Message(), "opening b.go") })
	close(gate)
	if err := s.pumpUntil(sh); err != nil {
		t.Fatal(err)
	}
	if f, m := w.Summary().File, w.Message(); f != "b.go" || strings.Contains(m, "opening") {
		t.Fatalf("after the read: shown %q, message %q", f, m)
	}
}

// The keys' open and a control open share one order: the person opens b.go
// (slow), then an agent shows c.go (slow); b.go's read lands first and is
// shown at once (R96: nothing asked later is on screen, nothing waits);
// c.go's lands next and is shown over it. The strip keeps the asked order.
func TestOpenOrderKeysThenControl(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gb, gc := g.gate(w.cfg.Root+"/b.go"), g.gate(w.cfg.Root+"/c.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/c.go")
	close(gb)
	s.landed2("b.go")
	close(gc)
	if err := s.pumpUntil(sh); err != nil {
		t.Fatal(err)
	}
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("shown %q, want c.go", f)
	}
	if got := stripNames(w); got != "a.go b.go c.go" {
		t.Fatalf("strip %q, want the asked order a.go b.go c.go", got)
	}
}

// A control Show overtaken by a newer open before its read lands is not
// failed (R96: never "superseded"): it ends ok as a tab only, at its asked
// place, and the screen keeps the newer file.
func TestControlShowOvertakenIsATab(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gate := g.gate(w.cfg.Root + "/b.go")
	type res struct {
		info wire.ViewInfo
		err  error
	}
	sh := make(chan res, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go"}})
		sh <- res{info, err}
	}()
	g.waitEntered(t, w.cfg.Root+"/b.go")
	if err := w.Open(s.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.landed2("c.go")
	close(gate)
	var r res
	s.until("the Show's answer", func() bool {
		s.frame()
		select {
		case r = <-sh:
			return true
		default:
			return false
		}
	})
	if r.err != nil || !r.info.Background {
		t.Fatalf("overtaken control open: %+v, %v; want ok in the background", r.info, r.err)
	}
	s.frame()
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("shown %q, want c.go kept", f)
	}
	if got := stripNames(w); got != "a.go b.go c.go" {
		t.Fatalf("strip %q, want b.go at its asked place", got)
	}
}
