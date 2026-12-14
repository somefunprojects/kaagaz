package serve

// Form S: a rest closes only while none of its editor's buffers is unsaved,
// of any kind; and the hover's unsaved check never waits on a feed. On a
// fake gopls, the first also on gopls v0.24.0 behind the hold proxy
// (hover_closes_saved_test.go's rig).

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// gen is the feed's generation.
func (e *csEd) gen() uint64 {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	return e.f.gen
}

// With one unsaved buffer of each kind beside a saved overlay (c.go, saved
// while a cmd-click fed it and is in flight), the rest step closes nothing,
// opens and changes nothing, the generation stays, and the click lands;
// the rest after it is silent. A kind is made unsaved before the click
// (sent: fed by it, when it is Go) or while the click is in flight (unsent).
func TestHoverClosesSavedFormSAnyUnsaved(t *testing.T) {
	big := "package p\n\n// " + strings.Repeat("x", workspace.MaxFile) + "\n"
	kinds := []struct {
		name, path, text string
		sent, link       bool // fed by the click; path a symlink to b.go
	}{
		{"a markdown note", "notes.md", "# notes\n", true, false},
		{"a Go buffer, sent", "b.go", csB + "// unsaved\n", true, false},
		{"a Go buffer, unsent", "b.go", csB + "// unsaved\n", false, false},
		{"an unnameable buffer", "../outside.go", "package p\n", false, false},
		{"a symlinked buffer (link -> b.go)", "link", csB + "// unsaved\n", false, true},
		{"an over-size buffer", "big.go", big, true, false},
	}
	csBoth(t, func(t *testing.T, real bool) {
		for _, k := range kinds {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()
			if k.link {
				if err := os.Symlink("b.go", filepath.Join(r.root, k.path)); err != nil {
					t.Fatal(err)
				}
			}
			e.edit("c.go", csFiles["c.go"]+"// saved\n")
			if k.sent {
				e.edit(k.path, k.text)
			}
			got := e.heldClick("a.go", 6)
			e.cleanOnly("c.go", csFiles["c.go"]+"// saved\n")
			if !k.sent {
				e.edit(k.path, k.text)
			}
			g0, mark, c0 := e.gen(), len(r.logLines()), r.counts()
			e.restStep()
			closed, d, g := r.closedSince(mark), r.counts().sub(c0), e.gen()-g0
			r.setHold(false)
			c := <-got
			rest := e.rest("a.go", 6)
			csLog(t, "%s: rest step closed %v, generation +%d, %v; click %v; rest after %v", k.name, closed, g, d, c, rest)
			if len(closed) != 0 || d[3] != 0 || d[4] != 0 || d[6] != 0 || g != 0 {
				t.Errorf("%s: the rest step closed %v (didOpen %d, didChange %d, generation +%d); want nothing", k.name, closed, d[3], d[6], g)
			}
			if !c.jumped() {
				t.Errorf("%s: the click in flight: %v; want it to land", k.name, c)
			}
			if rest.text != "" || rest.d[3] != 0 || rest.d[4] != 0 || rest.d[6] != 0 {
				t.Errorf("%s: the rest after: %v; want silent, nothing closed or sent", k.name, rest)
			}
		}
	})
}

// The unsaved check never waits on a feed. With 20 unsaved notes and a
// cmd-click's feed held inside run (holding the tracker and the feed's
// lock), a rest's two checks return and it reaches the slot, where its
// step then waits for the feed as before; a second rest waiting at the
// slot is freed by its context; ten more rests, as with gopls hung, each
// return at their context's end and none gathers before the slot. The
// held feed released, the click lands and the first rest answers.
func TestHoverClosesSavedCheckNeverWaitsOnFeed(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()
	for i := range 20 {
		name := fmt.Sprintf("note%02d.md", i)
		if err := os.WriteFile(filepath.Join(r.root, name), []byte("# note\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		e.edit(name, fmt.Sprintf("# unsaved note %d\n", i))
	}
	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	bufs := e.f.bufs
	e.f.bufs = func() []ui.Unsaved {
		once.Do(func() { close(held); <-release })
		return bufs()
	}
	calls := func() int { e.mu.Lock(); defer e.mu.Unlock(); return e.calls }
	click := make(chan csClick, 1)
	go func() { click <- e.click("a.go", 6) }()
	<-held
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()

	at := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"}
	if b, err := os.ReadFile(filepath.Join(r.root, "a.go")); err == nil {
		at.Seen = filestore.Hash(sha256.Sum256(b))
	}
	c0 := calls()
	first := make(chan csRest, 1)
	go func() {
		text, why, err := e.hover(context.Background(), at)
		first <- csRest{text: text, why: why, err: err}
	}()
	for end := time.Now().Add(5 * time.Second); calls() < c0+2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the first rest's checks: %d of 2 read the editor's list in 5 s with a feed held; want both (a check waits on the feed)", calls()-c0)
		}
	}
	select {
	case rs := <-first:
		t.Fatalf("the first rest returned %v with the click's feed held; want its step waiting for the feed", rs)
	case <-time.After(100 * time.Millisecond):
	}

	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, 11)
	for range 11 { // the second rest and ten more
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			_, _, err := e.hover(ctx, at)
			errs <- err
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("rests with a 100 ms context: %d of 11 returned in 5 s with a feed held; want all (they gather before the slot)", len(errs))
	}
	close(errs)
	for err := range errs {
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a rest freed by its context: err %v; want context.DeadlineExceeded", err)
		}
	}
	csLog(t, "11 rests at the slot returned in %v with the click's feed held", time.Since(start))

	released = true
	close(release)
	if c := <-click; !c.jumped() {
		t.Errorf("the click after its feed is released: %v; want it to land", c)
	}
	select {
	case rs := <-first:
		if rs.text == "" {
			t.Errorf("the first rest after the feed is released: %v; want an answer (only notes unsaved, nothing sent)", rs)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the first rest never returned after the feed was released")
	}
}
