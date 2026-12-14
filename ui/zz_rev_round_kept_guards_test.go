package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Guard (Attack a): views[r.ID] stores the asked lines (not nil and not the
// "not moved" note), so a subsequent on-time Show of the same view ID jumps to
// the asked lines with no stale note, and the late kept Show publishes zero
// EvFocus events (even with Lines == nil) and does not change c.focus.
func TestZZRevRoundKeptGuardViewsIDRetryAndNoEvFocus(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": roundKeptLines(40),
		"b.go": roundKeptLines(10),
	})
	s.settle()
	hub := wire.NewHub(nil)
	ctl := NewControl(w, hub)

	var evMu sync.Mutex
	var evs []wire.Event
	initialSeen := make(chan struct{}, 1)
	unsub, err := hub.Subscribe(context.Background(), wire.SubscribeRequest{}, func(ev wire.Event) {
		if ev.Kind == wire.EvFocus {
			evMu.Lock()
			evs = append(evs, ev)
			n := len(evs)
			evMu.Unlock()
			if n == 1 {
				select {
				case initialSeen <- struct{}{}:
				default:
				}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	<-initialSeen

	// 1. First Show with ID="v1" asks for a.go:30 and lands late (Kept).
	orderBefore := w.askedOrder()
	usedBefore := w.used.Load()
	infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{
			ID:   "v1",
			Kind: wire.ShowFile,
			Ref:  wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 30, To: 32}},
		})
		infos <- info
		errs <- err
	}()
	roundKeptWaitAsked(t, w, orderBefore)
	w.Event(s.h, port.Stroke{Key: port.KeyRight})
	if w.used.Load() == usedBefore {
		t.Fatal("precondition: KeyRight did not mark screen in use")
	}
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info1 := <-infos
	s.settle()

	if info1.Background || info1.Lines != nil || info1.Note != "not moved to line 30: screen in use" {
		t.Fatalf("late kept Show with ID: got %+v, want Background=false Lines=nil Note='not moved to line 30: screen in use'", info1)
	}
	if f := ctl.focus.Load(); f != nil && f.Lines != nil {
		t.Fatalf("late kept Show updated c.focus to %+v", f)
	}
	evMu.Lock()
	afterLate := len(evs)
	evMu.Unlock()
	if afterLate != 1 {
		t.Fatalf("late kept Show published %d extra EvFocus event(s), want 0", afterLate-1)
	}

	// 2. Subsequent ON-TIME Show with the same ID="v1" must act on the asked lines (30-32) with empty Note.
	infos2, errs2 := make(chan wire.ViewInfo, 1), make(chan error, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{
			ID:   "v1",
			Kind: wire.ShowFile,
			Ref:  wire.Ref{Path: "a.go"},
		})
		infos2 <- info
		errs2 <- err
	}()
	if err := s.pumpUntil(errs2); err != nil {
		t.Fatal(err)
	}
	info2 := <-infos2
	s.settle()

	if info2.Background || info2.Lines == nil || info2.Lines.From != 30 || info2.Lines.To != 32 {
		t.Fatalf("retry Show of view ID: got %+v, want Lines=30-32 Background=false", info2)
	}
	if info2.Note != "" {
		t.Fatalf("retry Show of view ID carried stale Note=%q, want empty", info2.Note)
	}
	if line := keptCaretLine(w, "a.go"); line != 30 {
		t.Fatalf("retry Show of view ID: caret on line %d, want 30", line)
	}
}

// Guard (Attack b & c): line ranges (N is first line), half range / line 0 /
// past-end refusals, cut-to-EOF range, and single-ref ShowRefs late on in-front file.
func TestZZRevRoundKeptGuardLineRangesAndShowRefs(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": roundKeptLines(40),
		"b.go": roundKeptLines(10),
	})
	s.settle()
	ctl := NewControl(w, wire.NewHub(nil))

	// Half range (To=0) and line 0 are refused before landing.
	for _, lr := range []*wire.LineRange{{From: 25, To: 0}, {From: 0, To: 0}, {From: 50, To: 50}} {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{
			Kind: wire.ShowFile,
			Ref:  wire.Ref{Path: "a.go", Lines: lr},
		})
		if err == nil {
			t.Fatalf("Show with invalid/past-end lines %+v succeeded, want refusal", lr)
		}
		var we *wire.Error
		if !errors.As(err, &we) {
			t.Fatalf("Show(%+v): expected *wire.Error, got %T (%v)", lr, err, err)
		}
	}

	// Range 25-35 and range cut at EOF (30-50 on 40-line file) kept late: N is first line.
	for _, tc := range []struct {
		name string
		req  wire.ShowRequest
		want string
	}{
		{
			name: "range_25_35",
			req:  wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 25, To: 35}}},
			want: "not moved to line 25: screen in use",
		},
		{
			name: "range_cut_at_eof",
			req:  wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 30, To: 50}}},
			want: "not moved to line 30: screen in use",
		},
		{
			name: "single_ref_showrefs",
			req:  wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "a.go", Lines: &wire.LineRange{From: 22, To: 24}}}},
			want: "not moved to line 22: screen in use",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orderBefore := w.askedOrder()
			infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
			go func() {
				info, err := ctl.Show(context.Background(), tc.req)
				infos <- info
				errs <- err
			}()
			roundKeptWaitAsked(t, w, orderBefore)
			w.Event(s.h, port.Stroke{Key: port.KeyRight})
			if err := s.pumpUntil(errs); err != nil {
				t.Fatal(err)
			}
			info := <-infos
			s.settle()
			if info.Background || info.Lines != nil || info.Note != tc.want {
				t.Fatalf("%s: got %+v, want Background=false Lines=nil Note=%q", tc.name, info, tc.want)
			}
		})
	}
}

// Guard (First Question): one-pane LayoutFile with a Tour tab covering a.go ->
// late Show of a.go:30 goes to background and ctrl-alt-shift-O shows a.go:30.
func TestZZRevRoundKeptGuardOnePaneCoveredByTour(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": roundKeptLines(40),
		"b.go": roundKeptLines(10),
	})
	w.cfg.Layout = LayoutFile
	s.settle()
	ctl := NewControl(w, wire.NewHub(nil))

	// Show a Tour covering a.go in one-pane LayoutFile.
	infosT, errsT := make(chan wire.ViewInfo, 1), make(chan error, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "Cover Tour",
			Tour: []wire.TourPart{
				{Lines: []string{"Overview."}},
				{Text: "Stop one.", Stop: &wire.Ref{Path: filepath.Join(w.cfg.Root, "b.go"), Lines: &wire.LineRange{From: 1, To: 2}}},
			},
		})
		infosT <- info
		errsT <- err
	}()
	if err := s.pumpUntil(errsT); err != nil {
		t.Fatal(err)
	}
	<-infosT
	s.settle()
	if w.Focus() != "results" {
		t.Fatalf("precondition: tour not in front, focus=%q", w.Focus())
	}

	orderBefore := w.askedOrder()
	infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
	roundKeptWaitAsked(t, w, orderBefore)
	w.Event(s.h, port.Stroke{Key: port.KeyDown})

	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()

	if !info.Background {
		t.Fatalf("one-pane tour covers a.go: Background=false, want true (info=%+v)", info)
	}
	if w.inBg == nil || w.inBg.name != "a.go" {
		t.Fatalf("one-pane tour covers a.go: w.inBg=%+v, want a.go", w.inBg)
	}
	if !strings.Contains(w.Message(), "a.go ready") {
		t.Fatalf("strip=%q, want a.go ready", w.Message())
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
	s.frame()
	if w.Focus() != "file" || w.cur.path != "a.go" || keptCaretLine(w, "a.go") != 30 {
		t.Fatalf("after ctrl-alt-shift-O: focus=%q cur=%q line=%d, want file a.go:30", w.Focus(), w.cur.path, keptCaretLine(w, "a.go"))
	}
}

// Guard (First Question): two-pane LayoutSplit with a.go on paneLeft and b.go
// focused on paneRight. Wide (!lay.onePane): a.go IS in front (Kept). Narrowed
// to one pane (lay.onePane): a.go is hidden behind b.go (Background, ready,
// ctrl-alt-shift-O shows a.go:30).
func TestZZRevRoundKeptGuardTwoPanesWideVsNarrowed(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": roundKeptLines(40),
		"b.go": roundKeptLines(40),
	})
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	// Move b.go to paneRight so paneLeft shows a.go and paneRight has b.go with keys.
	if !w.Run(s.h, CmdTabToSecond) {
		t.Fatalf("precondition: CmdTabToSecond failed: %q", w.Message())
	}
	s.settle()
	if !w.twoSides() || w.kside != paneRight || w.lay.onePane {
		t.Fatalf("precondition: twoSides=%v kside=%v onePane=%v", w.twoSides(), w.kside, w.lay.onePane)
	}

	ctl := NewControl(w, wire.NewHub(nil))

	// Wide split: a.go is visible on paneLeft even though keys are on paneRight (b.go).
	orderBefore := w.askedOrder()
	infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
	roundKeptWaitAsked(t, w, orderBefore)
	w.Event(s.h, port.Stroke{Key: port.KeyRight})
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	infoWide := <-infos
	s.settle()
	if infoWide.Background || infoWide.Lines != nil || infoWide.Note != "not moved to line 30: screen in use" {
		t.Fatalf("wide two-pane a.go in non-focused pane: got %+v, want Kept", infoWide)
	}
	if w.inBg != nil || w.kside != paneRight {
		t.Fatalf("wide two-pane: inBg=%+v kside=%v, want nil and paneRight", w.inBg, w.kside)
	}

	// Narrow the split window so only paneRight (b.go) fits (onePane=true).
	s.size = port.Point{X: 200, Y: 600}
	s.settle()
	if !w.lay.onePane {
		t.Fatal("precondition: expected lay.onePane=true after narrowing split window")
	}

	orderBefore = w.askedOrder()
	infos2, errs2 := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
	roundKeptWaitAsked(t, w, orderBefore)
	w.Event(s.h, port.Stroke{Key: port.KeyRight})
	if err := s.pumpUntil(errs2); err != nil {
		t.Fatal(err)
	}
	infoNarrow := <-infos2
	s.settle()
	if !infoNarrow.Background {
		t.Fatalf("narrowed split hiding a.go: Background=false, want true (info=%+v)", infoNarrow)
	}
	if w.inBg == nil || w.inBg.name != "a.go" {
		t.Fatalf("narrowed split hiding a.go: inBg=%+v, want a.go", w.inBg)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
	s.frame()
	if w.kside != paneLeft || w.cur.path != "a.go" || keptCaretLine(w, "a.go") != 30 {
		t.Fatalf("after ctrl-alt-shift-O in narrowed split: kside=%v cur=%q line=%d", w.kside, w.cur.path, keptCaretLine(w, "a.go"))
	}
}

// Guard (Attack e1): a file already in front that was deleted on disk is NOT
// letGo'd by toBackground and stays Kept (Background=false, tab still open).
func TestZZRevRoundKeptGuardInFrontDeletedOnDiskStaysKept(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{
		"a.go": roundKeptLines(40),
	})
	s.settle()
	aPath := filepath.Join(w.cfg.Root, "a.go")
	if err := os.Remove(aPath); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	g.fail[aPath] = os.ErrNotExist
	g.mu.Unlock()

	o, err := w.Want("a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o.End()
	loadErr := make(chan error, 1)
	go func() { loadErr <- o.Load(context.Background()) }()
	if err := s.pumpUntil(loadErr); err != nil {
		t.Fatal(err)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRight})
	if err := o.Show(s.h, &wire.LineRange{From: 10, To: 10}); err != nil {
		t.Fatalf("o.Show on deleted in-front file: %v", err)
	}
	if !o.Background() || !o.Kept() {
		t.Fatalf("deleted in-front file: bg=%v kept=%v, want both true", o.Background(), o.Kept())
	}
	if w.tabs["a.go"] == nil || w.fileTab(w.tabs["a.go"]) == nil {
		t.Fatal("deleted in-front file was letGo'd")
	}
	if w.inBg != nil {
		t.Fatalf("deleted in-front file added background entry: %+v", w.inBg)
	}
}

// Guard (Attack e3): in an empty wide LayoutSplit workspace with Review open
// on paneRight, a late first Show of a.go:30 opens a.go in paneLeft (at line 1,
// not 30), returns Background=false, Lines=nil, Note="not moved to line 30: screen in use",
// and leaves keys on Review.
func TestZZRevRoundKeptGuardEmptyWorkspaceBesideReviewSplit(t *testing.T) {
	w, g, s := keptGatedEmptyWorkspace(t, map[string]string{
		"a.go": roundKeptLines(40),
	})
	s.settle()
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if w.HasFile() || !w.twoSides() || w.kside != paneRight || w.lay.onePane {
		t.Fatalf("precondition: hasFile=%v twoSides=%v kside=%v onePane=%v", w.HasFile(), w.twoSides(), w.kside, w.lay.onePane)
	}

	ctl := NewControl(w, wire.NewHub(nil))
	ga := g.gate(w.cfg.Root + "/a.go")
	infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
	g.waitEntered(t, w.cfg.Root+"/a.go")

	w.Event(s.h, port.Stroke{Key: port.KeyDown})
	close(ga)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()

	if !w.HasFile() || w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.file.path != "a.go" {
		t.Fatalf("a.go not opened on paneLeft beside Review: hasFile=%v left=%v", w.HasFile(), w.sides[paneLeft].cur)
	}
	if info.Background || info.Lines != nil || info.Note != "not moved to line 30: screen in use" {
		t.Fatalf("empty split beside Review: got %+v, want Background=false Lines=nil Note='not moved to line 30: screen in use'", info)
	}
	if w.kside != paneRight || w.Focus() != "review" {
		t.Fatalf("Review lost keys: kside=%v focus=%q", w.kside, w.Focus())
	}
	if line := keptCaretLine(w, "a.go"); line != 1 {
		t.Fatalf("a.go caret at line %d, want 1 (top, not moved to 30)", line)
	}
	if w.inBg != nil {
		t.Fatalf("unexpected background entry %+v", w.inBg)
	}
}

// Guard (Attack d): a lookup (p.look != nil) landing late for the file already
// in front (two-pane LayoutSplit: paneLeft shows clean a.go, paneRight asks
// Go to Definition in b.go targeting a.go, then paneRight switches to c.go so
// lookAway is true) is NOT dropped as Kept — it goes into bgByPath/inBg so
// ctrl-alt-shift-O jumps to the definition in a.go.
func TestZZRevRoundKeptGuardLookupInFrontGoesToBackground(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"a.go": "package a\n\nfunc Helper() {}\n",
		"b.go": defSrc,
		"c.go": "package a\n\nfunc Other() {}\n",
	})
	w := r.w
	// Open b.go and move it to paneRight so a.go stays visibly in front on paneLeft.
	if err := w.Open(r.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if !w.Run(r.h, CmdTabToSecond) {
		t.Fatalf("precondition: CmdTabToSecond failed: %q", w.Message())
	}
	r.settle()
	if !w.twoSides() || w.kside != paneRight || w.lay.onePane || !w.inFront("a.go") {
		t.Fatalf("precondition: twoSides=%v kside=%v onePane=%v inFront(a)=%v", w.twoSides(), w.kside, w.lay.onePane, w.inFront("a.go"))
	}

	// Ask Go to Definition on Helper in b.go (paneRight), targeting a.go (in front on paneLeft).
	r.press(r.point("Helper"), port.ModCmd)
	asked := <-r.asked

	// Switch paneRight to the Keys tab so lookAway is true while a.go stays in front on paneLeft.
	if !w.Run(r.h, CmdKeysList) {
		t.Fatalf("precondition: CmdKeysList failed: %q", w.Message())
	}
	r.frame()
	if !w.inFront("a.go") || w.keysFocused() == nil {
		t.Fatalf("precondition: inFront(a)=%v keysFocused=%v", w.inFront("a.go"), w.keysFocused())
	}

	asked.answer <- defAt("a.go")
	r.until("lookup landed in background", func() bool {
		r.frame()
		return w.inBg != nil
	})
	if w.inBg == nil || w.inBg.name != "a.go" {
		t.Fatalf("lookup for in-front a.go with lookAway: w.inBg=%+v, want a.go", w.inBg)
	}
}

// Guard (Attack h): in one-pane LayoutFile with Review covering a.go, a late
// person open of a.go (openThen) gets "a.go ready" and ctrl-alt-shift-O shows it
// at its target line (previously silently dropped because w.cur.path == "a.go").
func TestZZRevRoundKeptGuardPersonLateOpenBehindReviewGetsReady(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{
		"a.go": roundKeptLines(40),
		"b.go": roundKeptLines(10),
	})
	w.cfg.Layout = LayoutFile
	s.settle()
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if w.Focus() != "review" {
		t.Fatalf("precondition: focus=%q, want review", w.Focus())
	}

	// Gate an async openExistingThen for a.go (as pressing Enter on a review line does).
	ga := g.gate(w.cfg.Root + "/a.go")
	// openExistingThen calls Store.Stat; use a place directly through openExistingThen
	// by closing a.go's gate after marking screen in use. Since gateStore gates Read
	// (not Stat), test via a slow openAt place that arrives after KeyDown.
	close(ga)
	p := w.takePlace()
	w.Event(s.h, port.Stroke{Key: port.KeyDown})
	w.openAt(s.h, p, "a.go", func(h port.Host, t *tab, err error) {
		if err == nil {
			w.showLines(h, t, &wire.LineRange{From: 25, To: 25})
		}
	})
	s.frame()

	if w.Focus() != "review" {
		t.Fatalf("late person open stole focus from review: focus=%q", w.Focus())
	}
	if w.inBg == nil || w.inBg.name != "a.go" {
		t.Fatalf("late person open of a.go behind review: w.inBg=%+v, want a.go", w.inBg)
	}
	if !strings.Contains(w.Message(), "a.go ready") {
		t.Fatalf("strip=%q, want a.go ready", w.Message())
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
	s.frame()
	if w.Focus() != "file" || keptCaretLine(w, "a.go") != 25 {
		t.Fatalf("after ctrl-alt-shift-O: focus=%q line=%d, want file line 25", w.Focus(), keptCaretLine(w, "a.go"))
	}
}
