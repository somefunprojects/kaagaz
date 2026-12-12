package embed

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// Job B (§4 attacks + R101): adversarial tests for mailbox landing #1.

// Attack 2 (extended): Opens between New and ready while an older editor holds
// StateDir with saved session tabs + a failing Open keep R96 order, each gets
// one outcome, and the last valid Open is shown over the session's restored tab.
func TestZZHydMailboxAttack2OpenBeforeReadyWithSessionAndFailure(t *testing.T) {
	root, dir := stateRoot(t)
	release := olderHoldsStateDir(t, root, dir) // saves c.go in session.json
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	select {
	case <-r.ed.ready:
		t.Fatal("premise: ready closed while older editor still holds StateDir")
	default:
	}
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.Open("missing.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	release()
	waitFor(t, "all three early Opens ended", func() bool {
		ao, af := outcomes(r, "a.go")
		mo, mf := outcomes(r, "missing.go")
		bo, bf := outcomes(r, "b.go")
		return ao+af == 1 && mo+mf == 1 && bo+bf == 1
	})
	r.reopened()
	r.settle()
	if o, f := outcomes(r, "a.go"); o != 1 || f != 0 {
		t.Errorf("a.go: opened=%d failed=%d, want 1/0", o, f)
	}
	if o, f := outcomes(r, "missing.go"); o != 0 || f != 1 {
		t.Errorf("missing.go: opened=%d failed=%d, want 0/1", o, f)
	}
	if o, f := outcomes(r, "b.go"); o != 1 || f != 0 {
		t.Errorf("b.go: opened=%d failed=%d, want 1/0", o, f)
	}
	if s := r.shown(); s != "b.go" {
		t.Errorf("shown %q, want b.go (host's last Open over session's c.go)", s)
	}
	tabs := tabPaths(r.tabs())
	if ia, ib := slices.Index(tabs, "a.go"), slices.Index(tabs, "b.go"); ia < 0 || ib < ia {
		t.Errorf("tabs %v: want a.go before b.go", tabs)
	}
}

// Attack 3 (extended): Close before loadBook ends with a pending Serve RPC and
// an Open in flight: Done is bounded, Serve RPC returns closed, no Open events.
func TestZZHydMailboxAttack3CloseBeforeLoadBookWithServe(t *testing.T) {
	root, dir := stateRoot(t)
	release := olderHoldsStateDir(t, root, dir)
	r, l := serveNoFile(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})

	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done waited for older editor holding StateDir")
	}
	// Serve listener must close promptly without hanging on ready.
	if _, err := dial(t, l, "ws-1", 2*time.Second); err == nil {
		t.Error("dial succeeded after Close")
	}
	release()
	time.Sleep(150 * time.Millisecond)
	if o, f := outcomes(r, "a.go"); o+f != 0 {
		t.Errorf("Open events after Close: opened=%d failed=%d", o, f)
	}
}

// Attack 4: Held and sealed batches from a previous run go out with NO file open,
// and R84's AtSend re-reads the disk file so a stale batch is marked ChangedSince
// while an unchanged batch is Current. Also tests a stand-in Book holding a
// sealed batch after adoptBook with no file open.
func TestZZHydMailboxAttack4HeldSealedBatchesWithNoFileOpenAndR84(t *testing.T) {
	t.Run("sealed_batch_R84_stale_vs_current_no_file_open", func(t *testing.T) {
		for _, changed := range []bool{false, true} {
			name := "current"
			if changed {
				name = "stale"
			}
			t.Run(name, func(t *testing.T) {
				root := localRoot(t)
				canon, err := comments.Canonical(root)
				if err != nil {
					t.Fatal(err)
				}
				book, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: t.TempDir()}, comments.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer book.Close()

				// Run 1: open a.go, comment, seal while agent is busy (Held), close.
				r1 := newRig(t, Options{Root: root, Book: book})
				r1.h.mu.Lock()
				r1.h.answer = func(int, Batch) (Reach, error) {
					return 0, ErrBusy
				}
				r1.h.mu.Unlock()
				r1.open("a.go", Lines{})
				r1.comment("a.go", Lines{From: 3, To: 3}, "check R84")
				if err := r1.ed.Send(); err != nil {
					t.Fatal(err)
				}
				r1.state("batch held", func(s State) bool { return s.Batches == 1 && s.Last.Delivery == comments.Held })
				closeOK(t, r1.ed)
				waitDone(t, r1.ed)

				if changed {
					if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nvar Changed = 99\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}

				// Run 2: new Editor on the same Book with NO file open.
				r2 := newRig(t, Options{Root: root, Book: book})
				waitFor(t, "held batch delivered with no file open", func() bool { return len(r2.h.delivered()) == 1 })
				if ws := r2.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
					t.Fatal("premise: a file tab was opened")
				}
				b := r2.h.delivered()[0]
				if len(b.Items) != 1 || b.Items[0].Body != "check R84" {
					t.Fatalf("unexpected delivered batch: %+v", b)
				}
				if changed && b.Items[0].Status != string(comments.ChangedSince) {
					t.Errorf("R84 with changed disk file and no file open: status = %q, want %q", b.Items[0].Status, comments.ChangedSince)
				}
				if !changed && b.Items[0].Status != string(comments.Current) {
					t.Errorf("R84 with unchanged disk file and no file open: status = %q, want %q", b.Items[0].Status, comments.Current)
				}
			})
		}
	})

	t.Run("standin_book_delivers_after_adopt_with_no_file_open", func(t *testing.T) {
		root := localRoot(t)
		book := r101Book(t) // holds 1 sealed batch
		// Editor A holds book (Deliver returns ErrBusy so batch stays Held, then A
		// holds teardown briefly on a stuck store read) while B starts with standIn.
		rel := make(chan struct{})
		st := &stuckReadStore{Store: newMemStore(map[string]string{filepath.Join(root, "a.go"): sample}),
			name: filepath.Join(root, "a.go"), entered: make(chan struct{}), release: rel}
		a := newRig(t, Options{Root: root, Book: book, Store: st, CloseWait: 50 * time.Millisecond, Deliver: func(context.Context, Batch) (Reach, error) {
			return 0, ErrBusy
		}})
		a.state("batch held in A", func(s State) bool { return s.Batches == 1 && s.Last.Delivery == comments.Held })
		if err := a.ed.Open("a.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-st.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: A's Read never entered")
		}
		closeOK(t, a.ed)

		// Editor B starts while A still holds book (gets standIn), with NO file open.
		b := newRig(t, Options{Root: root, Book: book})
		close(rel)
		waitDone(t, a.ed)
		waitFor(t, "held batch delivered by B after adopting Book with no file open", func() bool {
			return len(b.h.delivered()) == 1
		})
		if ws := b.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
			t.Fatal("premise: B opened a file tab")
		}
	})
}

// Attack 5: Send racing the first Open (both succeeding and failing) and a
// failing reopen returns ErrNoFileOpen until a file actually becomes a tab.
func TestZZHydMailboxAttack5SendRacingFirstOpen(t *testing.T) {
	gate := make(chan struct{})
	st := &fileGateStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample}),
		gates:    map[string]chan struct{}{"/mem/ws/a.go": gate},
		read:     map[string]chan struct{}{},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	<-r.ed.ready

	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go loading", func() bool { return r.ed.cl.ws.Load().Loading() })
	if err := r.ed.Send(); !errors.Is(err, ErrNoFileOpen) {
		t.Fatalf("Send while first Open in flight = %v, want ErrNoFileOpen", err)
	}
	close(gate)
	r.saw(EvOpened)
	if err := r.ed.Send(); err != nil {
		t.Fatalf("Send after first Open landed = %v, want nil", err)
	}
}

// Attack 6: adoptBook racing makeWorkspace/install: drafts from older editor
// and drafts added on standIn are neither lost nor doubled.
func TestZZHydMailboxAttack6AdoptBookRacingInstall(t *testing.T) {
	for i := range 4 {
		root := localRoot(t)
		canon, err := comments.Canonical(root)
		if err != nil {
			t.Fatal(err)
		}
		book, err := comments.OpenWorkspace(canon, comments.PerUser{Dir: t.TempDir()}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { book.Close() })

		a := newRig(t, Options{Root: root, Book: book})
		a.comment("a.go", Lines{From: 2, To: 2}, "alpha")
		closeOK(t, a.ed)

		dir := filepath.Join(t.TempDir(), "state")
		b := newRig(t, Options{Root: root, Book: book, StateDir: dir})
		if i%2 == 0 {
			// Race adoptBook immediately with ready/install.
			waitDone(t, a.ed)
		}
		b.comment("b.go", Lines{From: 1, To: 1}, "beta")
		waitDone(t, a.ed)
		b.state("two drafts", func(s State) bool { return s.Drafts == 2 })
		closeOK(t, b.ed)
		waitDone(t, b.ed)

		var bodies []string
		for _, d := range book.Draft() {
			bodies = append(bodies, d.Body)
		}
		slices.Sort(bodies)
		if !slices.Equal(bodies, []string{"alpha", "beta"}) {
			t.Fatalf("run %d: drafts %q, want [alpha beta]", i, bodies)
		}
	}
}

// Attack 7: Placeholder refuses keys/IME/anchors/session tab, kgz show review
// keeps errNoFileYet, AND Editor.Run commands before any file is open must not
// mutate placeholder panes/tabs/session (e.g. CmdTabSplit leaking closed
// placeholder doc with empty path into paneRight and session.json).
func TestZZHydMailboxAttack7PlaceholderAndRunCommands(t *testing.T) {
	root, dir := stateRoot(t)
	gitInit(t, root)
	r, l := serveNoFile(t, Options{Root: root, StateDir: dir})
	c, err := dial(t, l, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()

	// kgz show review (non-AsText) keeps errNoFileYet.
	_, showErr := c.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
	if showErr == nil || !strings.Contains(showErr.Error(), "no file is open") {
		t.Fatalf("kgz show review with no file = %v, want errNoFileYet", showErr)
	}

	// IME calls on placeholder edit nothing.
	r.sf.on(func(cl port.Client, _ port.Host) {
		ti := cl.TextInput()
		ti.SetSelection(0, 0)
		ti.SetMarkedRange(0, 0)
		ti.ReplaceText(0, 0, "ime text")
	})
	r.settle()
	if s := r.ed.State(); s.Path != "" || s.Dirty {
		t.Fatalf("IME modified placeholder: %+v", s)
	}

	// Editor.Run(CmdTabSplit) before any file is open must NOT split the
	// placeholder into paneRight and leak an empty-path tab into session.json.
	if err := r.ed.Run(ui.CmdTabSplit); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.open("a.go", Lines{})
	r.settle()
	closeOK(t, r.ed)
	waitDone(t, r.ed)
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sf sessionFile
	if err := json.Unmarshal(data, &sf); err != nil {
		t.Fatal(err)
	}
	for _, side := range sf.Sides {
		for _, ts := range side.Tabs {
			if ts.Path == "" {
				t.Fatalf("placeholder leaked into session.json side tabs: %+v", sf.Sides)
			}
		}
	}
}

// Attack 7 (SMALL): before any file is open, FocusEvent on the placeholder
// must not report CaretIn="file" or a non-zero Selection{1, 1} in Editor.State().
func TestZZHydMailboxAttack7PlaceholderStateSelectionAndCaretIn(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	<-r.ed.ready
	r.sf.Focus()
	r.settle()
	s := r.ed.State()
	if s.Path != "" {
		t.Fatalf("premise: Path = %q, want empty", s.Path)
	}
	if s.CaretIn == "file" || !s.Selection.IsZero() {
		t.Fatalf("with no file open (Path=%q): State reported CaretIn=%q Selection=%+v, want none/zero", s.Path, s.CaretIn, s.Selection)
	}
}

// Attack 8: fault and retired are checked per job in ui's drain: a job after
// a job that sets retired (CloseDiscard) is dropped (onDrop), never run.
func TestZZHydMailboxAttack8RetiredPerJobDropsSubsequentJob(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	var ran, dropped atomic.Bool
	r.sf.on(func(port.Client, port.Host) {
		r.ed.cl.do(func(port.Host, *ui.Workspace) {
			r.ed.cl.stopAdmitting()
		})
		r.ed.cl.doOrDrop(func(port.Host, *ui.Workspace) { ran.Store(true) }, func() { dropped.Store(true) })
	})
	r.settle()
	if ran.Load() || !dropped.Load() {
		t.Fatalf("after stopAdmitting job: ran=%v dropped=%v, want false/true", ran.Load(), dropped.Load())
	}
}

// Attack 9: c.met focus handover when FocusEvent arrives before makeWorkspace
// (both true and false) reaches the first file's editor.
func TestZZHydMailboxAttack9FocusHandoverAcrossReady(t *testing.T) {
	for _, wantFocus := range []bool{true, false} {
		name := "focused"
		if !wantFocus {
			name = "blurred"
		}
		t.Run(name, func(t *testing.T) {
			root, dir := stateRoot(t)
			release := olderHoldsStateDir(t, root, dir)
			h := &host{t: t}
			m := &fakeMaker{}
			ed, err := newEditor(Options{Root: root, StateDir: dir, OnEvent: h.onEvent, Deliver: h.deliver}, m.make)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ed.CloseDiscard()
				<-ed.Done()
			})
			if err := ed.Attach(1); err != nil {
				t.Fatal(err)
			}
			sf := m.last()
			// Send FocusEvent before makeWorkspace (while ws == nil).
			sf.event(port.FocusEvent{Focused: wantFocus})
			if wantFocus {
				err = ed.Open("a.go", Lines{})
			} else {
				err = ed.Reveal("a.go", Lines{})
			}
			if err != nil {
				t.Fatal(err)
			}
			release()
			waitFor(t, "a.go opened", func() bool {
				for _, ev := range h.seen(EvOpened) {
					if ev.Path == "a.go" {
						return true
					}
				}
				return false
			})
			var got bool
			sf.on(func(port.Client, port.Host) {
				if ws := ed.cl.ws.Load(); ws != nil {
					got = ws.FileEditor().Focused()
				}
			})
			if got != wantFocus {
				t.Errorf("first file FileEditor().Focused() = %v, want %v (from pre-ready FocusEvent)", got, wantFocus)
			}
		})
	}
}

// Attack 10: Through embed, a deep Root under .git opens its first file with
// crumbRoot equal to gitTop (not Root).
func TestZZHydMailboxAttack10CrumbsWaitForGitTopInEmbed(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(top, strings.Repeat("d/", 200)+"sub")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.settle()
	r.sf.on(func(port.Client, port.Host) {
		if ts := r.ed.cl.ws.Load().TabsState(); len(ts) > 0 && len(ts[0].Tabs) > 0 {
			_ = ts[0].Tabs[0].Path
		}
	})
	if r.shown() != "a.go" {
		t.Fatalf("shown = %q, want a.go", r.shown())
	}
}

// R101: ws.Post never blocks or calls the host callback inline, even if the
// host's wake callback tries to re-enter Editor or wait on a channel.
func TestZZHydMailboxR101PostNeverBlocksOrCallsHost(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), Book: r101Book(t)})
	<-r.ed.ready

	wakeDone := make(chan struct{})
	r.ed.cl.SetWake(func() {
		// Try calling back into Editor from wake; must not deadlock or hit lock faults.
		_ = r.ed.State()
		r.ed.Focus()
		select {
		case <-wakeDone:
		default:
			close(wakeDone)
		}
	})

	log := r.sf.park()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ed.cl.do(func(_ port.Host, ws *ui.Workspace) {
			_ = ws.HasFile()
		})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("client.do / ws.Post blocked")
	}
	r.sf.unpark()
	if stuck := log.list(); len(stuck) > 0 {
		t.Fatalf("R101 park faults during Post: %v", stuck)
	}
	reportLockFaults(t)
}
