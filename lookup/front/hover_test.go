package front

// Handle.Hover (hover plumbing, piece 1, form A): DefinitionAsIs asking
// hover. Never a start, a wait, a load or a send; it answers only while
// gopls holds the snapshot's files exactly as last sent, with no overlay.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

const hoverJSON = `{"contents":{"kind":"plaintext","value":"func Hello() int"}}`

const watched = "workspace/didChangeWatchedFiles"

func hoverAt(ctx context.Context, t *testing.T, h *Handle, root string) (string, error) {
	t.Helper()
	return h.Hover(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
}

// noTraffic: the fake read no hover and no file change, and started n gopls.
func noTraffic(t *testing.T, fk *fake, starts int) {
	t.Helper()
	if h, w, s := fakeCount(fk, "textDocument/hover"), fakeCount(fk, watched), fakeCount(fk, "start"); h != 0 || w != 0 || s != starts {
		t.Fatalf("sent %d hovers, %d file changes, %d starts; want 0, 0, %d", h, w, s, starts)
	}
}

// readyHover is a worktree gopls holds and has answered in, hover and
// definition scripted.
func readyHover(t *testing.T) (*fake, string, *hooked, *Handle) {
	fk := newFake(t)
	root := newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	for range 2 { // the second sends any file the load's sweep marked
		if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err != nil {
			t.Fatal(err)
		}
	}
	waitStatus(t, h, StatusReady)
	return fk, root, fr, h
}

func TestHoverNotRunning(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	h := newHooked(t, fk.options()).Handle(root, ModeGopls, nil)
	if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "gopls not running") {
		t.Fatalf("no gopls: %v", err)
	}
	noTraffic(t, fk, 0)
}

func TestHoverStarting(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	h := newHooked(t, fk.options()).Handle(root, ModeGopls, nil)
	fk.set("holdinit", "")
	first := make(chan error, 1)
	go func() { _, err := defNow(h, t, root); first <- err }()
	waitFake(t, fk, "initialize", 1)
	if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "gopls loading") {
		t.Fatalf("starting: %v", err)
	}
	noTraffic(t, fk, 1)
	fk.unset("holdinit")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func defNow(h *Handle, t *testing.T, root string) (lookup.Answer, error) {
	return h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go")))
}

func TestHoverLoading(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	h := newHooked(t, fk.options()).Handle(root, ModeGopls, nil)
	fk.set("hold", "") // the first question waits: the worktree loads
	first := make(chan error, 1)
	go func() { _, err := defNow(h, t, root); first <- err }()
	waitStatus(t, h, StatusLoading)
	write(t, filepath.Join(root, "b.go"), "package a\n\nvar B = 1\n") // a send would carry it
	if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "gopls loading") {
		t.Fatalf("loading: %v", err)
	}
	noTraffic(t, fk, 1)
	fk.unset("hold")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

// TestHoverStopping: while a stopped gopls is still being reaped, a hover
// refuses "gopls not running", waits for nothing, and starts and sends nothing.
func TestHoverStopping(t *testing.T) {
	fk, root, _, h := readyHover(t)
	hovers, sent := fakeCount(fk, "textDocument/hover"), fakeCount(fk, watched)
	fk.set("holdshutdown", "")
	h.StopNow()
	waitFake(t, fk, "shutdown", 1)
	if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "gopls not running") {
		t.Fatalf("stopping: %v", err)
	}
	fk.unset("holdshutdown")
	eventually(t, "the stopped gopls exits", func() bool { return alive(fk) == 0 })
	if hv, w, s := fakeCount(fk, "textDocument/hover")-hovers, fakeCount(fk, watched)-sent, fakeCount(fk, "start"); hv != 0 || w != 0 || s != 1 {
		t.Fatalf("sent %d hovers, %d file changes, %d starts; want 0, 0, 1", hv, w, s)
	}
}

func TestHoverCrashed(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	h := newHooked(t, fk.options()).Handle(root, ModeGopls, nil)
	fk.set("failinit", "")
	if _, err := defNow(h, t, root); err == nil {
		t.Fatal("a gopls that exits at initialize answered")
	}
	if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "gopls crashed") {
		t.Fatalf("crashed, backing off: %v", err)
	}
	noTraffic(t, fk, 1)
}

func TestHoverElsewhere(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	one, two := newHooked(t, o), newHooked(t, o)
	one.answer(t, atCall(root)) // one holds the repo's lock
	h := two.Handle(root, ModeGopls, nil)
	if _, err := hoverAt(context.Background(), t, h, root); !errors.Is(err, lookup.ErrElsewhere) {
		t.Fatalf("held by another front: %v", err)
	}
	if h, s := fakeCount(fk, "textDocument/hover"), fakeCount(fk, "start"); h != 0 || s != 1 {
		t.Fatalf("%d hovers, %d starts; want 0, 1", h, s)
	}
}

// Index and off mode, a released handle, no gopls binary: refused, nothing
// started or sent.
func TestHoverOff(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	for _, m := range []Mode{ModeIndex, ModeOff} {
		if _, err := hoverAt(context.Background(), t, fr.Handle(root, m, nil), root); !errors.Is(err, lookup.ErrIndexOnly) {
			t.Fatalf("mode %d: %v", m, err)
		}
	}
	h := fr.Handle(root, ModeGopls, nil)
	h.Release()
	if _, err := hoverAt(context.Background(), t, h, root); !errors.Is(err, lookup.ErrOff) {
		t.Fatalf("released: %v", err)
	}
	none := New(Options{Binary: filepath.Join(realTemp(t), "no-gopls")})
	defer func() { _ = none.Shutdown(context.Background()) }()
	if _, err := hoverAt(context.Background(), t, none.Handle(root, ModeGopls, nil), root); !errors.Is(err, lookup.ErrOff) {
		t.Fatalf("no binary: %v", err)
	}
	noTraffic(t, fk, 0)
}

// Ten hovers on a ready worktree: ten hover questions, nothing else sent.
func TestHoverTenSendNothing(t *testing.T) {
	fk, root, _, h := readyHover(t)
	before := len(fk.log())
	for range 10 {
		if got, err := hoverAt(context.Background(), t, h, root); err != nil || got != "func Hello() int" {
			t.Fatalf("%q, %v", got, err)
		}
	}
	if n, hv := len(fk.log())-before, fakeCount(fk, "textDocument/hover"); n != 10 || hv != 10 {
		t.Fatalf("%d messages, %d hovers; want 10 hovers only", n, hv)
	}
}

// Silent, nothing sent, where answer-first would not answer: an unsaved
// text open (another editor's too), a file changed since gopls was sent it.
func TestHoverSilentUnlessAsSent(t *testing.T) {
	fk, root, fr, h := readyHover(t)
	other := fr.Handle(root, ModeGopls, nil)
	opens, closes := fakeCount(fk, "textDocument/didOpen"), fakeCount(fk, "textDocument/didClose")
	if err := other.Open(filepath.Join(root, "a.go"), 1, srcA+"// unsaved\n"); err != nil {
		t.Fatal(err)
	}
	waitFake(t, fk, "textDocument/didOpen", opens+1) // Open returns before the fake logs it
	before := len(fk.log())
	if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "unsaved buffer") {
		t.Fatalf("another editor's unsaved text: %v", err)
	}
	if err := other.Close(filepath.Join(root, "a.go")); err != nil {
		t.Fatal(err)
	}
	waitFake(t, fk, "textDocument/didClose", closes+1)
	write(t, filepath.Join(root, "b.go"), "package a\n\nvar B = 1\n")
	if _, err := hoverAt(context.Background(), t, h, root); !notAsIs(err, "other") {
		t.Fatalf("a file changed since sent: %v", err)
	}
	if n := fakeCount(fk, "textDocument/hover"); n != 0 || len(fk.log()) != before+1 { // the close alone
		t.Fatalf("%d hovers, %d messages after the open; want 0, 1 (didClose)", n, len(fk.log())-before)
	}
	if _, err := defNow(h, t, root); err != nil { // a cmd-click sends it
		t.Fatal(err)
	}
	if got, err := hoverAt(context.Background(), t, h, root); err != nil || got != "func Hello() int" {
		t.Fatalf("after a cmd-click fed gopls: %q, %v", got, err)
	}
}

// An unsaved text opened during the call: the answer is dropped.
func TestHoverChangedDuringCall(t *testing.T) {
	fk, root, _, h := readyHover(t)
	fk.set("hold", "")
	hov := make(chan error, 1)
	go func() { _, err := hoverAt(context.Background(), t, h, root); hov <- err }()
	waitFake(t, fk, "textDocument/hover", 1)
	if err := h.Open(filepath.Join(root, "a.go"), 1, srcA+"// edited\n"); err != nil {
		t.Fatal(err)
	}
	fk.unset("hold")
	if err := <-hov; !notAsIs(err, "other") {
		t.Fatalf("an unsaved text opened during the call: %v", err)
	}
}

// No identifier: ErrNoIdent; null: "", no error.
func TestHoverNoIdent(t *testing.T) {
	fk, root, _, h := readyHover(t)
	fk.set("hover.json", "ERR:no identifier found")
	if _, err := hoverAt(context.Background(), t, h, root); !errors.Is(err, lookup.ErrNoIdent) {
		t.Fatalf("no identifier: %v", err)
	}
	fk.set("hover.json", "null")
	if got, err := hoverAt(context.Background(), t, h, root); err != nil || got != "" {
		t.Fatalf("null: %q, %v", got, err)
	}
}

// A hover cancelled mid-call returns at once with the context's error and
// lets go of the folder.
func TestHoverCancelled(t *testing.T) {
	fk, root, fr, h := readyHover(t)
	fk.set("hold", "")
	ctx, cancel := context.WithCancel(context.Background())
	hov := make(chan error, 1)
	go func() { _, err := hoverAt(ctx, t, h, root); hov <- err }()
	waitFake(t, fk, "textDocument/hover", 1)
	cancel()
	select {
	case err := <-hov:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled hover did not return")
	}
	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	withLock(&f.r.mu, func() {
		if f.inflight != 0 {
			t.Fatalf("%d questions still in the folder", f.inflight)
		}
	})
	fk.unset("hold")
	if got, err := hoverAt(context.Background(), t, h, root); err != nil || got != "func Hello() int" {
		t.Fatalf("after: %q, %v", got, err)
	}
}

// The as-is gap: a gopls gone between the pre-check and acquire is not
// started (nor waited for) by an as-is question; acquire refuses.
func TestAsIsAcquireStartsNone(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	f, _, err := fr.routeUse(context.Background(), filepath.Join(root, "a.go"), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := fr.acquire(context.Background(), f, &asker{h: h, asIs: true})
	fr.release(f)
	if cl != nil || !notAsIs(err, "gopls not running") || h.Gopls() != nil || fakeCount(fk, "start") != 0 {
		t.Fatalf("acquire: %v, %v; gopls %v, %d starts", cl, err, h.Gopls(), fakeCount(fk, "start"))
	}
}
