package serve

// Hover plumbing, piece 1, at the top (hoverFunc, the service, the front
// and a real gopls), form (A): a hover answers only where the answer-first
// cmd-click would, from the last snapshot, and otherwise is silent having
// sent, fed and walked nothing.

import (
	"context"
	"crypto/sha256"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

const hoverSrc = "package p\n\n// Hello says hi.\nfunc Hello() int { return 1 }\n\nvar X = Hello()\n"

func TestHoverAsIs(t *testing.T) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod, "a.go": hoverSrc})
	var mu sync.Mutex
	var bufs []ui.Unsaved
	unsaved := func() []ui.Unsaved { mu.Lock(); defer mu.Unlock(); return bufs }
	feeds := 0
	f := &feed{bufs: unsaved, ov: r.h, mode: r.h.ModeNow, root: r.root}
	l := lookupwire.NewFedTracked(offGate{lookup.New(r.ws, r.h), r.h}, &lookupwire.FedTracker{}, func() (map[string]int64, uint64, []string) {
		mu.Lock()
		feeds++
		mu.Unlock()
		return f.update()
	})
	hover := hoverFunc(l, unsaved)
	if hover == nil || hoverFunc(searchOnly{l}, unsaved) != nil {
		t.Fatal("hoverFunc: nil for the lookups, or not nil for a folder's")
	}
	at := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: filestore.Hash(sha256.Sum256([]byte(hoverSrc)))}
	ctx := context.Background()
	silent := func(step, want string) {
		t.Helper()
		if text, why, err := hover(ctx, at); err != nil || text != "" || why != want {
			t.Fatalf("%s: %q %q %v, want silent %q", step, text, why, err, want)
		}
	}
	silent("no snapshot yet", "changed since walked")
	if r.ws.Last() != nil {
		t.Fatal("a hover walked")
	}
	if _, err := r.ws.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	silent("cold", "gopls not running")
	if r.h.Gopls() != nil {
		t.Fatal("a cold hover started gopls")
	}
	if text, why, _ := hoverFunc(l)(ctx, at); text != "" || why != "unsaved buffer" {
		t.Fatalf("no buffer list: %q %q, want silent", text, why)
	}
	clickThen := func(want string) { // a cmd-click walks, feeds and starts gopls; then hover answers
		t.Helper()
		var text, why string
		var err error
		for end := time.Now().Add(60 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			if _, err := l.DefAt(ctx, at.Path, at.Line, at.Col, at.Name); err != nil {
				t.Fatal(err)
			}
			if text, why, err = hover(ctx, at); err == nil && strings.Contains(text, want) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("hover after a cmd-click: %q %q %v, want text with %q", text, why, err, want)
			}
		}
	}
	clickThen("Hello says hi.")

	mu.Lock()
	feeds0 := feeds
	mu.Unlock()
	st0 := r.ws.Stats()
	for i := range 10 {
		if text, why, err := hover(ctx, at); err != nil || !strings.Contains(text, "Hello says hi.") {
			t.Fatalf("hover %d: %q %q %v", i, text, why, err)
		}
	}
	mu.Lock()
	fed := feeds - feeds0
	mu.Unlock()
	if st := r.ws.Stats(); fed != 0 || st.Refreshes != st0.Refreshes {
		t.Fatalf("ten hovers: %d feeds, %d walks; want none", fed, st.Refreshes-st0.Refreshes)
	}

	mu.Lock()
	bufs = []ui.Unsaved{{Path: "b.go", Text: snap("package p\n")}}
	mu.Unlock()
	silent("another Go buffer unsaved", "unsaved buffer")
	mu.Lock()
	bufs = []ui.Unsaved{{Path: "notes.md", Text: snap("x")}}
	mu.Unlock()
	if text, _, err := hover(ctx, at); err != nil || !strings.Contains(text, "Hello says hi.") {
		t.Fatalf("a non-Go buffer unsaved: %q %v, want the answer", text, err)
	}
	mu.Lock()
	bufs = nil
	mu.Unlock()

	hoverSrc2 := strings.Replace(hoverSrc, "hi.", "bye.", 1)
	r.put("a.go", hoverSrc2)
	st1 := r.ws.Stats()
	silent("hovered file changed, tab not reloaded", "not the text shown")
	if n := r.ws.Stats().Refreshes - st1.Refreshes; n != 0 {
		t.Fatalf("unreloaded tab after disk change: %d walks, want 0", n)
	}
	at.Seen = filestore.Hash(sha256.Sum256([]byte(hoverSrc2)))
	began := time.Now()
	if text, why, err := hover(ctx, at); err != nil || !strings.Contains(text, "Hello says bye.") { // a reloaded stale rest walks once and sends
		t.Fatalf("hovered file changed on disk since the last walk: %q %q %v, want the new text", text, why, err)
	}
	if n := r.ws.Stats().Refreshes - st1.Refreshes; n != 1 {
		t.Fatalf("hovered file changed on disk: %d walks, want 1", n)
	}
	t.Logf("a stale rest (walk, send, real gopls's hover): %v", time.Since(began))

	r.h.SetMode(front.ModeIndex)
	silent("index mode", lookup.ErrIndexOnly.Error())
	r.h.SetMode(front.ModeOff)
	silent("lookups off", lookup.NoteLookupsOff)
}

// TestHoverModeChangedDuringCall: as LookupFast's confirm asks, a mode set
// while the hover ran (index, then gopls again: only the generation shows it)
// drops its answer.
func TestHoverModeChangedDuringCall(t *testing.T) {
	fr := front.New(front.Options{})
	t.Cleanup(func() { fr.Shutdown(context.Background()) })
	h := fr.Handle(t.TempDir(), front.ModeGopls, nil)
	svc := &blockingHoverService{started: make(chan struct{}), release: make(chan struct{})}
	type out struct{ text, why string }
	ch := make(chan out, 1)
	go func() {
		text, why, _ := offGate{svc, h}.LookupHover(context.Background(), lookup.Request{})
		ch <- out{text, why}
	}()
	<-svc.started
	h.SetMode(front.ModeIndex)
	h.SetMode(front.ModeGopls)
	close(svc.release)
	if got := <-ch; got.text != "" || got.why != "lookups mode changed" {
		t.Fatalf("mode set during the call: %q %q, want silent", got.text, got.why)
	}
}
