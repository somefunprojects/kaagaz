package embed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func makeTourStop(text, path string, from, to int) wire.TourPart {
	return wire.TourPart{
		Text: text,
		Stop: &wire.Ref{Path: path, Lines: &wire.LineRange{From: from, To: to}},
	}
}

// TestEditorShowTourMatchesSocket compares Editor.Show against the control
// socket (Serve -> lateControl.Show) on both a valid tour and refused tours:
// ViewInfo and refusal Code/Msg must match identically, and Origin defaults to
// "host".
func TestEditorShowTourMatchesSocket(t *testing.T) {
	fix := newTableNoOpenFixture(t)
	goodReq := wire.ShowRequest{
		Kind:  wire.ShowTour,
		Title: "Walkthrough",
		Tour: []wire.TourPart{
			{Lines: []string{"Overview of a and b."}},
			makeTourStop("First stop.", "a.go", 1, 3),
			makeTourStop("Second stop.", "b.go", 1, 2),
		},
	}

	// 1. Valid tour via Editor.Show vs socket: ViewInfo matches, Origin says "host".
	var infos [2]wire.ViewInfo
	var notes [2]string
	for i, viaSocket := range []bool{false, true} {
		r := newRig(t, Options{Root: fix.root})
		var cl *wire.Client
		if viaSocket {
			l := inproc.Listen("show-match-good")
			if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1", Lookups: LookupIndex}); err != nil {
				t.Fatal(err)
			}
			var err error
			cl, err = dial(t, l, "ws-1", answerWait)
			if err != nil {
				t.Fatal(err)
			}
		}
		r.open("a.go", Lines{})
		r.settle()

		var err error
		if viaSocket {
			infos[i], err = answersWithin(t, "socket tour", func(ctx context.Context) (wire.ViewInfo, error) {
				return cl.Show(ctx, goodReq)
			})
		} else {
			infos[i], err = answersWithin(t, "inproc tour", func(ctx context.Context) (wire.ViewInfo, error) {
				return r.ed.Show(ctx, goodReq)
			})
		}
		if err != nil {
			t.Fatalf("viaSocket=%v: %v", viaSocket, err)
		}
		r.settle()
		r.onWS(func(ws *ui.Workspace, _ port.Host) {
			notes[i] = ws.Message()
		})
		var dump string
		waitFor(t, "tour excerpts rendered", func() bool {
			r.onWS(func(ws *ui.Workspace, _ port.Host) { dump = ws.MultibufferDump() })
			return strings.Contains(dump, "First stop.") && strings.Contains(dump, "Second stop.")
		})
	}
	if !reflect.DeepEqual(infos[0], infos[1]) {
		t.Fatalf("ViewInfo differed:\n  inproc: %+v\n  socket: %+v", infos[0], infos[1])
	}
	if !strings.Contains(notes[0], "from host") || strings.Contains(notes[0], "kgz") {
		t.Fatalf("in-process Show note %q: want origin to say host, not kgz", notes[0])
	}

	// Explicit custom From.Program is preserved.
	rCustom := newRig(t, Options{Root: fix.root})
	rCustom.open("a.go", Lines{})
	rCustom.settle()
	customReq := goodReq
	customReq.From = wire.Origin{Program: "my-harness", Session: "s1"}
	if _, err := answersWithin(t, "custom origin", func(ctx context.Context) (wire.ViewInfo, error) {
		return rCustom.ed.Show(ctx, customReq)
	}); err != nil {
		t.Fatal(err)
	}
	rCustom.settle()
	var customMsg string
	rCustom.onWS(func(ws *ui.Workspace, _ port.Host) { customMsg = ws.Message() })
	if !strings.Contains(customMsg, "from my-harness in session s1") {
		t.Fatalf("custom From note %q", customMsg)
	}

	// 2. Refused tours: every reason, identical Code and Msg between in-process and socket.
	badCases := []struct {
		name string
		want []string
		req  wire.ShowRequest
	}{
		{
			name: "multi_stop_failures",
			want: []string{"3 of 4 stops cannot be shown; nothing was shown", "missing.go:1-2", "b.go:2-40: the file has", "overlaps"},
			req: wire.ShowRequest{
				Kind:  wire.ShowTour,
				Title: "Bad stops",
				Tour: []wire.TourPart{
					makeTourStop("ok", "a.go", 1, 3),
					makeTourStop("missing", "missing.go", 1, 2),
					makeTourStop("past end", "b.go", 2, 40),
					makeTourStop("overlap", "a.go", 2, 4),
				},
			},
		},
		{
			name: "check_tour_limits",
			want: []string{"no title", "names 70 lines (limit 60)", "has 70 words (limit 60)"},
			req: wire.ShowRequest{
				Kind: wire.ShowTour,
				Tour: []wire.TourPart{
					{Lines: []string{strings.Repeat("word ", 70)}},
					makeTourStop("too long", "a.go", 1, 70),
				},
			},
		},
		{
			name: "escape_outside",
			want: []string{"outside", "../escape.go:1-2"},
			req: wire.ShowRequest{
				Kind:  wire.ShowTour,
				Title: "Escape",
				Tour: []wire.TourPart{
					makeTourStop("escape", "../escape.go", 1, 2),
				},
			},
		},
	}
	for _, bc := range badCases {
		t.Run(bc.name, func(t *testing.T) {
			var errs [2]error
			for i, viaSocket := range []bool{false, true} {
				r := newRig(t, Options{Root: fix.root})
				if viaSocket {
					l := inproc.Listen("show-match-bad-" + bc.name)
					if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1", Lookups: LookupIndex}); err != nil {
						t.Fatal(err)
					}
					cl, err := dial(t, l, "ws-1", answerWait)
					if err != nil {
						t.Fatal(err)
					}
					_, errs[i] = answersWithin(t, bc.name, func(ctx context.Context) (wire.ViewInfo, error) {
						return cl.Show(ctx, bc.req)
					})
				} else {
					_, errs[i] = answersWithin(t, bc.name, func(ctx context.Context) (wire.ViewInfo, error) {
						return r.ed.Show(ctx, bc.req)
					})
				}
				if errs[i] == nil {
					t.Fatalf("viaSocket=%v: expected refusal, got nil", viaSocket)
				}
				for _, w := range bc.want {
					if !strings.Contains(errs[i].Error(), w) {
						t.Fatalf("viaSocket=%v: error %q missing %q", viaSocket, errs[i].Error(), w)
					}
				}
			}
			var a, b *wire.Error
			if !errors.As(errs[0], &a) || !errors.As(errs[1], &b) || a.Code != b.Code || a.Msg != b.Msg {
				t.Fatalf("refusal differed between in-process and socket:\n  inproc: %v\n  socket: %v", errs[0], errs[1])
			}
		})
	}
}

// TestEditorShowRefusesUIThread checks that calling Editor.Show on the host's
// main thread, the view's UI goroutine, or inside a synchronous host callback
// (HostKey, OnFocus, OnFocusOut, OnHostPress) returns ErrUIThread immediately
// rather than deadlocking.
func TestEditorShowRefusesUIThread(t *testing.T) {
	req := wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go"}}

	var (
		hostKeyErr, onFocusErr, onFocusOutErr, onHostPressErr error
		hostKeyRan, onFocusRan, onFocusOutRan, onHostPressRan bool
	)
	var ed *Editor
	r := newRig(t, Options{
		Root: localRoot(t),
		HostKey: func(KeyPress) bool {
			_, hostKeyErr = ed.Show(context.Background(), req)
			hostKeyRan = true
			return false
		},
		OnFocus: func(bool, FocusCause) {
			_, onFocusErr = ed.Show(context.Background(), req)
			onFocusRan = true
		},
		OnFocusOut: func(bool) {
			_, onFocusOutErr = ed.Show(context.Background(), req)
			onFocusOutRan = true
		},
		OnHostPress: func() {
			_, onHostPressErr = ed.Show(context.Background(), req)
			onHostPressRan = true
		},
	})
	ed = r.ed
	r.open("a.go", Lines{})
	r.settle()

	// 1. View's UI goroutine (fakeSurface.loop).
	var uiErr error
	done := make(chan struct{})
	go func() {
		r.sf.on(func(port.Client, port.Host) {
			_, uiErr = ed.Show(context.Background(), req)
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Editor.Show deadlocked on view UI goroutine")
	}
	if !errors.Is(uiErr, ErrUIThread) {
		t.Fatalf("on view UI goroutine: got %v, want ErrUIThread", uiErr)
	}

	// 2. Simulated host main thread (OnMainThread == true), even with view parked.
	parked, release := make(chan struct{}), make(chan struct{})
	go r.sf.on(func(port.Client, port.Host) { close(parked); <-release })
	<-parked
	var mainErr error
	mainDone := make(chan struct{})
	go func() {
		r.sf.mainG.Store(uint64(goid()))
		defer r.sf.mainG.Store(0)
		_, mainErr = ed.Show(context.Background(), req)
		close(mainDone)
	}()
	select {
	case <-mainDone:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("Editor.Show deadlocked on host main thread")
	}
	close(release)
	if !errors.Is(mainErr, ErrUIThread) {
		t.Fatalf("on host main thread: got %v, want ErrUIThread", mainErr)
	}

	// 3. Synchronous host callbacks: HostKey, OnFocus, OnFocusOut, OnHostPress.
	_ = r.sf.opts.HostKey(KeyPress{Chars: "a"})
	r.sf.opts.OnFocus(true, FocusHost)
	r.sf.opts.OnFocusOut(false)
	r.sf.opts.OnHostPress()
	for _, c := range []struct {
		name string
		ran  bool
		err  error
	}{
		{"HostKey", hostKeyRan, hostKeyErr},
		{"OnFocus", onFocusRan, onFocusErr},
		{"OnFocusOut", onFocusOutRan, onFocusOutErr},
		{"OnHostPress", onHostPressRan, onHostPressErr},
	} {
		if !c.ran {
			t.Fatalf("%s did not run", c.name)
		}
		if !errors.Is(c.err, ErrUIThread) {
			t.Fatalf("inside %s: got %v, want ErrUIThread", c.name, c.err)
		}
	}
}

// TestEditorShowBeforeReadyAndCtxCancel checks that Editor.Show waits for
// ready (same as the socket path) and respects context cancellation while
// waiting for ready or for a frame.
func TestEditorShowBeforeReadyAndCtxCancel(t *testing.T) {
	root := localRoot(t)

	// 1. Called immediately after newEditor (before ready is guaranteed) waits and succeeds.
	fm := &fakeMaker{}
	ed, err := newEditor(Options{Root: root, OnEvent: func(Event) {}}, fm.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r95Close(ed); <-ed.Done() })
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := ed.Show(ctx, wire.ShowRequest{
		Kind:  wire.ShowTour,
		Title: "Early",
		Tour:  []wire.TourPart{makeTourStop("First.", "a.go", 1, 2)},
	})
	if err != nil {
		t.Fatalf("Show right after New: %v", err)
	}
	if info.Kind != wire.ShowTour || len(info.Refs) != 1 || info.Refs[0].State != wire.Found {
		t.Fatalf("unexpected ViewInfo: %+v", info)
	}

	// 2. Context cancelled while waiting for e.ready.
	edHold := &Editor{
		ready: make(chan struct{}),
		ctx:   context.Background(),
	}
	cctx, ccancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := edHold.Show(cctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go"}})
		errCh <- err
	}()
	time.Sleep(10 * time.Millisecond)
	ccancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ctx cancel while waiting for ready: got %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Show did not return after ctx cancel while waiting for ready")
	}

	// 3. Context cancelled while waiting for a frame (editor ready, view parked).
	rParked := newRig(t, Options{Root: root})
	rParked.open("a.go", Lines{})
	rParked.settle()
	parked, release := make(chan struct{}), make(chan struct{})
	go rParked.sf.on(func(port.Client, port.Host) { close(parked); <-release })
	<-parked
	fctx, fcancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer fcancel()
	_, err = rParked.ed.Show(fctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go"}})
	close(release)
	if err == nil || (!errors.Is(err, wire.ErrClosed) && !errors.Is(err, wire.ErrBusy)) || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("ctx deadline waiting for frame: got %v", err)
	}
}

// TestEditorShowAfterCloseAndSleep checks that Editor.Show after Close, Sleep,
// or CloseDiscard returns wire.ErrClosed (matching the socket path).
func TestEditorShowAfterCloseAndSleep(t *testing.T) {
	req := wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go"}}
	for _, how := range []string{"close", "sleep", "discard"} {
		t.Run(how, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t), StateDir: t.TempDir()})
			r.open("a.go", Lines{})
			r.settle()
			switch how {
			case "close":
				if err := r.ed.Close(); err != nil {
					t.Fatal(err)
				}
			case "sleep":
				if err := r.ed.Sleep(); err != nil {
					t.Fatal(err)
				}
			case "discard":
				r.ed.CloseDiscard()
			}
			<-r.ed.Done()
			_, err := r.ed.Show(context.Background(), req)
			if !errors.Is(err, wire.ErrClosed) {
				t.Fatalf("Show after %s: got %v, want wire.ErrClosed", how, err)
			}
			cctx, ccancel := context.WithCancel(context.Background())
			ccancel()
			_, err = r.ed.Show(cctx, req)
			if !errors.Is(err, wire.ErrClosed) {
				t.Fatalf("Show after %s with cancelled ctx: got %v, want wire.ErrClosed", how, err)
			}
		})
	}
}

// TestEditorShowReviewWithNoFileOpen checks that ShowReview with no file open
// behaves identically to the socket path: errNoFileYet when AsText is false,
// and reviewTextEarly when AsText is true.
func TestEditorShowReviewWithNoFileOpen(t *testing.T) {
	fix := newTableNoOpenFixture(t)
	// Edit a.go in the fixture repo so the review text has real diff content.
	aPath := filepath.Join(fix.root, "a.go")
	orig, err := os.ReadFile(aPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aPath, append(orig, "\nvar AddedForShowTest = 1\n"...), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. ShowReview (not AsText) with no file open -> errNoFileYet, matching socket.
	var reviewErrs [2]error
	for i, viaSocket := range []bool{false, true} {
		r := newRig(t, Options{Root: fix.root})
		if viaSocket {
			l := inproc.Listen("show-rev-noopen")
			if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1", Lookups: LookupIndex}); err != nil {
				t.Fatal(err)
			}
			cl, err := dial(t, l, "ws-1", answerWait)
			if err != nil {
				t.Fatal(err)
			}
			_, reviewErrs[i] = answersWithin(t, "socket review", func(ctx context.Context) (wire.ViewInfo, error) {
				return cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview})
			})
		} else {
			_, reviewErrs[i] = answersWithin(t, "inproc review", func(ctx context.Context) (wire.ViewInfo, error) {
				return r.ed.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview})
			})
		}
	}
	var e0, e1 *wire.Error
	if !errors.As(reviewErrs[0], &e0) || !errors.As(reviewErrs[1], &e1) || e0.Code != e1.Code || e0.Msg != e1.Msg {
		t.Fatalf("ShowReview no-file differed:\n  inproc: %v\n  socket: %v", reviewErrs[0], reviewErrs[1])
	}
	if e0.Code != wire.CodeBusy || !strings.Contains(e0.Msg, "no file is open") {
		t.Fatalf("unexpected ShowReview no-file error: %v", e0)
	}

	// 2. ShowReview (AsText: true) with no file open -> reviewTextEarly, matching socket.
	var textInfos [2]wire.ViewInfo
	for i, viaSocket := range []bool{false, true} {
		r := newRig(t, Options{Root: fix.root})
		if viaSocket {
			l := inproc.Listen("show-revtext-noopen")
			if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1", Lookups: LookupIndex}); err != nil {
				t.Fatal(err)
			}
			cl, err := dial(t, l, "ws-1", answerWait)
			if err != nil {
				t.Fatal(err)
			}
			textInfos[i], err = answersWithin(t, "socket review text", func(ctx context.Context) (wire.ViewInfo, error) {
				return cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			})
			if err != nil {
				t.Fatalf("socket review text: %v", err)
			}
		} else {
			var err error
			textInfos[i], err = answersWithin(t, "inproc review text", func(ctx context.Context) (wire.ViewInfo, error) {
				return r.ed.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			})
			if err != nil {
				t.Fatalf("inproc review text: %v", err)
			}
		}
	}
	if !reflect.DeepEqual(textInfos[0], textInfos[1]) {
		t.Fatalf("reviewTextEarly differed:\n  inproc: %+v\n  socket: %+v", textInfos[0], textInfos[1])
	}
	if !strings.Contains(textInfos[0].Text, "AddedForShowTest") {
		t.Fatalf("reviewTextEarly missing change content:\n%s", textInfos[0].Text)
	}
}
