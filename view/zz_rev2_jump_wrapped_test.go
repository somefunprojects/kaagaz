package view

import (
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// rev2CountingShaper counts ShapeLine calls, shaped bytes, and FontMetrics calls.
type rev2CountingShaper struct {
	fakeShaper
	calls   *int
	bytes   *int
	metrics *int
}

func (s rev2CountingShaper) FontMetrics(f port.FontSpec) port.Metrics {
	if s.metrics != nil {
		*s.metrics++
	}
	return s.fakeShaper.FontMetrics(f)
}

func (s rev2CountingShaper) ShapeLine(str string, runs []port.FontRun) *port.ShapedLine {
	if s.calls != nil {
		*s.calls++
	}
	if s.bytes != nil {
		*s.bytes += len(str)
	}
	return s.fakeShaper.ShapeLine(str, runs)
}

// rev2HookShaper invokes onShape (if non-nil) before shaping a line.
type rev2HookShaper struct {
	fakeShaper
	onShape func(string)
}

func (s rev2HookShaper) ShapeLine(str string, runs []port.FontRun) *port.ShapedLine {
	if s.onShape != nil {
		s.onShape(str)
	}
	return s.fakeShaper.ShapeLine(str, runs)
}

func rev2FrameWith(t *testing.T, ed *Editor, h port.Host, w, ht float32, sh port.Shaper) *recCanvas {
	t.Helper()
	c := &recCanvas{}
	ed.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: w, Y: ht}, Scale: 2}, c, sh)
	if c.depth != 0 {
		t.Fatalf("unbalanced canvas stack: %d", c.depth)
	}
	if ed.unsettled != 0 {
		t.Fatalf("unsettled=%d", ed.unsettled)
	}
	return c
}

// rev2WrappedMarkdown builds a Markdown prose file with many multi-row paragraphs above
// and short lines below so unmeasured lines above cause a large vertical shift when laid out.
func rev2WrappedMarkdown(n int) string {
	var b strings.Builder
	b.WriteString("# Guide\n\n")
	for i := 3; i <= n; i++ {
		if i < 180 {
			fmt.Fprintf(&b, "Paragraph %d: %s end%d.\n", i, strings.Repeat("ordinary prose words ", 40), i)
		} else {
			fmt.Fprintf(&b, "Short line %d in view.\n", i)
		}
	}
	return b.String()
}

// rev2WrappedGo builds a valid Go file (< 48 KB so sync godecl parses synchronously
// unless godecl.SyncBytes is lowered) with long wrapped lines in func F above type T,
// a long doc comment immediately above type T, and short lines in type T and func M.
func rev2WrappedGo() (src string, lnF, lnT, lnM int) {
	var b strings.Builder
	b.WriteString("package p\n\nimport \"fmt\"\n\n")
	lnF = 4
	b.WriteString("func F(a int) {\n")
	for i := range 90 {
		fmt.Fprintf(&b, "\tfmt.Println(%d, %q)\n", i, strings.Repeat("wrapped go argument text ", 12))
	}
	b.WriteString("}\n\n")
	b.WriteString("// Tdoc: " + strings.Repeat("long wrapped doc comment for type T ", 10) + "\n")
	lnT = lnF + 1 + 90 + 3
	b.WriteString("type T struct {\n")
	for i := range 60 {
		fmt.Fprintf(&b, "\tField%d int\n", i)
	}
	b.WriteString("}\n\n")
	lnM = lnT + 1 + 60 + 2
	b.WriteString("func (t *T) M() {\n")
	for i := range 60 {
		fmt.Fprintf(&b, "\tfmt.Println(t.Field%d)\n", i)
	}
	b.WriteString("}\n")
	return b.String(), lnF, lnT, lnM
}

// rev2WantStill asserts the visible text did not move: anchorOff, anchor.dy, TopLine,
// and target's RowInView (top, bot) are identical before and after.
func rev2WantStill(t *testing.T, what string, ed *Editor, targetOff int, aOff int, aDy float32, topLine int, rTop, rBot float32) {
	t.Helper()
	gotTop, gotBot, _, ok := ed.RowInView(targetOff)
	if !ok {
		t.Fatalf("%s: no frame after jump", what)
	}
	if ed.anchorOff != aOff || ed.anchor.dy != aDy || ed.TopLine() != topLine || gotTop != rTop || gotBot != rBot {
		t.Fatalf("%s: target wholly in view moved text: anchorOff %d->%d, dy %.2f->%.2f, topLine %d->%d, row %.2f..%.2f -> %.2f..%.2f",
			what, aOff, ed.anchorOff, aDy, ed.anchor.dy, topLine, ed.TopLine(), rTop, rBot, gotTop, gotBot)
	}
}

// rev2WantCentred asserts the target row is wholly in the usable view (below any sticky band)
// and centred (unless clamped at file top).
func rev2WantCentred(t *testing.T, what string, ed *Editor, off int) {
	t.Helper()
	top, bot, H, ok := ed.RowInView(off)
	if !ok {
		t.Fatalf("%s: no frame", what)
	}
	bandBot := ed.bandBottom()
	if top < bandBot-0.5 || bot > H+0.5 {
		t.Fatalf("%s: target row %.2f..%.2f outside usable view %.2f..%.2f", what, top, bot, bandBot, H)
	}
	mid := (top + bot) / 2
	wantMid := bandBot + (H-bandBot)/2
	if d := math.Abs(float64(mid - wantMid)); d > float64(bot-top)/2+1.0 {
		if ed.ScrollY() == 0 && mid < wantMid {
			return
		}
		t.Fatalf("%s: target middle %.2f, usable view middle %.2f (band %.2f, H %.2f, row %.2f..%.2f)",
			what, mid, wantMid, bandBot, H, top, bot)
	}
}

// Attack 4 & 6 (BIG): In a Go file with a pending async godecl parse, Editor.jumpTo
// calls usableView(false, moving) BEFORE jumpSpan — getting (y=S+res, H=V-res, res=lineH)
// because the parse is not yet known — and then calls y, _, _ = usableView(false, moving)
// AFTER jumpSpan, discarding the updated H and res!
//
// When the async godecl parse finishes during jumpSpan on a scroll position that has NO
// sticky band (e.g. a declaration's own first line, or a blank line between decls),
// the second usableView returns (y=S, H=V, res=0), so jumpTo now holds y=S, H=V-lineH,
// res=lineH. The bottom row [S+V-lineH, S+V) is wholly in view under BOTH states
// (before parse: [S+lineH, S+V); after parse: [S, S+V)), yet bot > y+H = S+V-lineH,
// so JumpScroll treats it as off-screen and scrolls the viewport by ~half a screen!
//
// This affects BOTH wrapped (Attack 4) and unwrapped (Attack 6) Go files.
func TestZZRev2JumpAsyncParseLandingMidJumpScrollsInViewBottomRow(t *testing.T) {
	for _, tc := range []struct {
		name string
		wrap bool
		jump bool // true: Editor.Jump; false: Editor.RevealOffset
	}{
		{"wrapped_Jump", true, true},
		{"unwrapped_Jump", false, true},
		{"unwrapped_RevealOffset", false, false},
	} {
		wrap := tc.wrap
		t.Run(tc.name, func(t *testing.T) {
			origSync := godecl.SyncBytes
			t.Cleanup(func() { godecl.SyncBytes = origSync })
			godecl.SyncBytes = 64

			src, _, lnT, _ := rev2WrappedGo()
			x := newHarness(t, src)
			x.doc.Path = "p.go"
			x.ed.Sticky = true
			x.ed.Wrap = wrap

			wake := make(chan struct{}, 8)
			x.ed.SetWake(func() {
				select {
				case wake <- struct{}{}:
				default:
				}
			})

			w := float32(360) + laneZone(&x.ed.Theme)
			ht := float32(440) // viewH = 440 - statusH (~416 px, non-integer multiple of lineH=21)
			baseSh := fakeShaper{W: testCW}

			rev2FrameWith(t, x.ed, x.host, w, ht, baseSh)

			// Put type T's header line (lnT) at the top of the viewport via PutBack
			// (no sticky band once parsed; when wrap=true, lines above lnT are unmeasured).
			x.ed.PutBack(x.ed.text.LineStart(lnT), lnT)
			rev2FrameWith(t, x.ed, x.host, w, ht, baseSh)

			// Wait for initial parse to settle so we can verify setup cleanly.
			for deadline := time.Now().Add(3 * time.Second); !x.doc.decls.Ready(uint64(x.ed.rev)); {
				if time.Now().After(deadline) {
					t.Fatal("setup: initial godecl parse did not land")
				}
				select {
				case <-wake:
				case <-time.After(5 * time.Millisecond):
				}
			}
			rev2FrameWith(t, x.ed, x.host, w, ht, baseSh)
			if x.ed.band.ok {
				t.Fatalf("setup: expected no sticky band at lnT=%d, got band line %d", lnT, x.ed.band.line)
			}

			// Find the bottom-most row that is wholly in view.
			var targetLine int = -1
			var targetOff int
			for ln := lnT; ln < x.ed.text.LineCount(); ln++ {
				off := x.ed.text.LineStart(ln) + 2 // mid-line so unwrapped flatX shapes the line
				top, bot, vh, ok := x.ed.RowInView(off)
				if !ok {
					t.Fatal("setup: RowInView not ok")
				}
				if top >= 0 && bot <= vh {
					targetLine = ln
					targetOff = off
				} else if bot > vh {
					break
				}
			}
			if targetLine <= lnT+3 {
				t.Fatalf("setup: bad bottom target line %d (lnT=%d)", targetLine, lnT)
			}
			rTop, rBot, vh, _ := x.ed.RowInView(targetOff)
			if vh-rBot >= x.ed.lineH {
				t.Fatalf("setup: target line %d (%.2f..%.2f of %.2f) is not on the bottom row (lineH=%.2f)",
					targetLine, rTop, rBot, vh, x.ed.lineH)
			}

			// Record pre-jump position BEFORE AgentReplace so RowInView does not
			// pre-shape and cache the edited target line before jumpSpan runs.
			aOffBefore, aDyBefore, topLineBefore := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
			rTopBefore, rBotBefore := rTop, rBot

			// Trigger a new revision whose godecl parse is pending.
			// For wrapped: edit end of targetLine; measureUp crosses into Tdoc above lnT.
			// For unwrapped_Jump: edit targetLine-1 and jump to [targetLine-1, targetLine]
			//   so settle's caretPos(head=targetLine) doesn't cache targetLine-1, and jumpSpan's
			//   caretPos(from=targetLine-1) calls ShapeLine during jumpSpan.
			// For unwrapped_RevealOffset: edit targetLine; RevealOffset runs after settle's caretPos(head=lnT).
			editLine := targetLine
			if !wrap && tc.jump {
				editLine = targetLine - 1
			}
			le := x.ed.text.LineEnd(editLine)
			if _, err := x.ed.AgentReplace(le, le, " // note"); err != nil {
				t.Fatal(err)
			}
			// Drain stale wakes.
			for len(wake) > 0 {
				<-wake
			}

			// Sync the editor to the new revision without triggering godecl yet.
			x.ed.sync()
			if x.doc.decls.Ready(uint64(x.ed.rev)) {
				t.Fatal("setup: parse already ready before jump")
			}
			// Recompute targetOff after AgentReplace (editing targetLine-1 shifted targetLine's byte offset).
			targetOff = x.ed.text.LineStart(targetLine) + 2

			// Arm the shaper hook: on the first ShapeLine call AFTER the async parse
			// was kicked off by jumpTo's first usableView call, wait deterministically
			// for that parse to finish before returning from jumpSpan.
			var waited atomic.Bool
			hookSh := rev2HookShaper{
				fakeShaper: baseSh,
				onShape: func(s string) {
					if waited.Load() {
						return
					}
					if wrap {
						// measureUp in jumpSpan crosses lnT into the unmeasured doc comment above lnT.
						if !strings.Contains(s, "Tdoc") {
							return
						}
					} else {
						if !strings.Contains(s, "// note") {
							return
						}
					}
					waited.Store(true)
					deadline := time.Now().Add(3 * time.Second)
					for !x.doc.decls.Ready(uint64(x.ed.rev)) && time.Now().Before(deadline) {
						select {
						case <-wake:
						case <-time.After(2 * time.Millisecond):
						}
					}
				},
			}

			switch {
			case wrap:
				x.ed.Jump(x.host, targetOff, targetOff)
			case tc.jump:
				fromOff := x.ed.text.LineStart(targetLine-1) + 2
				x.ed.Jump(x.host, fromOff, targetOff)
			default:
				x.ed.RevealOffset(x.host, targetOff)
			}
			rev2FrameWith(t, x.ed, x.host, w, ht, hookSh)

			if !waited.Load() {
				t.Fatalf("setup: shaper hook did not fire during jumpSpan (%s)", tc.name)
			}
			if !x.doc.decls.Ready(uint64(x.ed.rev)) {
				t.Fatal("setup: godecl parse did not complete during jumpSpan")
			}

			rev2WantStill(t, "async godecl parse landing mid-jumpTo on bottom row ("+tc.name+")",
				x.ed, targetOff, aOffBefore, aDyBefore, topLineBefore, rTopBefore, rBotBefore)
		})
	}
}

// Baseline proof that editor's jumpTo (before this branch's added line) did NOT scroll
// on the exact same unwrapped async-parse-mid-jump scenario.
func TestZZRev2JumpAsyncParseMidJumpUnwrappedWasStillOnEditor(t *testing.T) {
	origSync := godecl.SyncBytes
	t.Cleanup(func() { godecl.SyncBytes = origSync })
	godecl.SyncBytes = 64

	src, _, lnT, _ := rev2WrappedGo()
	x := newHarness(t, src)
	x.doc.Path = "p.go"
	x.ed.Sticky = true
	x.ed.Wrap = false

	wake := make(chan struct{}, 8)
	x.ed.SetWake(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})

	w := float32(360) + laneZone(&x.ed.Theme)
	ht := float32(440)
	baseSh := fakeShaper{W: testCW}
	rev2FrameWith(t, x.ed, x.host, w, ht, baseSh)
	x.ed.PutBack(x.ed.text.LineStart(lnT), lnT)
	rev2FrameWith(t, x.ed, x.host, w, ht, baseSh)
	for deadline := time.Now().Add(3 * time.Second); !x.doc.decls.Ready(uint64(x.ed.rev)); {
		if time.Now().After(deadline) {
			t.Fatal("setup: initial godecl parse did not land")
		}
		select {
		case <-wake:
		case <-time.After(5 * time.Millisecond):
		}
	}
	rev2FrameWith(t, x.ed, x.host, w, ht, baseSh)

	var targetLine int = -1
	var targetOff int
	for ln := lnT; ln < x.ed.text.LineCount(); ln++ {
		off := x.ed.text.LineStart(ln) + 2
		top, bot, vh, _ := x.ed.RowInView(off)
		if top >= 0 && bot <= vh {
			targetLine, targetOff = ln, off
		} else if bot > vh {
			break
		}
	}
	aOffBefore, aDyBefore, topLineBefore := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
	rTopBefore, rBotBefore, _, _ := x.ed.RowInView(targetOff)

	le := x.ed.text.LineEnd(targetLine - 1)
	if _, err := x.ed.AgentReplace(le, le, " // note"); err != nil {
		t.Fatal(err)
	}
	for len(wake) > 0 {
		<-wake
	}
	x.ed.sync()
	targetOff = x.ed.text.LineStart(targetLine) + 2
	fromOff := x.ed.text.LineStart(targetLine-1) + 2

	var waited atomic.Bool
	x.ed.shaper = rev2HookShaper{
		fakeShaper: baseSh,
		onShape: func(s string) {
			if waited.Load() || !strings.Contains(s, "// note") {
				return
			}
			waited.Store(true)
			deadline := time.Now().Add(3 * time.Second)
			for !x.doc.decls.Ready(uint64(x.ed.rev)) && time.Now().Before(deadline) {
				select {
				case <-wake:
				case <-time.After(2 * time.Millisecond):
				}
			}
		},
	}
	x.ed.setSel(0, selection.Range{Anchor: fromOff, Head: targetOff})
	editorJumpToRef(x.ed, fromOff, targetOff)
	if !waited.Load() || !x.doc.decls.Ready(uint64(x.ed.rev)) {
		t.Fatal("setup: hook did not wait for parse")
	}
	rev2WantStill(t, "editor baseline unwrapped async parse mid-jump",
		x.ed, targetOff, aOffBefore, aDyBefore, topLineBefore, rTopBefore, rBotBefore)
}

// Attack 2 & 4 (synchronous sticky band + ways lines above are unmeasured):
// Tests Go (Sticky + Wrap) and Markdown (Prose + Wrap) with unmeasured lines above from:
// scrollbar click, scrollbar thumb drag, PutBack, and wrap-width change.
func TestZZRev2JumpWrappedUnmeasuredWays(t *testing.T) {
	type setupKind struct {
		name string
		prep func(t *testing.T, ed *Editor, h port.Host, w, ht float32, wantLine int)
	}
	setups := []setupKind{
		{
			name: "PutBack",
			prep: func(t *testing.T, ed *Editor, h port.Host, w, ht float32, wantLine int) {
				ed.PutBack(ed.text.LineStart(wantLine), wantLine)
				rev2FrameWith(t, ed, h, w, ht, fakeShaper{W: testCW})
			},
		},
		{
			name: "scrollbar_click",
			prep: func(t *testing.T, ed *Editor, h port.Host, w, ht float32, _ int) {
				// Click in the scrollbar lane at ~76% down to jump past unmeasured lines.
				pt := port.Point{X: w - 6, Y: ed.viewH() * 0.76}
				if !ed.InLane(pt) {
					t.Fatalf("setup: %v not in scrollbar lane", pt)
				}
				ed.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: pt})
				ed.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
				rev2FrameWith(t, ed, h, w, ht, fakeShaper{W: testCW})
				rev2FrameWith(t, ed, h, w, ht, fakeShaper{W: testCW})
			},
		},
		{
			name: "scrollbar_drag",
			prep: func(t *testing.T, ed *Editor, h port.Host, w, ht float32, _ int) {
				p0 := port.Point{X: w - 6, Y: ed.viewH() * 0.10}
				p1 := port.Point{X: w - 6, Y: ed.viewH() * 0.76}
				if !ed.InLane(p0) || !ed.InLane(p1) {
					t.Fatalf("setup: drag points not in lane")
				}
				ed.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: p0})
				rev2FrameWith(t, ed, h, w, ht, fakeShaper{W: testCW})
				ed.Event(h, port.PointerEvent{Kind: port.PointerDrag, Button: port.ButtonPrimary, Pos: p1})
				rev2FrameWith(t, ed, h, w, ht, fakeShaper{W: testCW})
				ed.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: p1})
				rev2FrameWith(t, ed, h, w, ht, fakeShaper{W: testCW})
			},
		},
		{
			name: "wrap_width_change",
			prep: func(t *testing.T, ed *Editor, h port.Host, w, ht float32, wantLine int) {
				// Paint at a very wide width first, PutBack down, then narrow so lines above have stale 1-row counts.
				rev2FrameWith(t, ed, h, 4000, ht, fakeShaper{W: testCW})
				ed.PutBack(ed.text.LineStart(wantLine), wantLine)
				rev2FrameWith(t, ed, h, 4000, ht, fakeShaper{W: testCW})
				rev2FrameWith(t, ed, h, w, ht, fakeShaper{W: testCW})
			},
		},
	}

	for _, fileKind := range []string{"markdown_prose", "go_wrapped"} {
		for _, su := range setups {
			t.Run(fileKind+"/"+su.name, func(t *testing.T) {
				var src string
				var wantLine int
				var path string
				var prose, sticky bool
				if fileKind == "markdown_prose" {
					src = rev2WrappedMarkdown(300)
					wantLine = 190
					path = "guide.md"
					prose = true
				} else {
					var lnT int
					src, _, lnT, _ = rev2WrappedGo()
					wantLine = lnT + 5
					path = "p.go"
					sticky = true
				}

				x := newHarness(t, src)
				x.doc.Path = path
				x.ed.Wrap = true
				x.ed.Markdown = prose
				x.ed.Prose = prose
				x.ed.Sticky = sticky

				w := float32(340) + laneZone(&x.ed.Theme)
				ht := float32(testH)
				rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})

				su.prep(t, x.ed, x.host, w, ht, wantLine)

				// Confirm there are unmeasured multi-row lines above the viewport.
				topLine := x.ed.TopLine()
				if topLine < 80 {
					t.Fatalf("setup: topLine=%d too shallow", topLine)
				}

				// Pick an in-view target (middle of painted rows, clear of any sticky band).
				_, rows := x.ed.PaintedRows()
				if len(rows) < 8 {
					t.Fatalf("setup: too few painted rows (%d)", len(rows))
				}
				var inViewOff int
				found := false
				for i := len(rows) / 2; i < len(rows)-1; i++ {
					off := x.ed.text.LineStart(rows[i].Line)
					rt, rb, vh, ok := x.ed.RowInView(off)
					if ok && rt >= x.ed.bandBottom()+0.5 && rb <= vh-0.5 {
						inViewOff = off
						found = true
						break
					}
				}
				if !found {
					t.Fatal("setup: no wholly-in-view row found")
				}

				// 1) Jump to target wholly in view: text must NOT move.
				aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
				rt, rb, _, _ := x.ed.RowInView(inViewOff)
				x.ed.Jump(x.host, inViewOff, inViewOff)
				rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
				rev2WantStill(t, "Jump in-view", x.ed, inViewOff, aOff, aDy, tl, rt, rb)

				// 2) RevealOffset to target wholly in view (fresh setup so lines above are unmeasured again):
				x2 := newHarness(t, src)
				x2.doc.Path = path
				x2.ed.Wrap = true
				x2.ed.Markdown = prose
				x2.ed.Prose = prose
				x2.ed.Sticky = sticky
				rev2FrameWith(t, x2.ed, x2.host, w, ht, fakeShaper{W: testCW})
				su.prep(t, x2.ed, x2.host, w, ht, wantLine)
				aOff2, aDy2, tl2 := x2.ed.anchorOff, x2.ed.anchor.dy, x2.ed.TopLine()
				rt2, rb2, _, _ := x2.ed.RowInView(inViewOff)
				if rt2 >= x2.ed.bandBottom() && rb2 <= x2.ed.viewH() {
					x2.ed.RevealOffset(x2.host, inViewOff)
					rev2FrameWith(t, x2.ed, x2.host, w, ht, fakeShaper{W: testCW})
					rev2WantStill(t, "RevealOffset in-view", x2.ed, inViewOff, aOff2, aDy2, tl2, rt2, rb2)
				}

				// 3) Jump to target OUT of view (into unmeasured wrapped lines above!): lands in middle.
				outOff := x.ed.text.LineStart(60)
				x.ed.Jump(x.host, outOff, outOff)
				rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
				rev2WantCentred(t, "Jump out-of-view above", x.ed, outOff)

				// 4) Second identical jump to outOff: must stay still.
				aOff, aDy, tl = x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
				rt, rb, _, _ = x.ed.RowInView(outOff)
				x.ed.Jump(x.host, outOff, outOff)
				rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
				rev2WantStill(t, "second identical Jump", x.ed, outOff, aOff, aDy, tl, rt, rb)
			})
		}
	}
}

// Attack 4 (synchronous sticky band two-pass cases, wrapped Go file):
// Exercises every combination of sticky band reserve between pass 1 (moving=false)
// and pass 2 (moving=true) with unmeasured wrapped lines above.
func TestZZRev2JumpStickyTwoPassesWrapped(t *testing.T) {
	src, lnF, lnT, lnM := rev2WrappedGo()
	th := DefaultTheme(true)
	w := float32(340) + laneZone(&th)
	ht := float32(testH)
	sh := fakeShaper{W: testCW}

	makeEd := func(topLine int) *harness {
		x := newHarness(t, src)
		x.doc.Path = "p.go"
		x.ed.Wrap = true
		x.ed.Sticky = true
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		x.ed.PutBack(x.ed.text.LineStart(topLine), topLine)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		return x
	}

	t.Run("no_band_at_top_jump_to_top_row_stays", func(t *testing.T) {
		x := makeEd(lnT) // type T header: no sticky band
		if x.ed.band.ok {
			t.Fatalf("setup: unexpected band %d at lnT", x.ed.band.line)
		}
		off := x.ed.text.LineStart(lnT)
		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(off)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "lnT top row no band", x.ed, off, aOff, aDy, tl, rt, rb)
	})

	t.Run("no_band_at_top_jump_to_doc_comment_above_lnT_stays", func(t *testing.T) {
		x := makeEd(lnT - 1) // doc comment above type T: no sticky band
		if x.ed.band.ok {
			t.Fatalf("setup: unexpected band %d", x.ed.band.line)
		}
		off := x.ed.text.LineStart(lnT - 1)
		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(off)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "doc comment top row no band", x.ed, off, aOff, aDy, tl, rt, rb)
	})

	t.Run("no_band_at_top_jump_out_of_view_into_func_uses_pass2_reserve", func(t *testing.T) {
		x := makeEd(lnT) // moving=false res=0, moving=true res=lineH
		off := x.ed.text.LineStart(lnM + 20)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		if !x.ed.band.ok || x.ed.band.line != lnM {
			t.Fatalf("expected band on lnM=%d, got ok=%v line=%d", lnM, x.ed.band.ok, x.ed.band.line)
		}
		rev2WantCentred(t, "out-of-view into M", x.ed, off)
	})

	t.Run("band_at_top_jump_to_covered_row_scrolls_and_uncovers", func(t *testing.T) {
		x := makeEd(lnT + 10) // inside type T: band covers top row
		if !x.ed.band.ok || x.ed.band.line != lnT {
			t.Fatalf("setup: expected band on lnT=%d, got ok=%v line=%d", lnT, x.ed.band.ok, x.ed.band.line)
		}
		off := x.ed.text.LineStart(lnT + 10)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantCentred(t, "covered top row uncovered", x.ed, off)
	})

	t.Run("band_at_top_jump_to_first_uncovered_row_stays", func(t *testing.T) {
		x := makeEd(lnT + 10)
		if !x.ed.band.ok {
			t.Fatal("setup: expected band")
		}
		off := x.ed.text.LineStart(lnT + 11) // row 1: right below band
		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(off)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "first uncovered row below band", x.ed, off, aOff, aDy, tl, rt, rb)
	})

	t.Run("band_at_top_jump_to_target_above_in_unmeasured_wrapped_F", func(t *testing.T) {
		x := makeEd(lnT + 10)
		off := x.ed.text.LineStart(lnF + 40)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantCentred(t, "jump up into unmeasured wrapped F", x.ed, off)
		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(off)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "repeat jump in F", x.ed, off, aOff, aDy, tl, rt, rb)
	})

	t.Run("partial_dy_in_view_does_not_scroll", func(t *testing.T) {
		x := makeEd(lnT + 10)
		// Scroll down 7.5 px into lnT+10.
		x.ed.placeAnchor(x.ed.text.LineStart(lnT+10), 7.5)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		off := x.ed.text.LineStart(lnT + 15)
		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(off)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "partial dy in-view", x.ed, off, aOff, aDy, tl, rt, rb)
	})
}

// Attack 3: a LONG wrapped line as the target (several rows; taller than half the view;
// taller than the view; > longLineBytes; > wrapBack), plus a multi-line wrapped range taller
// than the view with unmeasured lines inside it.
func TestZZRev2JumpLongWrappedLine(t *testing.T) {
	th := DefaultTheme(true)
	w := float32(200) + laneZone(&th)
	ht := float32(300) // ~13 rows visible
	sh := fakeShaper{W: testCW}

	var b strings.Builder
	for i := range 60 {
		fmt.Fprintf(&b, "above %d: %s\n", i, strings.Repeat("word ", 40))
	}
	lnSeveral := 60
	b.WriteString("SEVERAL: " + strings.Repeat("alpha ", 8) + "ENDSEV\n") // ~4 rows
	lnHalf := 61
	b.WriteString("HALF: " + strings.Repeat("bravo ", 18) + "ENDHALF\n") // ~9 rows (> half of ~13)
	lnTall := 62
	b.WriteString("TALL: " + strings.Repeat("charlie ", 60) + "ENDTALL\n") // ~35 rows (> view)
	lnVeryLong := 63
	// > wrapBack (16 KiB) so longLayout pieces & seams are exercised
	b.WriteString("VERYLONG: " + strings.Repeat("delta epsilon ", 1600) + "ENDVERY\n") // ~22 KB
	for i := range 40 {
		fmt.Fprintf(&b, "below %d: %s\n", i, strings.Repeat("tail ", 20))
	}
	src := b.String()

	fresh := func() *harness {
		x := newHarness(t, src)
		x.ed.Wrap = true
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		return x
	}

	// Verify row counts of our 3 target lines once measured.
	probe := fresh()
	viewRows := int(probe.ed.viewH() / probe.ed.lineH)
	rSev := probe.ed.ln(lnSeveral).rows()
	rHalf := probe.ed.ln(lnHalf).rows()
	rTall := probe.ed.ln(lnTall).rows()
	rVery := probe.ed.ln(lnVeryLong).rows()
	if !(rSev >= 3 && rSev < viewRows/2) {
		t.Fatalf("setup: lnSeveral rows=%d, viewRows=%d", rSev, viewRows)
	}
	if !(rHalf > viewRows/2 && rHalf < viewRows) {
		t.Fatalf("setup: lnHalf rows=%d, viewRows=%d", rHalf, viewRows)
	}
	if !(rTall > viewRows) {
		t.Fatalf("setup: lnTall rows=%d, viewRows=%d", rTall, viewRows)
	}
	if probe.ed.text.LineEnd(lnVeryLong)-probe.ed.text.LineStart(lnVeryLong) <= wrapBack {
		t.Fatalf("setup: lnVeryLong len <= wrapBack")
	}
	t.Logf("viewRows=%d, rSev=%d, rHalf=%d, rTall=%d, rVery=%d", viewRows, rSev, rHalf, rTall, rVery)

	for _, tc := range []struct {
		name      string
		line      int
		wholeLine bool
		backward  bool
		midOff    bool
	}{
		{"several_rows_caret_start", lnSeveral, false, false, false},
		{"several_rows_caret_mid", lnSeveral, false, false, true},
		{"several_rows_whole_line", lnSeveral, true, false, false},
		{"taller_than_half_caret_start", lnHalf, false, false, false},
		{"taller_than_half_caret_mid", lnHalf, false, false, true},
		{"taller_than_half_whole_line", lnHalf, true, false, false},
		{"taller_than_view_caret_start", lnTall, false, false, false},
		{"taller_than_view_caret_mid", lnTall, false, false, true},
		{"taller_than_view_whole_line_fwd", lnTall, true, false, false},
		{"taller_than_view_whole_line_back", lnTall, true, true, false},
		{"past_wrapBack_caret_far", lnVeryLong, false, false, true},
		{"past_wrapBack_whole_line_fwd", lnVeryLong, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := fresh()
			ls, le := x.ed.text.LineStart(tc.line), x.ed.text.LineEnd(tc.line)
			from, to := ls, ls
			if tc.midOff {
				from = ls + (le-ls)*3/4
				to = from
			} else if tc.wholeLine {
				from, to = ls, le
			}
			doJump := func() {
				if tc.backward {
					sel, _ := selection.New(0, selection.Range{Anchor: to, Head: from})
					x.ed.SelectFrom(x.host, sel, true)
				} else {
					x.ed.Jump(x.host, from, to)
				}
				rev2FrameWith(t, x.ed, x.host, w, ht, sh)
			}

			doJump()
			head := x.ed.Selections().Main().Head
			// Check what rows are shown:
			// - If wholeLine fits in view, BOTH first and last row of the line must be wholly in view.
			// - Otherwise, head's row must be wholly in view and centred.
			if tc.wholeLine && x.ed.ln(tc.line).rows() <= viewRows {
				t0, _, _, _ := x.ed.RowInView(from)
				_, b1, vh, _ := x.ed.RowInView(to)
				if t0 < -0.5 || b1 > vh+0.5 {
					t.Fatalf("whole line (fits in view) not wholly shown: %.2f..%.2f of %.2f", t0, b1, vh)
				}
				mid := (t0 + b1) / 2
				if math.Abs(float64(mid-vh/2)) > float64(x.ed.lineH)+1 {
					t.Fatalf("whole line middle %.2f vs view middle %.2f", mid, vh/2)
				}
			} else {
				rev2WantCentred(t, tc.name+" first jump", x.ed, head)
			}

			// Second identical jump MUST NOT move the text.
			aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
			rt, rb, _, _ := x.ed.RowInView(head)
			doJump()
			rev2WantStill(t, tc.name+" second identical jump", x.ed, head, aOff, aDy, tl, rt, rb)
		})
	}

	// Also test a multi-line wrapped range taller than the view where lines between from and to
	// are NOT laid out yet: does head land centred, and is a second identical jump still?
	t.Run("multiline_wrapped_range_taller_than_view_unmeasured_middle", func(t *testing.T) {
		var mb strings.Builder
		for i := range 120 {
			fmt.Fprintf(&mb, "line %d: %s\n", i, strings.Repeat("wrapped words here ", 16)) // ~6 rows each
		}
		x := newHarness(t, mb.String())
		x.ed.Wrap = true
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)

		from := x.ed.text.LineStart(50)
		to := x.ed.text.LineEnd(79) // 30 lines (~180 rows > ~13-row view)
		x.ed.Jump(x.host, from, to)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)

		rev2WantCentred(t, "multiline tall range head", x.ed, to)

		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(to)
		x.ed.Jump(x.host, from, to)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "multiline tall range repeat", x.ed, to, aOff, aDy, tl, rt, rb)
	})

	// Markdown Prose long wrapped lines (H1 at 1.60x row height and long body paragraph):
	// check rows shown and idempotence of a second identical jump.
	t.Run("markdown_prose_long_wrapped_lines", func(t *testing.T) {
		var mb strings.Builder
		for i := range 50 {
			fmt.Fprintf(&mb, "## Section %d\n\nParagraph %d: %s\n", i, i, strings.Repeat("prose words ", 25))
		}
		lnH1 := 150
		mb.WriteString("# " + strings.Repeat("LongHeadingWord ", 20) + "ENDH1\n")
		lnBodyTall := 151
		mb.WriteString("BODYTALL: " + strings.Repeat("prose paragraph text ", 70) + "ENDBODY\n")
		for i := range 20 {
			fmt.Fprintf(&mb, "tail %d\n", i)
		}
		x := newHarness(t, mb.String())
		x.doc.Path = "guide.md"
		x.ed.Markdown = true
		x.ed.Prose = true
		x.ed.Wrap = true
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)

		for _, tc := range []struct {
			name      string
			line      int
			wholeLine bool
		}{
			{"h1_caret", lnH1, false},
			{"h1_whole", lnH1, true},
			{"body_tall_caret_end", lnBodyTall, false},
			{"body_tall_whole", lnBodyTall, true},
		} {
			ls, le := x.ed.text.LineStart(tc.line), x.ed.text.LineEnd(tc.line)
			from, to := le, le
			if tc.wholeLine {
				from, to = ls, le
			}
			// Reset to top via PutBack so lines above are unmeasured.
			x.ed.PutBack(0, 0)
			rev2FrameWith(t, x.ed, x.host, w, ht, sh)

			x.ed.Jump(x.host, from, to)
			rev2FrameWith(t, x.ed, x.host, w, ht, sh)
			head := x.ed.Selections().Main().Head
			top, bot, vh, ok := x.ed.RowInView(head)
			if !ok || top < -0.5 || bot > vh+0.5 {
				t.Fatalf("%s: head row %.2f..%.2f not in view %.2f", tc.name, top, bot, vh)
			}
			aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
			x.ed.Jump(x.host, from, to)
			rev2FrameWith(t, x.ed, x.host, w, ht, sh)
			rev2WantStill(t, tc.name+" repeat", x.ed, head, aOff, aDy, tl, top, bot)
		}
	})

	// Go file with Sticky + Wrap: a single wrapped line whose height equals viewH rows
	// (fits moving=false H=viewH, clipped under moving=true H=viewH-lineH).
	t.Run("go_sticky_exact_viewH_wrapped_line_repeat_still", func(t *testing.T) {
		// Exact viewH = 12 * 21 = 252 px (ht = statusH + 12*21).
		exactH := float32(statusH + 12*21)
		var gb strings.Builder
		gb.WriteString("package p\n\n")
		for i := range 30 {
			fmt.Fprintf(&gb, "var v%d = %q\n", i, strings.Repeat("wrapped var value ", 10))
		}
		// Build a top-level comment line (no sticky band on it) that wraps to exactly 12 rows at width w.
		lnExact := 32
		// Probe how many words give 12 rows:
		basePrefix := gb.String()
		var exactLine string
		for reps := 3; reps <= 80; reps++ {
			cand := "// " + strings.Repeat("exactword ", reps) + "END\n"
			px := newHarness(t, basePrefix+cand+"func After() {}\n")
			px.doc.Path = "p.go"
			px.ed.Wrap = true
			px.ed.Sticky = true
			rev2FrameWith(t, px.ed, px.host, w, exactH, sh)
			if px.ed.ln(lnExact).rows() == 12 {
				exactLine = cand
				break
			}
		}
		if exactLine == "" {
			t.Fatal("setup: could not construct a 12-row wrapped line")
		}
		gb.WriteString(exactLine)
		gb.WriteString("func After() {\n")
		for i := range 30 {
			fmt.Fprintf(&gb, "\t_ = %d\n", i)
		}
		gb.WriteString("}\n")

		x := newHarness(t, gb.String())
		x.doc.Path = "p.go"
		x.ed.Wrap = true
		x.ed.Sticky = true
		rev2FrameWith(t, x.ed, x.host, w, exactH, sh)

		ls, le := x.ed.text.LineStart(lnExact), x.ed.text.LineEnd(lnExact)
		x.ed.Jump(x.host, ls, le)
		rev2FrameWith(t, x.ed, x.host, w, exactH, sh)
		rev2WantCentred(t, "exact viewH line first jump", x.ed, le)

		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(le)
		x.ed.Jump(x.host, ls, le)
		rev2FrameWith(t, x.ed, x.host, w, exactH, sh)
		rev2WantStill(t, "exact viewH line second identical jump", x.ed, le, aOff, aDy, tl, rt, rb)
	})
}

// editorJumpToRef is editor's jumpTo (before the one added line on this branch),
// used as the exact reference baseline for Attack 5 (layout cost).
func editorJumpToRef(e *Editor, from, to int) {
	for _, moving := range []bool{false, true} {
		y, H, res := e.usableView(false, moving)
		top, bot := e.jumpSpan(from, to, e.sel.Main().Head, H)
		ny := JumpScroll(e.heights(), y, H, top, bot)
		if ny == y {
			return
		}
		if _, _, r := e.usableView(false, true); moving || r == res {
			e.setScrollU(ny - res)
			return
		}
	}
}

// Attack 5: COST, measured not timed.
// Counts shaper calls, shaped bytes, cache misses, and work.Shaped for one jump
// on this branch's jumpTo vs editor's jumpTo on identical setups.
func TestZZRev2JumpLayoutCost(t *testing.T) {
	type counts struct {
		shapeCalls int
		shapeBytes int
		misses     int
		workShaped int64
	}
	measureJump := func(t *testing.T, src, path string, wrap, prose, sticky bool, putBackLine int, targetLine int, useBranch bool) counts {
		t.Helper()
		x := newHarness(t, src)
		x.doc.Path = path
		x.ed.Wrap = wrap
		x.ed.Markdown = prose
		x.ed.Prose = prose
		x.ed.Sticky = sticky

		w := float32(340) + laneZone(&x.ed.Theme)
		ht := float32(testH)
		rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
		if putBackLine > 0 {
			x.ed.PutBack(x.ed.text.LineStart(putBackLine), putBackLine)
			rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
		}

		// Measure only the jumpTo call itself (with shaper and counters freshly zeroed).
		var calls, bytes int
		cs := rev2CountingShaper{fakeShaper: fakeShaper{W: testCW}, calls: &calls, bytes: &bytes}
		x.ed.shaper = cs
		off := x.ed.text.LineStart(targetLine)
		x.ed.setSel(0, selection.Caret(off))
		missBefore := x.ed.cache.Misses
		work.Start()
		endCall := work.Call()
		if useBranch {
			x.ed.jumpTo(off, off)
		} else {
			editorJumpToRef(x.ed, off, off)
		}
		endCall()
		wAfter := work.Stop()
		return counts{
			shapeCalls: calls,
			shapeBytes: bytes,
			misses:     x.ed.cache.Misses - missBefore,
			workShaped: wAfter[work.Shaped],
		}
	}

	mdSrc := rev2WrappedMarkdown(300)
	goSrc, _, lnT, lnM := rev2WrappedGo()

	cases := []struct {
		name        string
		src, path   string
		wrap        bool
		prose       bool
		sticky      bool
		putBackLine int
		targetLine  int
	}{
		{"md_wrapped_laid_out_in_view", mdSrc, "guide.md", true, true, false, 0, 5},
		{"md_wrapped_laid_out_out_of_view", mdSrc, "guide.md", true, true, false, 0, 220},
		{"md_wrapped_unmeasured_in_view", mdSrc, "guide.md", true, true, false, 190, 195},
		{"md_wrapped_unmeasured_out_of_view", mdSrc, "guide.md", true, true, false, 190, 60},
		{"go_wrapped_sticky_unmeasured_in_view", goSrc, "p.go", true, false, true, lnT, lnT + 5},
		{"go_wrapped_sticky_two_passes_out_of_view", goSrc, "p.go", true, false, true, lnT, lnM + 20},
		{"go_unwrapped_in_view", goSrc, "p.go", false, false, true, lnT, lnT + 5},
		{"go_unwrapped_out_of_view", goSrc, "p.go", false, false, true, lnT, lnM + 20},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edC := measureJump(t, tc.src, tc.path, tc.wrap, tc.prose, tc.sticky, tc.putBackLine, tc.targetLine, false)
			brC := measureJump(t, tc.src, tc.path, tc.wrap, tc.prose, tc.sticky, tc.putBackLine, tc.targetLine, true)
			t.Logf("%-42s editor: shapeCalls=%d bytes=%d misses=%d workShaped=%d | branch: shapeCalls=%d bytes=%d misses=%d workShaped=%d",
				tc.name,
				edC.shapeCalls, edC.shapeBytes, edC.misses, edC.workShaped,
				brC.shapeCalls, brC.shapeBytes, brC.misses, brC.workShaped)
			if brC.shapeCalls > edC.shapeCalls || brC.misses > edC.misses {
				t.Fatalf("%s: branch added layout work: shapeCalls %d->%d, misses %d->%d",
					tc.name, edC.shapeCalls, brC.shapeCalls, edC.misses, brC.misses)
			}
		})
	}
}

// Attack 6: unwrapped files (plain, Go with sticky band, Go with folds) — anything
// that stayed still on editor must stay still now.
func TestZZRev2JumpUnwrappedStill(t *testing.T) {
	src, lnF, lnT, lnM := rev2WrappedGo()
	sh := fakeShaper{W: testCW}
	w := float32(testW)
	ht := float32(testH)

	t.Run("plain_unwrapped", func(t *testing.T) {
		x := newHarness(t, src)
		x.doc.Path = "p.txt"
		x.ed.Wrap = false
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		x.ed.PutBack(x.ed.text.LineStart(lnT), lnT)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		for _, ln := range []int{lnT, lnT + 5, lnT + 15} {
			off := x.ed.text.LineStart(ln)
			rt, rb, vh, _ := x.ed.RowInView(off)
			if rt < 0 || rb > vh {
				continue
			}
			aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
			x.ed.Jump(x.host, off, off)
			rev2FrameWith(t, x.ed, x.host, w, ht, sh)
			rev2WantStill(t, fmt.Sprintf("plain line %d", ln), x.ed, off, aOff, aDy, tl, rt, rb)
		}
	})

	t.Run("go_unwrapped_with_folds_above", func(t *testing.T) {
		x := newHarness(t, src)
		x.doc.Path = "p.go"
		x.ed.Wrap = false
		x.ed.Sticky = true
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		// Fold func F above the view.
		x.setSel(0, selection.Caret(x.ed.text.LineStart(lnF+1)))
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		if !x.ed.Fold() {
			t.Fatal("setup: Fold() returned false")
		}
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		if _, ok := x.ed.folded(lnF); !ok {
			t.Fatal("setup: func F did not fold")
		}
		x.ed.PutBack(x.ed.text.LineStart(lnT), lnT)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		for _, ln := range []int{lnT, lnT + 5, lnT + 12} {
			off := x.ed.text.LineStart(ln)
			rt, rb, vh, _ := x.ed.RowInView(off)
			if rt < x.ed.bandBottom() || rb > vh {
				continue
			}
			aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
			x.ed.Jump(x.host, off, off)
			rev2FrameWith(t, x.ed, x.host, w, ht, sh)
			rev2WantStill(t, fmt.Sprintf("folded above line %d", ln), x.ed, off, aOff, aDy, tl, rt, rb)
		}
		// Jump into folded func F: opens fold and centres target.
		offF := x.ed.text.LineStart(lnF + 10)
		x.ed.Jump(x.host, offF, offF)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		if _, ok := x.ed.folded(lnF); ok {
			t.Fatal("jump into folded func F did not unfold it")
		}
		rev2WantCentred(t, "jump into folded func F", x.ed, offF)

		// Jump to lnM out of view, then repeat: still.
		offM := x.ed.text.LineStart(lnM + 10)
		x.ed.Jump(x.host, offM, offM)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantCentred(t, "jump to M", x.ed, offM)
		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(offM)
		x.ed.Jump(x.host, offM, offM)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "repeat jump to M", x.ed, offM, aOff, aDy, tl, rt, rb)
	})
}
