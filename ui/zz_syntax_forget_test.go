package ui

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/syntax"
)

// The syntax service keeps a buffer's state from its first Tokens until
// the last holder of the buffer lets it go (perf deep dive #9: Forget had
// no caller, every closed .go buffer and its tokens stayed for the life of
// the workspace).

// bigGo is a Go file of about n bytes: enough tokens that a leaked buffer
// and its spans are far above the heap's noise per cycle.
func bigGo(n int) string {
	var b strings.Builder
	b.WriteString("package big\n\n")
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "// F%d adds.\nfunc F%d(a, b int) int { return a + b*%d } // \"s\"\n", i, i, i)
	}
	return b.String()
}

// liveHeap is the live heap after a full collection, in bytes.
func liveHeap() uint64 {
	var ms runtime.MemStats
	for range 3 {
		runtime.GC()
	}
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// scanned waits until the service holds finished tokens of t's buffer.
func scanned(t *testing.T, s *surface, tb *tab) {
	t.Helper()
	s.until("b.go's tokens", func() bool {
		s.frame()
		w := s.w
		w.syntax.Wait(tb.doc.Buf)
		return w.syntax.Tokens(tb.doc.Buf, tb.doc.Path) != nil
	})
}

// The bound: a leaked cycle keeps b.go's buffer (rope ~fileSize) and its
// spans (~24 bytes a token, several tokens a line): well over fileSize. A
// cycle that keeps nothing of the file costs what the workspace's bounded
// lists (reopen history, messages) grow by, a few hundred bytes. A quarter
// of the file per cycle is far from both.
const forgetFileSize = 16 << 10

func checkFlat(t *testing.T, what string, cycles int, before, after uint64) {
	t.Helper()
	per := (int64(after) - int64(before)) / int64(cycles)
	t.Logf("%s: live heap %d -> %d bytes over %d cycles: %d bytes per cycle (bound %d)", what, before, after, cycles, per, forgetFileSize/4)
	if per > forgetFileSize/4 {
		t.Fatalf("%s: the live heap grows %d bytes per open/close cycle (bound %d): closed buffers are kept", what, per, forgetFileSize/4)
	}
}

func TestZZSyntaxForgetThousandTabCycles(t *testing.T) {
	src := bigGo(forgetFileSize)
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": src}, "a.go", nil)
	s.frame()
	const cycles, warm = 1000, 50
	var before uint64
	for i := range cycles {
		if i == warm {
			before = liveHeap()
		}
		s.load("b.go")
		if err := w.Open(s.h, "b.go", nil); err != nil {
			t.Fatal(err)
		}
		buf := w.tabs["b.go"].doc.Buf // held here: the collector cannot be what drops it
		scanned(t, s, w.tabs["b.go"])
		if err := w.CloseFile(s.h, "b.go"); err != nil {
			t.Fatalf("cycle %d: %v", i, err)
		}
		s.frame()
		if w.tabs["b.go"] != nil {
			t.Fatalf("cycle %d: b.go still held after its close", i)
		}
		if w.syntax.Has(buf) {
			t.Fatalf("cycle %d: b.go closed, its buffer still in the syntax service", i)
		}
	}
	if n := w.syntax.Len(); n > 1 {
		t.Fatalf("the syntax service holds %d buffers after %d closes of b.go; want at most a.go's", n, cycles)
	}
	after := liveHeap()
	checkFlat(t, "tab", cycles-warm, before, after)
}

func TestZZSyntaxForgetThousandExcerptCycles(t *testing.T) {
	src := bigGo(forgetFileSize)
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": src}, "a.go", nil)
	s.frame()
	const cycles, warm = 1000, 50
	var before uint64
	for i := range cycles {
		if i == warm {
			before = liveHeap()
		}
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1-40"}); err != nil {
			t.Fatal(err)
		}
		s.until("b.go held by the excerpt", func() bool { s.frame(); return w.tabs["b.go"] != nil })
		buf := w.tabs["b.go"].doc.Buf
		scanned(t, s, w.tabs["b.go"])
		w.CloseMultibuffer(s.h)
		s.frame()
		if w.tabs["b.go"] != nil {
			t.Fatalf("cycle %d: b.go still held after its excerpt closed", i)
		}
		if w.syntax.Has(buf) {
			t.Fatalf("cycle %d: the excerpt closed, b.go's buffer still in the syntax service", i)
		}
	}
	if n := w.syntax.Len(); n > 1 {
		t.Fatalf("the syntax service holds %d buffers after %d excerpt closes of b.go; want at most a.go's", n, cycles)
	}
	after := liveHeap()
	checkFlat(t, "excerpt", cycles-warm, before, after)
}

// Two views of one file (both sides): closing one keeps the buffer's
// tokens for the other, the very same Tokens, no rescan.
func TestZZSyntaxForgetTwoViewsKeepTokens(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": bigGo(2 << 10)}, "a.go", nil)
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	tb := w.tabs["b.go"]
	scanned(t, s, tb)
	// a hidden holder: an excerpt of the same file
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-5"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	before := w.syntax.Tokens(tb.doc.Buf, tb.doc.Path)
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if w.tabs["b.go"] != tb {
		t.Fatal("the excerpt's document went with the tab")
	}
	if got := w.syntax.Tokens(tb.doc.Buf, tb.doc.Path); got == nil || got != before {
		t.Fatalf("closing the tab while an excerpt shows b.go dropped its tokens (%p, was %p)", got, before)
	}
	w.CloseMultibuffer(s.h)
	s.frame()
	if w.tabs["b.go"] != nil || w.syntax.Has(tb.doc.Buf) {
		t.Fatalf("the last holder let b.go go and the service still has it (tab %v)", w.tabs["b.go"] != nil)
	}
}

// Re-opened in the same frame: a new document, scanned again; the old
// buffer is gone from the service.
func TestZZSyntaxForgetReopenSameFrame(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": bigGo(2 << 10)}, "a.go", nil)
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	old := w.tabs["b.go"]
	scanned(t, s, old)
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatal(err)
	}
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	nt := w.tabs["b.go"]
	if nt == nil {
		t.Fatal("b.go not open again")
	}
	if nt.doc.Buf != old.doc.Buf && w.syntax.Has(old.doc.Buf) {
		t.Fatal("the closed document's buffer is still in the service")
	}
	scanned(t, s, nt)
	if n := w.syntax.Len(); n > 2 {
		t.Fatalf("%d buffers held, want a.go's and b.go's at most", n)
	}
}

// A close while a scan runs: the scan is cancelled and its result, landing
// after, puts nothing back.
func TestZZSyntaxForgetDuringScan(t *testing.T) {
	gate := make(chan struct{})
	src := &gatedSource{gate: gate, started: make(chan struct{}, 8)}
	svc := syntax.NewService(src)
	w, _, s := newMemWorkspace(t, map[string]string{"a.txt": "a\n", "b.go": "package b\n"}, "a.txt", nil)
	w.syntax = svc
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	tb := w.tabs["b.go"]
	s.frame()
	select {
	case <-src.started:
	case <-time.After(10 * time.Second):
		t.Fatal("no scan of b.go started")
	}
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatal(err)
	}
	if svc.Has(tb.doc.Buf) {
		t.Fatal("closed while scanning: the buffer is still in the service")
	}
	close(gate)
	svc.Wait(tb.doc.Buf)
	s.frame()
	if svc.Has(tb.doc.Buf) || svc.Len() != 0 {
		t.Fatalf("the cancelled scan's end put b.go back (%d held)", svc.Len())
	}
}

// gatedSource blocks every scan until gate closes, then honours ctx.
type gatedSource struct {
	gate    chan struct{}
	started chan struct{}
}

func (*gatedSource) Handles(path string) bool { return strings.HasSuffix(path, ".go") }

func (g *gatedSource) Scan(ctx context.Context, snap *buffer.Snapshot, _ syntax.Tokens) (syntax.Tokens, error) {
	select {
	case g.started <- struct{}{}:
	default:
	}
	select {
	case <-g.gate:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return syntax.NewTokens(snap.Rev(), nil, ""), nil
}

// Forget racing Tokens from other goroutines (run with -race): no
// deadlock, no panic, and a buffer forgotten last is not held.
func TestZZSyntaxForgetRacesTokens(t *testing.T) {
	svc := syntax.NewService(goSource{})
	var wg sync.WaitGroup
	bufs := make([]*buffer.Buffer, 64)
	for i := range bufs {
		bufs[i] = buffer.New(rope.FromString("package x\n"), buffer.Options{})
	}
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 2000 {
				b := bufs[(i+g)%len(bufs)]
				if (i+g)%3 == 0 {
					svc.Forget(b)
				} else {
					svc.Tokens(b, "x.go")
				}
			}
		}()
	}
	wg.Wait()
	for _, b := range bufs {
		svc.Forget(b)
	}
	for _, b := range bufs {
		svc.Wait(b)
	}
	if n := svc.Len(); n != 0 {
		t.Fatalf("%d buffers held after every one was forgotten", n)
	}
}

type goSource struct{}

func (goSource) Handles(path string) bool { return strings.HasSuffix(path, ".go") }
func (goSource) Scan(_ context.Context, snap *buffer.Snapshot, _ syntax.Tokens) (syntax.Tokens, error) {
	return syntax.NewTokens(snap.Rev(), []syntax.Span{{From: 0, To: 1, Class: syntax.Keyword}}, ""), nil
}

// One file in both sides: closing one view keeps the tokens for the other
// (the same Tokens, no rescan, no plain frame); closing the last forgets.
func TestZZSyntaxForgetSplitViews(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": bigGo(2 << 10)}, "a.go", nil)
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	tb := w.tabs["b.go"]
	scanned(t, s, tb)
	w.splitTab(s.h)
	s.frame()
	p := w.kside
	v := w.viewIn(tb, p)
	if v == nil || w.viewIn(tb, other(p)) == nil {
		t.Fatal("b.go not in both sides")
	}
	before := w.syntax.Tokens(tb.doc.Buf, tb.doc.Path)
	w.closeOneView(s.h, p, v)
	s.frame()
	if got := w.syntax.Tokens(tb.doc.Buf, tb.doc.Path); got == nil || got != before {
		t.Fatalf("closing one of two views dropped b.go's tokens (%p, was %p)", got, before)
	}
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if w.tabs["b.go"] != nil || w.syntax.Has(tb.doc.Buf) {
		t.Fatalf("b.go's last view closed and the service still has it (tab %v)", w.tabs["b.go"] != nil)
	}
}

// The review's code view shares the file's document with its tab: closing
// the tab keeps the tokens (the review still shows the file); the review
// is its last holder.
func TestZZSyntaxForgetReviewSharesBuffer(t *testing.T) {
	r := newGitRig(t, map[string]string{"other.go": "package other\n"}, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	r.release()
	s.settle()
	if w.rv.shown == nil {
		t.Fatal("no review")
	}
	s.until("the review holds "+Sample, func() bool { s.frame(); return w.rv.code.bufs != nil && w.rv.code.bufs.held[Sample] })
	tb := w.tabs[Sample]
	scanned(t, s, tb)
	before := w.syntax.Tokens(tb.doc.Buf, tb.doc.Path)
	s.load("other.go")
	if err := w.Open(s.h, "other.go", nil); err != nil {
		t.Fatal(err)
	}
	if err := w.CloseFile(s.h, Sample); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs[Sample] != tb {
		t.Fatal("the review's document went with the tab")
	}
	if got := w.syntax.Tokens(tb.doc.Buf, tb.doc.Path); got == nil || got != before {
		t.Fatalf("closing the tab of a file the review shows dropped its tokens (%p, was %p)", got, before)
	}
}
