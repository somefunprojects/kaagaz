package view

// Round-2 reviewer guards for view.Editor.CharInView (6306859ba over 0b1f26ef2).
// Surface (iii): compares CharInView against the painter's rowParts / CharAt
// across LTR cases (wrapped continuation row with caret up=true, row ends,
// tabs, wide CJK, combining clusters, folds, inline Above/Below blocks,
// horizontal scroll, EOF, empty line, wrapped long line > longLineBytes) and
// verifies it moves nothing on the editor or a sibling editor.

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// rev2WideClusterShaper shapes CJK runes as 2*W wide and combines a base rune
// with following combining marks (U+0300..U+036F) into one cluster, as a real
// shaper does.
type rev2WideClusterShaper struct{ W float32 }

func (f rev2WideClusterShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 12, Descent: 4}
}

func (f rev2WideClusterShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	var cl []port.Cluster
	var x float32
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		end := i + n
		for end < len(s) {
			nr, nn := utf8.DecodeRuneInString(s[end:])
			if nr >= 0x0300 && nr <= 0x036F {
				end += nn
				continue
			}
			break
		}
		adv := f.W
		if r >= 0x4E00 && r <= 0x9FFF {
			adv = 2 * f.W
		}
		cl = append(cl, port.Cluster{Byte: int32(i), Len: int32(end - i), X: x, Adv: adv})
		x += adv
		i = end
	}
	return &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{}), Clusters: cl, Width: x}
}

// Guard (Surface iii): CharInView agrees with CharAt and rowParts on LTR
// wrapped continuation rows (even with caret up=true), last char of rows, tabs,
// CJK, combining clusters, folds, inline blocks, horizontal scroll, EOF, empty
// lines, and wrapped long lines; and moves nothing.
func TestZZRev2CharInViewGuardsPainterMatchAndReadOnly(t *testing.T) {
	frame := func(ed *Editor, w, ht float32, sh port.Shaper) {
		ed.Frame(&nopHost{}, port.FrameInfo{Now: time.Now(), Size: port.Point{X: w, Y: ht}, Scale: 2}, &recCanvas{}, sh)
	}

	assertMatchCharAt := func(t *testing.T, ed *Editor, off, wantFrom, wantTo int, label string) {
		t.Helper()
		x, top, ok := ed.CharInView(off)
		if !ok {
			t.Fatalf("%s: CharInView(%d) ok=false", label, off)
		}
		gotFrom, gotTo, hit := ed.CharAt(port.Point{X: x + 1, Y: top + ed.LineHeight()/2})
		if !hit || gotFrom != wantFrom || gotTo != wantTo {
			t.Fatalf("%s: CharInView(%d)=(%v,%v) -> CharAt hit=%v [%d,%d), want [%d,%d)",
				label, off, x, top, hit, gotFrom, gotTo, wantFrom, wantTo)
		}
	}

	t.Run("before_first_frame_false", func(t *testing.T) {
		doc := NewDocument("hello\n", buffer.Options{})
		ed := NewEditor(doc, port.FontSpec{Family: "Mono", Size: 14})
		if x, top, ok := ed.CharInView(0); ok || x != 0 || top != 0 {
			t.Fatalf("before first frame: (%v,%v,%v), want (0,0,false)", x, top, ok)
		}
	})

	t.Run("wrapped_continuation_with_caret_up_and_row_ends", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatWrapsDown\n}\n"
		doc := NewDocument(src, buffer.Options{})
		ed := NewEditor(doc, port.FontSpec{Family: "Mono", Size: 14})
		ed.Wrap = true
		sh := fakeShaper{W: 8}
		frame(ed, 280, 240, sh)

		off := strings.Index(src, "VeryLong")
		l := ed.ln(3)
		if l.rows() < 2 {
			t.Fatalf("premise: line 3 not wrapped (rows=%d)", l.rows())
		}
		r1Start := l.ls + l.row(1).c0()
		if r1Start != off {
			t.Fatalf("premise: row 1 starts at %d, want VeryLong %d", r1Start, off)
		}
		// Force caret to r1Start with up=true (end of row 0).
		ed.SelectRange(&nopHost{}, r1Start, r1Start)
		ed.setUp(r1Start)
		frame(ed, 280, 240, sh)
		if !ed.isUp(r1Start) {
			t.Fatal("premise: caret not up at r1Start")
		}
		// First char of wrapped continuation row must match row 1 despite caret up=true.
		assertMatchCharAt(t, ed, r1Start, r1Start, r1Start+1, "first char of wrapped row 1")
		// Last char of row 0 (the space before VeryLong) and last char of row 1 ('n').
		assertMatchCharAt(t, ed, r1Start-1, r1Start-1, r1Start, "last char of row 0")
		endChar := strings.Index(src, "Down") + 3
		assertMatchCharAt(t, ed, endChar, endChar, endChar+1, "last char of wrapped line")
		// Empty line (line 1) and EOF must not panic and return ok=true.
		emptyOff := strings.Index(src, "\n\n") + 1
		if _, top, ok := ed.CharInView(emptyOff); !ok || top != ed.lineTop(1) {
			t.Fatalf("empty line: top=%v want=%v ok=%v", top, ed.lineTop(1), ok)
		}
		if _, _, ok := ed.CharInView(len(src)); !ok {
			t.Fatal("EOF returned ok=false")
		}
		if _, _, ok := ed.CharInView(-10); !ok {
			t.Fatal("negative off returned ok=false")
		}
		if _, _, ok := ed.CharInView(len(src) + 100); !ok {
			t.Fatal("past-EOF off returned ok=false")
		}
	})

	t.Run("tabs_wide_cjk_and_combining_cluster", func(t *testing.T) {
		const src = "\t中a\u0301b\n"
		doc := NewDocument(src, buffer.Options{})
		ed := NewEditor(doc, port.FontSpec{Family: "Mono", Size: 14})
		ed.Wrap = false
		sh := rev2WideClusterShaper{W: 8}
		frame(ed, 400, 200, sh)

		tabOff := 0
		cjkOff := 1  // "中" = bytes [1, 4)
		combOff := 4 // "a\u0301" = bytes [4, 7)
		bOff := 7    // "b" = bytes [7, 8)
		assertMatchCharAt(t, ed, tabOff, 0, 1, "tab")
		assertMatchCharAt(t, ed, cjkOff, cjkOff, cjkOff+3, "CJK start")
		assertMatchCharAt(t, ed, cjkOff+1, cjkOff, cjkOff+3, "CJK interior byte clipped Left")
		assertMatchCharAt(t, ed, combOff, combOff, combOff+3, "combining cluster start")
		assertMatchCharAt(t, ed, combOff+1, combOff, combOff+3, "combining mark inside merged cluster")
		assertMatchCharAt(t, ed, bOff, bOff, bOff+1, "char after combining cluster")
	})

	t.Run("horizontal_scroll_inline_blocks_and_fold_neighbours", func(t *testing.T) {
		src := "package a\n\nfunc F() {\n\t_ = 1\n\t_ = 2\n}\n\nvar " + strings.Repeat("Z", 60) + ", Target = 1, 2\n"
		doc := NewDocument(src, buffer.Options{})
		doc.Path = "a.go"
		ed := NewEditor(doc, port.FontSpec{Family: "Mono", Size: 14})
		ed.Wrap = false
		ed.Sticky = true
		sh := fakeShaper{W: 8}
		frame(ed, 300, 240, sh)

		// Fold func F() { ... } (lines 2..5).
		fOff := strings.Index(src, "func F")
		ed.SelectRange(&nopHost{}, fOff, fOff)
		frame(ed, 300, 240, sh)
		if !ed.Fold() {
			t.Fatal("premise: Fold() returned false")
		}
		// Add an Above block on line 7 (var ZZZ..., Target) and a Below block on line 6.
		ed.RowBlocks = func(*buffer.Snapshot) []RowBlock {
			return []RowBlock{
				{Key: 1, Line: 7, Below: false, Lines: []string{"- removed 1", "- removed 2"}},
				{Key: 2, Line: 6, Below: true, Lines: []string{"comment line"}},
			}
		}
		targetOff := strings.Index(src, "Target")
		ed.SelectRange(&nopHost{}, targetOff, targetOff)
		frame(ed, 300, 240, sh)
		if ed.scrollX <= 0 {
			t.Fatalf("premise: did not scroll horizontally (scrollX=%v)", ed.scrollX)
		}
		assertMatchCharAt(t, ed, targetOff, targetOff, targetOff+1, "horizontally scrolled + blocks + fold above")
	})

	t.Run("wrapped_long_line_past_longLineBytes", func(t *testing.T) {
		longLine := strings.Repeat("word ", 1000) + "TargetWord\n"
		if len(longLine) <= longLineBytes {
			t.Fatalf("premise: len=%d <= %d", len(longLine), longLineBytes)
		}
		doc := NewDocument(longLine, buffer.Options{})
		ed := NewEditor(doc, port.FontSpec{Family: "Mono", Size: 14})
		ed.Wrap = true
		sh := fakeShaper{W: 8}
		targetOff := strings.Index(longLine, "TargetWord")
		ed.SelectRange(&nopHost{}, targetOff, targetOff)
		frame(ed, 300, 200, sh)
		assertMatchCharAt(t, ed, targetOff, targetOff, targetOff+1, "wrapped long line TargetWord")
	})

	t.Run("moves_nothing_on_synced_editor_or_sibling", func(t *testing.T) {
		const src = "package a\n\nvar " + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + ", Name = 1, 2\n"
		doc := NewDocument(src, buffer.Options{})
		font := port.FontSpec{Family: "Mono", Size: 14}
		ed1, ed2 := NewEditor(doc, font), NewEditor(doc, font)
		ed1.Wrap, ed2.Wrap = false, false
		sh := fakeShaper{W: 8}
		off := strings.Index(src, "Name")
		ed1.SelectRange(&nopHost{}, off, off)
		frame(ed1, 300, 200, sh)
		frame(ed2, 300, 200, sh)

		sy1, sx1, sel1 := ed1.ScrollY(), ed1.scrollX, ed1.Selections()
		cg1, _ := ed1.CaretGeom()
		sy2, sx2, sel2, rev2 := ed2.ScrollY(), ed2.scrollX, ed2.Selections(), ed2.rev

		if _, _, ok := ed1.CharInView(0); !ok {
			t.Fatal("CharInView(0) ok=false")
		}
		if _, _, ok := ed1.CharInView(off); !ok {
			t.Fatal("CharInView(off) ok=false")
		}
		cg1After, _ := ed1.CaretGeom()
		if ed1.ScrollY() != sy1 || ed1.scrollX != sx1 || ed1.Selections().Main() != sel1.Main() || cg1After != cg1 {
			t.Fatalf("CharInView mutated ed1: scroll (%v,%v)->(%v,%v) sel %v->%v cg %v->%v",
				sy1, sx1, ed1.ScrollY(), ed1.scrollX, sel1.Main(), ed1.Selections().Main(), cg1, cg1After)
		}
		if ed2.ScrollY() != sy2 || ed2.scrollX != sx2 || ed2.Selections().Main() != sel2.Main() || ed2.rev != rev2 {
			t.Fatalf("CharInView mutated sibling ed2")
		}
		// Foreign edit + CharInView on ed1 does not advance ed2.
		s := doc.Buf.Snapshot()
		cs, err := change.New(s.Text().Len(), change.Replace{Start: s.Text().Len(), End: s.Text().Len(), Text: "// x\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if _, _, ok := ed1.CharInView(0); !ok {
			t.Fatal("CharInView(0) after foreign edit ok=false")
		}
		if ed2.rev != rev2 {
			t.Fatalf("ed1.CharInView advanced sibling ed2 rev %v -> %v", rev2, ed2.rev)
		}
	})
}
