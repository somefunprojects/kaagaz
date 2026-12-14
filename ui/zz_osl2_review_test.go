package ui

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

type panicStringer struct{}

func (panicStringer) String() string { panic("String() itself panicked") }
func (panicStringer) Error() string  { panic("Error() itself panicked") }

// Attack 1: with Strict false and OnServiceDown set, a panic inside the look
// (nil-map write, nil dereference, or a panic value whose String()/Error()
// panics) must report once to OnServiceDown("review", "ui: review text look",
// ...) with OnPanic=0, panics=0, no strip note, answer NOT CHECKED, and let
// the next ask answer cleanly. runtime.Goexit is not a panic (recover() is nil,
// as across the review layer's safego.Catch): it still answers NOT CHECKED
// with OnServiceDown=0, OnPanic=0, panics=0, no strip note, and next ask clean.
func TestZZOsl2PanicVariants(t *testing.T) {
	cases := []struct {
		name     string
		wantDown int32
		look     func(context.Context, *changeset.ChangeSet) (string, error)
	}{
		{
			name:     "nil_map_write",
			wantDown: 1,
			look: func(context.Context, *changeset.ChangeSet) (string, error) {
				var m map[string]int
				m["k"] = 1
				return "", nil
			},
		},
		{
			name:     "runtime_error_nil_deref",
			wantDown: 1,
			look: func(context.Context, *changeset.ChangeSet) (string, error) {
				var p *int
				*p = 42
				return "", nil
			},
		},
		{
			name:     "panicking_stringer_and_error",
			wantDown: 1,
			look: func(context.Context, *changeset.ChangeSet) (string, error) {
				panic(panicStringer{})
			},
		},
		{
			name:     "runtime_goexit",
			wantDown: 0,
			look: func(context.Context, *changeset.ChangeSet) (string, error) {
				runtime.Goexit()
				return "", nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := makeGitNoFileRepo(t)
			var onPanic, onDown atomic.Int32
			var downMu sync.Mutex
			var downSvc, downWhat string
			var calls atomic.Int32
			w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
				c.Strict = false
				c.OnPanic = func(string, any, []byte) { onPanic.Add(1) }
				c.OnServiceDown = func(service, what string, _ any, _ []byte) {
					downMu.Lock()
					downSvc, downWhat = service, what
					downMu.Unlock()
					onDown.Add(1)
				}
				c.ReviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
					if calls.Add(1) == 1 {
						return tc.look(ctx, cs)
					}
					return "", nil
				}
			})

			v, err := oneshotAsk(t, ctl)
			if err != nil {
				t.Fatalf("oneshotAsk: %v", err)
			}
			if first := oneshotFirst(v.Text); first != oneshotHead(w, true) {
				t.Fatalf("first line = %q, want %q", first, oneshotHead(w, true))
			}
			n, _ := w.Panics()
			w.mu.Lock()
			note := w.panicNote
			w.mu.Unlock()
			downMu.Lock()
			svc, what := downSvc, downWhat
			downMu.Unlock()
			if onPanic.Load() != 0 || onDown.Load() != tc.wantDown || n != 0 || note {
				t.Fatalf("got OnPanic=%d OnServiceDown=%d (service=%q, what=%q) panics=%d note=%v; want OnPanic=0 OnServiceDown=%d panics=0 note=false",
					onPanic.Load(), onDown.Load(), svc, what, n, note, tc.wantDown)
			}
			if tc.wantDown == 1 && (svc != "review" || !strings.Contains(what, "review text look")) {
				t.Fatalf("OnServiceDown got service=%q what=%q; want service=\"review\" and what containing \"review text look\"", svc, what)
			}
			// Subsequent ask still answers cleanly without a head.
			v2, err := oneshotAsk(t, ctl)
			if err != nil {
				t.Fatalf("second oneshotAsk: %v", err)
			}
			if first := oneshotFirst(v2.Text); strings.HasPrefix(first, "NOT CHECKED") || strings.HasPrefix(first, "WITHDRAWN") {
				t.Fatalf("second ask unexpectedly headed: %q", first)
			}
		})
	}
}

// Attack 2: Close waits even if the look ignores its context, and a caller
// context cancel waits for the look to finish before returning CodeCancelled
// (so nothing writes reviewTextOnce locals after it returns).
func TestZZOsl2CloseAndCancelJoinLook(t *testing.T) {
	t.Run("close_waits_for_look_ignoring_ctx", func(t *testing.T) {
		inLook := make(chan struct{})
		var lookDone atomic.Bool
		const vroot = "/remote/osl2-close-ignore-ctx"
		w, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f := makeSyntheticRemoteCS(vroot)
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			close(inLook)
			time.Sleep(150 * time.Millisecond)
			lookDone.Store(true)
			return "main.go", nil
		})

		done := make(chan error, 1)
		go func() {
			_, err := oneshotAsk(t, ctl)
			done <- err
		}()
		<-inLook
		w.Close()
		if !lookDone.Load() {
			t.Fatal("Workspace.Close returned before look ignoring ctx finished")
		}
		err := <-done
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeClosed {
			t.Fatalf("ask err = %v, want CodeClosed", err)
		}
	})

	t.Run("caller_cancel_waits_for_look_and_answers_cancelled", func(t *testing.T) {
		inLook := make(chan struct{})
		var lookDone atomic.Bool
		const vroot = "/remote/osl2-cancel-join"
		_, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f := makeSyntheticRemoteCS(vroot)
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			close(inLook)
			time.Sleep(120 * time.Millisecond)
			lookDone.Store(true)
			return "main.go", nil
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			done <- err
		}()
		<-inLook
		cancel()
		err := <-done
		if !lookDone.Load() {
			t.Fatal("Show returned on cancel before look goroutine finished")
		}
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeCancelled {
			t.Fatalf("ask err = %v, want CodeCancelled", err)
		}
	})
}

// Attack 3: Concurrent kgz review text asks with live frames and SetCapture
// flipping on another goroutine (run under -race).
func TestZZOsl2ConcurrentAsksAndLiveFrames(t *testing.T) {
	base, wk := rtFiles(3)
	g := rtOpen(t, base, wk)
	g.w.Run(g.h, CmdReviewPane)
	g.frame()
	g.w.Run(g.h, CmdTabClose)
	g.frame()
	if g.w.reviewShown() {
		t.Fatal("premise: review pane is hidden")
	}
	was := reviewMoved
	reviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
		time.Sleep(10 * time.Millisecond)
		return "main.go", nil
	}
	t.Cleanup(func() { reviewMoved = was })

	ctl := NewControl(g.w, wire.NewHub(nil))
	stop := make(chan struct{})
	var capWG sync.WaitGroup
	capWG.Add(1)
	go func() {
		defer capWG.Done()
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

	_, _, err := g.serve(t, func() error {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		texts := make([]string, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				for round := 0; round < 3; round++ {
					v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
					if err != nil {
						errs[idx] = err
						return
					}
					texts[idx] = v.Text
				}
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				return err
			}
			if first := oneshotFirst(texts[i]); !strings.HasPrefix(first, "WITHDRAWN (") {
				t.Errorf("caller %d first line = %q, want WITHDRAWN", i, first)
			}
		}
		return nil
	})
	close(stop)
	capWG.Wait()
	if err != nil {
		t.Fatal(err)
	}
}

// Attack 4: Coarse ladder edge cases (refined on retry, panicking retry,
// torn retry, kept-coarse).
func TestZZOsl2CoarseLadderEdgeCases(t *testing.T) {
	t.Run("refined_on_retry_runs_look_once_on_last", func(t *testing.T) {
		const vroot = "/remote/osl2-refined"
		var looks, lookAtLoad atomic.Int32
		var loadsP *atomic.Int32
		w, ctl, loads := remoteOneshot(t, vroot, func(n int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			if n == 1 {
				cs, f := coarseRemoteCS(vroot)
				return cs, f, nil
			}
			cs, f := makeSyntheticRemoteCS(vroot)
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			looks.Add(1)
			lookAtLoad.Store(loadsP.Load())
			return "", nil
		})
		loadsP = loads
		_ = w
		if _, err := oneshotAsk(t, ctl); err != nil {
			t.Fatal(err)
		}
		if loads.Load() != 2 || looks.Load() != 1 || lookAtLoad.Load() != 2 {
			t.Fatalf("loads=%d looks=%d lookAtLoad=%d; want 2, 1, 2", loads.Load(), looks.Load(), lookAtLoad.Load())
		}
	})

	t.Run("panicking_retry_no_look_no_spin", func(t *testing.T) {
		const vroot = "/remote/osl2-retry-panic"
		var looks, onPanic atomic.Int32
		panicCh := make(chan struct{}, 1)
		var loads atomic.Int32
		_, ctl := newEmptyGitWorkspace(t, vroot, func(c *Config) {
			c.RootCanonical = true
			c.Remote = true
			c.Strict = false
			c.OnPanic = func(string, any, []byte) {
				onPanic.Add(1)
				select {
				case panicCh <- struct{}{}:
				default:
				}
			}
			c.ReviewLoad = func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				if loads.Add(1) > 1 {
					panic("retry load panicked")
				}
				cs, f := coarseRemoteCS(vroot)
				return cs, f, nil
			}
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				looks.Add(1)
				return "", nil
			}
		})
		if _, err := oneshotAsk(t, ctl); err == nil {
			t.Fatal("expected error when retry load panicked")
		}
		select {
		case <-panicCh:
		case <-time.After(2 * time.Second):
			t.Fatal("OnPanic was not called for panicking retry load")
		}
		if looks.Load() != 0 || loads.Load() != 2 || onPanic.Load() != 1 {
			t.Fatalf("looks=%d loads=%d onPanic=%d; want 0, 2, 1", looks.Load(), loads.Load(), onPanic.Load())
		}
	})

	t.Run("torn_retry_breaks_without_spinning", func(t *testing.T) {
		const vroot = "/remote/osl2-retry-torn"
		var looks atomic.Int32
		_, ctl, loads := remoteOneshot(t, vroot, func(n int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			if n == 1 {
				cs, f := coarseRemoteCS(vroot)
				return cs, f, nil
			}
			cs, f := makeSyntheticRemoteCS(vroot)
			cs.Torn = true
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			looks.Add(1)
			return "", nil
		})
		if _, err := oneshotAsk(t, ctl); err != nil {
			t.Fatal(err)
		}
		if loads.Load() != 2 {
			t.Fatalf("loads=%d, want 2 (no spin)", loads.Load())
		}
		// Notice: on a torn final load (res.torn == true), reviewTextOnce breaks
		// out of the retry loop without spinning and runs look once on that final load.
		if looks.Load() != 1 {
			t.Fatalf("looks=%d on final torn load, want 1", looks.Load())
		}
	})
}

// Attack 5: Marked items, error+path, cancelled/closed never headed, small room
// cutting NOT CHECKED cleanly across pages without losing any part of the head.
func TestZZOsl2HeadsPagingAndSmallRoom(t *testing.T) {
	t.Run("marked_items_not_bare_after_moved_or_error", func(t *testing.T) {
		const vroot = "/remote/osl2-marked"
		cs0, _ := makeSyntheticRemoteCS(vroot)
		l0, err := ledger.Build(cs0)
		if err != nil {
			t.Fatal(err)
		}
		store := reviewdoc.NewMemStore()
		sess, err := reviewdoc.Open(store, l0, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range sess.Doc().Items {
			if err := sess.Mark(it.Content); err != nil {
				t.Fatal(err)
			}
		}

		var mode atomic.Int32 // 0: clean, 1: moved, 2: err, 3: panic
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		w, err := NewEmpty(Config{
			Root: vroot, RootCanonical: true, Remote: true, AutoBase: true,
			Layout: LayoutFile, Font: testFont(), Book: book, Marks: store,
			Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
			Strict: false,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				cs, f := makeSyntheticRemoteCS(vroot)
				return cs, f, nil
			},
			ReviewMoved: func(context.Context, *changeset.ChangeSet) (string, error) {
				switch mode.Load() {
				case 1:
					return "main.go", nil
				case 2:
					return "main.go", errors.New("look failed")
				case 3:
					panic("look boom")
				default:
					return "", nil
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.Close)
		ctl := NewControl(w, wire.NewHub(nil))

		// Clean -> no head.
		v0, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatal(err)
		}
		if first := oneshotFirst(v0.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("clean marked review got head: %q", first)
		}
		if !strings.Contains(v0.Text, "[x]") {
			t.Fatalf("premise: expected reviewed mark in clean text:\n%s", v0.Text)
		}

		// Moved -> WITHDRAWN.
		mode.Store(1)
		v1, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatal(err)
		}
		if first := oneshotFirst(v1.Text); first != oneshotHead(w, false) {
			t.Fatalf("moved first line = %q, want %q", first, oneshotHead(w, false))
		}

		// Error with path -> NOT CHECKED.
		mode.Store(2)
		v2, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatal(err)
		}
		if first := oneshotFirst(v2.Text); first != oneshotHead(w, true) {
			t.Fatalf("error first line = %q, want %q", first, oneshotHead(w, true))
		}

		// Panic -> NOT CHECKED.
		mode.Store(3)
		v3, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatal(err)
		}
		if first := oneshotFirst(v3.Text); first != oneshotHead(w, true) {
			t.Fatalf("panic first line = %q, want %q", first, oneshotHead(w, true))
		}
	})

	t.Run("small_room_keeps_entire_not_checked_head_and_head_only_on_page1", func(t *testing.T) {
		const vroot = "/remote/osl2-small-room"
		w, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f := makeSyntheticRemoteCS(vroot)
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			return "", errors.New("boom")
		})
		// Find a FrameMax whose PageRoom is between 64 and 75 bytes (< len(NotCheckedReload)).
		frameMax := 0
		for fm := 180; fm <= 512; fm += 4 {
			if rm, err := wire.PageRoom(fm, wire.ViewInfo{Kind: wire.ShowReview}); err == nil && rm >= 64 {
				frameMax = fm
				break
			}
		}
		if frameMax == 0 {
			t.Fatal("could not find small valid FrameMax")
		}
		var full strings.Builder
		version := ""
		var pages int
		for page := 1; ; page++ {
			v, err := ctl.Show(context.Background(), wire.ShowRequest{
				Kind: wire.ShowReview, AsText: true,
				FrameMax: frameMax, Page: page, Version: version,
			})
			if err != nil {
				t.Fatalf("page %d: %v", page, err)
			}
			if page == 1 {
				version = v.Version
				pages = v.Pages
				if pages < 2 {
					t.Fatalf("premise: expected multi-page at MinMaxFrame, got %d pages", pages)
				}
			} else if strings.Contains(v.Text, "NOT CHECKED") {
				t.Fatalf("page %d unexpectedly repeated NOT CHECKED: %q", page, v.Text)
			}
			full.WriteString(v.Text)
			if v.Page >= v.Pages {
				break
			}
		}
		wantHead := oneshotHead(w, true)
		if first := oneshotFirst(full.String()); first != wantHead {
			t.Fatalf("joined first line = %q, want %q", first, wantHead)
		}
	})

	t.Run("cancelled_after_moved_look_answers_cancelled", func(t *testing.T) {
		const vroot = "/remote/osl2-cancel-after-look"
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f := makeSyntheticRemoteCS(vroot)
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			cancel()
			return "main.go", nil
		})
		_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeCancelled {
			t.Fatalf("err = %v, want CodeCancelled", err)
		}
	})
}

// Attack 6: When review pane IS shown, answers from reviewPages (no one-shot look);
// when review pane is hidden, one-shot look does not touch rv/chk look state.
func TestZZOsl2PaneShownAndPaneStateUntouched(t *testing.T) {
	base, wk := rtFiles(2)
	g := rtOpen(t, base, wk)

	// Open review pane (rtOpen already loaded and settled the review).
	g.w.Run(g.h, CmdReviewPane)
	g.frame()
	if !g.w.reviewShown() {
		t.Fatal("premise: review pane must be shown")
	}

	var oneShotCalls atomic.Int32
	g.w.cfg.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
		oneShotCalls.Add(1)
		return "main.go", nil
	}

	ctl := NewControl(g.w, wire.NewHub(nil))
	var shownText string
	_, _, err := g.serve(t, func() error {
		v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		if err != nil {
			return err
		}
		shownText = v.Text
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if oneShotCalls.Load() != 0 {
		t.Fatalf("ReviewMoved called %d times while review pane was shown, want 0", oneShotCalls.Load())
	}
	if strings.HasPrefix(oneshotFirst(shownText), "WITHDRAWN") {
		t.Fatalf("shown review text unexpectedly headed WITHDRAWN: %q", oneshotFirst(shownText))
	}

	// Now switch away from the review tab so it is hidden, settle any in-flight
	// pane look, and record pane look state.
	g.w.Run(g.h, CmdTabClose)
	g.frame()
	g.rest()
	g.settle(t)
	if g.w.reviewShown() {
		t.Fatal("premise: review pane must be hidden after CmdTabClose")
	}
	if g.w.rv.looking {
		t.Fatal("premise: pane look still running after settle")
	}
	g.w.rv.moved = "kept.go"
	g.w.rv.unchecked = true
	g.w.rv.unsure = true
	wantFullNext := time.Now().Add(time.Hour)
	g.w.rv.fullNext = wantFullNext
	g.w.mu.Lock()
	wantTreeRes := g.w.treeRes
	wantChkCS := g.w.chk.cs
	wantChkOn := g.w.chk.on
	g.w.mu.Unlock()

	// Make one-shot error (NOT CHECKED) and verify none of the pane state changes.
	g.w.cfg.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
		oneShotCalls.Add(1)
		return "", errors.New("one-shot look err")
	}
	var hiddenText string
	_, _, err = g.serve(t, func() error {
		v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		if err != nil {
			return err
		}
		hiddenText = v.Text
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if oneShotCalls.Load() != 1 {
		t.Fatalf("ReviewMoved calls = %d, want 1", oneShotCalls.Load())
	}
	if oneshotFirst(hiddenText) != oneshotHead(g.w, true) {
		t.Fatalf("hidden first line = %q, want NOT CHECKED", oneshotFirst(hiddenText))
	}
	if g.w.rv.looking || g.w.rv.moved != "kept.go" || !g.w.rv.unchecked || !g.w.rv.unsure || !g.w.rv.fullNext.Equal(wantFullNext) {
		t.Fatalf("pane rv look state mutated: looking=%v moved=%q unchecked=%v unsure=%v fullNext=%v",
			g.w.rv.looking, g.w.rv.moved, g.w.rv.unchecked, g.w.rv.unsure, g.w.rv.fullNext)
	}
	g.w.mu.Lock()
	gotTreeRes, gotChkCS, gotChkOn := g.w.treeRes, g.w.chk.cs, g.w.chk.on
	g.w.mu.Unlock()
	if gotTreeRes != wantTreeRes || gotChkCS != wantChkCS || gotChkOn != wantChkOn {
		t.Fatalf("pane chk/treeRes mutated")
	}
}

// Attack 7: Remote workspace uses cfg.ReviewMoved (not package var reviewMoved)
// once per ask; nil ChangeSet returns load error with no look.
func TestZZOsl2RemoteConfigAndNilChangeSet(t *testing.T) {
	was := reviewMoved
	reviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
		panic("package var reviewMoved must not be used when cfg.ReviewMoved is set")
	}
	t.Cleanup(func() { reviewMoved = was })

	const vroot = "/remote/osl2-cfg-only"
	var cfgCalls atomic.Int32
	w, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		cs, f := makeSyntheticRemoteCS(vroot)
		return cs, f, nil
	}, func(context.Context, *changeset.ChangeSet) (string, error) {
		cfgCalls.Add(1)
		return "main.go", nil
	})
	v, err := oneshotAsk(t, ctl)
	if err != nil {
		t.Fatal(err)
	}
	if cfgCalls.Load() != 1 || oneshotFirst(v.Text) != oneshotHead(w, false) {
		t.Fatalf("calls=%d first=%q", cfgCalls.Load(), oneshotFirst(v.Text))
	}

	// Nil ChangeSet returned from ReviewLoad -> load error, 0 looks.
	var nilLooks atomic.Int32
	_, nilCtl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		return nil, nil, nil
	}, func(context.Context, *changeset.ChangeSet) (string, error) {
		nilLooks.Add(1)
		return "", nil
	})
	if _, err := oneshotAsk(t, nilCtl); err == nil {
		t.Fatal("expected error for nil ChangeSet")
	}
	if nilLooks.Load() != 0 {
		t.Fatalf("looks=%d on nil ChangeSet, want 0", nilLooks.Load())
	}
}

// Extra question: Asking kgz review text again after WITHDRAWN or NOT CHECKED
// runs a fresh load and fresh look each ask, including on every page of --all.
func TestZZOsl2AskAgainAndAllPagesFreshLoadAndLook(t *testing.T) {
	const vroot = "/remote/osl2-ask-again"
	var step atomic.Int32
	w, ctl, loads := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		cs, f := makeSyntheticRemoteCS(vroot)
		return cs, f, nil
	}, func(context.Context, *changeset.ChangeSet) (string, error) {
		switch step.Add(1) {
		case 1:
			return "main.go", nil // ask 1: WITHDRAWN
		case 2:
			return "", errors.New("transient") // ask 2: NOT CHECKED
		default:
			return "", nil // ask 3 + pages of --all: clean
		}
	})

	v1, err := oneshotAsk(t, ctl)
	if err != nil || oneshotFirst(v1.Text) != oneshotHead(w, false) {
		t.Fatalf("ask 1: err=%v first=%q", err, oneshotFirst(v1.Text))
	}
	v2, err := oneshotAsk(t, ctl)
	if err != nil || oneshotFirst(v2.Text) != oneshotHead(w, true) {
		t.Fatalf("ask 2: err=%v first=%q", err, oneshotFirst(v2.Text))
	}
	v3, err := oneshotAsk(t, ctl)
	if err != nil {
		t.Fatalf("ask 3: %v", err)
	}
	if first := oneshotFirst(v3.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
		t.Fatalf("ask 3 after WITHDRAWN/NOT CHECKED still headed: %q", first)
	}
	if loads.Load() != 3 || step.Load() != 3 {
		t.Fatalf("loads=%d looks=%d, want 3 and 3", loads.Load(), step.Load())
	}

	// Multi-page (--all pattern) runs a fresh load and fresh look per page.
	frameMax := 0
	for fm := 180; fm <= 512; fm += 4 {
		if rm, err := wire.PageRoom(fm, wire.ViewInfo{Kind: wire.ShowReview}); err == nil && rm >= 64 {
			frameMax = fm
			break
		}
	}
	if frameMax == 0 {
		t.Fatal("could not find small valid FrameMax")
	}
	loadsBefore := loads.Load()
	looksBefore := step.Load()
	p1, err := ctl.Show(context.Background(), wire.ShowRequest{
		Kind: wire.ShowReview, AsText: true, FrameMax: frameMax, Page: 1,
	})
	if err != nil || p1.Pages < 2 {
		t.Fatalf("page 1: err=%v pages=%d", err, p1.Pages)
	}
	p2, err := ctl.Show(context.Background(), wire.ShowRequest{
		Kind: wire.ShowReview, AsText: true, FrameMax: frameMax, Page: 2, Version: p1.Version,
	})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if loads.Load()-loadsBefore != 2 || step.Load()-looksBefore != 2 {
		t.Fatalf("2-page fetch ran %d loads and %d looks, want 2 and 2", loads.Load()-loadsBefore, step.Load()-looksBefore)
	}
	_ = p2
}
