package embed

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// recFill is one Fill call recorded in window coordinates.
type recFill struct {
	r port.Rect
	c port.Color
}

// recGlyph is one Glyphs call recorded in window coordinates.
type recGlyph struct {
	text string
	at   port.Point
	w    float32
}

// recCanvas records fills and glyphs in window coordinates (applying PushTransform).
type recCanvas struct {
	stack  []port.Point
	cur    port.Point
	fills  []recFill
	glyphs []recGlyph
}

func (c *recCanvas) Fill(r port.Rect, col port.Color) {
	c.fills = append(c.fills, recFill{
		r: port.R(r.Min.X+c.cur.X, r.Min.Y+c.cur.Y, r.Max.X+c.cur.X, r.Max.Y+c.cur.Y),
		c: col,
	})
}

func (c *recCanvas) FillPath([]port.Point, port.Color) {}

func (c *recCanvas) Glyphs(l *port.ShapedLine, from, to int, origin port.Point, _ port.Color) {
	if l == nil || from >= to || from < 0 || to > len(l.Text) {
		return
	}
	var startX, w float32
	gotStart := false
	for _, cl := range l.Clusters {
		if int(cl.Byte) >= from && int(cl.Byte) < to {
			if !gotStart {
				startX = cl.X
				gotStart = true
			}
			w += cl.Adv
		}
	}
	c.glyphs = append(c.glyphs, recGlyph{
		text: l.Text[from:to],
		at:   port.Point{X: origin.X + c.cur.X + startX, Y: origin.Y + c.cur.Y},
		w:    w,
	})
}

func (c *recCanvas) PushClip(port.Rect) {
	c.stack = append(c.stack, c.cur)
}

func (c *recCanvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, c.cur)
	c.cur.X += a.C
	c.cur.Y += a.F
}

func (c *recCanvas) Pop() {
	if n := len(c.stack); n > 0 {
		c.cur = c.stack[n-1]
		c.stack = c.stack[:n-1]
	}
}

// findGlyph returns the window-space center of needle in the recorded glyphs
// whose Y >= minY (to skip headers/tab strips), and its X span [x0, x1].
func (c *recCanvas) findGlyph(needle string, minY float32) (pt port.Point, x0, x1 float32, ok bool) {
	for _, g := range c.glyphs {
		if g.at.Y < minY {
			continue
		}
		idx := strings.Index(g.text, needle)
		if idx < 0 {
			continue
		}
		// testShaper uses fixed width 8 px per rune (ASCII here).
		x0 = g.at.X + float32(idx)*8
		x1 = x0 + float32(len(needle))*8
		// origin.Y is the baseline; center of the glyph is ~4 px above baseline.
		return port.Point{X: (x0 + x1) / 2, Y: g.at.Y - 4}, x0, x1, true
	}
	return port.Point{}, 0, 0, false
}

// hasUnderline reports whether a thin hairline fill (height <= 2 px) covering
// [x0, x1] around baseline y was drawn in color col.
func (c *recCanvas) hasUnderline(x0, x1, y float32, col port.Color) bool {
	for _, f := range c.fills {
		if f.c != col {
			continue
		}
		h := f.r.Dy()
		if h <= 0 || h > 2.5 {
			continue
		}
		if f.r.Min.Y >= y-2 && f.r.Max.Y <= y+12 &&
			f.r.Min.X <= x0+1 && f.r.Max.X >= x1-1 &&
			f.r.Dx() <= (x1-x0)+2 {
			return true
		}
	}
	return false
}

// allText concatenates every painted glyph run so status/strip words can be checked.
func (c *recCanvas) allText() string {
	var b strings.Builder
	for _, g := range c.glyphs {
		b.WriteString(g.text)
		b.WriteByte('\n')
	}
	return b.String()
}

type recHost struct {
	cursor      port.Cursor
	invalidated bool
}

func (h *recHost) Invalidate()             { h.invalidated = true }
func (h *recHost) InvalidateAt(time.Time)  {}
func (h *recHost) WriteClipboard(string)   {}
func (h *recHost) RequestPaste()           {}
func (h *recHost) SetCursor(c port.Cursor) { h.cursor = c }
func (h *recHost) RequestFocus()           {}

// defHoverRepo creates a git repo with main.go and helper.go, where main.go
// has an uncommitted edit calling Helper() and Other() so the review tab shows
// a live excerpt of main.go containing both symbols.
func defHoverRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
	baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int {\n\treturn 42\n}\n\nfunc Other() int {\n\treturn 7\n}\n")
	baseWrite(t, root, "main.go", "package main\n\nfunc run() int {\n\treturn OldName()\n}\n")
	baseGit(t, root, "init", "-q")
	baseGit(t, root, "config", "user.email", "t@example.com")
	baseGit(t, root, "config", "user.name", "T")
	baseGit(t, root, "add", ".")
	baseGit(t, root, "commit", "-q", "-m", "base")
	// Uncommitted change so Review shows a live excerpt of main.go calling Helper() + Other().
	baseWrite(t, root, "main.go", "package main\n\nfunc run() int {\n\treturn Helper() + Other()\n}\n")
	return root
}

// TestEmbedDefClickAndHoverInReviewAndFile reproduces headless through embed
// (JetBrains preset, one-pane LayoutFile):
//   - cmd-click in the review tab does Go to Definition and shows the gopls wait line within 1 frame;
//   - cmd-click in a file tab does Go to Definition and shows the gopls wait line within 1 frame;
//   - cmd-hover underlines the symbol and switches cursor to CursorPointer, in both file and review tabs;
//   - modifier-only changes (Cmd down/up with no pointer move) update underline and cursor;
//   - pointer moves off a symbol, PointerLeave, and FocusLost clear underline and cursor;
//   - zero lookups are sent on hover.
func TestEmbedDefClickAndHoverInReviewAndFile(t *testing.T) {
	root := defHoverRepo(t)
	r := newRig(t, Options{
		Root:   root,
		Layout: LayoutFile,
		Keymap: Keymap{Preset: PresetJetBrains},
	})
	r.open("main.go", Lines{})
	r.settle()

	var defCalls atomic.Int32
	type defCall struct {
		req   ui.DefRequest
		reply chan wire.LookupResult
	}
	calls := make(chan defCall, 4)

	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		ws.SetDef(func(ctx context.Context, req ui.DefRequest) (wire.LookupResult, error) {
			defCalls.Add(1)
			ch := make(chan wire.LookupResult, 1)
			calls <- defCall{req: req, reply: ch}
			select {
			case res := <-ch:
				return res, nil
			case <-ctx.Done():
				return wire.LookupResult{}, ctx.Err()
			}
		})
	})

	var rh recHost
	paint := func() *recCanvas {
		cv := &recCanvas{}
		r.sf.on(func(c port.Client, _ port.Host) {
			c.Frame(&rh, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, cv, testShaper{W: 8})
		})
		return cv
	}
	send := func(ev port.Event) {
		r.sf.on(func(c port.Client, _ port.Host) {
			c.Event(&rh, ev)
		})
	}
	var linkColor port.Color
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		linkColor = ws.Theme().You
	})

	// Helper to test hover underline + cursor + modifier-only + pointer moves + no lookup on hover
	// in whichever tab (file or review) is currently visible in the one-pane layout.
	checkHover := func(mode string) (helperPt port.Point) {
		t.Helper()
		cv := paint()
		pt, x0, x1, ok := cv.findGlyph("Helper", 70)
		if !ok {
			t.Fatalf("%s: could not locate Helper in painted glyphs:\n%s", mode, cv.allText())
		}
		otherPt, ox0, ox1, ok := cv.findGlyph("Other", 70)
		if !ok {
			t.Fatalf("%s: could not locate Other in painted glyphs", mode)
		}
		// Find a non-symbol point on the same line: the '+' between Helper() and Other().
		plusPt := port.Point{X: (x1 + ox0) / 2, Y: pt.Y}

		callsBefore := defCalls.Load()

		// 1. Move pointer over Helper with no modifiers -> no underline, I-beam cursor.
		send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: 0})
		if rh.cursor != port.CursorText {
			t.Fatalf("%s: plain hover cursor = %v, want CursorText", mode, rh.cursor)
		}
		cv = paint()
		if cv.hasUnderline(x0, x1, pt.Y, linkColor) {
			t.Fatalf("%s: unexpected underline without Cmd held", mode)
		}

		// 2. Modifier-only change (Cmd down, NO pointer move) -> underline appears + pointing hand.
		send(port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
		if rh.cursor != port.CursorPointer {
			t.Fatalf("%s: Cmd down (no move) cursor = %v, want CursorPointer", mode, rh.cursor)
		}
		cv = paint()
		if !cv.hasUnderline(x0, x1, pt.Y, linkColor) {
			t.Fatalf("%s: expected underline under Helper [%v,%v] y=%v after Cmd down", mode, x0, x1, pt.Y)
		}

		// 3. Move pointer onto '+' (non-symbol) with Cmd held -> underline goes, cursor returns to I-beam.
		send(port.PointerEvent{Kind: port.PointerMove, Pos: plusPt, Mods: port.ModCmd})
		if rh.cursor != port.CursorText {
			t.Fatalf("%s: Cmd hover on '+' cursor = %v, want CursorText", mode, rh.cursor)
		}
		cv = paint()
		if cv.hasUnderline(x0, x1, pt.Y, linkColor) || cv.hasUnderline(ox0, ox1, otherPt.Y, linkColor) {
			t.Fatalf("%s: unexpected underline while hovering '+'", mode)
		}

		// 4. Move pointer onto Other with Cmd held -> underline appears under Other + pointing hand.
		send(port.PointerEvent{Kind: port.PointerMove, Pos: otherPt, Mods: port.ModCmd})
		if rh.cursor != port.CursorPointer {
			t.Fatalf("%s: Cmd hover on Other cursor = %v, want CursorPointer", mode, rh.cursor)
		}
		cv = paint()
		if !cv.hasUnderline(ox0, ox1, otherPt.Y, linkColor) {
			t.Fatalf("%s: expected underline under Other [%v,%v] y=%v", mode, ox0, ox1, otherPt.Y)
		}

		// 5. Modifier-only change (Cmd up, NO pointer move) -> underline goes + I-beam.
		send(port.Stroke{Key: port.KeyNone, Mods: 0})
		if rh.cursor != port.CursorText {
			t.Fatalf("%s: Cmd up (no move) cursor = %v, want CursorText", mode, rh.cursor)
		}
		cv = paint()
		if cv.hasUnderline(ox0, ox1, otherPt.Y, linkColor) {
			t.Fatalf("%s: underline stayed after Cmd up", mode)
		}

		// 6. Cmd down again, then FocusEvent{Focused: false} (e.g. Cmd-Tab away) -> underline goes.
		send(port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
		if rh.cursor != port.CursorPointer {
			t.Fatalf("%s: second Cmd down cursor = %v, want CursorPointer", mode, rh.cursor)
		}
		send(port.FocusEvent{Focused: false})
		if rh.cursor != port.CursorText {
			t.Fatalf("%s: after FocusLost cursor = %v, want CursorText", mode, rh.cursor)
		}
		cv = paint()
		if cv.hasUnderline(ox0, ox1, otherPt.Y, linkColor) {
			t.Fatalf("%s: underline stayed after FocusLost", mode)
		}
		send(port.FocusEvent{Focused: true})

		// 7. Cmd down again, then PointerLeave -> underline goes + default cursor.
		send(port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
		if rh.cursor != port.CursorPointer {
			t.Fatalf("%s: third Cmd down cursor = %v, want CursorPointer", mode, rh.cursor)
		}
		send(port.PointerEvent{Kind: port.PointerLeave})
		if rh.cursor != port.CursorDefault {
			t.Fatalf("%s: after PointerLeave cursor = %v, want CursorDefault", mode, rh.cursor)
		}
		cv = paint()
		if cv.hasUnderline(ox0, ox1, otherPt.Y, linkColor) {
			t.Fatalf("%s: underline stayed after PointerLeave", mode)
		}

		// 8. No lookup was sent during any hover or modifier change.
		if got := defCalls.Load(); got != callsBefore {
			t.Fatalf("%s: hover triggered %d lookup(s), want 0", mode, got-callsBefore)
		}
		return pt
	}

	helperDef := wire.LookupResult{
		Layer: wire.LayerGopls,
		Groups: []wire.HitGroup{{
			Hits: []wire.LookupHit{{Path: "helper.go", Line: 3, Col: 6}},
		}},
	}

	checkCmdClick := func(mode string, pt port.Point) {
		t.Helper()
		send(port.PointerEvent{Kind: port.PointerPress, Pos: pt, Mods: port.ModCmd, Clicks: 1})
		send(port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Mods: port.ModCmd})

		// Status line within ONE frame of the click (before gopls replies).
		cv := paint()
		var msg string
		r.onWS(func(ws *ui.Workspace, _ port.Host) { msg = ws.Message() })
		const wantWait = "finding the definition of Helper (waiting for gopls)… (esc cancels)"
		if msg != wantWait {
			t.Fatalf("%s: status message within 1 frame = %q, want %q", mode, msg, wantWait)
		}
		if !strings.Contains(cv.allText(), "finding the definition of Helper") {
			t.Fatalf("%s: wait line not painted in first frame after click; glyphs:\n%s", mode, cv.allText())
		}

		// Lookup must have been invoked for Helper in main.go.
		select {
		case c := <-calls:
			if c.req.Path != "main.go" || c.req.Name != "Helper" || c.req.Kind != ui.LookDef {
				t.Fatalf("%s: unexpected DefRequest = %+v", mode, c.req)
			}
			c.reply <- helperDef
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: cmd-click never invoked DefFunc", mode)
		}

		// Wait for jump to land in helper.go with Helper selected.
		waitFor(t, mode+" jump to helper.go", func() bool {
			var curFile, sel string
			r.onWS(func(ws *ui.Workspace, _ port.Host) {
				curFile = ws.Summary().File
				if ed := ws.FileEditor(); ed != nil {
					m := ed.Selections().Main()
					if !m.Empty() {
						sel = ed.TextView().Text.Slice(m.From(), m.To()).String()
					}
				}
			})
			return curFile == "helper.go" && sel == "Helper"
		})
	}

	// --- Case A: File tab (one-pane LayoutFile, JetBrains preset) ---
	fileHelperPt := checkHover("file-tab")
	checkCmdClick("file-tab", fileHelperPt)

	// --- Case B: Review tab (one-pane LayoutFile, JetBrains preset) ---
	// Open Review tab and wait for its composite to build.
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatalf("Run(CmdReviewPane): %v", err)
	}
	waitFor(t, "review composite ready", func() bool {
		var ready bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) {
			ready = ws.Focus() == "review" && ws.ReviewList() != nil && strings.Contains(ws.CodeDump(), "Helper()")
		})
		return ready
	})
	paint() // ensure layout + painted rows of the review tab are fresh

	// Hovering over a removed line (OldName) with Cmd must not underline or trigger a lookup.
	cvRev := paint()
	if remPt, rx0, rx1, ok := cvRev.findGlyph("OldName", 70); ok {
		callsBefore := defCalls.Load()
		send(port.PointerEvent{Kind: port.PointerMove, Pos: remPt, Mods: port.ModCmd})
		cvAfter := paint()
		if cvAfter.hasUnderline(rx0, rx1, remPt.Y, linkColor) {
			t.Fatalf("review-tab: unexpected underline on removed line OldName")
		}
		if defCalls.Load() != callsBefore {
			t.Fatalf("review-tab: hovering removed line triggered a lookup")
		}
	}

	reviewHelperPt := checkHover("review-tab")
	checkCmdClick("review-tab", reviewHelperPt)
}
