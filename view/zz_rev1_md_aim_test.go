package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

func TestZZRev1MdAimCutRowsAndKinds(t *testing.T) {
	t.Run("cut at bottom less than half visible", func(t *testing.T) {
		src := "intro\n\n> - " + strings.Repeat("word ", 30) + "\n"
		x := mdHarness(t, src)
		// Scroll so the last row of line 2 has only 4 px visible at the bottom.
		sz := port.Point{X: 300, Y: 100 + statusH}
		nbFrame(x, sz, fakeShaper{W: testCW})
		rows := x.ed.ln(2).rows()
		if rows < 3 {
			t.Fatalf("setup: only %d rows", rows)
		}
		lastRow := rows - 1
		// Position lastRow so its top is 4 px above viewH (viewH = 100).
		topOfLast := x.ed.rowTop(2, lastRow)
		viewH := x.ed.viewH()
		x.ed.scrollBy(ToUnits(float64(topOfLast - (viewH - 4))))
		nbFrame(x, sz, fakeShaper{W: testCW})

		// Click on the visible 4 px strip of the cut bottom row.
		p := port.Point{X: x.ed.textX() + 5*testCW, Y: viewH - 2}
		// Oracle: click on the painted frame itself.
		y := mdHarness(t, src)
		nbFrame(y, sz, fakeShaper{W: testCW})
		y.ed.scrollBy(ToUnits(float64(topOfLast - (viewH - 4))))
		nbFrame(y, sz, fakeShaper{W: testCW})
		y.ed.Event(y.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		y.release()
		want := y.ed.sel.Main().Head

		// Agent edits another line before the next frame.
		if _, err := x.ed.AgentReplace(0, 0, "```\n"); err != nil {
			t.Fatal(err)
		}
		to, ok := x.ed.Aim(p)
		if !ok {
			t.Fatalf("Aim refused click on visible strip of cut bottom row (p=%v, viewH=%v)", p, viewH)
		}
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
		x.release()
		if got := x.ed.sel.Main().Head - len("```\n"); got != want {
			t.Fatalf("landed at %d, want %d", got, want)
		}
	})

	t.Run("cut at top less than half visible", func(t *testing.T) {
		src := "intro\n\n> - " + strings.Repeat("word ", 40) + "\nend\n"
		x := mdHarness(t, src)
		x.goTo(len(src) - 1)
		sz := port.Point{X: 300, Y: 100 + statusH}
		nbFrame(x, sz, fakeShaper{W: testCW})
		// Scroll so row 0 of line 2 has only 4 px visible at the top.
		top0 := x.ed.rowTop(2, 0)
		x.ed.scrollBy(ToUnits(float64(top0 + x.ed.lineH - 4)))
		nbFrame(x, sz, fakeShaper{W: testCW})

		p := port.Point{X: x.ed.textX() + 5*testCW, Y: 2}
		y := mdHarness(t, src)
		y.goTo(len(src) - 1)
		nbFrame(y, sz, fakeShaper{W: testCW})
		y.ed.scrollBy(ToUnits(float64(y.ed.rowTop(2, 0) + y.ed.lineH - 4)))
		nbFrame(y, sz, fakeShaper{W: testCW})
		y.ed.Event(y.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		y.release()
		want := y.ed.sel.Main().Head

		if _, err := x.ed.AgentReplace(0, 0, "```\n"); err != nil {
			t.Fatal(err)
		}
		to, ok := x.ed.Aim(p)
		if !ok {
			t.Fatalf("Aim refused click on visible strip of cut top row (p=%v)", p)
		}
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
		x.release()
		if got := x.ed.sel.Main().Head - len("```\n"); got != want {
			t.Fatalf("landed at %d, want %d", got, want)
		}
	})

	t.Run("tab and past end of every row kind", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			md     bool
			src    string
			shaper port.Shaper
		}{
			{"md tab wrapped", true, "intro\n\n- \t" + strings.Repeat("word ", 20) + "\n", fakeShaper{W: testCW}},
			{"go tab wrapped", false, "intro\n\n\t" + strings.Repeat("word ", 20) + "\n", fakeShaper{W: testCW}},
			{"md empty and unwrapped and wrapped", true, "\nshort\n- " + strings.Repeat("word ", 20) + "\n", fakeShaper{W: testCW}},
			{"md rtl past end", true, "intro\n\n- " + strings.Repeat("שלום ", 20) + "\n", rtlTestShaper{W: testCW}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var x, y *harness
				if tc.md {
					x, y = mdHarness(t, tc.src), mdHarness(t, tc.src)
				} else {
					mk := func() *harness {
						h := newHarnessDoc(t, func(o buffer.Options) *Document {
							d := NewDocument(tc.src, o)
							d.Path = "a.go"
							return d
						})
						h.ed.Wrap = true
						return h
					}
					x, y = mk(), mk()
				}
				sz := port.Point{X: 300, Y: 300}
				nbFrame(x, sz, tc.shaper)
				nbFrame(x, sz, tc.shaper)
				nbFrame(y, sz, tc.shaper)
				nbFrame(y, sz, tc.shaper)

				// Click past the end of row 0 of line 2 (and line 0/1 if present).
				p := port.Point{X: x.ed.textX() + x.ed.wrapW - 2, Y: x.ed.rowTop(2, 0) + x.ed.lineH/2}
				y.ed.Event(y.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
				y.release()
				want := y.ed.sel.Main().Head

				edit := "// e\n"
				if tc.md {
					edit = "```\n"
				}
				if _, err := x.ed.AgentReplace(0, 0, edit); err != nil {
					t.Fatal(err)
				}
				to, ok := x.ed.Aim(p)
				if !ok {
					t.Fatalf("Aim refused: %v", p)
				}
				x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
				x.release()
				if got := x.ed.sel.Main().Head - len(edit); got != want {
					t.Fatalf("landed at %d, want %d", got, want)
				}
			})
		}
	})

	t.Run("agent edit on clicked line refuses", func(t *testing.T) {
		src := "intro\n\n- " + strings.Repeat("word ", 20) + "\n"
		x := mdHarness(t, src)
		sz := port.Point{X: 300, Y: 300}
		nbFrame(x, sz, fakeShaper{W: testCW})
		nbFrame(x, sz, fakeShaper{W: testCW})
		p := port.Point{X: x.ed.textX() + 5*testCW, Y: x.ed.rowTop(2, 0) + x.ed.lineH/2}
		off := x.ed.text.LineStart(2) + 4
		if _, err := x.ed.AgentReplace(off, off, "X"); err != nil {
			t.Fatal(err)
		}
		if _, ok := x.ed.Aim(p); ok {
			t.Fatal("Aim succeeded after agent edit on clicked line")
		}
	})
}

func TestZZRev1MdStrikeInTableCell(t *testing.T) {
	for _, tc := range []struct {
		name   string
		src    string
		struck int
	}{
		{"table cell", "| a | ~~struck~~ |\n| --- | --- |\n", len("struck")},
		{"table cell mixed rtl", "| a | ~~abc שלום def~~ |\n| --- | --- |\n", len([]rune("abc שלום def"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := mdHarness(t, tc.src)
			cv := &recCanvas{}
			x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 400, Y: 200}, Scale: 2}, cv, rtlTestShaper{W: testCW})
			fs := strikeFills(x, cv)
			var sum float32
			for _, r := range fs {
				sum += r.Max.X - r.Min.X
			}
			want := float32(tc.struck) * testCW
			if sum < want-1 || sum > want+1 {
				t.Fatalf("strike width %v, want ~%v (%d fills)", sum, want, len(fs))
			}
		})
	}
}

func TestZZRev1MdNarrowHeaderNoCrumbs(t *testing.T) {
	th := Theme{}.Resolve()
	h := HeaderSpec{
		Help: true,
		Name: "main.go",
		Decl: "func Main",
		Counters: []Counter{
			{Text: "3 files open", Yield: true},
			{Text: "saved", Yield: true},
		},
	}
	// At a width where main.go + func Main fits only if Yield counters fold,
	// or at any width where Decl fits without Yield counters:
	for w := float32(120); w <= 300; w += 10 {
		l := LayoutHeader(&th, w, h, mono)
		bare := h
		bare.Counters = nil
		if LayoutHeader(&th, w, bare, mono).Decl.W > 0 && l.Decl.W == 0 {
			// If Decl fits without Yield counters, did Yield counters block it?
			t.Logf("width %v: Decl hidden when Yield counters present (Crumbs=%d)", w, len(h.Crumbs))
		}
	}
}
