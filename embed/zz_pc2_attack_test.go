package embed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// findGlyphRunes locates needle using rune counts (matching testShaper's fixed
// per-rune width W=8) so multi-byte UTF-8 identifiers resolve accurately.
func (c *recCanvas) findGlyphRunes(needle string, minX, maxX, minY float32) (pt port.Point, x0, x1 float32, ok bool) {
	runeLen := float32(utf8.RuneCountInString(needle))
	for _, g := range c.glyphs {
		if g.at.Y < minY || g.at.X < minX || g.at.X >= maxX {
			continue
		}
		idx := strings.Index(g.text, needle)
		if idx < 0 {
			continue
		}
		preRunes := float32(utf8.RuneCountInString(g.text[:idx]))
		x0 = g.at.X + preRunes*8
		x1 = x0 + runeLen*8
		if x0 < minX || x1 > maxX {
			continue
		}
		return port.Point{X: (x0 + x1) / 2, Y: g.at.Y - 4}, x0, x1, true
	}
	return port.Point{}, 0, 0, false
}

// BIG: Review reload while Cmd is held over a live excerpt symbol drops the
// underline and CursorPointer (Frame clears defHover via defHoverStillAt and
// never calls updateDefHover to re-resolve the hovered symbol).
func TestZZPC2ReviewReloadWhileCmdHeld(t *testing.T) {
	t.Run("same_item_reloaded", func(t *testing.T) {
		root := t.TempDir()
		baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
		baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int { return 42 }\n")
		baseWrite(t, root, "z.go", "package main\n\nfunc Z() int {\n\treturn OldZ()\n}\n")
		baseGit(t, root, "init", "-q")
		baseGit(t, root, "config", "user.email", "t@example.com")
		baseGit(t, root, "config", "user.name", "T")
		baseGit(t, root, "add", ".")
		baseGit(t, root, "commit", "-q", "-m", "base")
		baseWrite(t, root, "z.go", "package main\n\nfunc Z() int {\n\treturn Helper()\n}\n\nfunc Extra() int { return 1 }\n")

		h := newPCHarness(t, root, LayoutFile, "z.go")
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
		pt, x0, x1, ok := cv.findGlyphRunes("Helper", 0, 900, 70)
		if !ok {
			t.Fatalf("Helper not found:\n%s", cv.allText())
		}
		h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
		cv = h.paint()
		if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) || h.rh.cursor != port.CursorPointer {
			t.Fatalf("setup: expected underline + CursorPointer (cursor=%v)", h.rh.cursor)
		}

		// Agent edits Extra() below Helper(), triggering a review reload while Helper stays at pt.
		baseWrite(t, root, "z.go", "package main\n\nfunc Z() int {\n\treturn Helper()\n}\n\nfunc Extra() int { return 2 }\n")
		h.r.ed.FileChanged("z.go")
		waitFor(t, "review reloaded with Extra=2", func() bool {
			var ok bool
			h.r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = strings.Contains(ws.CodeDump(), "return 2") })
			return ok
		})
		h.paint()
		cvAfter := h.paint()
		if !cvAfter.hasUnderline(x0, x1, pt.Y, h.linkColor) {
			t.Fatalf("review reload broke underline on Helper still under pointer at %v while Cmd held", pt)
		}
		if h.rh.cursor != port.CursorPointer {
			t.Fatalf("review reload dropped CursorPointer on Helper still under pointer (got %v)", h.rh.cursor)
		}
	})

	t.Run("earlier_file_shifts_new_symbol_under_pointer", func(t *testing.T) {
		root := t.TempDir()
		baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
		baseWrite(t, root, "a.go", "package main\n\nfunc A() int {\n\treturn 1\n}\n")
		baseWrite(t, root, "z.go", "package main\n\nfunc Z() int {\n\treturn OldZ()\n}\n")
		baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int { return 42 }\nfunc Alpha() int { return 9 }\n")
		baseGit(t, root, "init", "-q")
		baseGit(t, root, "config", "user.email", "t@example.com")
		baseGit(t, root, "config", "user.name", "T")
		baseGit(t, root, "add", ".")
		baseGit(t, root, "commit", "-q", "-m", "base")
		baseWrite(t, root, "a.go", "package main\n\nfunc A() int {\n\treturn 2\n}\n")
		baseWrite(t, root, "z.go", "package main\n\nfunc Z() int {\n\treturn Helper()\n}\n")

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
		cv := h.paint()
		pt, x0, x1, ok := cv.findGlyphRunes("Helper", 0, 900, 70)
		if !ok {
			t.Fatalf("Helper not found:\n%s", cv.allText())
		}
		// Changed (2026-12-14: the shorter heads): shrinking z.go's heads by 15 px
		// (not a multiple of the 21 px row pitch) shifts Alpha's baseline 6 px up
		// relative to Helper; aim 4 px higher within Helper's row so Alpha still
		// lands at pt.Y after the reload — positions only.
		pt.Y -= 4
		h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
		cv = h.paint()
		if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) {
			t.Fatal("setup: expected underline on Helper")
		}

		// Grow a.go so Alpha() lands right at pt's Y/X coordinates.
		var aLines []string
		aLines = append(aLines, "package main", "", "func A() int {")
		for i := 0; i < 12; i++ {
			aLines = append(aLines, "\treturn Alpha()")
		}
		aLines = append(aLines, "}", "")
		baseWrite(t, root, "a.go", strings.Join(aLines, "\n"))
		h.r.ed.FileChanged("a.go")
		waitFor(t, "a.go reload in review", func() bool {
			var ok bool
			h.r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = strings.Contains(ws.CodeDump(), "return Alpha()") })
			return ok
		})
		h.paint()
		cvAfter := h.paint()
		var alphaPt port.Point
		var ax0, ax1 float32
		foundSameY := false
		for _, g := range cvAfter.glyphs {
			if g.at.Y < pt.Y-2 || g.at.Y > pt.Y+10 {
				continue
			}
			if idx := strings.Index(g.text, "Alpha"); idx >= 0 {
				ax0 = g.at.X + float32(idx)*8
				ax1 = ax0 + 5*8
				alphaPt = port.Point{X: (ax0 + ax1) / 2, Y: g.at.Y - 4}
				foundSameY = true
				break
			}
		}
		if !foundSameY {
			t.Fatalf("could not align Alpha at pt.Y=%v:\n%s", pt.Y, cvAfter.allText())
		}
		if pt.X < ax0 || pt.X > ax1 {
			t.Fatalf("premise: pt.X=%v not in Alpha [%v,%v]", pt.X, ax0, ax1)
		}
		if !cvAfter.hasUnderline(ax0, ax1, alphaPt.Y, h.linkColor) || h.rh.cursor != port.CursorPointer {
			t.Fatalf("new symbol Alpha under still pointer at %v not underlined/pointed after review shift (cursor=%v)", pt, h.rh.cursor)
		}
	})
}

// BIG: An agent edit landing in the hovered file while Cmd is held drops the
// underline and CursorPointer (rev bump fails defHoverStillAt and Frame never
// calls updateDefHover).
func TestZZPC2AgentEditInHoveredFileWhileCmdHeld(t *testing.T) {
	t.Run("unrelated_line_edited", func(t *testing.T) {
		root := t.TempDir()
		baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
		baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int { return 42 }\n")
		baseWrite(t, root, "main.go", "package main\n\nfunc run() int {\n\treturn Helper()\n}\n\nfunc tail() int { return 1 }\n")

		h := newPCHarness(t, root, LayoutFile, "main.go")
		cv := h.paint()
		pt, x0, x1, ok := cv.findGlyphRunes("Helper", 0, 900, 70)
		if !ok {
			t.Fatal("Helper not found")
		}
		h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
		cv = h.paint()
		if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) || h.rh.cursor != port.CursorPointer {
			t.Fatalf("setup: expected underline + CursorPointer (cursor=%v)", h.rh.cursor)
		}

		// Agent edits tail() below Helper() without moving Helper().
		newBody := "package main\n\nfunc run() int {\n\treturn Helper()\n}\n\nfunc tail() int { return 2 }\n"
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(newBody), 0o644); err != nil {
			t.Fatal(err)
		}
		h.r.ed.FileChanged("main.go")
		waitFor(t, "agent edit landed", func() bool {
			var ok bool
			h.r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = strings.Contains(ws.Text(), "return 2") })
			return ok
		})
		h.paint()
		cvAfter := h.paint()
		if !cvAfter.hasUnderline(x0, x1, pt.Y, h.linkColor) {
			t.Fatalf("agent edit on unrelated line dropped underline on Helper still under pointer at %v", pt)
		}
		if h.rh.cursor != port.CursorPointer {
			t.Fatalf("agent edit on unrelated line dropped CursorPointer (got %v)", h.rh.cursor)
		}
	})

	t.Run("symbol_replaced_under_pointer", func(t *testing.T) {
		root := defHoverRepo(t)
		h := newPCHarness(t, root, LayoutFile, "main.go")
		cv := h.paint()
		pt, x0, x1, ok := cv.findGlyphRunes("Helper", 0, 900, 70)
		if !ok {
			t.Fatal("Helper not found")
		}
		h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
		cv = h.paint()
		if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) || h.rh.cursor != port.CursorPointer {
			t.Fatalf("setup: expected underline + CursorPointer")
		}

		// Replace Helper with Target (same 6-char length) right under pt.
		newBody := "package main\n\nfunc run() int {\n\treturn Target() + Other()\n}\n"
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(newBody), 0o644); err != nil {
			t.Fatal(err)
		}
		h.r.ed.FileChanged("main.go")
		waitFor(t, "Target landed", func() bool {
			var ok bool
			h.r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = strings.Contains(ws.Text(), "Target()") })
			return ok
		})
		h.paint()
		cvAfter := h.paint()
		if !cvAfter.hasUnderline(x0, x1, pt.Y, h.linkColor) {
			t.Fatalf("new symbol Target under still pointer at %v not underlined after agent edit", pt)
		}
		if h.rh.cursor != port.CursorPointer {
			t.Fatalf("new symbol Target under still pointer dropped CursorPointer (got %v)", h.rh.cursor)
		}
	})
}

// BIG: Switching tabs with the keyboard while Cmd is held leaves the new tab's
// symbol under the still pointer un-underlined (sideAt rejects cur != lay.tab[p]
// during Event before Frame, clearing defHover, and Frame never refreshes it).
func TestZZPC2TabSwitchKeyboardWhileCmdHeld(t *testing.T) {
	root := t.TempDir()
	baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
	baseWrite(t, root, "a.go", "package main\n\nfunc runA() int {\n\treturn Alpha()\n}\n")
	baseWrite(t, root, "b.go", "package main\n\nfunc runB() int {\n\treturn Helper()\n}\n")
	baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int { return 42 }\nfunc Alpha() int { return 1 }\n")

	h := newPCHarness(t, root, LayoutFile, "a.go")
	h.r.open("b.go", Lines{})
	h.r.settle()
	if err := h.r.ed.Run(ui.CmdTabPrevious); err != nil {
		t.Fatalf("Run(CmdTabPrevious): %v", err)
	}
	h.paint()
	cv := h.paint()
	pt, x0, x1, ok := cv.findGlyphRunes("Alpha", 0, 900, 70)
	if !ok {
		t.Fatalf("Alpha not found in a.go:\n%s", cv.allText())
	}

	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
	cv = h.paint()
	if !cv.hasUnderline(x0, x1, pt.Y, h.linkColor) || h.rh.cursor != port.CursorPointer {
		t.Fatalf("setup: expected Alpha underlined + CursorPointer")
	}

	// Switch to b.go via keyboard (cmd-shift-] then release Shift while keeping Cmd held).
	var cvB *recCanvas
	h.r.sf.on(func(c port.Client, _ port.Host) {
		c.Event(h.rh, port.Stroke{Key: port.KeyRune, Rune: ']', Mods: port.ModCmd | port.ModShift})
		c.Event(h.rh, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
		h.paintOn(c)
		cvB = h.paintOn(c)
	})
	bPt, bx0, bx1, ok := cvB.findGlyphRunes("Helper", 0, 900, 70)
	if !ok {
		t.Fatalf("Helper not found in b.go:\n%s", cvB.allText())
	}
	if bPt != pt && (pt.X < bx0 || pt.X > bx1 || pt.Y < bPt.Y-6 || pt.Y > bPt.Y+6) {
		t.Fatalf("premise: expected Helper in b.go under pt=%v (got [%v,%v] y=%v)", pt, bx0, bx1, bPt.Y)
	}
	if !cvB.hasUnderline(bx0, bx1, bPt.Y, h.linkColor) {
		t.Fatalf("after keyboard tab switch while Cmd held, Helper under still pointer at %v was NOT underlined", pt)
	}
	if h.rh.cursor != port.CursorPointer {
		t.Fatalf("after keyboard tab switch while Cmd held, cursor = %v, want CursorPointer", h.rh.cursor)
	}
}

// SMALL: ScrollEvent followed by PointerMove before Frame in Review wipes
// pointerAt.scrolled in notePointer before Frame applies List.pending, missing
// the newly scrolled-in symbol under the pointer.
func TestZZPC2ScrollThenMoveBeforeFrame(t *testing.T) {
	root := t.TempDir()
	baseWrite(t, root, "go.mod", "module example.com/t\n\ngo 1.24\n")
	baseWrite(t, root, "helper.go", "package main\n\nfunc Helper() int { return 42 }\n")
	baseWrite(t, root, "main.go", "package main\n\nfunc run() int {\n\treturn 0\n}\n")
	baseGit(t, root, "init", "-q")
	baseGit(t, root, "config", "user.email", "t@example.com")
	baseGit(t, root, "config", "user.name", "T")
	baseGit(t, root, "add", ".")
	baseGit(t, root, "commit", "-q", "-m", "base")
	var b strings.Builder
	b.WriteString("package main\n\nfunc run() int {\n")
	for i := 0; i < 30; i++ {
		b.WriteString("\t// spacer line\n")
	}
	b.WriteString("\treturn Helper()\n}\n")
	baseWrite(t, root, "main.go", b.String())

	h := newPCHarness(t, root, LayoutFile, "main.go")
	if err := h.r.ed.Run(CmdReviewPane); err != nil {
		t.Fatalf("Run(CmdReviewPane): %v", err)
	}
	waitFor(t, "review ready", func() bool {
		var ok bool
		h.r.onWS(func(ws *ui.Workspace, _ port.Host) {
			ok = ws.Focus() == "review" && strings.Contains(ws.CodeDump(), "spacer line")
		})
		return ok
	})
	cv := h.paint()
	pt, _, _, ok := cv.findGlyphRunes("spacer line", 0, 900, 70)
	if !ok {
		t.Fatalf("spacer not found:\n%s", cv.allText())
	}
	h.send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
	h.paint()

	// Scroll down enough to bring "return Helper()" into view and find its Y.
	h.send(port.ScrollEvent{Pos: pt, Delta: port.Point{Y: 450}})
	cvAfter := h.paint()
	hPt, _, _, ok := cvAfter.findGlyphRunes("Helper", 0, 900, 70)
	if !ok {
		t.Fatalf("Helper not visible after scroll:\n%s", cvAfter.allText())
	}
	h.send(port.ScrollEvent{Pos: pt, Delta: port.Point{Y: -450}})
	h.paint()

	// Scroll so Helper lands at targetPt.Y, followed by PointerMove at targetPt before Frame,
	// atomically on the UI goroutine so no background frame lands between them.
	targetPt := port.Point{X: hPt.X, Y: pt.Y}
	deltaY := hPt.Y - pt.Y
	var cvFinal *recCanvas
	h.r.sf.on(func(c port.Client, _ port.Host) {
		c.Event(h.rh, port.ScrollEvent{Pos: targetPt, Delta: port.Point{Y: 450 + deltaY}})
		c.Event(h.rh, port.PointerEvent{Kind: port.PointerMove, Pos: targetPt, Mods: port.ModCmd})
		h.paintOn(c)
		cvFinal = h.paintOn(c)
	})
	_, fx0, fx1, ok := cvFinal.findGlyphRunes("Helper", 0, 900, 70)
	if !ok {
		t.Fatalf("Helper not visible after aligned scroll:\n%s", cvFinal.allText())
	}
	if !cvFinal.hasUnderline(fx0, fx1, targetPt.Y, h.linkColor) {
		t.Fatalf("ScrollEvent followed by PointerMove before Frame wiped scrolled and left Helper at %v un-underlined", targetPt)
	}
}
