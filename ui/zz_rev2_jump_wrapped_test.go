package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func rev2MarkdownDoc() string {
	var b strings.Builder
	b.WriteString("# Guide\n\n")
	for i := 3; i <= 420; i++ {
		if i == 60 {
			fmt.Fprintf(&b, "Paragraph %d: FIND_OUT_MD %s end%d.\n", i, strings.Repeat("ordinary prose words ", 40), i)
		} else if i < 180 {
			fmt.Fprintf(&b, "Paragraph %d: %s end%d.\n", i, strings.Repeat("ordinary prose words ", 40), i)
		} else {
			fmt.Fprintf(&b, "Short line %d TOKEN_%d in view.\n", i, i)
		}
	}
	return b.String()
}

// rev2GoDoc builds a Go file (< 48 KB so godecl parses synchronously) with long
// wrapped lines in func F above type T and short lines in type T and func M.
func rev2GoDoc() (src string, lnF, lnT, lnM int) {
	var b strings.Builder
	b.WriteString("package p\n\nimport \"fmt\"\n\n")
	lnF = 4
	b.WriteString("func F(a int) {\n")
	for i := range 90 {
		if i == 40 {
			fmt.Fprintf(&b, "\tfmt.Println(%d, \"FIND_OUT_GO\", %q)\n", i, strings.Repeat("wrapped go argument text ", 12))
		} else {
			fmt.Fprintf(&b, "\tfmt.Println(%d, %q)\n", i, strings.Repeat("wrapped go argument text ", 12))
		}
	}
	b.WriteString("}\n\n")
	lnT = lnF + 1 + 90 + 2
	b.WriteString("type T struct {\n")
	for i := range 60 {
		fmt.Fprintf(&b, "\tField%d int // TOKEN_%d\n", i, lnT+1+i)
	}
	b.WriteString("}\n\n")
	lnM = lnT + 1 + 60 + 2
	b.WriteString("func (t *T) M() {\n")
	for i := range 60 {
		fmt.Fprintf(&b, "\tfmt.Println(t.Field%d) // CallTarget TOKEN_%d\n", i, lnM+1+i)
	}
	b.WriteString("}\n")
	return b.String(), lnF, lnT, lnM
}

type rev2AnchorState struct {
	topLine   int
	firstLine int
	rowTop    float32
	rowBot    float32
	viewH     float32
}

func rev2Capture(t *testing.T, ed *view.Editor, targetOff int) rev2AnchorState {
	t.Helper()
	_, rows := ed.PaintedRows()
	if len(rows) == 0 {
		t.Fatal("rev2Capture: no painted rows")
	}
	top, bot, vh, ok := ed.RowInView(targetOff)
	if !ok {
		t.Fatal("rev2Capture: RowInView not ok")
	}
	return rev2AnchorState{
		topLine:   ed.TopLine(),
		firstLine: rows[0].Line,
		rowTop:    top,
		rowBot:    bot,
		viewH:     vh,
	}
}

func rev2AssertStill(t *testing.T, what string, ed *view.Editor, targetOff int, before rev2AnchorState) {
	t.Helper()
	after := rev2Capture(t, ed, targetOff)
	if after.topLine != before.topLine || after.firstLine != before.firstLine ||
		math.Abs(float64(after.rowTop-before.rowTop)) > 0.01 ||
		math.Abs(float64(after.rowBot-before.rowBot)) > 0.01 {
		t.Fatalf("%s: wholly-in-view target moved text: topLine %d->%d, firstPainted %d->%d, row %.2f..%.2f -> %.2f..%.2f (viewH %.2f)",
			what, before.topLine+1, after.topLine+1, before.firstLine+1, after.firstLine+1,
			before.rowTop, before.rowBot, after.rowTop, after.rowBot, after.viewH)
	}
}

func rev2AssertCentred(t *testing.T, what string, ed *view.Editor, targetOff int) {
	t.Helper()
	top, bot, vh, ok := ed.RowInView(targetOff)
	if !ok {
		t.Fatalf("%s: RowInView not ok", what)
	}
	bandBot := float32(0)
	if _, r, ok := ed.StickyBand(); ok {
		bandBot = r.Max.Y
	}
	if top < bandBot-0.5 || bot > vh+0.5 {
		t.Fatalf("%s: target row %.2f..%.2f outside usable view %.2f..%.2f", what, top, bot, bandBot, vh)
	}
	mid := (top + bot) / 2
	wantMid := bandBot + (vh-bandBot)/2
	if math.Abs(float64(mid-wantMid)) > float64(bot-top)+1.5 {
		if ed.ScrollY() == 0 && mid < wantMid {
			return
		}
		t.Fatalf("%s: target not centred: mid=%.2f, want=%.2f (row %.2f..%.2f, band %.2f, viewH %.2f)",
			what, mid, wantMid, top, bot, bandBot, vh)
	}
}

// rev2SetupFile opens path in r (turning Wrap on for .go) and establishes unmeasured
// wrapped lines above the viewport by method: "scrollbar_click", "scrollbar_drag",
// "PutBack", or "secondView_split". Returns the active editor and a wholly-in-view target line.
func rev2SetupFile(t *testing.T, r *defRig, path string, isGo bool, method string, putBackLine int) (ed *view.Editor, targetLine int) {
	t.Helper()
	if err := r.w.Open(r.h, path, nil); err != nil {
		t.Fatal(err)
	}
	r.until(path, func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == path })
	if isGo {
		r.w.cur.ed.Wrap = true
	}
	for range 3 {
		r.frame()
	}

	switch method {
	case "scrollbar_click":
		ed = r.w.cur.ed
		body := r.w.bodyOf(paneLeft)
		lanePt := port.Point{X: body.Max.X - 10, Y: body.Min.Y + (body.Max.Y-body.Min.Y)*0.65}
		if r.w.onDivider(lanePt) || !ed.InLane(port.Point{X: lanePt.X - body.Min.X, Y: lanePt.Y - body.Min.Y}) {
			t.Fatalf("setup: scrollbar click point %v not in lane (body=%v)", lanePt, body)
		}
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: lanePt})
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: lanePt})
		r.frame()
		r.frame()
	case "scrollbar_drag":
		ed = r.w.cur.ed
		body := r.w.bodyOf(paneLeft)
		p0 := port.Point{X: body.Max.X - 10, Y: body.Min.Y + (body.Max.Y-body.Min.Y)*0.10}
		p1 := port.Point{X: body.Max.X - 10, Y: body.Min.Y + (body.Max.Y-body.Min.Y)*0.65}
		if !ed.InLane(port.Point{X: p0.X - body.Min.X, Y: p0.Y - body.Min.Y}) ||
			!ed.InLane(port.Point{X: p1.X - body.Min.X, Y: p1.Y - body.Min.Y}) {
			t.Fatalf("setup: scrollbar drag points not in lane")
		}
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: p0})
		r.frame()
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Button: port.ButtonPrimary, Pos: p1})
		r.frame()
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: p1})
		r.frame()
		r.frame()
	case "PutBack":
		ed = r.w.cur.ed
		tx := ed.TextView().Text
		ed.PutBack(tx.LineStart(putBackLine), putBackLine)
		r.frame()
		r.frame()
	case "secondView_split":
		// Put first view down at putBackLine, then split to create a fresh secondView
		// whose lines above TopLine are unmeasured.
		tx := r.w.cur.ed.TextView().Text
		r.w.cur.ed.PutBack(tx.LineStart(putBackLine), putBackLine)
		r.frame()
		if !r.w.Run(r.h, CmdTabSplit) {
			t.Fatal("setup: CmdTabSplit returned false")
		}
		r.frame()
		ed = r.w.focusedEditor()
		if ed == nil {
			t.Fatal("setup: no focused editor after split")
		}
		if isGo {
			ed.Wrap = true
		}
		r.frame()
		r.frame()
	default:
		t.Fatalf("unknown setup method %q", method)
	}

	_, rows := ed.PaintedRows()
	if len(rows) < 8 {
		t.Fatalf("setup(%s/%s): too few painted rows (%d)", path, method, len(rows))
	}
	bandBot := float32(0)
	if _, br, ok := ed.StickyBand(); ok {
		bandBot = br.Max.Y
	}
	tx := ed.TextView().Text
	for i := len(rows) / 2; i < len(rows)-1; i++ {
		ln := rows[i].Line
		top, bot, vh, ok := ed.RowInView(tx.LineStart(ln))
		if ok && top >= bandBot+0.5 && bot <= vh-0.5 {
			return ed, ln
		}
	}
	t.Fatalf("setup(%s/%s): no wholly-in-view row found (painted %d..%d)", path, method, rows[0].Line+1, rows[len(rows)-1].Line+1)
	return nil, 0
}

func rev2TypeSlot(r *defRig, s string) {
	r.surface.typ(s)
	r.surface.press(port.KeyEnter, 0)
	r.settle()
	r.frame()
	r.frame()
}

// Attacks 1 & 2: every jump kind (go to line, find next, back, forward, cmd-click
// definition, result open) into wrapped Markdown prose and wrapped Go with unmeasured
// lines above the viewport from scrollbar click, scrollbar drag, PutBack, and secondView split.
func TestZZRev2WorkspaceJumpsWrappedUnmeasured(t *testing.T) {
	mdSrc := rev2MarkdownDoc()
	goSrc, lnF, lnT, _ := rev2GoDoc()

	files := []struct {
		name        string
		path        string
		isGo        bool
		putBackLine int
		outLine     int // 0-based, in the unmeasured wrapped region above
		outCol      int // 1-based start of an identifier on outLine
		outToken    string
	}{
		{"markdown_prose", "docs/guide.md", false, 190, 59, 1, "FIND_OUT_MD"},
		{"go_wrapped", "long.go", true, lnT + 5, lnF + 41, 2, "FIND_OUT_GO"},
	}
	methods := []string{"scrollbar_click", "scrollbar_drag", "PutBack", "secondView_split"}

	newRig := func(t *testing.T) *defRig {
		fs := resultFiles()
		fs["a.go"] = defSrc + strings.Repeat("// pad\n", 10)
		fs["docs/guide.md"] = mdSrc
		fs["long.go"] = goSrc
		return newDefRigOf(t, fs)
	}

	for _, f := range files {
		for _, m := range methods {
			prefix := f.name + "/" + m

			t.Run(prefix+"/goto_line", func(t *testing.T) {
				r := newRig(t)
				ed, inLine := rev2SetupFile(t, r, f.path, f.isGo, m, f.putBackLine)
				tx := ed.TextView().Text
				inOff := tx.LineStart(inLine)

				// Target wholly in view: must NOT scroll.
				before := rev2Capture(t, ed, inOff)
				if !r.w.Run(r.h, CmdGoToLine) {
					t.Fatal("CmdGoToLine failed")
				}
				r.frame()
				rev2TypeSlot(r, fmt.Sprintf("%d", inLine+1))
				rev2AssertStill(t, "goto_line in-view", ed, inOff, before)

				// Target out of view (into unmeasured wrapped lines above): lands in middle.
				outOff := tx.LineStart(f.outLine)
				if !r.w.Run(r.h, CmdGoToLine) {
					t.Fatal("CmdGoToLine(out) failed")
				}
				r.frame()
				rev2TypeSlot(r, fmt.Sprintf("%d", f.outLine+1))
				rev2AssertCentred(t, "goto_line out-of-view", ed, outOff)
			})

			t.Run(prefix+"/find_next", func(t *testing.T) {
				r := newRig(t)
				ed, inLine := rev2SetupFile(t, r, f.path, f.isGo, m, f.putBackLine)
				tx := ed.TextView().Text
				inOff := tx.LineStart(inLine)
				_, rows := ed.PaintedRows()
				ed.SelectRange(r.h, tx.LineStart(rows[1].Line), tx.LineStart(rows[1].Line))
				r.frame()

				inToken := fmt.Sprintf("TOKEN_%d", inLine+1)
				if f.isGo {
					inToken = fmt.Sprintf("TOKEN_%d", inLine)
				}
				lineStr := tx.Slice(tx.LineStart(inLine), tx.LineEnd(inLine)).String()
				if !strings.Contains(lineStr, inToken) {
					t.Fatalf("setup: line %d (%q) missing %q", inLine+1, lineStr, inToken)
				}

				before := rev2Capture(t, ed, inOff)
				if !r.w.Run(r.h, CmdFind) {
					t.Fatal("CmdFind failed")
				}
				r.frame()
				rev2TypeSlot(r, inToken)
				r.w.Run(r.h, CmdFindNext)
				r.frame()
				r.frame()
				rev2AssertStill(t, "find_next in-view", ed, inOff, before)

				if !r.w.Run(r.h, CmdFind) {
					t.Fatal("CmdFind(out) failed")
				}
				r.frame()
				rev2TypeSlot(r, f.outToken)
				r.w.Run(r.h, CmdFindNext)
				r.frame()
				r.frame()
				outOff := tx.LineStart(f.outLine)
				rev2AssertCentred(t, "find_next out-of-view", ed, outOff)
			})

			t.Run(prefix+"/back", func(t *testing.T) {
				r := newRig(t)
				ed, inLine := rev2SetupFile(t, r, f.path, f.isGo, m, f.putBackLine)
				tx := ed.TextView().Text
				inOff := tx.LineStart(inLine)
				ed.SelectRange(r.h, inOff, inOff)
				r.frame()
				before := rev2Capture(t, ed, inOff)

				// Jump away to a.go via QuickOpen/result-enter or nav leave so f.path@inOff
				// is recorded on nav.back WITHOUT measuring lines above in f.path.
				r.w.leave()
				if err := r.w.Open(r.h, "a.go", nil); err != nil {
					t.Fatal(err)
				}
				r.until("a.go", func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == "a.go" })
				r.frame()

				// Back returns to f.path@inOff (wholly in view, lines above still unmeasured).
				if !r.w.Run(r.h, CmdNavBack) {
					t.Fatal("CmdNavBack failed")
				}
				r.frame()
				r.frame()
				if r.w.focusedEditor() != ed {
					t.Fatalf("back in-view: focused editor mismatch (path=%q)", r.w.Summary().File)
				}
				rev2AssertStill(t, "back in-view", ed, inOff, before)

				// Out-of-view back: record outOff on nav.back, move viewport away via PutBack,
				// then Back must land outOff in the middle.
				outOff := tx.LineStart(f.outLine)
				ed.SelectRange(r.h, outOff, outOff)
				r.frame()
				r.w.leave()
				if err := r.w.Open(r.h, "a.go", nil); err != nil {
					t.Fatal(err)
				}
				r.until("a.go2", func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == "a.go" })
				ed.PutBack(tx.LineStart(f.putBackLine), f.putBackLine)
				if !r.w.Run(r.h, CmdNavBack) {
					t.Fatal("CmdNavBack(out) failed")
				}
				r.frame()
				r.frame()
				rev2AssertCentred(t, "back out-of-view", ed, outOff)
			})

			t.Run(prefix+"/forward", func(t *testing.T) {
				r := newRig(t)
				// Start on a.go (already open by newDefRigOf), then open f.path so a.go is on nav.back.
				ed, inLine := rev2SetupFile(t, r, f.path, f.isGo, m, f.putBackLine)
				tx := ed.TextView().Text
				inOff := tx.LineStart(inLine)
				ed.SelectRange(r.h, inOff, inOff)
				r.frame()
				before := rev2Capture(t, ed, inOff)

				// Back goes to a.go and pushes f.path@inOff onto nav.fwd (lines above f.path still unmeasured).
				if !r.w.Run(r.h, CmdNavBack) {
					t.Fatal("setup: CmdNavBack to a.go failed")
				}
				r.frame()
				r.frame()

				// Forward returns to f.path@inOff: must NOT move text.
				if !r.w.Run(r.h, CmdNavForward) {
					t.Fatal("CmdNavForward failed")
				}
				r.frame()
				r.frame()
				rev2AssertStill(t, "forward in-view", ed, inOff, before)

				// Out-of-view forward: push outLine onto nav.fwd, move viewport away, Forward lands in middle.
				outOff := tx.LineStart(f.outLine)
				ed.SelectRange(r.h, outOff, outOff)
				r.frame()
				if !r.w.Run(r.h, CmdNavBack) {
					t.Fatal("setup: CmdNavBack(2) failed")
				}
				r.frame()
				ed.PutBack(tx.LineStart(f.putBackLine), f.putBackLine)
				if !r.w.Run(r.h, CmdNavForward) {
					t.Fatal("CmdNavForward(out) failed")
				}
				r.frame()
				r.frame()
				rev2AssertCentred(t, "forward out-of-view", ed, outOff)
			})

			t.Run(prefix+"/cmd_click_def", func(t *testing.T) {
				r := newRig(t)
				ed, inLine := rev2SetupFile(t, r, f.path, f.isGo, m, f.putBackLine)
				tx := ed.TextView().Text
				inOff := tx.LineStart(inLine)
				before := rev2Capture(t, ed, inOff)

				// Switch to a.go on the same side as ed (without disturbing ed's scroll/unmeasured lines)
				// and cmd-click Helper, answering with a definition in f.path at inLine.
				// Note: for secondView_split, a.go is already on paneLeft; open a.go in the focused side
				// or cmd-click from a.go on paneLeft when f.path is on paneLeft!
				if m == "secondView_split" {
					// On secondView_split, paneRight has our fresh secondView of f.path.
					// If we switch to a.go on paneRight and cmd-click, definition lands back in paneRight's view of f.path!
					if err := r.w.Open(r.h, "a.go", nil); err != nil {
						t.Fatal(err)
					}
					r.until("a.go", func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == "a.go" })
					r.frame()
				} else {
					if err := r.w.Open(r.h, "a.go", nil); err != nil {
						t.Fatal(err)
					}
					r.until("a.go", func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == "a.go" })
					r.frame()
				}

				a := r.click("Helper")
				a.answer <- wire.LookupResult{Groups: []wire.HitGroup{{
					Hits: []wire.LookupHit{{Path: f.path, Line: inLine + 1, Col: f.outCol}},
				}}}
				r.settle()
				for range 3 {
					r.frame()
				}
				gotEd := r.w.focusedEditor()
				if gotEd == nil {
					t.Fatal("cmd_click_def: no focused editor")
				}
				// Verify the editor that received the jump (for secondView_split, check if it landed on ed).
				if gotEd == ed {
					rev2AssertStill(t, "cmd_click_def in-view", ed, inOff, before)
				} else {
					// Landed on the other side's view of f.path — check its target is in view and didn't scroll if already in view.
					top, bot, vh, ok := gotEd.RowInView(inOff)
					if !ok || top < 0 || bot > vh {
						t.Fatalf("cmd_click_def in-view (split): target row %.2f..%.2f not in view %.2f", top, bot, vh)
					}
				}

				// Out-of-view cmd-click definition into f.path at f.outLine: lands in middle.
				if err := r.w.Open(r.h, "a.go", nil); err != nil {
					t.Fatal(err)
				}
				r.until("a.go_out", func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == "a.go" })
				r.frame()
				a2 := r.click("Other")
				a2.answer <- wire.LookupResult{Groups: []wire.HitGroup{{
					Hits: []wire.LookupHit{{Path: f.path, Line: f.outLine + 1, Col: f.outCol}},
				}}}
				r.settle()
				for range 3 {
					r.frame()
				}
				gotEd2 := r.w.focusedEditor()
				outOff := gotEd2.TextView().Text.LineStart(f.outLine)
				rev2AssertCentred(t, "cmd_click_def out-of-view", gotEd2, outOff)
			})

			t.Run(prefix+"/result_open", func(t *testing.T) {
				for _, how := range []string{"enter", "double_click"} {
					t.Run(how, func(t *testing.T) {
						r := newRig(t)
						ed, inLine := rev2SetupFile(t, r, f.path, f.isGo, m, f.putBackLine)
						tx := ed.TextView().Text
						inOff := tx.LineStart(inLine)
						before := rev2Capture(t, ed, inOff)

						openHit := func(line1 int) {
							r.showHits(refLine("a.go", 3), refLine(f.path, line1))
							id := mbID(t, r, "file|"+f.path)
							if how == "enter" {
								if !r.w.mbEnter(r.h, r.w.listResults(), id) {
									t.Fatal("mbEnter failed")
								}
							} else {
								p := mbHeadPoint(t, r, id)
								for _, n := range []int{1, 2} {
									r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: n})
									r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
								}
							}
							r.settle()
							for range 3 {
								r.frame()
							}
						}

						// In-view result open: must NOT move text.
						openHit(inLine + 1)
						if m != "secondView_split" {
							rev2AssertStill(t, "result_open("+how+") in-view", ed, inOff, before)
						} else {
							// After showHits, results tab opened on paneRight; check focused file editor.
							fe := r.w.focusedEditor()
							if fe == ed {
								rev2AssertStill(t, "result_open("+how+") in-view split", ed, inOff, before)
							} else {
								top, bot, vh, ok := fe.RowInView(inOff)
								if !ok || top < 0 || bot > vh {
									t.Fatalf("result_open(%s) in-view split: row %.2f..%.2f not in view %.2f", how, top, bot, vh)
								}
							}
						}

						// Out-of-view result open: lands in middle.
						openHit(f.outLine + 1)
						fe := r.w.focusedEditor()
						outOff := fe.TextView().Text.LineStart(f.outLine)
						rev2AssertCentred(t, "result_open("+how+") out-of-view", fe, outOff)
					})
				}
			})
		}
	}
}

// Same-file cmd-click in wrapped Go with unmeasured wrapped lines above the viewport
// (both wholly in view -> still, and out of view -> centred).
func TestZZRev2SameFileCmdClickGoWrappedUnmeasured(t *testing.T) {
	goSrc, lnF, lnT, lnM := rev2GoDoc()
	fs := resultFiles()
	fs["long.go"] = goSrc
	r := newDefRigOf(t, fs)

	ed, inLine := rev2SetupFile(t, r, "long.go", true, "PutBack", lnM+5)
	tx := ed.TextView().Text
	// Pick a call token visible on screen (CallTarget on inLine) and jump to another line wholly in view.
	targetInLine := inLine + 2
	targetInOff := tx.LineStart(targetInLine)
	top, bot, vh, ok := ed.RowInView(targetInOff)
	if !ok || top < 0 || bot > vh {
		t.Fatalf("setup: targetInLine %d not in view (%.2f..%.2f of %.2f)", targetInLine+1, top, bot, vh)
	}
	before := rev2Capture(t, ed, targetInOff)

	// Cmd-click CallTarget on inLine (compute its screen point without moving scroll).
	lineStr := tx.Slice(tx.LineStart(inLine), tx.LineEnd(inLine)).String()
	idx := strings.Index(lineStr, "CallTarget")
	if idx < 0 {
		t.Fatalf("setup: CallTarget not on line %d (%q)", inLine+1, lineStr)
	}
	cx, cy, ok := ed.CharInView(tx.LineStart(inLine) + idx + 2)
	if !ok {
		t.Fatal("setup: CharInView failed")
	}
	pt := port.Point{X: r.w.fileRect().Min.X + cx + 1, Y: r.w.fileRect().Min.Y + cy + ed.LineHeight()/2}
	r.press(pt, port.ModCmd)
	r.frame()
	asked := r.ask() // waits: the lookup asks from its own goroutine
	asked.answer <- wire.LookupResult{Groups: []wire.HitGroup{{
		Hits: []wire.LookupHit{{Path: "long.go", Line: targetInLine + 1, Col: 2}},
	}}}
	r.settle()
	for range 3 {
		r.frame()
	}
	rev2AssertStill(t, "same-file cmd-click in-view", ed, targetInOff, before)

	// Now same-file cmd-click to an out-of-view definition in func F (unmeasured wrapped lines above).
	cx2, cy2, _ := ed.CharInView(tx.LineStart(inLine) + idx + 2)
	pt2 := port.Point{X: r.w.fileRect().Min.X + cx2 + 1, Y: r.w.fileRect().Min.Y + cy2 + ed.LineHeight()/2}
	r.press(pt2, port.ModCmd)
	r.frame()
	asked2 := r.ask() // waits: the lookup asks from its own goroutine
	outLine := lnF + 41
	asked2.answer <- wire.LookupResult{Groups: []wire.HitGroup{{
		Hits: []wire.LookupHit{{Path: "long.go", Line: outLine + 1, Col: 2}},
	}}}
	r.settle()
	for range 3 {
		r.frame()
	}
	_ = lnT
	rev2AssertCentred(t, "same-file cmd-click out-of-view", ed, tx.LineStart(outLine))
}

// Same-file cmd-click directly inside a fresh secondView (CmdTabSplit) of a wrapped Go file
// whose lines above TopLine are unmeasured, plus result-open into a surviving secondView.
func TestZZRev2SecondViewDirectCmdClickAndResultOpen(t *testing.T) {
	goSrc, lnF, _, lnM := rev2GoDoc()

	t.Run("same_file_cmd_click_in_secondView", func(t *testing.T) {
		fs := resultFiles()
		fs["long.go"] = goSrc
		r := newDefRigOf(t, fs)

		ed, inLine := rev2SetupFile(t, r, "long.go", true, "secondView_split", lnM+5)
		tx := ed.TextView().Text
		targetInLine := inLine + 2
		targetInOff := tx.LineStart(targetInLine)
		before := rev2Capture(t, ed, targetInOff)

		lineStr := tx.Slice(tx.LineStart(inLine), tx.LineEnd(inLine)).String()
		idx := strings.Index(lineStr, "CallTarget")
		if idx < 0 {
			t.Fatalf("setup: CallTarget not on line %d (%q)", inLine+1, lineStr)
		}
		cx, cy, ok := ed.CharInView(tx.LineStart(inLine) + idx + 2)
		if !ok {
			t.Fatal("setup: CharInView failed")
		}
		body := r.w.bodyOf(r.w.kside)
		pt := port.Point{X: body.Min.X + cx + 1, Y: body.Min.Y + cy + ed.LineHeight()/2}
		r.press(pt, port.ModCmd)
		r.frame()
		asked := r.ask() // waits: the lookup asks from its own goroutine
		asked.answer <- wire.LookupResult{Groups: []wire.HitGroup{{
			Hits: []wire.LookupHit{{Path: "long.go", Line: targetInLine + 1, Col: 2}},
		}}}
		r.settle()
		for range 3 {
			r.frame()
		}
		if r.w.focusedEditor() != ed {
			t.Fatal("same-file cmd-click in secondView did not stay on secondView")
		}
		rev2AssertStill(t, "secondView same-file cmd-click in-view", ed, targetInOff, before)

		// Out-of-view definition into unmeasured func F above: lands in middle.
		cx2, cy2, _ := ed.CharInView(tx.LineStart(inLine) + idx + 2)
		pt2 := port.Point{X: body.Min.X + cx2 + 1, Y: body.Min.Y + cy2 + ed.LineHeight()/2}
		r.press(pt2, port.ModCmd)
		r.frame()
		asked2 := r.ask() // waits: the lookup asks from its own goroutine
		outLine := lnF + 41
		asked2.answer <- wire.LookupResult{Groups: []wire.HitGroup{{
			Hits: []wire.LookupHit{{Path: "long.go", Line: outLine + 1, Col: 2}},
		}}}
		r.settle()
		for range 3 {
			r.frame()
		}
		rev2AssertCentred(t, "secondView same-file cmd-click out-of-view", ed, tx.LineStart(outLine))
	})

	t.Run("result_open_into_surviving_secondView", func(t *testing.T) {
		fs := resultFiles()
		fs["docs/guide.md"] = rev2MarkdownDoc()
		r := newDefRigOf(t, fs)

		// Open docs/guide.md on paneLeft, PutBack down, split to paneRight (fresh secondView),
		// then close paneLeft's view so the fresh secondView is the sole tab of docs/guide.md.
		ed, inLine := rev2SetupFile(t, r, "docs/guide.md", false, "secondView_split", 190)
		// Close view on paneLeft so secondView survives as the only view of docs/guide.md.
		r.w.focusSide(r.h, paneLeft)
		r.frame()
		if !r.w.Run(r.h, CmdTabClose) {
			t.Fatal("setup: CmdTabClose on paneLeft failed")
		}
		r.w.focusSide(r.h, paneRight)
		r.frame()
		r.frame()
		if r.w.focusedEditor() != ed {
			t.Fatal("setup: surviving editor is not the secondView")
		}
		tx := ed.TextView().Text
		inOff := tx.LineStart(inLine)
		before := rev2Capture(t, ed, inOff)

		r.showHits(refLine("a.go", 3), refLine("docs/guide.md", inLine+1))
		id := mbID(t, r, "file|docs/guide.md")
		if !r.w.mbEnter(r.h, r.w.listResults(), id) {
			t.Fatal("mbEnter failed")
		}
		r.settle()
		for range 3 {
			r.frame()
		}
		if r.w.focusedEditor() != ed {
			t.Fatal("result open did not focus the surviving secondView")
		}
		rev2AssertStill(t, "result_open into surviving secondView in-view", ed, inOff, before)
	})
}
