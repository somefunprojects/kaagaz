package front

// HoverSend (hover send on a rest), through the service as the editor asks
// it: a hover refused as stale, for a file the last walk read, walks once and
// sends as a cmd-click does, then answers; once per write, never for a file
// no walk read, and a move never cuts a send begun.

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

type sendRig struct {
	fk   *fake
	root string
	fr   *hooked
	h    *Handle
	ws   *workspace.Workspace
	svc  lookup.Service
}

// newSendRig is a worktree gopls holds and has answered in, asked through
// the service (its own walk), with files (name, text pairs) added first.
func newSendRig(t *testing.T, files ...string) *sendRig {
	t.Helper()
	fk, root := newFake(t), newRepo(t)
	for i := 0; i+1 < len(files); i += 2 {
		write(t, filepath.Join(root, files[i]), files[i+1])
	}
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	r := &sendRig{fk: fk, root: root, fr: fr, h: fr.Handle(root, ModeGopls, nil), ws: ws}
	r.svc = lookup.New(ws, r.h)
	for range 2 { // the second sends any file the load's sweep marked
		if _, err := r.click(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	waitStatus(t, r.h, StatusReady)
	if text, why, err := r.hover(context.Background(), "a.go"); text != "func Hello() int" {
		t.Fatalf("ready: %q %q %v", text, why, err)
	}
	return r
}

func (r *sendRig) click(ctx context.Context) (*lookup.Result, error) {
	return r.svc.Lookup(ctx, lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 5, Col: 9}})
}

func (r *sendRig) seen(t *testing.T, rel string) workspace.Blob {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return workspace.Blob(sha256.Sum256(b))
}

func (r *sendRig) hover(ctx context.Context, path string) (string, string, error) {
	b, _ := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(path)))
	return r.svc.(lookup.Hovers).LookupHover(ctx, lookup.Request{
		Pos:  &lookup.Pos{Path: path, Line: 5, Col: 9},
		Seen: workspace.Blob(sha256.Sum256(b)),
	})
}

// counts is walks, file-change sends and hovers asked so far.
type counts struct{ walks, sends, hovers int }

func (r *sendRig) counts() counts {
	return counts{r.ws.Stats().Refreshes, fakeCount(r.fk, watched), fakeCount(r.fk, "textDocument/hover")}
}

func (r *sendRig) since(t *testing.T, c0 counts, want counts) {
	t.Helper()
	c := r.counts()
	if got := (counts{c.walks - c0.walks, c.sends - c0.sends, c.hovers - c0.hovers}); got != want {
		t.Fatalf("walks, sends, hovers: %+v, want %+v", got, want)
	}
}

// waitInflight waits until n questions are in the folder (the fake gopls
// reads one message at a time: one held hides the next from its log).
func (r *sendRig) waitInflight(t *testing.T, n int) {
	t.Helper()
	var f *folder
	withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		var in int
		withLock(&f.r.mu, func() { in = f.inflight })
		if in >= n {
			time.Sleep(50 * time.Millisecond) // its send and call written
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%d questions in the folder, want %d", in, n)
		}
	}
}

// edit rewrites the hovered file, its positions kept.
func (r *sendRig) edit(t *testing.T, n int) {
	write(t, filepath.Join(r.root, "a.go"), srcA+"// edit "+string(rune('a'+n))+"\n")
}

func TestHoverSendStaleAnswersAfterOneWalk(t *testing.T) {
	r := newSendRig(t)
	r.edit(t, 0)
	c0 := r.counts()
	if text, why, err := r.hover(context.Background(), "a.go"); err != nil || text != "func Hello() int" {
		t.Fatalf("stale hover: %q %q %v, want the answer", text, why, err)
	}
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 1})
}

// Five rests after one write: one walk, one send; the rest answer as is.
func TestHoverSendFiveRestsWalkOnce(t *testing.T) {
	r := newSendRig(t)
	r.edit(t, 0)
	c0 := r.counts()
	for i := range 5 {
		if text, why, err := r.hover(context.Background(), "a.go"); err != nil || text != "func Hello() int" {
			t.Fatalf("rest %d: %q %q %v", i, text, why, err)
		}
	}
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 5})
}

// A file no walk read (gitignored, or new since the last walk) never walks
// or sends; a walked file changed next to it does.
func TestHoverSendNotWalkedNever(t *testing.T) {
	r := newSendRig(t, ".gitignore", "ig.go\n", "ig.go", srcA)
	if _, in := r.ws.Last().Files["ig.go"]; in {
		t.Fatal("setup: ig.go walked")
	}
	write(t, filepath.Join(r.root, "new.go"), srcA)
	c0 := r.counts()
	for range 3 {
		for _, p := range []string{"ig.go", "new.go"} {
			if text, why, err := r.hover(context.Background(), p); err != nil || text != "" || why != "changed since walked" {
				t.Fatalf("%s: %q %q %v, want silent", p, text, why, err)
			}
		}
	}
	r.since(t, c0, counts{})
	r.edit(t, 0)
	if text, _, err := r.hover(context.Background(), "a.go"); err != nil || text == "" {
		t.Fatalf("a walked file changed: %q %v", text, err)
	}
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 1})
}

// A hover cancelled after its send was written and before gopls answered:
// the send stands, the answer is dropped, nothing is marked to go again.
func TestHoverSendCancelledMarksNothing(t *testing.T) {
	r := newSendRig(t)
	r.edit(t, 0)
	r.fk.set("hold", "")
	c0 := r.counts()
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() { _, _, err := r.hover(ctx, "a.go"); got <- err }()
	waitFake(t, r.fk, "textDocument/hover", c0.hovers+1)
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 1})
	cancel()
	r.fk.unset("hold")
	select {
	case err := <-got:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled hover never returned")
	}
	var f *folder
	withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
	withLock(&f.pmu, func() {
		if len(f.marks) != 0 {
			t.Fatalf("%d marks queued", len(f.marks))
		}
	})
	withLock(&f.mu, func() {
		for p, b := range f.sent {
			if b == resend {
				t.Fatalf("%s marked to go again", p)
			}
		}
	})
	c1 := r.counts()
	if text, why, err := r.hover(context.Background(), "a.go"); err != nil || text != "func Hello() int" {
		t.Fatalf("next rest: %q %q %v", text, why, err)
	}
	r.since(t, c1, counts{hovers: 1})
}

// A hover and a cmd-click at the same moment, each way round: both answer,
// the click fresh (not stale, not fed-moved), one send between them.
func TestHoverSendBesideClick(t *testing.T) {
	for _, hoverFirst := range []bool{true, false} {
		r := newSendRig(t)
		r.edit(t, 0)
		r.fk.set("hold", "")
		c0 := r.counts()
		defs := fakeCount(r.fk, "textDocument/definition")
		type hres struct {
			text, why string
			err       error
		}
		hov, clk := make(chan hres, 1), make(chan *lookup.Result, 1)
		var clkErr error
		startHover := func() {
			go func() { text, why, err := r.hover(context.Background(), "a.go"); hov <- hres{text, why, err} }()
		}
		startClick := func() {
			go func() { res, err := r.click(context.Background()); clkErr = err; clk <- res }()
		}
		if hoverFirst {
			startHover()
			waitFake(t, r.fk, "textDocument/hover", c0.hovers+1)
			startClick()
		} else {
			startClick()
			waitFake(t, r.fk, "textDocument/definition", defs+1)
			startHover()
		}
		r.waitInflight(t, 2)
		r.fk.unset("hold")
		if h := <-hov; h.err != nil || h.text != "func Hello() int" {
			t.Fatalf("hover first %v: %q %q %v", hoverFirst, h.text, h.why, h.err)
		}
		res := <-clk
		if clkErr != nil || res.Layer != index.LayerLanguageServer || res.Fallback != "" || len(res.Hits) == 0 || res.Hits[0].Stale || res.Hits[0].Fed == lookup.FedMoved {
			t.Fatalf("hover first %v: click %v %+v", hoverFirst, clkErr, res)
		}
		if s := r.counts().sends - c0.sends; s != 1 {
			t.Fatalf("hover first %v: %d sends, want 1", hoverFirst, s)
		}
	}
}

// While gopls loads the worktree (a first question held), a rest is silent
// having walked and sent nothing ("gopls loading" is no reason to send, front
// 2026-12-13); once the load is answered a rest answers.
func TestHoverSendDuringLoad(t *testing.T) {
	fk, root := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	r := &sendRig{fk: fk, root: root, fr: fr, h: fr.Handle(root, ModeGopls, nil), ws: ws}
	r.svc = lookup.New(ws, r.h)
	fk.set("hold", "")
	first := make(chan error, 1)
	go func() { _, err := r.click(context.Background()); first <- err }()
	waitStatus(t, r.h, StatusLoading)
	write(t, filepath.Join(root, "b.go"), "package a\n\nvar B = 1\n")
	c0 := r.counts()
	for i := range 3 {
		if text, why, err := r.hover(context.Background(), "a.go"); err != nil || text != "" || why != "gopls loading" {
			t.Fatalf("rest %d during the load: %q %q %v, want silent", i, text, why, err)
		}
	}
	r.since(t, c0, counts{})
	fk.unset("hold")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if text, why, err := r.hover(context.Background(), "a.go"); err != nil || text != "func Hello() int" {
		t.Fatalf("after the load: %q %q %v", text, why, err)
	}
}

// hoverSend asks HoverSend at a.go 5:9 in root, as the service's second leg.
func hoverSend(ctx context.Context, t *testing.T, h *Handle, root string) (string, error) {
	t.Helper()
	return h.HoverSend(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
}

// waitIn waits until n questions are in root's folder.
func waitIn(t *testing.T, fr *hooked, root string, n int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		var f *folder
		withLock(&fr.mu, func() { f = fr.folders[root] })
		in := -1
		if f != nil {
			withLock(&f.r.mu, func() { in = f.inflight })
		}
		if in >= n {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%d questions in the folder, want %d", in, n)
		}
	}
}

// An unsaved text open: HoverSend refuses before sending anything. In a
// worktree gopls does not hold yet that is no folder add and no didOpen
// (a load never begins under a hover); in one it holds, no file change and
// no hover. Closed, an unloaded worktree is still refused "gopls loading"
// (a hover never begins a load), while the loaded worktree sends and answers.
func TestHoverSendRefusesOverlay(t *testing.T) {
	fk, main := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(main, 2, 5))
	wt := linkedWorktree(t, main)
	fr := newHooked(t, fk.options())
	hm, hw, other, otherM := fr.Handle(main, ModeGopls, nil), fr.Handle(wt, ModeGopls, nil), fr.Handle(wt, ModeGopls, nil), fr.Handle(main, ModeGopls, nil)
	for range 2 {
		if _, err := defNow(hm, t, main); err != nil {
			t.Fatal(err)
		}
	}
	waitStatus(t, hm, StatusReady)
	if err := other.Open(filepath.Join(wt, "a.go"), 1, srcA+"// unsaved\n"); err != nil {
		t.Fatal(err)
	}
	if err := otherM.Open(filepath.Join(main, "a.go"), 1, srcA+"// unsaved\n"); err != nil {
		t.Fatal(err)
	}
	waitFake(t, fk, "textDocument/didOpen", 1) // main's, gopls holds main
	write(t, filepath.Join(main, "b.go"), "package a\n\nvar B = 1\n")
	before := len(fk.log())
	for _, root := range []string{wt, main} {
		if _, err := hoverSend(context.Background(), t, hw, root); !notAsIs(err, "unsaved buffer") {
			t.Fatalf("%s, an unsaved text open: %v", root, err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(fk.log()) - before; n != 0 {
		t.Fatalf("%d messages sent under a refused HoverSend: %v", n, fk.log()[before:])
	}
	if n := fakeCount(fk, "textDocument/didOpen"); n != 1 {
		t.Fatalf("%d didOpens, want main's 1", n)
	}
	if err := other.Close(filepath.Join(wt, "a.go")); err != nil {
		t.Fatal(err)
	}
	if _, err := hoverSend(context.Background(), t, hw, wt); !notAsIs(err, "gopls loading") {
		t.Fatalf("wt closed, not loaded: %v, want gopls loading", err)
	}
	if slices.ContainsFunc(fk.methods("workspace/didChangeWorkspaceFolders"), func(r rec) bool { return hasFolder(r, "added", wt) }) {
		t.Fatal("HoverSend added an unloaded worktree")
	}
	if n := fakeCount(fk, "textDocument/didOpen"); n != 1 {
		t.Fatalf("%d didOpens, want main's 1 (wt's text closed)", n)
	}
	if err := otherM.Close(filepath.Join(main, "a.go")); err != nil {
		t.Fatal(err)
	}
	waitFake(t, fk, "textDocument/didClose", 1)
	if got, err := hoverSend(context.Background(), t, hm, main); err != nil || got != "func Hello() int" {
		t.Fatalf("main closed (loaded): %q %v", got, err)
	}
}

// HoverSend never starts gopls and never joins a start under way: it is
// refused "gopls not running" immediately without disturbing the start.
func TestHoverSendNeverStarts(t *testing.T) {
	fk, root := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	if _, err := hoverSend(context.Background(), t, h, root); !notAsIs(err, "gopls not running") {
		t.Fatalf("no gopls: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := fakeCount(fk, "start"); n != 0 {
		t.Fatalf("%d starts, want 0", n)
	}
	fk.set("holdinit", "")
	first := make(chan error, 1)
	go func() { _, err := defNow(h, t, root); first <- err }()
	waitFake(t, fk, "initialize", 1)
	hov := make(chan error, 1)
	go func() { _, err := hoverSend(context.Background(), t, h, root); hov <- err }()
	select {
	case err := <-hov:
		if !notAsIs(err, "gopls not running") {
			fk.unset("holdinit")
			<-first
			t.Fatalf("during start under way: %v, want gopls not running", err)
		}
	case <-time.After(2 * time.Second):
		fk.unset("holdinit")
		<-first
		t.Fatal("HoverSend joined a start under way instead of refusing immediately")
	}
	fk.unset("holdinit")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if n := fakeCount(fk, "start"); n != 1 {
		t.Fatalf("%d starts, want 1", n)
	}
}

// Another editor's unsaved text opened while HoverSend's hover is out: the
// answer is refused ("other"), as Hover's is.
func TestHoverSendOthers(t *testing.T) {
	fk, root, fr, h := readyHover(t)
	other := fr.Handle(root, ModeGopls, nil)
	write(t, filepath.Join(root, "b.go"), "package a\n\nvar B = 1\n")
	fk.set("hold", "")
	hov := make(chan error, 1)
	go func() { _, err := hoverSend(context.Background(), t, h, root); hov <- err }()
	waitFake(t, fk, "textDocument/hover", 1)
	if n := fakeCount(fk, watched); n != 1 {
		t.Fatalf("%d file changes before the hover, want 1 (b.go)", n)
	}
	if err := other.Open(filepath.Join(root, "a.go"), 1, srcA+"// unsaved\n"); err != nil {
		t.Fatal(err)
	}
	fk.unset("hold")
	if err := <-hov; !notAsIs(err, "other") {
		t.Fatalf("another editor's text opened during the call: %v", err)
	}
}
