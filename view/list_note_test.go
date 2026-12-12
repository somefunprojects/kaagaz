package view

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// A window with Hide shows none of its lines, only its note rows: one row
// high, dumped as the note, painted, no caret goes into it and no edit is
// made in it. A window with Above paints from First and tells OwnEdit the
// line Above lines higher. A note row is drawn without a sign or a number.
func TestWindowHideAboveNote(t *testing.T) {
	doc := NewDocument("l1\nl2\nl3\nl4\nl5\nl6\n", buffer.Options{})
	var gotFirst, gotLast int
	clip := Item{ID: 1, Kind: TextWindow, EstLines: 3, Text: &TextItem{Doc: doc,
		Window: func(snap *buffer.Snapshot) (Window, bool) {
			n := snap.Text().LineCount()
			return Window{First: 1, Last: n - 3, Above: 1, Blocks: []RowBlock{{Key: 9, Line: 1, Below: true, Lines: []string{"a note"}, BaseLine: -1, Note: true}}}, true
		},
		OwnEdit: func(_ *buffer.Snapshot, first, last int) { gotFirst, gotLast = first, last }}}
	hide := Item{ID: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: doc,
		Window: func(*buffer.Snapshot) (Window, bool) {
			return Window{First: 3, Last: 3, Hide: true, Blocks: []RowBlock{{Key: 9, Line: 3, Below: true, Lines: []string{"shown above"}, BaseLine: -1, Note: true}}}, true
		}}}
	x := newListHarness(t, clip, hide)
	got := x.l.Dump()
	want := []string{"    2\tl2", "  · a note", "    3\tl3", "    4\tl4", "    5\tl5", "  · shown above"}
	if !slices.Equal(got, want) {
		t.Fatalf("dump\n%q\nwant\n%q", got, want)
	}
	c := x.frame()
	var painted []string
	for _, g := range c.glyphs {
		painted = append(painted, g.text)
	}
	if !slices.Contains(painted, "shown above") || !slices.Contains(painted, "a note") {
		t.Fatalf("the notes are not painted: %q", painted)
	}
	ed := x.l.EditorOf(2)
	if h := ed.embedHeight(); h != ToUnits(float64(ed.lineH)) {
		t.Fatalf("a hidden window is %v high, want one row (%v)", h, ToUnits(float64(ed.lineH)))
	}
	if ed.inWindow(nil) {
		t.Fatal("a hidden window takes edits")
	}
	// the caret does not cross into the hidden item
	x.l.FocusItem(x.h, 1)
	if x.l.cross(x.h, false, func(ed *Editor) { ed.enterAt(listHost{x.h}, false, 0) }) {
		t.Fatal("the caret crossed into a window with no line")
	}
	// typing a line in the clipped item: OwnEdit hears of the line above First
	x.l.EditorOf(1).SelectRange(listHost{x.h}, 3, 3) // start of l2
	x.typ("z\n")
	if gotFirst != 0 || gotLast != 5 {
		t.Fatalf("OwnEdit(%d, %d), want (0, 5): the window's own first line is Above lines higher", gotFirst, gotLast)
	}
}

// L3's doubt, closed: when another writer's entry lands between the
// reader's sync and his own edit, the advance has two entries; the line the
// reader typed at the window's last line is still in the window (its
// counts grow to it), and the other writer's line is not.
func TestOwnEditRacedStaysInWindow(t *testing.T) {
	doc := NewDocument(lines(12, "line"), buffer.Options{})
	it, x := excerptOf(t, 1, doc, offOfLine(doc, 5), offOfLine(doc, 7)) // lines 5-6, one line of context: 4-7
	h := newListHarness(t, it)
	ed := h.l.EditorOf(1)
	r0 := ed.rev
	text := ed.text
	// another writer: a line at the top of the file and one just below the window
	foreign, err := change.New(text.Len(), change.Replace{Start: 0, End: 0, Text: "top\n"}, change.Replace{Start: text.LineStart(7), End: text.LineStart(7), Text: "theirs\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: r0, Changes: foreign}); err != nil {
		t.Fatal(err)
	}
	// the reader's edit, made on r0: a new line at the end of the window's last line
	own, err := change.New(text.Len(), change.Replace{Start: text.LineEnd(6), End: text.LineEnd(6), Text: "\nmine"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := doc.Buf.Apply(buffer.Tx{Actor: Human, Base: r0, Changes: own})
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("own edit: %v %v", err, res.Conflicts)
	}
	ed.advance(doc.Buf.Snapshot(), &ownEdit{rev: res.Rev, base: r0})
	snap := doc.Buf.Snapshot()
	f, l, _ := x.Lines(snap)
	shown := snap.Text().Slice(snap.Text().LineStart(f), snap.Text().LineEnd(l)).String()
	if want := "line 4\nline 5\nline 6\nline 7\nmine"; shown != want {
		t.Fatalf("the window shows %q, want %q", shown, want)
	}
	if ed.win.First != f || ed.win.Last != l {
		t.Fatalf("the editor shows lines %d-%d, the excerpt %d-%d", ed.win.First, ed.win.Last, f, l)
	}
}
