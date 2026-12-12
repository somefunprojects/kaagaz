package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// ecBlockingStore wraps a filestore.Store so Read blocks on release until closed.
type ecBlockingStore struct {
	filestore.Store
	started chan struct{}
	release chan struct{}
}

func (b *ecBlockingStore) Read(ctx context.Context, path string) ([]byte, filestore.Identity, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, filestore.Identity{}, ctx.Err()
	}
	return b.Store.Read(ctx, path)
}

// BIG: A late Show (or Load/Open) replacing the empty state flashes a solid
// blank canvas (wiping header, empty list, Review pane and status bar) for
// every frame while the file read is in flight, because emptyUp() returns false
// whenever w.flights has an active flight (ui/empty.go:155-159, ui/frame.go:121-128).
func TestZZEC_LateShowFlashesBlankCanvas(t *testing.T) {
	var bs *ecBlockingStore
	w, s := emptySurface(t, func(c *Config) {
		bs = &ecBlockingStore{
			Store:   c.Store,
			started: make(chan struct{}, 1),
			release: make(chan struct{}),
		}
		c.Store = bs
	})
	if !s.shows("Open File") {
		t.Fatalf("premise: empty state not shown: %q", s.c.texts)
	}

	ctl := NewControl(w, &wire.Hub{})
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{
			Kind: wire.ShowFile,
			Ref:  wire.Ref{Path: "a.go"},
		})
		done <- err
	}()
	select {
	case <-bs.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Show never started reading a.go")
	}

	s.c.texts = nil
	s.c.fills, s.c.glyphs = 0, 0
	s.frame()
	midTexts := slices.Clone(s.c.texts)
	midFills, midGlyphs := s.c.fills, s.c.glyphs

	close(bs.release)
	if err := s.pumpUntil(done); err != nil {
		t.Fatalf("Show: %v", err)
	}
	s.settle()
	if !w.HasFile() || w.cur.path != "a.go" {
		t.Fatalf("a.go did not open: HasFile=%v", w.HasFile())
	}
	if midFills == 1 && midGlyphs == 0 {
		t.Fatalf("late Show flashed solid blank canvas while reading (fills=%d glyphs=%d texts=%q)", midFills, midGlyphs, midTexts)
	}
}

// BIG: While an overlay (Quick Open / Search) is open over the empty state,
// w.onPlaceholder() is false, so emptyTakes lets all strokes through and
// openKey/inputKey calls w.run(h, id) directly, bypassing emptyCmd
// (ui/empty.go:281-285, ui/find.go:233-235). CmdTabSplit leaks the placeholder
// into side 1 and CmdFind opens Find on the placeholder.
func TestZZEC_OverlayStrokeBypassesEmptyCmd(t *testing.T) {
	t.Run("split_from_quick_open_leaks_placeholder", func(t *testing.T) {
		w, s := emptySurface(t, nil)
		w.Event(s.h, port.FocusEvent{Focused: true})
		if !w.Run(s.h, CmdQuickOpen) || w.inp == nil {
			t.Fatal("premise: quick open did not open")
		}
		s.frame()

		w.Event(s.h, w.keymap().Keys(CmdTabSplit)[0])
		s.frame()

		assertNoSide1FileTab(t, w, "after CmdTabSplit stroke from Quick Open on empty state")
		if w.sides[paneRight].cur != nil && w.sides[paneRight].cur.kind == kindFile {
			t.Fatalf("placeholder split into side 2: %+v", w.sides[paneRight].tabs)
		}
	})

	t.Run("find_from_quick_open_activates_on_placeholder", func(t *testing.T) {
		w, s := emptySurface(t, nil)
		w.Event(s.h, port.FocusEvent{Focused: true})
		if !w.Run(s.h, CmdQuickOpen) || w.inp == nil {
			t.Fatal("premise: quick open did not open")
		}
		s.frame()

		w.Event(s.h, w.keymap().Keys(CmdFind)[0])
		s.frame()

		if w.inp != nil && w.inp.kind == inputFind {
			t.Fatalf("find box opened on placeholder via Quick Open stroke")
		}
	})
}

// SMALL: Status strip on the empty state still advertises file-only keys
// ("comment on this line", "save") even though no file is open and both refuse
// (ui/frame.go:2116,2134).
func TestZZEC_EmptyStatusStripNoFileOnlyKeys(t *testing.T) {
	w, _ := emptySurface(t, nil)
	hints := strings.Join(w.Hints(), " | ")
	if strings.Contains(hints, "comment on this line") || strings.Contains(hints, "save") {
		t.Fatalf("empty state status strip advertises file-only keys: %q", hints)
	}
}

// SMALL: Clicking on the empty pane body outside an open root-crumb dropdown or
// Quick Open box is dropped by emptyTakes (ui/empty.go:273-279) and fails to
// dismiss the overlay.
func TestZZEC_ClickEmptyBodyDismissesOverlays(t *testing.T) {
	w, s := emptySurface(t, nil)
	body := w.lay.body[paneLeft]
	outside := port.Point{X: body.Max.X - 20, Y: body.Max.Y - 20}

	s.pressHead(w.lay.fileHeads[paneLeft].Name)
	if !w.dropdown.open() {
		t.Fatal("premise: root crumb dropdown did not open")
	}
	s.click(outside, 1)
	s.settle()
	if w.dropdown.open() {
		t.Fatalf("clicking empty pane body did not dismiss root-crumb dropdown")
	}

	w.Event(s.h, port.FocusEvent{Focused: true})
	if !w.Run(s.h, CmdQuickOpen) || w.inp == nil {
		t.Fatal("premise: quick open did not open")
	}
	s.settle()
	s.click(outside, 1)
	s.settle()
	if w.inp != nil {
		t.Fatalf("clicking empty pane body did not dismiss Quick Open box")
	}
}

// SMALL: Clicking '?' on the empty header opens Keys in paneLeft alongside
// w.noFile, exposing a nameless ("") placeholder tab in the tab strip
// (ui/tabs.go:499-511).
func TestZZEC_HelpTabDoesNotShowNamelessPlaceholderTab(t *testing.T) {
	w, s := emptySurface(t, nil)
	s.pressHead(w.lay.fileHeads[paneLeft].Help)
	specs := w.lay.strips[paneLeft].tabSpecs
	for i, sp := range specs {
		if sp.Name == "" {
			t.Fatalf("tab strip exposed nameless placeholder tab at index %d: %+v", i, specs)
		}
	}
}

// SMALL: liveKey drops a command's key completely when HostKeys reserves only
// its primary key, even if a secondary binding in the active keymap is free
// (ui/empty.go:172-178).
func TestZZEC_HostKeyFallsBackToSecondBinding(t *testing.T) {
	jb := PresetKeymap(PresetJetBrains)
	ks := jb.Keys(CmdQuickOpen)
	if len(ks) < 2 {
		t.Fatalf("premise: JetBrains CmdQuickOpen expected >=2 keys, got %v", ks)
	}
	w, _ := emptySurface(t, func(c *Config) {
		c.Keys = &jb
		c.HostKeys = []port.Stroke{ks[0]} // reserves cmd-shift-O, leaves cmd-E free
	})
	want := KeyString(ks[1])
	if got := w.liveKey(CmdQuickOpen); got != want {
		t.Fatalf("liveKey(CmdQuickOpen) = %q, want fallback binding %q", got, want)
	}
}

// SMALL: Standalone zoom (R78 cmd-=) and CmdKeysList shortcut are swallowed on
// the empty state by emptyTakes/emptyCmd (ui/empty.go:258-265,281-285).
func TestZZEC_StandaloneZoomAndKeysShortcutOnEmpty(t *testing.T) {
	w, s := emptySurface(t, nil)
	w.Event(s.h, port.FocusEvent{Focused: true})
	before := w.codeSize
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCmd})
	s.frame()
	if w.codeSize == before {
		t.Errorf("standalone cmd-= zoom swallowed on empty state (codeSize stayed %v)", w.codeSize)
	}
	keysStroke := w.keymap().Keys(CmdKeysList)[0]
	w.Event(s.h, keysStroke)
	s.frame()
	if w.keysFocused() == nil {
		t.Errorf("CmdKeysList (%s) swallowed on empty state", KeyString(keysStroke))
	}
}
