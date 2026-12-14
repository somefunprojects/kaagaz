package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// The one-shot review text (no review pane shown) looks at the tree once,
// after its last load, before it answers: a change found heads the answer
// WITHDRAWN, a look that did not finish NOT CHECKED (reviewTextOnce).

func oneshotHead(w *Workspace, notChecked bool) string {
	key := keyNameIn(w.keymapFor(w.keysCaptured.Load()), CmdReviewReload)
	if notChecked {
		return claim.NotCheckedReload(key)
	}
	return claim.WithdrawnReload(key)
}

func oneshotAsk(t *testing.T, ctl *Control) (wire.ViewInfo, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
}

func oneshotFirst(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }

// TestOneshotLookHeadsTheAnswer: a look that found a change heads it
// WITHDRAWN; one that returned an error or ran out of time, NOT CHECKED;
// a clean look adds no head.
func TestOneshotLookHeadsTheAnswer(t *testing.T) {
	cases := []struct {
		name  string
		look  func(context.Context, *changeset.ChangeSet) (string, error)
		head  bool
		unchk bool
	}{
		{"moved", func(context.Context, *changeset.ChangeSet) (string, error) { return "a.go", nil }, true, false},
		{"error", func(context.Context, *changeset.ChangeSet) (string, error) { return "", errors.New("disk") }, true, true},
		{"error_with_path", func(context.Context, *changeset.ChangeSet) (string, error) { return "a.go", errors.New("half") }, true, true},
		{"timed_out", func(context.Context, *changeset.ChangeSet) (string, error) { return "", context.DeadlineExceeded }, true, true},
		{"clean", func(context.Context, *changeset.ChangeSet) (string, error) { return "", nil }, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := makeGitNoFileRepo(t)
			var calls atomic.Int32
			w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
				c.ReviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
					calls.Add(1)
					return tc.look(ctx, cs)
				}
			})
			v, err := oneshotAsk(t, ctl)
			if err != nil {
				t.Fatal(err)
			}
			if n := calls.Load(); n != 1 {
				t.Fatalf("%d looks, want 1", n)
			}
			first := oneshotFirst(v.Text)
			if tc.head {
				if want := oneshotHead(w, tc.unchk); first != want {
					t.Fatalf("first line %q, want %q", first, want)
				}
				return
			}
			if strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
				t.Fatalf("a clean look headed the answer: %q", first)
			}
		})
	}
}

// TestOneshotLookPanicIsTheAnswersAlone: a panic in the look heads the
// answer NOT CHECKED and reports once as the review layer to
// OnServiceDown("review", "ui: review text look", ...) with no OnPanic, no
// strip note, no count of panics; and the answer comes only after the
// recover (handler included) has finished.
func TestOneshotLookPanicIsTheAnswersAlone(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	var onPanic, onDown atomic.Int32
	var recovered atomic.Bool
	var downMu sync.Mutex
	var downSvc, downWhat string
	w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
		c.Strict = false
		c.OnPanic = func(string, any, []byte) { onPanic.Add(1) }
		c.OnServiceDown = func(service, what string, _ any, _ []byte) {
			time.Sleep(100 * time.Millisecond)
			downMu.Lock()
			downSvc, downWhat = service, what
			downMu.Unlock()
			onDown.Add(1)
			recovered.Store(true)
		}
		c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
			panic("injected one-shot look panic")
		}
	})
	v, err := oneshotAsk(t, ctl)
	done := recovered.Load()
	if err != nil {
		t.Fatal(err)
	}
	if first := oneshotFirst(v.Text); first != oneshotHead(w, true) {
		t.Fatalf("first line %q, want NOT CHECKED", first)
	}
	if !done {
		t.Error("the answer came before the look's recover finished")
	}
	n, _ := w.Panics()
	w.mu.Lock()
	note := w.panicNote
	w.mu.Unlock()
	downMu.Lock()
	svc, what := downSvc, downWhat
	downMu.Unlock()
	if onPanic.Load() != 0 || onDown.Load() != 1 || svc != "review" || !strings.Contains(what, "review text look") || n != 0 || note {
		t.Fatalf("a look's panic reported OnPanic %d, OnServiceDown %d (service %q, what %q), panics %d, strip note %v; want OnPanic 0, OnServiceDown 1 (review), panics 0, strip note false",
			onPanic.Load(), onDown.Load(), svc, what, n, note)
	}
	// the workspace still answers
	if _, err := oneshotAsk(t, ctl); err != nil {
		t.Fatalf("the next ask: %v", err)
	}
}

// remoteOneshot is a remote workspace whose loads come from load.
func remoteOneshot(t *testing.T, vroot string, load func(n int32) (*changeset.ChangeSet, *wsfacts.Facts, error), look func(context.Context, *changeset.ChangeSet) (string, error)) (*Workspace, *Control, *atomic.Int32) {
	t.Helper()
	var loads atomic.Int32
	w, ctl := newEmptyGitWorkspace(t, vroot, func(c *Config) {
		c.RootCanonical = true
		c.Remote = true
		c.ReviewLoad = func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return load(loads.Add(1))
		}
		c.ReviewMoved = look
	})
	return w, ctl, &loads
}

func coarseRemoteCS(vroot string) (*changeset.ChangeSet, *wsfacts.Facts) {
	cs, facts := makeSyntheticRemoteCS(vroot)
	for _, f := range cs.Files {
		f.Precision = diffcore.Coarse
	}
	return cs, facts
}

// TestOneshotLookOncePerAskRemote: a remote workspace looks through
// Config.ReviewMoved once per ask, after that ask's last load.
func TestOneshotLookOncePerAskRemote(t *testing.T) {
	const vroot = "/remote/oneshot-once"
	var looks atomic.Int32
	_, ctl, loads := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		cs, f := makeSyntheticRemoteCS(vroot)
		return cs, f, nil
	}, func(context.Context, *changeset.ChangeSet) (string, error) { looks.Add(1); return "", nil })
	for i := 1; i <= 2; i++ {
		if _, err := oneshotAsk(t, ctl); err != nil {
			t.Fatal(err)
		}
		if looks.Load() != int32(i) || loads.Load() != int32(i) {
			t.Fatalf("after ask %d: %d looks, %d loads", i, looks.Load(), loads.Load())
		}
	}
}

// TestOneshotLookOnlyAfterLastCoarseLoad: coarse loads read again; the
// look runs once, on the last load only.
func TestOneshotLookOnlyAfterLastCoarseLoad(t *testing.T) {
	const vroot = "/remote/oneshot-coarse"
	var looks, loadAtLook atomic.Int32
	var loadsP *atomic.Int32
	w, ctl, loads := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		cs, f := coarseRemoteCS(vroot)
		return cs, f, nil
	}, func(context.Context, *changeset.ChangeSet) (string, error) {
		looks.Add(1)
		loadAtLook.Store(loadsP.Load())
		return "main.go", nil
	})
	loadsP = loads
	v, err := oneshotAsk(t, ctl)
	if err != nil {
		t.Fatal(err)
	}
	if loads.Load() != coarseTries+1 {
		t.Fatalf("premise: %d loads, want %d (a ladder kept coarse)", loads.Load(), coarseTries+1)
	}
	if looks.Load() != 1 || loadAtLook.Load() != coarseTries+1 {
		t.Fatalf("%d looks, the first after load %d; want one, after load %d", looks.Load(), loadAtLook.Load(), coarseTries+1)
	}
	if first := oneshotFirst(v.Text); first != oneshotHead(w, false) {
		t.Fatalf("first line %q, want WITHDRAWN", first)
	}
}

// TestOneshotLookNoneAfterFailedRetry: a coarse load read again that then
// fails answers the load's error with no look and no further loads.
func TestOneshotLookNoneAfterFailedRetry(t *testing.T) {
	const vroot = "/remote/oneshot-retryfail"
	var looks atomic.Int32
	_, ctl, loads := remoteOneshot(t, vroot, func(n int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		if n > 1 {
			return nil, nil, errors.New("the host went away")
		}
		cs, f := coarseRemoteCS(vroot)
		return cs, f, nil
	}, func(context.Context, *changeset.ChangeSet) (string, error) { looks.Add(1); return "", nil })
	v, err := oneshotAsk(t, ctl)
	if err == nil {
		t.Fatalf("a failed load answered %q", oneshotFirst(v.Text))
	}
	if looks.Load() != 0 || loads.Load() != 2 {
		t.Fatalf("%d looks, %d loads; want 0 looks, 2 loads", looks.Load(), loads.Load())
	}
}

// TestOneshotLookNoneWhenCancelledLate: an ask cancelled at the load's end
// starts no look and answers cancelled.
func TestOneshotLookNoneWhenCancelledLate(t *testing.T) {
	const vroot = "/remote/oneshot-cancel"
	var looks atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		cancel() // the ask goes as the load returns
		cs, f := makeSyntheticRemoteCS(vroot)
		return cs, f, nil
	}, func(context.Context, *changeset.ChangeSet) (string, error) { looks.Add(1); return "", nil })
	_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeCancelled {
		t.Fatalf("a cancelled ask answered %v, want cancelled", err)
	}
	if looks.Load() != 0 {
		t.Fatalf("%d looks after the ask was cancelled", looks.Load())
	}
}

// TestOneshotLookCloseCancelsIt: Close during the look cancels the look's
// context and waits for it; the ask answers closed.
func TestOneshotLookCloseCancelsIt(t *testing.T) {
	const vroot = "/remote/oneshot-closelook"
	inLook := make(chan struct{})
	var sawCancel, ended atomic.Bool
	w, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		cs, f := makeSyntheticRemoteCS(vroot)
		return cs, f, nil
	}, func(ctx context.Context, _ *changeset.ChangeSet) (string, error) {
		close(inLook)
		select {
		case <-ctx.Done():
			sawCancel.Store(true)
		case <-time.After(5 * time.Second):
		}
		time.Sleep(50 * time.Millisecond)
		ended.Store(true)
		return "", ctx.Err()
	})
	done := make(chan error, 1)
	go func() { _, err := oneshotAsk(t, ctl); done <- err }()
	<-inLook
	w.Close()
	if !ended.Load() || !sawCancel.Load() {
		t.Fatalf("Close returned with the look ended %v, cancelled %v", ended.Load(), sawCancel.Load())
	}
	err := <-done
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeClosed {
		t.Fatalf("the ask answered %v, want closed", err)
	}
}

// TestOneshotLookKeyNameWithFramesLive: a file open, frames ticking, the
// review tab hidden, capture flipping on another goroutine while the one-shot
// builds a head with the reload key's name (run with -race).
func TestOneshotLookKeyNameWithFramesLive(t *testing.T) {
	base, wk := rtFiles(3)
	g := rtOpen(t, base, wk)
	g.w.Run(g.h, CmdReviewPane)
	g.frame()
	g.w.Run(g.h, CmdTabClose)
	g.frame()
	if g.w.reviewShown() {
		t.Fatal("premise: the review tab is hidden")
	}
	was := reviewMoved
	reviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) { return "main.go", nil }
	t.Cleanup(func() { reviewMoved = was })
	ctl := NewControl(g.w, wire.NewHub(nil))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for on := false; ; on = !on {
			select {
			case <-stop:
				return
			default:
			}
			g.w.SetCapture(on)
			time.Sleep(50 * time.Microsecond)
		}
	}()
	var text string
	_, _, err := g.serve(t, func() error {
		for i := 0; i < 3; i++ {
			v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			if err != nil {
				return err
			}
			text = v.Text
		}
		return nil
	})
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if first := oneshotFirst(text); !strings.HasPrefix(first, "WITHDRAWN (") {
		t.Fatalf("first line %q, want a WITHDRAWN head", first)
	}
}

// TestOneshotLookLaterPage: every page ask is its own load and look, and
// the head is a line of page 1. A later page whose own look found a change
// or did not finish is never a bare page: asked with page 1's version
// (kgz review text --all) it is refused as changed (the head moved the
// hash); asked with no version it is refused with words to ask page 1
// again. A clean look answers the page as before, with a version or not.
func TestOneshotLookLaterPage(t *testing.T) {
	const refusal = "the review changed or could not be checked since it was loaded (page 1 says which): ask again from page 1, or ask page 2 with page 1's version"
	for _, tc := range []struct {
		name  string
		look  func(context.Context, *changeset.ChangeSet) (string, error)
		clean bool
	}{
		{"moved", func(context.Context, *changeset.ChangeSet) (string, error) { return "a.go", nil }, false},
		{"error", func(context.Context, *changeset.ChangeSet) (string, error) { return "", errors.New("disk") }, false},
		{"clean", func(context.Context, *changeset.ChangeSet) (string, error) { return "", nil }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := rt3Repo(t)
			var later atomic.Bool
			_, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
				c.ReviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
					if later.Load() {
						return tc.look(ctx, cs)
					}
					return "", nil
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ask := func(page int, version string) (wire.ViewInfo, error) {
				return ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: page, Version: version})
			}
			p1, err := ask(0, "")
			if err != nil {
				t.Fatal(err)
			}
			if p1.Pages < 2 || strings.HasPrefix(p1.Text, "WITHDRAWN") || strings.HasPrefix(p1.Text, "NOT CHECKED") {
				t.Fatalf("premise: a clean page 1 of 2+ pages, got %d pages, %q", p1.Pages, oneshotFirst(p1.Text))
			}
			p2, err := ask(2, p1.Version)
			if err != nil {
				t.Fatalf("premise: page 2 of a clean version: %v", err)
			}
			later.Store(true)
			for _, version := range []string{p1.Version, ""} {
				v, err := ask(2, version)
				if tc.clean {
					if err != nil || v.Text != p2.Text || v.Version != p1.Version {
						t.Fatalf("page 2 (version %q) after a clean look: err %v, same text %v", version, err, v.Text == p2.Text)
					}
					continue
				}
				var we *wire.Error
				if !errors.As(err, &we) || we.Code != wire.CodeBadRequest {
					t.Fatalf("page 2 (version %q) after its look said %s: err %v, page %q", version, tc.name, err, oneshotFirst(v.Text))
				}
				if version != "" && !strings.HasPrefix(we.Msg, "the review changed since version ") {
					t.Fatalf("page 2 with a version: %q, want CheckVersion's refusal", we.Msg)
				}
				if version == "" && we.Msg != refusal {
					t.Fatalf("page 2 with no version: %q, want %q", we.Msg, refusal)
				}
			}
			if _, err := ask(0, ""); err != nil {
				t.Fatalf("page 1 is still answered: %v", err)
			}
		})
	}
}
