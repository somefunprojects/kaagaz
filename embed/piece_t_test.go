package embed

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

type paintedGlyph struct {
	text string
	x, y float32
	w    float32
}

type captureCanvas struct {
	glyphs []paintedGlyph
}

func (*captureCanvas) Fill(port.Rect, port.Color)        {}
func (*captureCanvas) FillPath([]port.Point, port.Color) {}
func (*captureCanvas) PushClip(port.Rect)                {}
func (*captureCanvas) PushTransform(port.Affine)         {}
func (*captureCanvas) Pop()                              {}
func (c *captureCanvas) Glyphs(s *port.ShapedLine, _, _ int, pt port.Point, _ port.Color) {
	if s != nil && s.Text != "" {
		c.glyphs = append(c.glyphs, paintedGlyph{text: s.Text, x: pt.X, y: pt.Y, w: s.Width})
	}
}

func (c *captureCanvas) findBelow(text string, maxY float32) (port.Point, bool) {
	var best paintedGlyph
	var ok bool
	for _, g := range c.glyphs {
		if g.text == text && g.y <= maxY && (!ok || g.y < best.y) {
			best, ok = g, true
		}
	}
	if ok {
		w := max(best.w, 8)
		return port.Point{X: best.x + w/2, Y: max(best.y-4, 1)}, true
	}
	return port.Point{}, false
}

func (c *captureCanvas) topTexts(maxY float32) []string {
	var out []string
	for _, g := range c.glyphs {
		if g.y <= maxY {
			out = append(out, g.text)
		}
	}
	return out
}

func capFrame(t *testing.T, r *rig, width, height float32) *captureCanvas {
	t.Helper()
	cv := &captureCanvas{}
	ok := r.sf.on(func(c port.Client, h port.Host) {
		c.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: width, Y: height}, Scale: 2}, cv, testShaper{W: 8})
	})
	if !ok {
		t.Fatal("surface closed before Frame")
	}
	return cv
}

func clickAt(t *testing.T, r *rig, pt port.Point) {
	t.Helper()
	ok := r.sf.on(func(c port.Client, h port.Host) {
		c.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt, Clicks: 1})
		c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
	})
	if !ok {
		t.Fatal("surface closed before PointerEvent")
	}
}

func wsFocus(r *rig) (focus string, hasFile, empty bool) {
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		focus = ws.Focus()
		hasFile = ws.HasFile()
		empty = ws.EmptyShown()
	})
	return focus, hasFile, empty
}

func waitFocus(t *testing.T, r *rig, want string) {
	t.Helper()
	waitFor(t, "focus "+want, func() bool {
		f, _, _ := wsFocus(r)
		return f == want
	})
}

func pieceTRoot(t *testing.T, withGit bool) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "a.go", "package p\n\nfunc Alpha() string {\n\treturn \"needlePieceT\"\n}\n")
	writeFile(t, root, "b.go", "package p\n\nfunc Beta() string {\n\treturn \"needlePieceT\"\n}\n")
	writeFile(t, root, "c.go", "package p\n\nfunc Gamma() int {\n\treturn 42\n}\n")
	if withGit {
		gitInit(t, root)
		// Dirty a.go in git so Review has a concrete changed file.
		writeFile(t, root, "a.go", "package p\n\nfunc Alpha() string {\n\t// changed in worktree\n\treturn \"needlePieceT\"\n}\n")
		cmd := testgit.Command("", "status", "--short")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "a.go") {
			t.Fatalf("git status = %q (%v)", out, err)
		}
	}
	return root
}

// Piece T item 1: in one-pane (LayoutFile + JetBrains), whenever more than one
// tab exists to switch between, the strip shows on every tab including Review,
// vanishes only when <= 1 tab exists, keeps working at narrow widths, and
// responds to kgz review even while the window holds keys (e.g. composer open).
func TestPieceTOnePaneTabStripAroundReview(t *testing.T) {
	root := pieceTRoot(t, true)
	r := newRig(t, Options{
		Root:   root,
		Layout: LayoutFile,
		Keymap: Keymap{Preset: PresetJetBrains},
	})
	l := inproc.Listen("piece-t-strip")
	if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "piece-t-ctl"}); err != nil {
		t.Fatal(err)
	}

	// Empty state: no tab strip, empty pane shown.
	waitFor(t, "empty shown", func() bool { _, _, empty := wsFocus(r); return empty })
	cv := capFrame(t, r, 900, 700)
	if _, ok := cv.findBelow("a.go", 100); ok {
		t.Fatalf("empty state painted a.go in top area: %v", cv.topTexts(100))
	}

	// 1 file + Review closed: no strip (only cap), Review cap is shown and opens Review on click.
	r.open("a.go", Lines{})
	r.state("a.go open", func(s State) bool { return s.Path == "a.go" })
	cv = capFrame(t, r, 900, 700)
	revBtn, ok := cv.findBelow("Review", 100)
	if !ok {
		t.Fatalf("lone file did not paint Review cap: %v", cv.topTexts(100))
	}
	clickAt(t, r, revBtn)
	waitFocus(t, r, "review")

	// 1 file + Review open, on Review: strip MUST list both a.go and Review.
	cv = capFrame(t, r, 900, 700)
	aTab, okA := cv.findBelow("a.go", 100)
	_, okR := cv.findBelow("Review", 100)
	if !okA || !okR {
		t.Fatalf("on Review with a.go open, strip lacked tabs: %v", cv.topTexts(100))
	}

	// Switch back to a.go via strip: strip MUST still list both a.go and Review!
	clickAt(t, r, aTab)
	waitFocus(t, r, "file")
	cv = capFrame(t, r, 900, 700)
	revTab, okR := cv.findBelow("Review", 100)
	if _, okA = cv.findBelow("a.go", 100); !okA || !okR {
		t.Fatalf("on a.go with Review open, strip vanished: %v", cv.topTexts(100))
	}

	// Narrow width (200px) on Review: strip stays painted and navigation still works.
	clickAt(t, r, revTab)
	waitFocus(t, r, "review")
	cv = capFrame(t, r, 200, 400)
	if _, ok := cv.findBelow("Review", 100); !ok {
		t.Fatalf("at 200px on Review, Review tab missing from strip: %v", cv.topTexts(100))
	}
	if err := r.ed.Run(CmdTabPrevious); err != nil {
		t.Fatalf("CmdTabPrevious at 200px: %v", err)
	}
	waitFocus(t, r, "file")

	// Held state (key held down on a.go) + kgz review via Serve:
	// Review must come to the front in one pane!
	r.sf.event(port.KeyEvent{Key: port.KeyUp})
	defer r.sf.event(port.KeyRelease{Key: port.KeyUp})
	c, err := dial(t, l, "piece-t-ctl", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Show(context.Background(), wire.ShowRequest{ID: "review", Kind: wire.ShowReview}); err != nil {
		t.Fatalf("ShowReview while held: %v", err)
	}
	waitFocus(t, r, "review")
}

// Piece T item 2: Search in Files (cmd-shift-F) works from the empty state,
// and its multi-hit results open as a Results tab without forcing an unrequested file open.
func TestPieceTSearchInFilesFromEmptyState(t *testing.T) {
	root := pieceTRoot(t, false)
	r := newRig(t, Options{
		Root:   root,
		Layout: LayoutFile,
		Keymap: Keymap{Preset: PresetJetBrains},
	})
	if err := r.ed.Serve(context.Background(), inproc.Listen("piece-t-search"), ServeOptions{}); err != nil {
		t.Fatal(err)
	}
	<-r.ed.ready
	r.sf.Focus()
	r.saw(EvFocus)
	r.state("focused", func(s State) bool { return s.Focused })
	waitFor(t, "empty state", func() bool { _, has, empty := wsFocus(r); return empty && !has })

	// cmd-shift-F opens Search in Files from the empty state.
	r.sf.chord('F', port.ModShift)
	r.state("search prompt open", func(s State) bool { return s.Pane == "search" })

	r.sf.typeText("needlePieceT")
	r.sf.key(port.KeyEnter, 0)

	// Multi-hit search opens Results tab WITHOUT force-opening a.go or b.go.
	waitFocus(t, r, "results")
	cv := capFrame(t, r, 900, 700)
	if _, has, _ := wsFocus(r); has {
		t.Fatalf("after empty-state search, unexpected open file; top=%v", cv.topTexts(100))
	}
	for _, g := range cv.glyphs {
		if g.text == "Open File" {
			t.Fatalf("empty state still painted under Results: %v", cv.topTexts(200))
		}
	}
	if st := r.ed.State(); st.Path != "" {
		t.Fatalf("unexpected auto-opened file path %q", st.Path)
	}
	waitFor(t, "both result hits rendered", func() bool {
		cv := capFrame(t, r, 900, 700)
		var sawA, sawB bool
		for _, g := range cv.glyphs {
			if strings.Contains(g.text, "a.go") {
				sawA = true
			}
			if strings.Contains(g.text, "b.go") {
				sawB = true
			}
		}
		return sawA && sawB
	})
	waitFor(t, "results caret", func() bool {
		var itemFocused bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) {
			if l := ws.MultibufferList(); l != nil {
				id, _ := l.Focused()
				itemFocused = id != 0
			}
		})
		st := r.ed.State()
		return itemFocused && st.Pane == "results" && st.CaretIn == "results"
	})

	// F4 (CmdMbEnter in JetBrains) opens the selected result's file alongside Results in the strip.
	r.sf.key(port.KeyF4, 0)
	st := r.state("hit file opened", func(s State) bool { return s.Path == "a.go" || s.Path == "b.go" })
	cv = capFrame(t, r, 900, 700)
	_, okFile := cv.findBelow(filepath.Base(st.Path), 100)
	_, okRes := cv.findBelow("needlePieceT", 100)
	if !okFile || !okRes {
		t.Fatalf("opening hit did not keep file + Results in strip: %v", cv.topTexts(100))
	}

	// Closing that file returns to Results with no open file; closing Results (and Review if open) returns to empty.
	r.sf.chord('W', 0)
	r.state("back to no file open", func(s State) bool { return s.Path == "" })
	waitFocus(t, r, "results")
	r.sf.chord('W', 0)
	waitFor(t, "results closed", func() bool {
		f, _, _ := wsFocus(r)
		return f != "results"
	})
	if f, _, _ := wsFocus(r); f == "review" {
		r.sf.chord('W', 0)
	}
	waitFor(t, "back to empty after closing tabs", func() bool {
		cv := capFrame(t, r, 900, 700)
		_, has, _ := wsFocus(r)
		if has {
			return false
		}
		for _, g := range cv.glyphs {
			if g.text == "Open File" {
				return true
			}
		}
		return false
	})
}

// Piece T item 3: closing the last open file tab closes it cleanly (without Review,
// with Review open, and still prompting when the last file has unsaved edits).
func TestPieceTClosingLastFileTab(t *testing.T) {
	t.Run("WithoutReview", func(t *testing.T) {
		root := pieceTRoot(t, false)
		r := newRig(t, Options{
			Root:   root,
			Layout: LayoutFile,
			Keymap: Keymap{Preset: PresetJetBrains},
		})
		r.open("a.go", Lines{From: 2, To: 2})
		r.state("a.go selected", func(s State) bool { return s.Path == "a.go" && s.Selection == (Lines{2, 2}) })

		// Close Review first so closing a.go leaves no other tab open.
		if err := r.ed.Run(CmdReviewPane); err != nil {
			t.Fatal(err)
		}
		waitFocus(t, r, "review")
		r.sf.chord('W', 0)
		waitFocus(t, r, "file")

		before := r.h.count()
		r.sf.chord('W', 0)

		st := r.state("closed to empty state", func(s State) bool {
			_, has, empty := wsFocus(r)
			return s.Path == "" && !has && empty
		})
		if st.Selection != (Lines{}) {
			t.Fatalf("after closing last file, selection = %+v, want zero", st.Selection)
		}
		if strings.Contains(st.Note, "last open file") {
			t.Fatalf("unexpected refusal note: %q", st.Note)
		}
		// Host sees EvSelection with empty Path and zero Selection.
		waitFor(t, "EvSelection with empty Path", func() bool {
			evs := r.h.seen(EvSelection)
			return len(evs) > 0 && evs[len(evs)-1].State.Path == "" && evs[len(evs)-1].State.Selection == (Lines{})
		})
		_ = before
		if err := r.ed.Send(); !errors.Is(err, ErrNoFileOpen) {
			t.Fatalf("Send after last close = %v, want ErrNoFileOpen", err)
		}
		// Reopening a file works cleanly after empty transition.
		r.open("b.go", Lines{})
		r.state("reopened b.go", func(s State) bool { return s.Path == "b.go" })
	})

	t.Run("WithReviewOpen", func(t *testing.T) {
		root := pieceTRoot(t, true)
		r := newRig(t, Options{
			Root:   root,
			Layout: LayoutFile,
			Keymap: Keymap{Preset: PresetJetBrains},
		})
		r.open("a.go", Lines{})
		r.state("a.go open", func(s State) bool { return s.Path == "a.go" })
		if err := r.ed.Run(CmdReviewPane); err != nil {
			t.Fatal(err)
		}
		waitFocus(t, r, "review")
		// Switch back to a.go and close it while Review is open.
		cv := capFrame(t, r, 900, 700)
		aTab, ok := cv.findBelow("a.go", 100)
		if !ok {
			t.Fatalf("missing a.go tab in strip: %v", cv.topTexts(100))
		}
		clickAt(t, r, aTab)
		waitFor(t, "focus file after clicking a.go", func() bool {
			f, _, _ := wsFocus(r)
			return f == "file"
		})

		r.sf.chord('W', 0)
		st := r.state("closed to review", func(s State) bool { return s.Path == "" })
		if strings.Contains(st.Note, "last open file") {
			t.Fatalf("unexpected refusal: %q", st.Note)
		}
		waitFocus(t, r, "review")
		if _, has, _ := wsFocus(r); has {
			t.Fatalf("expected Review shown with no open file")
		}
		revCV := capFrame(t, r, 900, 700)
		for _, g := range revCV.glyphs {
			if g.text == "Open File" {
				t.Fatalf("empty state painted while Review open")
			}
		}

		// Closing Review leaves empty state.
		r.sf.chord('W', 0)
		waitFor(t, "empty after closing Review", func() bool { _, has, empty := wsFocus(r); return !has && empty })
	})

	t.Run("UnsavedStillPrompts", func(t *testing.T) {
		root := pieceTRoot(t, false)
		r := newRig(t, Options{
			Root:   root,
			Layout: LayoutFile,
			Keymap: Keymap{Preset: PresetJetBrains},
		})
		r.open("a.go", Lines{})
		r.state("a.go open", func(s State) bool { return s.Path == "a.go" })
		r.typeOK("// dirty edit\n")
		r.state("a.go dirty", func(s State) bool { return s.Dirty })

		r.sf.chord('W', 0)
		waitFor(t, "close modal opens on dirty last file", func() bool {
			var open bool
			r.onWS(func(ws *ui.Workspace, _ port.Host) { open = ws.CloseModalOpen() })
			return open
		})
		if st := r.ed.State(); st.Path != "a.go" || !st.Dirty {
			t.Fatalf("dirty last file closed without confirmation: %+v", st)
		}

		// Cancel keeps file open and dirty.
		r.sf.key(port.KeyEscape, 0)
		waitFor(t, "modal dismissed", func() bool {
			var open bool
			r.onWS(func(ws *ui.Workspace, _ port.Host) { open = ws.CloseModalOpen() })
			return !open
		})
		if st := r.ed.State(); st.Path != "a.go" || !st.Dirty {
			t.Fatalf("Cancel lost dirty file: %+v", st)
		}

		// Discard closes cleanly to empty state.
		r.sf.chord('W', 0)
		var discardPt port.Point
		waitFor(t, "Discard button ready", func() bool {
			var ok bool
			r.onWS(func(ws *ui.Workspace, _ port.Host) {
				if !ws.CloseModalOpen() {
					return
				}
				discardPt, ok = ws.ModalButton(1)
			})
			return ok
		})
		clickAt(t, r, discardPt)
		r.state("discarded last file", func(s State) bool {
			_, has, _ := wsFocus(r)
			return s.Path == "" && !s.Dirty && !has
		})
	})
}
