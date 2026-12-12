package embed

// Held scenarios of the freeze review: each PASSED on editor e6d39bff
// (2026-11-26) and is a guard for the fix of zz_freeze_review_test.go's
// cause (moving the name resolution must not move a wait onto the host's
// thread elsewhere). Measured worst UI-thread call, budget 50 ms:
// after a 500-file review is in, scroll 2.3 ms, theme/hide/resize 4.7 ms,
// cmd-R of the same files 6.4 ms, CloseDiscard 0 ms; gopls, go and git
// hung on PATH 0.5 ms; StateDir marks.json a stalled read: New 32 ms;
// .git/HEAD a stalled read: New 8 ms; host not painting 3 s with OnEvent
// blocked 0.1 ms per host call, 14 ms first frames after; 300k-line file
// and 4 MB one-line bundle 7 ms. (300 tabs opened one by one: worst Open
// 31-51 ms, at the budget: see TestZZFreezeOpenInWideDir.)

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// freezeFakeBin puts a directory first on PATH holding scripts named for
// the tools the editor may run (gopls, go, git) that sleep: a hung tool.
func freezeFakeBin(t *testing.T, names ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, n := range names {
		// exec so the sleeping process is the one the editor started (its
		// kill ends it); stdin read first, so one that waits on input hangs too
		script := "#!/bin/sh\nexec sleep 30\n"
		if err := os.WriteFile(filepath.Join(bin, n), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestZZFreezeGoplsHung: gopls (and go, and git) on PATH hang. The person
// cmd-clicks a name (go to definition), scrolls, asks again, closes. No
// UI-thread call waits for the hung tool.
func TestZZFreezeGoplsHung(t *testing.T) {
	freezeFakeBin(t, "gopls", "go", "git")
	root := localRoot(t)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/a\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fr := newFreezeRig(t, Options{Root: root})
	if err := fr.ed.Serve(context.Background(), inproc.Listen("freeze-gopls"), ServeOptions{Lookups: LookupGopls}); err != nil {
		t.Fatal(err)
	}
	m := fr.rec.mark()
	fr.host("Open", func() { _ = fr.ed.Open("a.go", Lines{}) })
	fr.saw(EvOpened)
	for i := 0; i < 3; i++ {
		fr.host("Reveal", func() { _ = fr.ed.Reveal("a.go", Lines{From: 3, To: 3}) })
		fr.host("Run(definition)", func() { _ = fr.ed.Run(CmdDefinition) })
		// cmd-click itself, at a name on screen
		fr.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 120, Y: 60}, Mods: port.ModCmd, Clicks: 1})
		fr.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 120, Y: 60}, Mods: port.ModCmd})
		fr.host("Run(references)", func() { _ = fr.ed.Run(CmdReferences) })
		fr.scroll(25, 60)
	}
	time.Sleep(500 * time.Millisecond)
	fr.scroll(10, -60)
	fr.requireUnder(t, "lookups with gopls hung", m)
	if d := fr.host("CloseDiscard", func() { fr.ed.CloseDiscard() }); d > freezeBudget() {
		t.Errorf("CloseDiscard with gopls hung held the host's UI thread %v (budget %v)", d, freezeBudget())
	}
}

// freezeFIFO makes path a named pipe no one writes: a read of it never
// returns, as a read on a stalled network mount (or an iCloud-evicted
// file) does not.
func freezeFIFO(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	// let a stuck reader go at the end, so the test binary can exit
	t.Cleanup(func() {
		if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})
}

// freezeNew calls New as the host does on its UI thread, timed, with a
// deadline: a New that does not return is a frozen host.
func freezeNew(t *testing.T, o Options) (*Editor, time.Duration, bool) {
	t.Helper()
	loadbudget.Watch(t)
	fm := &fakeMaker{}
	type res struct {
		ed  *Editor
		err error
	}
	ch := make(chan res, 1)
	start := time.Now()
	go func() {
		ed, err := newEditor(o, fm.make)
		ch <- res{ed, err}
	}()
	select {
	case r := <-ch:
		d := time.Since(start)
		if r.err == nil {
			t.Cleanup(func() {
				r.ed.CloseDiscard()
				select {
				case <-r.ed.Done():
				case <-time.After(20 * time.Second):
				}
			})
		}
		return r.ed, d, true
	case <-time.After(freezeHang):
		return nil, time.Since(start), false
	}
}

// TestZZFreezeStateDirStalledRead: StateDir lies on a path whose reads
// stall (a network home, a synced folder): here its review marks file
// never answers. New, which the host calls on its UI thread when the
// person opens the editor, must not wait for it.
func TestZZFreezeStateDirStalledRead(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	freezeFIFO(t, filepath.Join(state, "marks.json"))
	_, d, ok := freezeNew(t, Options{Root: localRoot(t), StateDir: state, Deliver: (&host{}).deliver})
	if !ok {
		t.Fatalf("FREEZE: New did not return in %v with StateDir's marks.json stalled (budget %v): the host's UI thread is held for good", freezeHang, freezeBudget())
	}
	t.Logf("New with a stalled StateDir read returned after %v", d.Round(time.Millisecond))
	if d > freezeBudget() {
		t.Errorf("New with a stalled StateDir read held the host's UI thread %v (budget %v)", d.Round(time.Millisecond), freezeBudget())
	}
}

// TestZZFreezeGitHeadStalledRead: no Base given, so New reads HEAD from
// .git itself (the editor never runs the git binary: changeset reads the
// repository). .git/HEAD on a stalled mount: New must not hold the host's
// UI thread waiting for it.
func TestZZFreezeGitHeadStalledRead(t *testing.T) {
	root := localRoot(t)
	freezeGit(t, root, "init", "-q", "-b", "main")
	freezeGit(t, root, "add", "-A")
	freezeGit(t, root, "commit", "-q", "-m", "base")
	head := filepath.Join(root, ".git", "HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	freezeFIFO(t, head)
	_, d, ok := freezeNew(t, Options{Root: root, Deliver: (&host{}).deliver})
	if !ok {
		t.Fatalf("FREEZE: New did not return in %v with .git/HEAD stalled (budget %v)", freezeHang, freezeBudget())
	}
	t.Logf("New with .git/HEAD stalled returned after %v", d.Round(time.Millisecond))
	if d > freezeBudget() {
		t.Errorf("New with .git/HEAD stalled held the host's UI thread %v (budget %v)", d.Round(time.Millisecond), freezeBudget())
	}
}

// TestZZFreezeHostStopsPainting: the host's main thread is busy for 3 s
// (no frames, no events: the view's goroutine is held, as Gio's is while
// the main thread does not answer) and its OnEvent blocks meanwhile (a
// host that hops with a waiting call). Meanwhile files change and the
// host calls the editor from its thread. No host call blocks, and the
// first frames after the stall stay under the budget.
func TestZZFreezeHostStopsPainting(t *testing.T) {
	root, head := freezeRepo(t, 30, 2)
	gate := make(chan struct{})
	var blocked atomic.Bool
	h := &host{t: t}
	fr := newFreezeRig(t, Options{Root: root, Base: head, OnEvent: func(ev Event) {
		if blocked.Load() {
			<-gate
		}
		h.onEvent(ev)
	}})
	fr.h = h
	fr.openFile(t, "a.go")
	fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.reviewIn(30 * time.Second)

	held, release := make(chan struct{}), make(chan struct{})
	go fr.sf.on(func(port.Client, port.Host) { close(held); <-release })
	<-held
	blocked.Store(true)
	m := fr.rec.mark()
	for i := 0; i < 30; i++ {
		p := filepath.Join(root, fmt.Sprintf("pkg%03d", i%200), "sub00", fmt.Sprintf("f%05d.go", i))
		_ = os.WriteFile(p, []byte(freezeGoFile(i, 7, 2)), 0o644)
		fr.host("FileChanged", func() { _ = fr.ed.FileChanged(p) })
		fr.host("Open", func() { _ = fr.ed.Open(p, Lines{From: 1, To: 1}) })
		fr.host("State", func() { _ = fr.ed.State() })
		fr.host("SetFrame", func() { fr.ed.SetFrame(0, 0, float32(800+i), 600) })
		fr.host("Run(reload)", func() { _ = fr.ed.Run(CmdReviewReload) })
		fr.host("SetLook", func() { _ = fr.ed.SetLook(view.DefaultTheme(i%2 == 0)) })
		fr.host("Unsaved", func() { _ = fr.ed.Unsaved() })
		time.Sleep(100 * time.Millisecond)
	}
	fr.requireUnder(t, "host calls while the host does not paint", m)

	m = fr.rec.mark()
	close(release)
	fr.scroll(20, 100)
	blocked.Store(false)
	close(gate)
	fr.reviewIn(30 * time.Second)
	fr.scroll(20, -100)
	fr.requireUnder(t, "the frames after a 3 s stall", m)
}

// TestZZFreezeBigFiles: what a cmd-click may land on in a work repository:
// a generated file of 300k lines, and a minified bundle that is one line of
// 4 MB. Opening each and scrolling it stays under the budget.
func TestZZFreezeBigFiles(t *testing.T) {
	root := localRoot(t)
	var b strings.Builder
	for i := 0; i < 300000; i++ {
		fmt.Fprintf(&b, "var generated%06d = %q // %d\n", i, "some generated value", i*7)
	}
	if err := os.WriteFile(filepath.Join(root, "gen.go"), []byte("package a\n\n"+b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	for b.Len() < 4<<20 {
		b.WriteString("function f(a){return a+1};var x=[1,2,3].map(f);")
	}
	if err := os.WriteFile(filepath.Join(root, "bundle.min.js"), []byte(b.String()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fr := newFreezeRig(t, Options{Root: root})
	for _, f := range []string{"gen.go", "bundle.min.js"} {
		m := fr.rec.mark()
		n := len(fr.h.seen(EvOpened))
		fr.host("Open "+f, func() { _ = fr.ed.Open(f, Lines{From: 150000, To: 150000}) })
		waitFor(t, "EvOpened "+f, func() bool { return len(fr.h.seen(EvOpened)) > n || len(fr.h.seen(EvOpenFailed)) > 0 })
		fr.scroll(30, 400)
		fr.sf.key(port.KeyEnd, port.ModCmd)
		fr.scroll(30, -400)
		fr.requireUnder(t, "open and scroll "+f, m)
	}
}

// TestZZFreezeAfterReviewLoaded: with a large review in, what the host
// does next (scroll, change the theme, hide and show the pane, resize,
// reload with cmd-R, close) stays under the budget. The load's own frame
// is excluded (TestZZFreezeMassiveDiff has it).
func TestZZFreezeAfterReviewLoaded(t *testing.T) {
	root, head := freezeRepo(t, 500, 4)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	fr.openFile(t, "a.go")
	fr.reviewIn(45 * time.Second)
	fr.scroll(5, 100)

	m := fr.rec.mark()
	fr.scroll(40, 400)
	fr.requireUnder(t, "scrolling a loaded review", m)

	m = fr.rec.mark()
	fr.host("SetLook(dark)", func() { _ = fr.ed.SetLook(view.DefaultTheme(true)) })
	fr.scroll(10, -200)
	fr.host("SetHidden(true)", func() { fr.ed.SetHidden(true) })
	fr.scroll(3, 0)
	fr.host("SetHidden(false)", func() { fr.ed.SetHidden(false) })
	fr.host("SetFrame", func() { fr.ed.SetFrame(0, 0, 1200, 900) })
	fr.scroll(10, 200)
	fr.requireUnder(t, "theme change, hide/show, resize", m)

	m = fr.rec.mark()
	fr.host("Run(reload)", func() { _ = fr.ed.Run(CmdReviewReload) })
	fr.reviewIn(45 * time.Second)
	fr.scroll(10, 200)
	fr.requireUnder(t, "cmd-R reload of the same large review", m)

	m = fr.rec.mark()
	if d := fr.host("Close", func() { fr.ed.CloseDiscard() }); d > freezeBudget() {
		t.Errorf("CloseDiscard held the host's UI thread %v (budget %v)", d, freezeBudget())
	}
	fr.requireUnder(t, "close", m)
}
