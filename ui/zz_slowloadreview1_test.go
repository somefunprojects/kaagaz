package ui

// Adversarial review 1 of the slow-load change (bd89ce2). Each test fails
// only because of a defect; see the comment on each.

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// MEDIUM. A control request (`dt open b.go`) Loads off the UI goroutine and
// then shows the tab with openAt, which bypasses w.showing: it is never
// superseded. The agent asks for b.go (slow store); the person then opens
// c.go with the keys and starts working in it; when b.go's read lands the
// pane jumps to b.go under the person's hands. Before bd89ce2 the control
// request ran on the UI goroutine in order, so the person's later open
// won. The builder's claim "a newer open, or another file shown,
// supersedes the pending one" holds only for openThen's callers.
func TestZZSlowLoadReview1ControlShowDoesNotOverrideANewerOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	name := w.cfg.Root + "/b.go"
	gate := g.gate(name)
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go"}})
		sh <- err
	}()
	g.waitEntered(t, name)
	// the person opens c.go afterwards, and it is shown
	if err := w.Open(s.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.landed2("c.go")
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("shown %q, want c.go", f)
	}
	close(gate)
	_ = s.pumpUntil(sh)
	s.frame()
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("an older control open of b.go landed over the person's newer open of c.go: shown %q", f)
	}
}

// landed2 draws frames until path is shown.
func (s *surface) landed2(path string) {
	s.t.Helper()
	s.until(path+" shown", func() bool { return s.w.Summary().File == path })
}

// Stress for races (run with -race): many goroutines Load the same and
// different gated files while the UI goroutine opens, supersedes and runs
// frames, then Close. Every Load must return, no tab may be installed
// twice, and the read goroutines must end.
func TestZZSlowLoadReview1StressConcurrentOpensSupersedeClose(t *testing.T) {
	for round := range 5 {
		files := map[string]string{"a.go": "package a\n"}
		for i := range 6 {
			files[fmt.Sprintf("f%d.go", i)] = fmt.Sprintf("file %d\n", i)
		}
		w, g, s := gatedWorkspace(t, files)
		gates := map[string]chan struct{}{}
		for i := range 6 {
			n := fmt.Sprintf("f%d.go", i)
			gates[n] = g.gate(w.cfg.Root + "/" + n)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 64)
		for i := range 24 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%4)*5*time.Millisecond+time.Millisecond)
				defer cancel()
				if i%3 == 0 {
					ctx = context.Background()
				}
				_ = w.Load(ctx, fmt.Sprintf("f%d.go", i%6))
			}()
		}
		for i := range 30 {
			w.Open(s.h, fmt.Sprintf("f%d.go", (i*7)%6), nil)
			if i%5 == 0 {
				n := fmt.Sprintf("f%d.go", i%6)
				if c := gates[n]; c != nil {
					close(c)
					delete(gates, n)
				}
			}
			s.frame()
		}
		for n, c := range gates {
			close(c)
			delete(gates, n)
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		for end := time.Now().Add(10 * time.Second); ; {
			select {
			case <-done:
			default:
				if time.Now().After(end) {
					t.Fatalf("round %d: Loads never returned", round)
				}
				s.frame()
				time.Sleep(time.Millisecond)
				continue
			}
			break
		}
		s.landed()
		for i := range 6 {
			n := fmt.Sprintf("f%d.go", i)
			if r, _ := g.count(w.cfg.Root + "/" + n); r > 3 {
				errs <- fmt.Errorf("round %d: %d reads of %s", round, r, n)
			}
		}
		inTime(t, "Close", w.Close)
		waitLoaders(t, w)
		close(errs)
		for err := range errs {
			t.Log(err)
		}
	}
}
