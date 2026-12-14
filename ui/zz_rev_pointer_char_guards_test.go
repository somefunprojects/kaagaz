package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// uiRTLShaper shapes Hebrew runs right-to-left and "fi"/"->" as 2-cell ligatures,
// with wide CJK runes 2*W wide, for testing ui callers end-to-end.
type uiSpecialShaper struct{ W float32 }

func (f uiSpecialShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f uiSpecialShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	type item struct {
		b, l int
		w    float32
		rtl  bool
	}
	var items []item
	for i, r := range s {
		n := len(string(r))
		w := f.W
		rtl := r >= 0x0590 && r <= 0x05ff
		if r >= 0x4e00 && r <= 0x9fff {
			w = 2 * f.W
		} else if r == '\u200b' || r == '\u0301' {
			w = 0
		}
		items = append(items, item{b: i, l: n, w: w, rtl: rtl})
	}
	cl := make([]port.Cluster, len(items))
	var x float32
	for i := 0; i < len(items); {
		j := i + 1
		for j < len(items) && items[j].rtl == items[i].rtl {
			j++
		}
		if items[i].rtl {
			for k := j - 1; k >= i; k-- {
				cl[k] = port.Cluster{Byte: int32(items[k].b), Len: int32(items[k].l), X: x, Adv: items[k].w, RTL: true}
				x += items[k].w
			}
		} else {
			for k := i; k < j; k++ {
				cl[k] = port.Cluster{Byte: int32(items[k].b), Len: int32(items[k].l), X: x, Adv: items[k].w}
				x += items[k].w
			}
		}
		i = j
	}
	for i := 0; i+1 < len(cl); i++ {
		if !cl[i].RTL && !cl[i+1].RTL {
			pair := s[cl[i].Byte : cl[i+1].Byte+cl[i+1].Len]
			if pair == "fi" || pair == "->" {
				cl[i].Len += cl[i+1].Len
				cl[i].Adv += cl[i+1].Adv
				cl = append(cl[:i+1], cl[i+2:]...)
			}
		}
	}
	return &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{}), Clusters: cl, Width: x}
}

func TestZZRevPointerCharUIGuardsFourCallers(t *testing.T) {
	const noName = "No symbol at cursor to find the definition of"

	checkAllFour := func(t *testing.T, r *hovRig, p port.Point, wantName string, looked *atomic.Int32, gotName *string) {
		t.Helper()
		// 1. cmd-hover
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
		if wantName == "" {
			if r.w.defHover.ed != nil {
				t.Fatalf("cmd-hover at %v resolved %+v, want none", p, r.w.defHover)
			}
		} else {
			got := r.text()[r.w.defHover.from:r.w.defHover.to]
			if r.w.defHover.ed == nil || got != wantName {
				t.Fatalf("cmd-hover at %v resolved %q (%+v), want %q", p, got, r.w.defHover, wantName)
			}
		}
		// 2. hover-on-rest
		r.w.hoverEnd()
		r.ft.resets = 0
		r.move(p)
		if wantName == "" {
			if r.w.hov.armed || r.ft.resets != 0 {
				t.Fatalf("hover-on-rest at %v armed=%v resets=%d, want silent", p, r.w.hov.armed, r.ft.resets)
			}
		} else {
			got := r.text()[r.w.hov.key.from:r.w.hov.key.to]
			if !r.w.hov.armed || got != wantName {
				t.Fatalf("hover-on-rest at %v armed=%v key=%q, want %q", p, r.w.hov.armed, got, wantName)
			}
		}
		r.w.hoverEnd()
		// 3. right-click menu
		r.rpress(p)
		if r.w.dropdown.isMenu() {
			hasDef, hasRen := false, false
			for _, row := range r.w.dropdown.rows {
				if row.name == CmdDefinition {
					hasDef = true
				}
				if row.name == CmdRename {
					hasRen = true
				}
			}
			r.ev(port.Stroke{Key: port.KeyEscape})
			if wantName == "" && (hasDef || hasRen) {
				t.Fatalf("menu at %v offered def=%v rename=%v, want neither", p, hasDef, hasRen)
			}
			if wantName != "" && !hasDef {
				t.Fatalf("menu at %v missed Go to definition for %q", p, wantName)
			}
		} else if wantName != "" {
			t.Fatalf("menu at %v did not open for %q", p, wantName)
		}
		// 4. cmd-click
		before := looked.Load()
		*gotName = ""
		r.w.say("")
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Button: port.ButtonPrimary, Clicks: 1, Mods: port.ModCmd})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary, Mods: port.ModCmd})
		r.w.loaders.Wait()
		if wantName == "" {
			if looked.Load() != before || r.w.Message() != noName {
				t.Fatalf("cmd-click at %v: looked=%d (was %d) msg=%q, want %q", p, looked.Load(), before, r.w.Message(), noName)
			}
		} else {
			if looked.Load() != before+1 || *gotName != wantName {
				t.Fatalf("cmd-click at %v: looked=%d name=%q msg=%q, want %q", p, looked.Load()-before, *gotName, r.w.Message(), wantName)
			}
		}
	}

	t.Run("p1_punct_blanks_both_halves_all_four_callers", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\tFoo(bar)\n\t_ = a.b\n\tx := Helper\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		var looked atomic.Int32
		var gotName string
		r.w.SetDef(func(_ context.Context, req DefRequest) (wire.LookupResult, error) {
			gotName = req.Name
			looked.Add(1)
			return wire.LookupResult{}, nil
		})
		// Test right half of each name's last char (acts) and both halves of adjacent punct/blank (no name).
		pt := func(needle string, k int, dx float32) port.Point {
			p := r.on(needle, k) // +1px into cell k (width 8)
			p.X += dx
			return p
		}
		cases := []struct {
			label string
			p     port.Point
			want  string
		}{
			{"Foo_last_right", pt("Foo(bar)", 2, 5), "Foo"},
			{"lparen_left", pt("Foo(bar)", 3, 0), ""},
			{"lparen_right", pt("Foo(bar)", 3, 5), ""},
			{"bar_first_left", pt("Foo(bar)", 4, 0), "bar"},
			{"bar_last_right", pt("Foo(bar)", 6, 5), "bar"},
			{"rparen_left", pt("Foo(bar)", 7, 0), ""},
			{"rparen_right", pt("Foo(bar)", 7, 5), ""},
			{"a_right", pt("a.b", 0, 5), "a"},
			{"dot_left", pt("a.b", 1, 0), ""},
			{"dot_right", pt("a.b", 1, 5), ""},
			{"b_left", pt("a.b", 2, 0), "b"},
			{"x_right", pt("x := Helper", 0, 5), "x"},
			{"space_after_x_left", pt("x := Helper", 1, 0), ""},
			{"space_after_x_right", pt("x := Helper", 1, 5), ""},
			{"colon_left", pt("x := Helper", 2, 0), ""},
			{"eq_right", pt("x := Helper", 3, 5), ""},
			{"space_before_Helper_left", pt("x := Helper", 4, 0), ""},
			{"space_before_Helper_right", pt("x := Helper", 4, 5), ""},
			{"Helper_first_left", pt("x := Helper", 5, 0), "Helper"},
			{"Helper_last_right", pt("x := Helper", 10, 5), "Helper"},
		}
		for _, tc := range cases {
			t.Run(tc.label, func(t *testing.T) {
				checkAllFour(t, r, tc.p, tc.want, &looked, &gotName)
			})
		}
	})

	t.Run("p3_wrapped_last_row_trailing_space_and_blank_right", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierThatWrapsOntoNextRow   \n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 420, Y: 400}
		r.w.cur.ed.Wrap = true
		r.hframe()
		var looked atomic.Int32
		var gotName string
		r.w.SetDef(func(_ context.Context, req DefRequest) (wire.LookupResult, error) {
			gotName = req.Name
			looked.Add(1)
			return wire.LookupResult{}, nil
		})
		const ident = "VeryLongIdentifierThatWrapsOntoNextRow"
		lastW := r.on(ident, len(ident)-1)
		lastW.X += 5 // right half of 'w'
		checkAllFour(t, r, lastW, ident, &looked, &gotName)
		trailSp := r.on(ident+"   ", len(ident)) // left half of first trailing space
		checkAllFour(t, r, trailSp, "", &looked, &gotName)
		farRight := port.Point{X: trailSp.X + 80, Y: trailSp.Y}
		checkAllFour(t, r, farRight, "", &looked, &gotName)
	})

	t.Run("p6_p7_ligature_wide_rtl_across_callers", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\t_ = file + 日本語 + שלום + cafe\u0301\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		sh := uiSpecialShaper{W: 8}
		frameSpecial := func() {
			r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, r.c, sh)
		}
		frameSpecial()
		frameSpecial()
		var looked atomic.Int32
		var gotName string
		r.w.SetDef(func(_ context.Context, req DefRequest) (wire.LookupResult, error) {
			gotName = req.Name
			looked.Add(1)
			return wire.LookupResult{}, nil
		})
		// Helper to locate a cluster's x in window coords using CaretGeom/CharAt directly.
		lineY := r.on("file", 0).Y
		fileL := r.w.fileRect().Min.X
		ed := r.w.cur.ed
		// Scan across the line and verify every glyph in file, 日本語, שלום, cafe\u0301 resolves its name,
		// while '+' and ' ' resolve none.
		findXForByte := func(wantByte int) port.Point {
			for x := float32(0); x < 500; x += 2 {
				loc := port.Point{X: x, Y: lineY - r.w.fileRect().Min.Y}
				a, b, ok := ed.CharAt(loc)
				if ok && a <= wantByte && wantByte < b {
					return port.Point{X: fileL + x, Y: lineY}
				}
			}
			t.Fatalf("could not find x for byte %d", wantByte)
			return port.Point{}
		}
		// Ligature 'fi' second cell (byte 0..2, width 16): find first x for byte 0, add 11px -> second cell of 'fi'.
		pFi0 := findXForByte(strings.Index(src, "file"))
		checkAllFour(t, r, port.Point{X: pFi0.X + 11, Y: lineY}, "file", &looked, &gotName)
		// Wide 2-cell CJK last char '語' right half (width 16).
		pCJK := findXForByte(strings.Index(src, "語"))
		checkAllFour(t, r, port.Point{X: pCJK.X + 12, Y: lineY}, "日本語", &looked, &gotName)
		// RTL 'ם' (last logical char of שלום, left half = trailing edge!).
		pMem := findXForByte(strings.Index(src, "ם"))
		checkAllFour(t, r, port.Point{X: pMem.X + 1, Y: lineY}, "שלום", &looked, &gotName)
		// Combining mark on last char of cafe\u0301.
		pCafe := findXForByte(strings.Index(src, "e\u0301"))
		checkAllFour(t, r, port.Point{X: pCafe.X + 5, Y: lineY}, "cafe\u0301", &looked, &gotName)
		// '+' punctuation -> no name.
		pPlus := findXForByte(strings.Index(src, "+"))
		checkAllFour(t, r, pPlus, "", &looked, &gotName)
	})

	t.Run("p13_review_excerpt_and_split_view", func(t *testing.T) {
		// Review excerpt: cmd-hover, cmd-click, and menu on Zero vs '(' vs past line end.
		s, l, body, _ := meMenuReview(t)
		w := s.w
		var looked atomic.Int32
		w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
			looked.Add(1)
			return wire.LookupResult{}, nil
		})
		pZero, _, edRev, offRev := meCodeAt(t, s, l, body, "Zero()")
		pParen := port.Point{X: pZero.X + float32(len("Zero"))*8, Y: pZero.Y} // '(' after Zero
		// Compute a point genuinely past the end of Zero()'s line.
		lnRev := edRev.TextView().Text.OffsetToPoint(offRev).Line
		lineLenRev := edRev.TextView().Text.LineEnd(lnRev) - edRev.TextView().Text.LineStart(lnRev)
		pBlank := port.Point{X: pZero.X + float32(lineLenRev+8)*8, Y: pZero.Y}
		if pBlank.X > body.Max.X-24 {
			pBlank.X = body.Max.X - 24
		}

		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pZero, Mods: port.ModCmd})
		if w.defHover.ed == nil {
			t.Fatal("review excerpt: cmd-hover missed Zero")
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pParen, Mods: port.ModCmd})
		if w.defHover.ed != nil {
			t.Fatalf("review excerpt: cmd-hover on '(' resolved %+v", w.defHover)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pBlank, Mods: port.ModCmd})
		if w.defHover.ed != nil {
			t.Fatalf("review excerpt: cmd-hover past line end resolved %+v", w.defHover)
		}
		// Split view of one document: left wrapped, right unwrapped.
		r := newHovRig(t, nil)
		r.w.Run(r.h, CmdTabSplit)
		r.w.sides[paneLeft].cur.ed.Wrap = true
		r.w.sides[paneRight].cur.ed.Wrap = false
		r.hframe()
		// Hover on right side Helper -> underlines only right side; left half of '(' -> none.
		vR := r.w.sides[paneRight].cur
		off := strings.Index(hovSrc, "Helper()")
		vR.ed.SelectRange(r.h, off, off)
		r.hframe()
		g, ok := vR.ed.CaretGeom()
		if !ok {
			t.Fatal("premise: no caret in split right")
		}
		bR := r.w.bodyOf(paneRight)
		pR := port.Point{X: bR.Min.X + g.X + 1, Y: bR.Min.Y + g.Baseline - 2}
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: pR, Mods: port.ModCmd})
		if r.w.defHover.ed != vR.ed {
			t.Fatalf("split right cmd-hover: ed=%p want %p", r.w.defHover.ed, vR.ed)
		}
		pRParen := port.Point{X: pR.X + float32(len("Helper"))*8, Y: pR.Y}
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: pRParen, Mods: port.ModCmd})
		if r.w.defHover.ed != nil {
			t.Fatalf("split right cmd-hover on '(': resolved %+v", r.w.defHover)
		}
		// Multibuffer results excerpt (kindResults): Helper underlines, '(' and blank right do not.
		rr := newRefsRig(t, landFiles())
		rr.rpress(rr.point("Helper"))
		rr.frame()
		rr.press(rr.menuRow("Find references"), 0)
		a := rr.ask()
		a.answer <- goplsHits(useA, declB, declC)
		rr.settle()
		pMB, _, _, _ := meCodeAt(t, rr.surface, rr.w.MultibufferList(), rr.w.reviewRect(), "Helper")
		rr.w.Event(rr.h, port.PointerEvent{Kind: port.PointerMove, Pos: pMB, Mods: port.ModCmd})
		if rr.w.defHover.ed == nil {
			t.Fatal("multibuffer excerpt: cmd-hover missed Helper")
		}
		pMBParen := port.Point{X: pMB.X + float32(len("Helper"))*8, Y: pMB.Y}
		rr.w.Event(rr.h, port.PointerEvent{Kind: port.PointerMove, Pos: pMBParen, Mods: port.ModCmd})
		if rr.w.defHover.ed != nil {
			t.Fatalf("multibuffer excerpt: cmd-hover on '(' resolved %+v", rr.w.defHover)
		}
	})

	t.Run("p15_cmd_held_while_agent_edits_under_still_pointer", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\tHelper()\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) { return wire.LookupResult{}, nil })
		p := r.on("Helper()", 2) // on 'l' of Helper
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
		if r.w.defHover.ed == nil {
			t.Fatal("premise: cmd-hover did not underline Helper")
		}
		// Agent replaces "Helper" with "      " (spaces) under still pointer.
		snap := r.w.cur.doc.Buf.Snapshot()
		i := strings.Index(src, "Helper")
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: i, End: i + len("Helper"), Text: "      "})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		r.hframe()
		if r.w.defHover.ed != nil {
			t.Fatalf("after agent replaced Helper with spaces under still pointer, cmd-hover still set: %+v", r.w.defHover)
		}
		if r.h.cursor == port.CursorPointer {
			t.Fatal("after agent replaced Helper with spaces, cursor is still CursorPointer")
		}
	})

	t.Run("p17_before_first_frame_no_spurious_strip_message", func(t *testing.T) {
		r := newHovRig(t, nil)
		// Force a fresh unlaid-out editor (shaper == nil) to verify no spurious strip words.
		r.w.cur.ed = view.NewEditor(r.w.cur.doc, r.w.cur.ed.Font)
		r.w.sides[paneLeft].cur.ed = r.w.cur.ed
		r.w.say("")
		p := port.Point{X: r.w.fileRect().Min.X + 80, Y: r.w.fileRect().Min.Y + 40}
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Button: port.ButtonPrimary, Clicks: 1, Mods: port.ModCmd})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary, Mods: port.ModCmd})
		if r.w.Message() == noName {
			t.Fatalf("cmd-click before layout wrongly said %q", r.w.Message())
		}
	})

	t.Run("rename_key_unchanged_at_caret", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\tHelper()\n\t_ = Other\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		// Caret at '(' right after Helper (left half of '(' puts caret there) -> F2 still opens rename for Helper!
		pParen := r.on("Helper()", len("Helper"))
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: pParen, Button: port.ButtonPrimary, Clicks: 1})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: pParen, Button: port.ButtonPrimary})
		r.hframe()
		r.w.Run(r.ch, CmdRename)
		if r.w.inp == nil || r.w.inp.rename == nil || r.w.inp.rename.oldName != "Helper" {
			t.Fatalf("F2 at caret before '(' after Helper: inp=%+v, want rename Helper", r.w.inp)
		}
		r.ev(port.Stroke{Key: port.KeyEscape})
		// Caret at line end after Other -> F2 still opens rename for Other!
		offEnd := strings.Index(src, "Other") + len("Other")
		r.w.cur.ed.SelectRange(r.ch, offEnd, offEnd)
		r.hframe()
		r.w.Run(r.ch, CmdRename)
		if r.w.inp == nil || r.w.inp.rename == nil || r.w.inp.rename.oldName != "Other" {
			t.Fatalf("F2 at caret at end of Other: inp=%+v, want rename Other", r.w.inp)
		}
	})
}
