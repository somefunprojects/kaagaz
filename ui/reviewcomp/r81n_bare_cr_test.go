package reviewcomp

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// Removed rows split where the diff's lines (bytetext) end, a lone CR
// included, and no row holds a "\r" or a "\n"; each row's bytes in the raw
// base are found again from the rows (baseRowsEnd: copying a run gives the
// file's bytes), and the cut rule counts the same rows (cutBytesEnd).
func TestR81NBareCRRowsAsTheDiffSplits(t *testing.T) {
	for _, raw := range []string{
		"a\r\nb\r\nc\r\n", // CRLF
		"a\nb\rc",         // lone CR inside
		"a\nb\r",          // ends in a lone CR
		"x\r\r\ny\n",      // "\r\r\n": a lone CR, then CRLF
		"\r\r\r",          // three empty rows
		"\\\r\rx ​\nif x {\n}\né\t\\\r",
		"no ending",
	} {
		lf, _ := lfOnly([]byte(raw))
		rows := cutLinesLF(lf)
		var want []string
		bt := bytetext.New([]byte(raw))
		for i := range bt.Lines() {
			want = append(want, string(bytetext.TrimEOL(bt.Line(i))))
		}
		if !slices.Equal(rows, want) {
			t.Errorf("%q: rows %q, want the diff's lines %q", raw, rows, want)
		}
		for _, r := range rows {
			if strings.ContainsAny(r, "\r\n") {
				t.Errorf("%q: a row holds an ending: %q", raw, r)
			}
		}
		if end := baseRowsEnd([]byte(raw), 0, rows); end != len(raw) {
			t.Errorf("%q: rows span %d bytes of the base, want %d", raw, end, len(raw))
		}
		for shown := 1; shown < len(rows); shown++ {
			end := cutBytesEnd([]byte(raw), 0, len(raw), shown, shown)
			if got := baseRowsEnd([]byte(raw), 0, rows[:shown]); end != got {
				t.Errorf("%q: cut after %d rows ends at %d, its rows end at %d", raw, shown, end, got)
			}
		}
	}
}

// A row a lone CR ends has its trailing blanks drawn visibly, as one a "\n"
// ends does.
func TestR81NBareCRTrailingBlanksMarked(t *testing.T) {
	old := []byte("a \rb\t\r\nc")
	lf, _ := lfOnly(old)
	rows := cutLinesLF(lf)
	if !slices.Equal(rows, []string{"a ", "b\t", "c"}) {
		t.Fatalf("rows %q", rows)
	}
	_, o := shownBlanks(nil, lf)
	bl := rowBlanks(lf, len(rows), o)
	if len(bl) != 3 || !slices.Equal(bl[1], [][2]int{{1, 2}}) {
		t.Errorf("rowBlanks %v: the tab before the CR LF not on row 1", bl)
	}
}

// Ruling 3 (2026-12-07): a removed row's base line is the diff's (a lone CR
// ends a line), one line per row, the same for a row alone as in any range.
func TestR81NRowRangeDiffLinesAfterLoneCR(t *testing.T) {
	text := []byte("a\rb\rc\nd\r\r\ne\n")
	rows := []string{"a", "b", "c", "d", "", "e"}
	b := BaseBlock{Text: text, Start: 0, End: len(text), Rows: rows}
	for r0 := range rows {
		for r1 := r0; r1 < len(rows); r1++ {
			_, _, f, l, ok := b.RowRange(r0, r1)
			if !ok || f != r0 || l != r1 {
				t.Errorf("RowRange(%d,%d) lines %d..%d ok=%v, want %d..%d", r0, r1, f, l, ok, r0, r1)
			}
		}
	}
	// a block that starts below lone CRs
	at := strings.Index(string(text), "c")
	b = BaseBlock{Text: text, Start: at, End: len(text), Rows: rows[2:]}
	if _, _, f, l, ok := b.RowRange(0, 3); !ok || f != 2 || l != 5 {
		t.Errorf("block from c: RowRange(0,3) lines %d..%d ok=%v, want 2..5", f, l, ok)
	}
}
