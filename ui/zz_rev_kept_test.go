package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

func keptLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func keptWaitAsked(t *testing.T, w *Workspace, before uint64) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if w.askedOrder() > before {
			return
		}
	}
	t.Fatal("ctl.Show never placed its open request")
}

func keptCaretLine(w *Workspace, path string) int {
	a, _ := w.FileEditor().Selection()
	return w.tabs[path].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1
}

func keptGatedEmptyWorkspace(t *testing.T, files map[string]string) (*Workspace, *gateStore, *surface) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newMemStore(map[string]string{})
	m.noWatch = true
	for k, v := range files {
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
		m.set(p, v)
	}
	g := newGateStore(m)
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := NewEmpty(Config{Root: root, Store: g, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, g, newSurface(t, w)
}

// (i) Late Show of the file already in front, no lines:
// Background false, Lines nil, Note empty, nothing in the background
// (inBg nil, bgByPath empty), caret and strip word unchanged.
func TestZZRevKeptLateShowInFrontNoLines(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": keptLines(40),
		"b.go": keptLines(10),
	})
	s.settle()
	ctl := NewControl(w, wire.NewHub(nil))

	orderBefore := w.askedOrder()
	usedBefore := w.used.Load()
	infos, errs := showAsync(ctl, "a.go", nil)
	keptWaitAsked(t, w, orderBefore)

	// Person uses the screen while the Show for the already-in-front file is pending.
	w.Event(s.h, port.Stroke{Key: port.KeyRight})
	if w.used.Load() == usedBefore {
		t.Fatal("precondition: KeyRight did not mark the screen in use")
	}
	w.say("prior strip word")
	msgBefore := w.Message()
	beforeA, beforeB := w.FileEditor().Selection()

	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()

	if info.Background {
		t.Errorf("promise broken (late Show of file already in front, no lines): ViewInfo.Background=true, want false (info=%+v)", info)
	}
	if info.Lines != nil {
		t.Errorf("promise broken (late Show of file already in front, no lines): ViewInfo.Lines=%v, want nil", info.Lines)
	}
	if info.Note != "" {
		t.Errorf("promise broken (late Show of file already in front, no lines): ViewInfo.Note=%q, want empty", info.Note)
	}
	if w.inBg != nil || len(w.bgByPath) != 0 {
		t.Errorf("promise broken (late Show of file already in front, no lines): background state not empty (inBg=%+v bgByPath=%v)", w.inBg, w.bgByPath)
	}
	afterA, afterB := w.FileEditor().Selection()
	if afterA != beforeA || afterB != beforeB {
		t.Errorf("promise broken (R96 no yank): caret moved from (%d,%d) to (%d,%d)", beforeA, beforeB, afterA, afterB)
	}
	if got := w.Message(); got != msgBefore {
		t.Errorf("promise broken (late Show of file already in front, no lines): strip changed from %q to %q", msgBefore, got)
	}
}

// (ii) Late Show of the file already in front, with lines (line 30):
// Background false, Lines nil, Note == "not moved to line 30: screen in use",
// nothing in background, caret unchanged, no EvFocus event published for that Show.
func TestZZRevKeptLateShowInFrontWithLines(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": keptLines(40),
		"b.go": keptLines(10),
	})
	s.settle()
	hub := wire.NewHub(nil)
	ctl := NewControl(w, hub)

	var (
		evMu        sync.Mutex
		evs         []wire.Event
		initialDone bool
		initialCh   = make(chan wire.Event, 1)
		flushed     = make(chan struct{}, 1)
	)
	unsub, err := hub.Subscribe(context.Background(), wire.SubscribeRequest{}, func(ev wire.Event) {
		switch ev.Kind {
		case wire.EvFocus:
			evMu.Lock()
			if !initialDone {
				initialDone = true
				evMu.Unlock()
				initialCh <- ev
				return
			}
			evs = append(evs, ev)
			evMu.Unlock()
		case wire.EvEnd:
			select {
			case flushed <- struct{}{}:
			default:
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	// Consume and verify the one initial state replay from Subscribe before
	// starting Show so that any subsequent EvFocus must come from Show.
	select {
	case initEv := <-initialCh:
		if initEv.View == nil || initEv.View.Path != "a.go" || initEv.View.Lines != nil {
			t.Fatalf("unexpected initial subscribe EvFocus: %+v", initEv)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial subscribe EvFocus")
	}

	orderBefore := w.askedOrder()
	usedBefore := w.used.Load()
	infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
	keptWaitAsked(t, w, orderBefore)

	// Person uses the screen while the Show for a.go:30 is pending.
	w.Event(s.h, port.Stroke{Key: port.KeyRight})
	if w.used.Load() == usedBefore {
		t.Fatal("precondition: KeyRight did not mark the screen in use")
	}
	beforeA, beforeB := w.FileEditor().Selection()

	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()

	if info.Background {
		t.Errorf("promise broken (late Show of file already in front with lines): ViewInfo.Background=true, want false (info=%+v)", info)
	}
	if info.Lines != nil {
		t.Errorf("promise broken (R96 late Show of file already in front with lines): ViewInfo.Lines=%v, want nil (view was not moved)", info.Lines)
	}
	const wantNote = "not moved to line 30: screen in use"
	if info.Note != wantNote {
		t.Errorf("promise broken (late Show of file already in front with lines): ViewInfo.Note=%q, want %q", info.Note, wantNote)
	}
	if w.inBg != nil || len(w.bgByPath) != 0 {
		t.Errorf("promise broken (late Show of file already in front with lines): background state not empty (inBg=%+v bgByPath=%v)", w.inBg, w.bgByPath)
	}
	afterA, afterB := w.FileEditor().Selection()
	if afterA != beforeA || afterB != beforeB {
		t.Errorf("promise broken (R96 no yank): caret moved from (%d,%d) to (%d,%d)", beforeA, beforeB, afterA, afterB)
	}
	if msg := w.Message(); strings.Contains(msg, "a.go:30 shown") || strings.Contains(msg, "a.go ready") {
		t.Errorf("promise broken (late Show of file already in front with lines): strip falsely said %q", msg)
	}
	// Flush the hub's FIFO delivery queue before reading evs so no event
	// published by Show can still be in flight.
	hub.Publish(wire.Event{Kind: wire.EvEnd, Reason: "flush"})
	select {
	case <-flushed:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out flushing hub subscriber")
	}
	evMu.Lock()
	gotEvs := append([]wire.Event(nil), evs...)
	evMu.Unlock()
	if len(gotEvs) != 0 {
		t.Errorf("promise broken (late Show of file already in front with lines): expected no EvFocus after kept Show, got %d (%+v)", len(gotEvs), gotEvs)
	}
}

// (iii) ONE-PANE layout with another tab (Review, Results, Keys) in front of
// a.go, late Show of a.go:30: a.go is NOT in front, so Background must be true,
// a background entry must exist, the strip must say the usual ready word, and
// ctrl-alt-shift-O must then show a.go at line 30.
func TestZZRevKeptOnePaneCoveredByOtherTab(t *testing.T) {
	cases := []struct {
		name      string
		wantFocus string
		cover     func(t *testing.T, w *Workspace, s *surface)
		use       func(w *Workspace, s *surface)
	}{
		{
			name:      "review in front",
			wantFocus: "review",
			cover: func(t *testing.T, w *Workspace, s *surface) {
				w.Run(s.h, CmdReviewPane)
				s.settle()
				if !w.reviewShown() || w.Focus() != "review" {
					t.Fatalf("precondition: review not in front (reviewShown=%v focus=%q)", w.reviewShown(), w.Focus())
				}
			},
			use: func(w *Workspace, s *surface) {
				w.Event(s.h, port.Stroke{Key: port.KeyDown})
			},
		},
		{
			name:      "results in front",
			wantFocus: "results",
			cover: func(t *testing.T, w *Workspace, s *surface) {
				if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
					t.Fatal(err)
				}
				s.settle()
				if w.Focus() != "results" || w.listResults() == nil {
					t.Fatalf("precondition: results not in front (focus=%q list=%v)", w.Focus(), w.listResults())
				}
			},
			use: func(w *Workspace, s *surface) {
				w.Event(s.h, port.Stroke{Key: port.KeyDown})
			},
		},
		{
			name:      "keys in front",
			wantFocus: "keys",
			cover: func(t *testing.T, w *Workspace, s *surface) {
				w.Run(s.h, CmdKeysList)
				s.settle()
				if w.keysFocused() == nil || w.Focus() != "keys" {
					t.Fatalf("precondition: keys tab not in front (keysFocused=%v focus=%q)", w.keysFocused(), w.Focus())
				}
			},
			use: func(w *Workspace, s *surface) {
				s.typeText("a")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, map[string]string{
				"a.go": keptLines(40),
				"b.go": keptLines(10),
			})
			w.cfg.Layout = LayoutFile
			s.settle()
			if !w.lay.onePane {
				t.Fatal("precondition: expected one-pane layout (LayoutFile)")
			}

			tc.cover(t, w, s)
			if w.cur == nil || w.cur.path != "a.go" {
				t.Fatalf("precondition: expected w.cur to remain a.go behind %s, got %v", tc.name, w.cur)
			}

			ctl := NewControl(w, wire.NewHub(nil))
			orderBefore := w.askedOrder()
			usedBefore := w.used.Load()
			infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
			keptWaitAsked(t, w, orderBefore)

			tc.use(w, s)
			if w.used.Load() == usedBefore {
				t.Fatalf("precondition: input on %s did not mark screen in use", tc.name)
			}

			if err := s.pumpUntil(errs); err != nil {
				t.Fatal(err)
			}
			info := <-infos
			s.settle()

			if !info.Background {
				t.Errorf("promise broken (one-pane %s covers a.go): ViewInfo.Background=false, want true", tc.name)
			}
			if w.Focus() != tc.wantFocus {
				t.Errorf("promise broken (R96 one-pane %s covers a.go): late Show stole focus, got %q want %q", tc.name, w.Focus(), tc.wantFocus)
			}
			if w.inBg == nil || w.inBg.name != "a.go" {
				t.Errorf("promise broken (one-pane %s covers a.go): no background entry in w.inBg (got %+v), ctrl-alt-shift-O would do nothing", tc.name, w.inBg)
			}
			if _, ok := w.bgByPath["a.go"]; !ok {
				t.Errorf("promise broken (one-pane %s covers a.go): no background entry for a.go in w.bgByPath", tc.name)
			}
			if msg := w.Message(); !strings.Contains(msg, "a.go ready") || !strings.Contains(msg, "ctrl-alt-shift-O") {
				t.Errorf("promise broken (one-pane %s covers a.go): strip=%q, want usual ready word with ctrl-alt-shift-O", tc.name, msg)
			}

			// Pressing ctrl-alt-shift-O must show a.go at line 30.
			w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
			s.frame()
			if w.Focus() != "file" || w.cur == nil || w.cur.path != "a.go" {
				curPath := ""
				if w.cur != nil {
					curPath = w.cur.path
				}
				t.Fatalf("promise broken (one-pane %s covers a.go): ctrl-alt-shift-O did not show a.go (focus=%q cur=%q)", tc.name, w.Focus(), curPath)
			}
			if line := keptCaretLine(w, "a.go"); line != 30 {
				t.Fatalf("promise broken (one-pane %s covers a.go): ctrl-alt-shift-O landed on line %d, want 30", tc.name, line)
			}
		})
	}
}

// (iv) Empty workspace (NewEmpty), first Show lands late with lines:
// the file IS shown by that very open, so Background must be false.
func TestZZRevKeptEmptyWorkspaceFirstShowLate(t *testing.T) {
	w, g, s := keptGatedEmptyWorkspace(t, map[string]string{
		"a.go": keptLines(40),
	})
	s.settle()
	if w.HasFile() {
		t.Fatal("precondition: expected empty workspace with no file")
	}
	ctl := NewControl(w, wire.NewHub(nil))

	ga := g.gate(w.cfg.Root + "/a.go")
	usedBefore := w.used.Load()
	infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
	g.waitEntered(t, w.cfg.Root+"/a.go")

	// Person uses the screen while the first file is still loading.
	w.Run(s.h, CmdToggleTabMarks)
	if w.used.Load() == usedBefore {
		t.Fatal("precondition: CmdToggleTabMarks on empty workspace did not mark screen in use")
	}

	close(ga)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()

	if !w.HasFile() || w.Summary().File != "a.go" || w.cur == nil || w.cur.path != "a.go" {
		curPath := ""
		if w.cur != nil {
			curPath = w.cur.path
		}
		t.Fatalf("promise broken (NewEmpty first Show late): a.go was not shown (hasFile=%v summary=%q cur=%q)", w.HasFile(), w.Summary().File, curPath)
	}
	if info.Background {
		t.Fatalf("promise broken (NewEmpty first Show late): a.go IS shown by that very open, yet ViewInfo.Background=true (info=%+v)", info)
	}
	if info.Lines != nil {
		t.Errorf("promise broken (NewEmpty first Show late): ViewInfo.Lines=%v, want nil (not moved to line 30)", info.Lines)
	}
	const wantNote = "not moved to line 30: screen in use"
	if info.Note != wantNote {
		t.Errorf("promise broken (NewEmpty first Show late): ViewInfo.Note=%q, want %q", info.Note, wantNote)
	}
	if w.inBg != nil {
		t.Errorf("promise broken (NewEmpty first Show late): w.inBg=%+v, want nil", w.inBg)
	}
	if _, ok := w.bgByPath["a.go"]; ok {
		t.Errorf("promise broken (NewEmpty first Show late): unexpected bgByPath entry for a.go (bgByPath=%v)", w.bgByPath)
	}
}

// Guard: a late Show of a DIFFERENT file than the one in front still lands in
// the background with Background=true, a background entry, and the ready word.
func TestZZRevKeptGuardLateShowDifferentFile(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{
		"a.go": keptLines(40),
		"b.go": keptLines(40),
	})
	s.settle()
	ctl := NewControl(w, wire.NewHub(nil))

	gb := g.gate(w.cfg.Root + "/b.go")
	usedBefore := w.used.Load()
	infos, errs := showAsync(ctl, "b.go", &wire.LineRange{From: 30, To: 30})
	g.waitEntered(t, w.cfg.Root+"/b.go")

	w.Event(s.h, port.Stroke{Key: port.KeyRight})
	if w.used.Load() == usedBefore {
		t.Fatal("precondition: KeyRight did not mark screen in use")
	}

	close(gb)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	info := <-infos
	s.settle()

	if !info.Background {
		t.Fatalf("guard broken (late Show of different file): ViewInfo.Background=false, want true (info=%+v)", info)
	}
	if w.Summary().File != "a.go" {
		t.Fatalf("guard broken (late Show of different file): shown file=%q, want a.go kept", w.Summary().File)
	}
	if w.inBg == nil || w.inBg.name != "b.go" {
		t.Fatalf("guard broken (late Show of different file): w.inBg=%+v, want b.go", w.inBg)
	}
	if _, ok := w.bgByPath["b.go"]; !ok {
		t.Fatal("guard broken (late Show of different file): b.go missing from w.bgByPath")
	}
	if msg := w.Message(); !strings.Contains(msg, "b.go ready") || !strings.Contains(msg, "ctrl-alt-shift-O") {
		t.Fatalf("guard broken (late Show of different file): strip=%q, want b.go ready with ctrl-alt-shift-O", msg)
	}
}

// Guard: a Show that is not late reports Background=false, Lines as asked,
// and no Note, for both the file already in front and a different file.
func TestZZRevKeptGuardNotLateShow(t *testing.T) {
	for _, target := range []string{"a.go", "b.go"} {
		t.Run(target, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, map[string]string{
				"a.go": keptLines(40),
				"b.go": keptLines(40),
			})
			s.settle()
			ctl := NewControl(w, wire.NewHub(nil))

			infos, errs := showAsync(ctl, target, &wire.LineRange{From: 30, To: 30})
			if err := s.pumpUntil(errs); err != nil {
				t.Fatal(err)
			}
			info := <-infos
			s.settle()

			if info.Background {
				t.Fatalf("guard broken (non-late Show %s): ViewInfo.Background=true, want false", target)
			}
			if info.Lines == nil || info.Lines.From != 30 || info.Lines.To != 30 {
				t.Fatalf("guard broken (non-late Show %s): ViewInfo.Lines=%v, want 30-30", target, info.Lines)
			}
			if info.Note != "" {
				t.Fatalf("guard broken (non-late Show %s): ViewInfo.Note=%q, want empty", target, info.Note)
			}
			if w.Summary().File != target {
				t.Fatalf("guard broken (non-late Show %s): shown=%q, want %s", target, w.Summary().File, target)
			}
			if line := keptCaretLine(w, target); line != 30 {
				t.Fatalf("guard broken (non-late Show %s): caret on line %d, want 30", target, line)
			}
			if w.inBg != nil || len(w.bgByPath) != 0 {
				t.Fatalf("guard broken (non-late Show %s): unexpected background state inBg=%+v bgByPath=%v", target, w.inBg, w.bgByPath)
			}
		})
	}
}
