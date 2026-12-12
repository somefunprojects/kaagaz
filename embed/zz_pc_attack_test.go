package embed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/wire"
)

type pcDefCall struct {
	req   ui.DefRequest
	reply chan wire.LookupResult
}

type pcHarness struct {
	r         *rig
	defCalls  *atomic.Int32
	calls     chan pcDefCall
	rh        *recHost
	linkColor port.Color
	size      port.Point
}

func newPCHarness(t *testing.T, root string, layout Layout, openPath string) *pcHarness {
	t.Helper()
	r := newRig(t, Options{
		Root:   root,
		Layout: layout,
		Keymap: Keymap{Preset: PresetJetBrains},
	})
	r.open(openPath, Lines{})
	r.settle()

	var defCalls atomic.Int32
	calls := make(chan pcDefCall, 8)
	var linkColor port.Color
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		linkColor = ws.Theme().You
		ws.SetDef(func(ctx context.Context, req ui.DefRequest) (wire.LookupResult, error) {
			defCalls.Add(1)
			ch := make(chan wire.LookupResult, 1)
			calls <- pcDefCall{req: req, reply: ch}
			select {
			case res := <-ch:
				return res, nil
			case <-ctx.Done():
				return wire.LookupResult{}, ctx.Err()
			}
		})
	})
	size := port.Point{X: 900, Y: 700}
	if layout == LayoutSplit {
		size = port.Point{X: 1400, Y: 700}
	}
	return &pcHarness{
		r:         r,
		defCalls:  &defCalls,
		calls:     calls,
		rh:        &recHost{},
		linkColor: linkColor,
		size:      size,
	}
}

func (h *pcHarness) paintOn(c port.Client) *recCanvas {
	cv := &recCanvas{}
	c.Frame(h.rh, port.FrameInfo{Now: time.Now(), Size: h.size, Scale: 2}, cv, testShaper{W: 8})
	return cv
}

func (h *pcHarness) paint() *recCanvas {
	var cv *recCanvas
	h.r.sf.on(func(c port.Client, _ port.Host) {
		cv = h.paintOn(c)
	})
	return cv
}

func (h *pcHarness) send(ev port.Event) {
	h.r.sf.on(func(c port.Client, _ port.Host) {
		c.Event(h.rh, ev)
	})
}

func (c *recCanvas) findGlyphX(needle string, minX, maxX, minY float32) (pt port.Point, x0, x1 float32, ok bool) {
	for _, g := range c.glyphs {
		if g.at.Y < minY || g.at.X < minX || g.at.X >= maxX {
			continue
		}
		idx := strings.Index(g.text, needle)
		if idx < 0 {
			continue
		}
		x0 = g.at.X + float32(idx)*8
		x1 = x0 + float32(len(needle))*8
		if x0 < minX || x1 > maxX {
			continue
		}
		return port.Point{X: (x0 + x1) / 2, Y: g.at.Y - 4}, x0, x1, true
	}
	return port.Point{}, 0, 0, false
}

func (c *recCanvas) anyUnderline(col port.Color) bool {
	for _, f := range c.fills {
		if f.c == col && f.r.Dy() > 0 && f.r.Dy() <= 2.5 {
			return true
		}
	}
	return false
}

// 1. Results tab: cmd-hover underline + cursor + cmd-click Go to Definition.
func TestZZPCResultsTabDefClickAndHover(t *testing.T) {
	root := defHoverRepo(t)
	h := newPCHarness(t, root, LayoutFile, "main.go")

	// Install in-process search that returns 2 hits so Results tab opens.
	h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
		ui.NewControl(ws, wire.NewHub(nil)).SetSearch(func(_ context.Context, _ wire.SearchRequest) (wire.LookupResult, error) {
			return wire.LookupResult{
				Layer: wire.LayerGopls,
				Groups: []wire.HitGroup{{
					Group: "code",
					Count: 2,
					Hits: []wire.LookupHit{
						{Path: "main.go", Line: 4, Col: 9},
						{Path: "helper.go", Line: 3, Col: 6},
					},
				}},
			}, nil
		})
	})

	if err := h.r.ed.Run(CmdSearch); err != nil {
		t.Fatalf("Run(CmdSearch): %v", err)
	}
	h.r.settle()
	h.r.typeOK("Helper")
	h.r.settle()
	h.r.sf.key(port.KeyEnter, 0)
	waitFor(t, "results tab shown", func() bool {
		var ok bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
			ok = ws.Focus() == "results" && ws.Multibuffer() != nil
		})
		return ok
	})
	h.paint()
	cv := h.paint()
	pt, x0, x1, ok := cv.findGlyph("Helper", 70)
	if !ok {
		t.Fatalf("could not locate Helper in results:\n%s", cv.allText())
	}
	before := h.defCalls.Load()
	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: 0})
	if h.rh.cursor != port.CursorText {
		t.Fatalf("results plain hover cursor = %v, want CursorText", h.rh.cursor)
	}
	h.send(port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
	if h.rh.cursor != port.CursorPointer {
		t.Fatalf("results Cmd hover cursor = %v, want CursorPointer", h.rh.cursor)
	}
	cv = h.paint()
	if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) {
		t.Fatalf("results: expected underline under Helper")
	}
	if h.defCalls.Load() != before {
		t.Fatalf("results: hover triggered lookup")
	}
	h.send(port.PointerEvent{Kind: port.PointerPress, Pos: pt, Mods: port.ModCmd, Clicks: 1})
	h.send(port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Mods: port.ModCmd})
	h.paint()
	select {
	case c := <-h.calls:
		if c.req.Path != "main.go" || c.req.Name != "Helper" {
			t.Fatalf("results cmd-click req = %+v", c.req)
		}
		c.reply <- wire.LookupResult{
			Layer:  wire.LayerGopls,
			Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "helper.go", Line: 3, Col: 6}}}},
		}
	case <-time.After(3 * time.Second):
		t.Fatal("results cmd-click never invoked DefFunc")
	}
	waitFor(t, "results jump to helper.go", func() bool {
		var file string
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { file = ws.Summary().File })
		return file == "helper.go"
	})
}

// 2. Whitespace and Go keywords must not underline or trigger a lookup on cmd-click.
func TestZZPCWhitespaceAndKeywordNoLookup(t *testing.T) {
	root := defHoverRepo(t)
	h := newPCHarness(t, root, LayoutFile, "main.go")
	cv := h.paint()

	// Whitespace past end of line.
	ptHelper, _, x1, ok := cv.findGlyph("Helper", 70)
	if !ok {
		t.Fatal("Helper not found")
	}
	pastEOL := port.Point{X: x1 + 150, Y: ptHelper.Y}
	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pastEOL, Mods: port.ModCmd})
	if h.rh.cursor == port.CursorPointer {
		t.Fatalf("past-EOL cursor = %v, want non-pointer", h.rh.cursor)
	}
	cv = h.paint()
	if cv.anyUnderline(h.linkColor) {
		t.Fatal("unexpected underline past EOL")
	}
	before := h.defCalls.Load()
	h.send(port.PointerEvent{Kind: port.PointerPress, Pos: pastEOL, Mods: port.ModCmd, Clicks: 1})
	h.send(port.PointerEvent{Kind: port.PointerRelease, Pos: pastEOL, Mods: port.ModCmd})
	h.paint()
	if h.defCalls.Load() != before {
		t.Fatal("cmd-click past EOL triggered lookup")
	}

	// Keyword "return" must not underline, show CursorPointer, or trigger a lookup.
	retPt, rx0, rx1, ok := cv.findGlyph("return", 70)
	if !ok {
		t.Fatal("return not found")
	}
	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: retPt, Mods: port.ModCmd})
	if h.rh.cursor == port.CursorPointer {
		t.Fatalf("keyword 'return' hover cursor = CursorPointer, want CursorText")
	}
	cv = h.paint()
	if cv.hasUnderline(rx0, rx1, retPt.Y, h.linkColor) {
		t.Fatal("keyword 'return' should not be underlined on Cmd hover")
	}
	h.send(port.PointerEvent{Kind: port.PointerPress, Pos: retPt, Mods: port.ModCmd, Clicks: 1})
	h.send(port.PointerEvent{Kind: port.PointerRelease, Pos: retPt, Mods: port.ModCmd})
	h.paint()
	if h.defCalls.Load() != before {
		t.Fatal("cmd-click on keyword 'return' triggered a lookup")
	}
}

// 3. Scroll under a still pointer (with Cmd held) in the Review tab must move/clear
// the hover underline and update the cursor shape when the symbol scrolls away.
func TestZZPCScrollUnderStillPointerInReview(t *testing.T) {
	root := t.TempDir()
	baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
	baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int { return 42 }\n")
	var base, work strings.Builder
	base.WriteString("package main\n\nfunc run() int {\n\treturn 0\n}\n")
	work.WriteString("package main\n\nfunc run() int {\n\tx := Helper()\n")
	for i := range 30 {
		work.WriteString(fmt.Sprintf("\t// spacer line %02d\n", i))
	}
	work.WriteString("\treturn x\n}\n")
	baseWrite(t, root, "main.go", base.String())
	baseGit(t, root, "init", "-q")
	baseGit(t, root, "config", "user.email", "t@example.com")
	baseGit(t, root, "config", "user.name", "T")
	baseGit(t, root, "add", ".")
	baseGit(t, root, "commit", "-q", "-m", "base")
	baseWrite(t, root, "main.go", work.String())

	h := newPCHarness(t, root, LayoutFile, "main.go")
	if err := h.r.ed.Run(CmdReviewPane); err != nil {
		t.Fatalf("Run(CmdReviewPane): %v", err)
	}
	waitFor(t, "review ready", func() bool {
		var ok bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
			ok = ws.Focus() == "review" && strings.Contains(ws.CodeDump(), "Helper()")
		})
		return ok
	})
	cv := h.paint()
	pt, x0, x1, ok := cv.findGlyph("Helper", 70)
	if !ok {
		t.Fatalf("Helper not found:\n%s", cv.allText())
	}

	// Hover Helper with Cmd held.
	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
	if h.rh.cursor != port.CursorPointer {
		t.Fatalf("initial hover cursor = %v, want CursorPointer", h.rh.cursor)
	}
	cv = h.paint()
	if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) {
		t.Fatal("expected initial underline under Helper")
	}

	// Scroll down under the still pointer so Helper moves above pt and a spacer comment moves under pt.
	h.send(port.ScrollEvent{Pos: pt, Delta: port.Point{Y: 160}})
	cvAfter := h.paint()

	if newPt, nx0, nx1, ok := cvAfter.findGlyph("Helper", 70); ok {
		if cvAfter.hasUnderline(nx0, nx1, newPt.Y, h.linkColor) {
			t.Fatalf("stale underline remained on Helper after scroll (old y=%v, new y=%v)", pt.Y, newPt.Y)
		}
	}
	if h.rh.cursor == port.CursorPointer {
		t.Fatalf("stale CursorPointer remained after scrolling Helper away from under still pointer")
	}
}

// 4. Agent edit under the hovered name (same file clears; earlier file in review shifts below pointer).
func TestZZPCAgentEditUnderHoveredName(t *testing.T) {
	t.Run("same_file", func(t *testing.T) {
		t.Skip("premise dropped: contradicted by TestZZPC2AgentEditInHoveredFileWhileCmdHeld/symbol_replaced_under_pointer (hover re-derives on replacement identifier while Cmd held)")
		root := defHoverRepo(t)
		h := newPCHarness(t, root, LayoutFile, "main.go")
		cv := h.paint()
		pt, x0, x1, ok := cv.findGlyph("Helper", 70)
		if !ok {
			t.Fatal("Helper not found")
		}
		h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
		cv = h.paint()
		if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) || h.rh.cursor != port.CursorPointer {
			t.Fatalf("setup: expected underline and CursorPointer (cursor=%v)", h.rh.cursor)
		}
		// Agent overwrites main.go replacing Helper with Alpha.
		newBody := "package main\n\nfunc run() int {\n\treturn Alpha() + Other()\n}\n"
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(newBody), 0o644); err != nil {
			t.Fatal(err)
		}
		h.r.ed.FileChanged("main.go")
		waitFor(t, "agent edit landed", func() bool {
			var has bool
			h.r.onWS(func(ws *ui.Workspace, _ port.Host) { has = strings.Contains(ws.Text(), "Alpha()") })
			return has
		})
		cvAfter := h.paint()
		if cvAfter.anyUnderline(h.linkColor) {
			t.Fatal("stale underline after agent edit in same file")
		}
		if h.rh.cursor == port.CursorPointer {
			t.Fatal("stale CursorPointer after agent edit in same file")
		}
	})

	t.Run("earlier_file_in_review_shifts_hovered_item", func(t *testing.T) {
		root := t.TempDir()
		baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
		baseWrite(t, root, "a.go", "package main\n\nfunc A() int { return 1 }\n")
		baseWrite(t, root, "z.go", "package main\n\nfunc Z() int { return OldZ() }\n")
		baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int { return 42 }\n")
		baseGit(t, root, "init", "-q")
		baseGit(t, root, "config", "user.email", "t@example.com")
		baseGit(t, root, "config", "user.name", "T")
		baseGit(t, root, "add", ".")
		baseGit(t, root, "commit", "-q", "-m", "base")
		baseWrite(t, root, "a.go", "package main\n\nfunc A() int { return 2 }\n")
		baseWrite(t, root, "z.go", "package main\n\nfunc Z() int { return Helper() + 1 }\n")

		h := newPCHarness(t, root, LayoutFile, "z.go")
		if err := h.r.ed.Run(CmdReviewPane); err != nil {
			t.Fatalf("Run(CmdReviewPane): %v", err)
		}
		waitFor(t, "review ready", func() bool {
			var ok bool
			h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
				d := ws.CodeDump()
				ok = ws.Focus() == "review" && strings.Contains(d, "Helper()") && strings.Contains(d, "return 2") && !strings.Contains(d, "read-only copy")
			})
			return ok
		})
		var pt port.Point
		var x0, x1 float32
		var setupErr string
		h.r.sf.on(func(c port.Client, _ port.Host) {
			cv := h.paintOn(c)
			var ok bool
			pt, x0, x1, ok = cv.findGlyph("Helper", 70)
			if !ok {
				setupErr = fmt.Sprintf("Helper not found:\n%s", cv.allText())
				return
			}
			c.Event(h.rh, port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
			cv = h.paintOn(c)
			if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) || h.rh.cursor != port.CursorPointer {
				setupErr = fmt.Sprintf("setup: expected underline and CursorPointer on z.go Helper (cursor=%v, pt=%v, x=[%v,%v], fills=%+v)", h.rh.cursor, pt, x0, x1, cv.fills)
			}
		})
		if setupErr != "" {
			t.Fatal(setupErr)
		}

		// Agent edits a.go (above z.go) so z.go shifts down on screen while z.go's rev does not change.
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package main\n\nfunc A() int {\n\tx := 1\n\ty := 2\n\tz := 3\n\tw := 4\n\treturn x + y + z + w\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.r.ed.FileChanged("a.go")
		waitFor(t, "a.go edit reflected in review", func() bool {
			var ok bool
			h.r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = strings.Contains(ws.CodeDump(), "w := 4") })
			return ok
		})
		cvAfter := h.paint()
		newPt, nx0, nx1, ok := cvAfter.findGlyph("Helper", 70)
		if !ok || newPt.Y <= pt.Y+10 {
			t.Fatalf("expected Helper in z.go to shift down (was y=%v, now y=%v, ok=%v)", pt.Y, newPt.Y, ok)
		}
		if cvAfter.hasUnderline(nx0, nx1, newPt.Y, h.linkColor) {
			t.Fatalf("stale underline remained on shifted z.go Helper at y=%v while still pointer is at y=%v", newPt.Y, pt.Y)
		}
	})
}

// 5. Several panes: split views of the same file and file+review side by side.
func TestZZPCSeveralPanes(t *testing.T) {
	root := defHoverRepo(t)
	h := newPCHarness(t, root, LayoutSplit, "main.go")

	// Split main.go into both panes.
	if err := h.r.ed.Run(ui.CmdTabSplit); err != nil {
		t.Fatalf("Run(CmdTabSplit): %v", err)
	}
	h.r.settle()

	// Run 1400x700 frame+event+frame atomically on UI goroutine so the 900x700 fakeSurface ticker cannot collapse the split.
	var splitErr string
	h.r.sf.on(func(c port.Client, _ port.Host) {
		cv := h.paintOn(c)
		ptL, lx0, lx1, okL := cv.findGlyphX("Helper", 0, 700, 70)
		_, rx0, rx1, okR := cv.findGlyphX("Helper", 700, 1400, 70)
		if !okL || !okR {
			splitErr = fmt.Sprintf("expected Helper in both panes (okL=%v okR=%v):\n%s", okL, okR, cv.allText())
			return
		}
		c.Event(h.rh, port.PointerEvent{Kind: port.PointerMove, Pos: ptL, Mods: port.ModCmd})
		cv = h.paintOn(c)
		if !cv.hasUnderline(lx0, lx1, ptL.Y, h.linkColor) {
			splitErr = "left pane Helper should be underlined"
			return
		}
		if cv.hasUnderline(rx0, rx1, ptL.Y, h.linkColor) {
			splitErr = "right pane duplicate of same file must NOT be underlined"
			return
		}
	})
	if splitErr != "" {
		t.Fatal(splitErr)
	}

	// Open Review (goes to right side in LayoutSplit) while main.go stays on left side.
	if err := h.r.ed.Run(CmdReviewPane); err != nil {
		t.Fatalf("Run(CmdReviewPane): %v", err)
	}
	waitFor(t, "review ready in right pane", func() bool {
		var ok bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
			ok = ws.ReviewList() != nil && strings.Contains(ws.CodeDump(), "Helper()")
		})
		return ok
	})

	h.r.sf.on(func(c port.Client, _ port.Host) {
		cv := h.paintOn(c)
		ptLeft, _, _, ok := cv.findGlyphX("Helper", 0, 700, 70)
		if !ok {
			splitErr = "left Helper not found"
			return
		}
		c.Event(h.rh, port.PointerEvent{Kind: port.PointerPress, Pos: ptLeft, Clicks: 1})
		c.Event(h.rh, port.PointerEvent{Kind: port.PointerRelease, Pos: ptLeft})

		ptRev, rvx0, rvx1, ok := cv.findGlyphX("Helper", 700, 1400, 70)
		if !ok {
			splitErr = fmt.Sprintf("right review Helper not found:\n%s", cv.allText())
			return
		}
		c.Event(h.rh, port.PointerEvent{Kind: port.PointerMove, Pos: ptRev, Mods: port.ModCmd})
		if h.rh.cursor != port.CursorPointer {
			splitErr = fmt.Sprintf("right review Cmd hover cursor = %v, want CursorPointer", h.rh.cursor)
			return
		}
		cv = h.paintOn(c)
		if !cv.hasUnderline(rvx0, rvx1, ptRev.Y, h.linkColor) {
			splitErr = "right review Helper should be underlined even while left pane had focus"
			return
		}
		c.Event(h.rh, port.PointerEvent{Kind: port.PointerPress, Pos: ptRev, Mods: port.ModCmd, Clicks: 1})
		c.Event(h.rh, port.PointerEvent{Kind: port.PointerRelease, Pos: ptRev, Mods: port.ModCmd})
		h.paintOn(c)
	})
	if splitErr != "" {
		t.Fatal(splitErr)
	}
	select {
	case c := <-h.calls:
		if c.req.Name != "Helper" {
			t.Fatalf("unexpected req %+v", c.req)
		}
		c.reply <- wire.LookupResult{
			Layer:  wire.LayerGopls,
			Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "helper.go", Line: 3, Col: 6}}}},
		}
	case <-time.After(3 * time.Second):
		t.Fatal("right review cmd-click did not invoke lookup")
	}
	waitFor(t, "jumped to helper.go", func() bool {
		var f string
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { f = ws.Summary().File })
		return f == "helper.go"
	})
}

// 6. Review list's own clicks without Cmd: fold caret, tick, and "+".
func TestZZPCReviewControlsWithoutCmd(t *testing.T) {
	root := defHoverRepo(t)
	h := newPCHarness(t, root, LayoutFile, "main.go")
	if err := h.r.ed.Run(CmdReviewPane); err != nil {
		t.Fatalf("Run(CmdReviewPane): %v", err)
	}
	waitFor(t, "review ready", func() bool {
		var ok bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
			ok = ws.Focus() == "review" && strings.Contains(ws.CodeDump(), "Helper()")
		})
		return ok
	})
	h.paint()

	click := func(p port.Point) {
		h.send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		h.send(port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		h.paint()
	}

	// Fold caret (ActFold): folds then unfolds.
	var foldPt port.Point
	var ctrlErr string
	h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
		p, ok := ws.CodeActionPoint(1, reviewcomp.ActFold)
		if !ok {
			ctrlErr = "missing ActFold point"
			return
		}
		foldPt = p
	})
	if ctrlErr != "" {
		t.Fatal(ctrlErr)
	}
	click(foldPt)
	waitFor(t, "item folded", func() bool {
		var has bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { has = !strings.Contains(ws.CodeDump(), "Helper()") })
		return has
	})
	click(foldPt)
	waitFor(t, "item unfolded", func() bool {
		var has bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { has = strings.Contains(ws.CodeDump(), "Helper()") })
		return has
	})

	// Tick (ActMark): marks reviewed and auto-folds, then unmarks.
	var markPt port.Point
	h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
		p, ok := ws.CodeActionPoint(1, reviewcomp.ActMark)
		if !ok {
			ctrlErr = "missing ActMark point"
			return
		}
		markPt = p
	})
	if ctrlErr != "" {
		t.Fatal(ctrlErr)
	}
	click(markPt)
	waitFor(t, "item ticked", func() bool {
		var rev int
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { rev = ws.Summary().Reviewed })
		return rev == 1
	})
	click(markPt)
	waitFor(t, "item unticked", func() bool {
		var rev int
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { rev = ws.Summary().Reviewed })
		return rev == 0
	})

	// "+" comment button on a line in review.
	cv := h.paint()
	pt, _, _, ok := cv.findGlyph("Helper", 70)
	if !ok {
		t.Fatal("Helper not found")
	}
	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt})
	h.paint()
	var plusPt port.Point
	h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
		l := ws.ReviewList()
		_, _, listAt, _, ok := l.CommentButton()
		if !ok {
			ctrlErr = "review comment '+' button did not appear on hover"
			return
		}
		winAct, ok1 := ws.CodeActionPoint(1, reviewcomp.ActMark)
		var listAct port.Point
		var ok2 bool
		for _, it := range l.PaintedItems() {
			if it.Head {
				if p, ok := l.ActionPoint(it.ID, reviewcomp.ActMark); ok {
					listAct, ok2 = p, true
					break
				}
			}
		}
		if !ok1 || !ok2 {
			ctrlErr = fmt.Sprintf("could not translate list coords (ok1=%v ok2=%v)", ok1, ok2)
			return
		}
		plusPt = port.Point{X: listAt.X + winAct.X - listAct.X, Y: listAt.Y + winAct.Y - listAct.Y}
	})
	if ctrlErr != "" {
		t.Fatal(ctrlErr)
	}
	click(plusPt)
	waitFor(t, "composer opened from review '+'", func() bool {
		var open bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { _, _, open = ws.ComposerLines() })
		return open
	})
	if h.defCalls.Load() != 0 {
		t.Fatalf("plain review clicks triggered %d lookup(s), want 0", h.defCalls.Load())
	}
}

// 7. JetBrains preset keys (cmd-B in review, cmd-[ back) + PointerLeave while Cmd held.
func TestZZPCJetBrainsKeysAndPointerLeave(t *testing.T) {
	root := defHoverRepo(t)
	h := newPCHarness(t, root, LayoutFile, "main.go")
	if err := h.r.ed.Run(CmdReviewPane); err != nil {
		t.Fatalf("Run(CmdReviewPane): %v", err)
	}
	waitFor(t, "review ready", func() bool {
		var ok bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
			ok = ws.Focus() == "review" && strings.Contains(ws.CodeDump(), "Helper()")
		})
		return ok
	})
	cv := h.paint()
	pt, x0, x1, ok := cv.findGlyph("Helper", 70)
	if !ok {
		t.Fatal("Helper not found")
	}

	// Hover with Cmd held, then PointerLeave while Cmd is still reported -> cursor must reset to CursorDefault.
	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
	if h.rh.cursor != port.CursorPointer {
		t.Fatalf("cursor = %v, want CursorPointer", h.rh.cursor)
	}
	cv = h.paint()
	if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) {
		t.Fatal("expected underline before PointerLeave")
	}
	h.send(port.PointerEvent{Kind: port.PointerLeave, Pos: port.Point{X: -10, Y: -10}, Mods: port.ModCmd})
	if h.rh.cursor != port.CursorDefault {
		t.Fatalf("after PointerLeave with Cmd held: cursor = %v, want CursorDefault", h.rh.cursor)
	}
	cv = h.paint()
	if cv.anyUnderline(h.linkColor) {
		t.Fatal("underline stayed after PointerLeave")
	}

	// Plain click on Helper in review to place caret, then JetBrains cmd-B -> Go to Definition.
	h.send(port.PointerEvent{Kind: port.PointerPress, Pos: pt, Clicks: 1})
	h.send(port.PointerEvent{Kind: port.PointerRelease, Pos: pt})
	h.paint()
	h.r.sf.chord('B', 0)
	select {
	case c := <-h.calls:
		if c.req.Name != "Helper" {
			t.Fatalf("cmd-B req = %+v", c.req)
		}
		c.reply <- wire.LookupResult{
			Layer:  wire.LayerGopls,
			Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "helper.go", Line: 3, Col: 6}}}},
		}
	case <-time.After(3 * time.Second):
		t.Fatal("JetBrains cmd-B in review never invoked DefFunc")
	}
	waitFor(t, "cmd-B jumped to helper.go", func() bool {
		var f string
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { f = ws.Summary().File })
		return f == "helper.go"
	})

	// JetBrains cmd-[ navigates back to review.
	h.r.sf.chord('[', 0)
	waitFor(t, "cmd-[ back to review", func() bool {
		var foc string
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) { foc = ws.Focus() })
		return foc == "review"
	})
}
