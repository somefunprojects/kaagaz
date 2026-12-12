package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// marked text: "|" a caret, "[" ... "]" a selection from [ to ], "⟨" ... "⟩"
// a selection from ⟩ back to ⟨.
func parseMarked(s string) (string, []selection.Range) {
	var b strings.Builder
	var rs []selection.Range
	open := -1
	for _, c := range s {
		switch c {
		case '|':
			rs = append(rs, selection.Caret(b.Len()))
		case '[', '⟨':
			open = b.Len()
		case ']':
			rs = append(rs, selection.Range{Anchor: open, Head: b.Len()})
		case '⟩':
			rs = append(rs, selection.Range{Anchor: b.Len(), Head: open})
		default:
			b.WriteRune(c)
		}
	}
	return b.String(), rs
}

func (x *harness) marked() string {
	text := x.text()
	type mk struct {
		at int
		s  string
	}
	var ms []mk
	for _, r := range x.ed.Selections().Ranges() {
		switch {
		case r.Empty():
			ms = append(ms, mk{r.Head, "|"})
		case r.Anchor < r.Head:
			ms = append(ms, mk{r.Anchor, "["}, mk{r.Head, "]"})
		default:
			ms = append(ms, mk{r.Head, "⟨"}, mk{r.Anchor, "⟩"})
		}
	}
	var b strings.Builder
	k := 0
	for i := 0; i <= len(text); i++ {
		for k < len(ms) && ms[k].at == i {
			b.WriteString(ms[k].s)
			k++
		}
		if i < len(text) {
			b.WriteByte(text[i])
		}
	}
	return b.String()
}

func lineHarness(t *testing.T, path, s string) *harness {
	text, rs := parseMarked(s)
	x := newHarnessDoc(t, func(o buffer.Options) *Document { d := NewDocument(text, o); d.Path = path; return d })
	x.setSel(0, rs...)
	return x
}

// checkLine runs cmd on before, wants after, and one undo gives back the
// text and the selections exactly.
func checkLine(t *testing.T, path, cmd, before, after string) {
	t.Helper()
	x := lineHarness(t, path, before)
	x.do(cmd)
	if got := x.marked(); got != after {
		t.Errorf("%s on %q:\n got %q\nwant %q", cmd, before, got, after)
	}
	x.do("edit.undo")
	if got := x.marked(); got != before {
		t.Errorf("%s on %q, undone once:\n got %q\nwant %q", cmd, before, got, before)
	}
}

func TestLineCommandsCursors(t *testing.T) {
	for _, c := range []struct{ cmd, before, after string }{
		// three cursors on three separate lines
		{"edit.moveLineUp", "a\nb|\nc\nd|\ne\nf|\n", "b|\na\nd|\nc\nf|\ne\n"},
		{"edit.moveLineDown", "a|\nb\nc|\nd\ne|\nf\n", "b\na|\nd\nc|\nf\ne|\n"},
		// three cursors on three neighbouring lines move together
		{"edit.moveLineUp", "a\nb|\nc|\nd|\ne\n", "b|\nc|\nd|\na\ne\n"},
		{"edit.moveLineDown", "a\nb|\nc|\nd|\ne\n", "a\ne\nb|\nc|\nd|\n"},
		// two cursors on one line: the line once
		{"edit.moveLineUp", "a\nb|b|\nc\n", "b|b|\na\nc\n"},
		{"edit.moveLineDown", "a\nb|b|\nc\n", "a\nc\nb|b|\n"},
		{"edit.copyLineDown", "a\nb|b|\nc\n", "a\nbb\nb|b|\nc\n"},
		{"edit.copyLineUp", "a\nb|b|\nc\n", "a\nb|b|\nbb\nc\n"},
		{"edit.duplicate", "a\nb|b|\nc\n", "a\nbb\nb|b|\nc\n"},
		{"edit.deleteLine", "a\nb|b|\nc\n", "a\nc|\n"}, // the column of the first cursor
		{"edit.insertLineBelow", "a\nb|b|\nc\n", "a\nbb\n|\nc\n"},
		{"edit.insertLineAbove", "a\nb|b|\nc\n", "a\n|\nbb\nc\n"},
		// a selection over four lines and a cursor elsewhere
		{"edit.moveLineUp", "0\n1\n[a\nb\nc\nd]\ne\nf|\ng\n", "0\n[a\nb\nc\nd]\n1\nf|\ne\ng\n"},
		{"edit.moveLineDown", "0\n[a\nb\nc\nd]\ne\nf|\ng\n", "0\ne\n[a\nb\nc\nd]\ng\nf|\n"},
		{"edit.moveLineDown", "0\n[a\nb\nc\nd]\ne\nf|\ng\nh\n", "0\ne\n[a\nb\nc\nd]\ng\nf|\nh\n"},
		{"edit.copyLineDown", "0\n[a\nb\nc\nd]\ne\nf|\n", "0\na\nb\nc\nd\n[a\nb\nc\nd]\ne\nf\nf|\n"},
		{"edit.copyLineUp", "0\n[a\nb\nc\nd]\ne\nf|\n", "0\n[a\nb\nc\nd]\na\nb\nc\nd\ne\nf|\nf\n"},
		{"edit.deleteLine", "0\n[a\nb\nc\nd]\ne\nf|\ng\n", "0\ne|\ng|\n"},
		{"edit.insertLineBelow", "0\n[a\nb\nc\nd]\ne\nf|\n", "0\na\nb\nc\nd\n|\ne\nf\n|\n"},
		{"edit.insertLineAbove", "0\n[a\nb\nc\nd]\ne\nf|\n", "0\n|\na\nb\nc\nd\ne\n|\nf\n"},
		// a selection ending at a line's start does not touch that line
		{"edit.moveLineUp", "0\n[a\n]b\n", "[a\n]0\nb\n"},
		{"edit.moveLineDown", "[a\n]b\nc\n", "b\n[a\n]c\n"},
		{"edit.deleteLine", "[a\n]b\nc\n", "|b\nc\n"},
		// a backward selection keeps its direction
		{"edit.moveLineUp", "0\n⟨ab⟩\n", "⟨ab⟩\n0\n"},
		// JetBrains' duplicate: a selection is copied after itself and selected there
		{"edit.duplicate", "x[ab]y\n", "xab[ab]y\n"},
		{"edit.duplicate", "x[ab]y\nc|\n", "xab[ab]y\nc\nc|\n"},
		{"edit.duplicate", "[a\n]b\n", "a\n[a\n]b\n"},
	} {
		checkLine(t, "", c.cmd, c.before, c.after)
	}
}

// The text's edges: nothing moves (no cursor moves, the text is the same
// and nothing is said); an empty text; a last line with no line break; the
// copy keeps the column.
func TestLineCommandsEdges(t *testing.T) {
	for _, c := range []struct{ cmd, before string }{
		{"edit.moveLineUp", "a|\nb\n"},
		{"edit.moveLineUp", "a|\nb|\n"}, // one cursor at the edge: none moves
		{"edit.moveLineDown", "a\nb\n|"},
		{"edit.moveLineDown", "a\nb|"},
		{"edit.moveLineUp", "|"},
		{"edit.moveLineDown", "|"},
	} {
		x := lineHarness(t, "", c.before)
		res, _ := x.ed.Exec(x.host, c.cmd, Args{})
		if got := x.marked(); got != c.before || res != Failed || x.ed.msg != "" {
			t.Errorf("%s on %q: %q, %v, msg %q", c.cmd, c.before, got, res, x.ed.msg)
		}
		if u, _ := x.doc.Hist.Groups(Human); len(u) != 0 {
			t.Errorf("%s on %q left an undo step", c.cmd, c.before)
		}
	}
	for _, c := range []struct{ cmd, before, after string }{
		// no line break at the end: the break stays at the same place
		{"edit.moveLineUp", "a\nb|", "b|\na"},
		{"edit.moveLineDown", "a|\nb", "b\na|"},
		{"edit.moveLineUp", "a\n|", "|\na"},
		{"edit.copyLineDown", "a\nb|", "a\nb\nb|"},
		{"edit.copyLineUp", "a\nb|", "a\nb|\nb"},
		{"edit.duplicate", "a\nb|", "a\nb\nb|"},
		{"edit.deleteLine", "a\nb|", "a|"},
		{"edit.deleteLine", "a|", "|"},
		{"edit.deleteLine", "|", "|"},
		{"edit.insertLineBelow", "a|", "a\n|"},
		{"edit.insertLineAbove", "a|", "|\na"},
		{"edit.insertLineBelow", "|", "\n|"},
		{"edit.copyLineDown", "|", "\n|"},
		// the column: delete keeps it on the line that comes up
		{"edit.deleteLine", "abc|d\nxy\nlonger\n", "xy|\nlonger\n"},
		{"edit.deleteLine", "ab|cd\nxyzw\n", "xy|zw\n"},
		{"edit.deleteLine", "abcd\nxy|\n", "abcd\n|"},
		{"edit.deleteLine", "abcd\nxy|", "ab|cd"},
		{"edit.copyLineDown", "ab|c\n", "abc\nab|c\n"},
		// non-ASCII and wide characters
		{"edit.moveLineUp", "日本\né|ü\n", "é|ü\n日本\n"},
		{"edit.deleteLine", "日本語|\n日本\n", "日本|\n"},
		{"edit.duplicate", "😀|\n", "😀\n😀|\n"},
	} {
		checkLine(t, "", c.cmd, c.before, c.after)
	}
}

// CRLF: no pair is split, the file's line endings stay, a break the command
// adds is the file's.
func TestLineCommandsCRLF(t *testing.T) {
	for _, c := range []struct{ cmd, before, after string }{
		{"edit.moveLineUp", "a\r\nb|\r\nc", "b|\r\na\r\nc"},
		{"edit.moveLineUp", "a\r\nb\r\nc|", "a\r\nc|\r\nb"},
		{"edit.moveLineDown", "a|\r\nb\r\nc", "b\r\na|\r\nc"},
		{"edit.moveLineDown", "a\r\nb|\r\nc", "a\r\nc\r\nb|"},
		{"edit.copyLineDown", "a\r\nb|", "a\r\nb\r\nb|"},
		{"edit.copyLineUp", "a|\r\nb", "a|\r\na\r\nb"},
		{"edit.deleteLine", "a\r\nb|", "a|"},
		{"edit.deleteLine", "a|\r\nb", "b|"},
		{"edit.insertLineBelow", "a|\r\nb", "a\r\n|\r\nb"},
		{"edit.insertLineAbove", "a\r\nb|", "a\r\n|\r\nb"},
	} {
		checkLine(t, "", c.cmd, c.before, c.after)
	}
}

// Insert line takes the indentation enter would give: the line's, one
// level more after an opener (below); above, the line's own.
func TestLineInsertIndents(t *testing.T) {
	for _, c := range []struct{ path, cmd, before, after string }{
		{"a.go", "edit.insertLineBelow", "func A() {|\n}\n", "func A() {\n\t|\n}\n"},
		{"a.go", "edit.insertLineBelow", "func A() {\n\tx|()\n}\n", "func A() {\n\tx()\n\t|\n}\n"},
		{"a.go", "edit.insertLineAbove", "func A() {\n\tx|()\n}\n", "func A() {\n\t|\n\tx()\n}\n"},
		{"a.js", "edit.insertLineBelow", "if (a) {\n  b|\n}\n", "if (a) {\n  b\n  |\n}\n"},
		{"a.js", "edit.insertLineBelow", "if (a) {|\n  b\n}\n", "if (a) {\n  |\n  b\n}\n"},
		{"a.js", "edit.insertLineAbove", "  |b\n", "  |\n  b\n"},
	} {
		checkLine(t, c.path, c.cmd, c.before, c.after)
	}
	// the blanks of an inserted line go as enter's do when the caret leaves
	x := lineHarness(t, "a.go", "func A() {|\n}\n")
	x.do("edit.insertLineBelow")
	x.do("cursor.lineUp")
	if got := x.text(); got != "func A() {\n\n}\n" {
		t.Errorf("the inserted line's blanks stay: %q", got)
	}
}

// Each press is one undo step: 30 presses of move line, 30 undos (as both
// editors: every move is its own step).
func TestLineMoveRepeatUndo(t *testing.T) {
	src := lines(40, "l")
	x := lineHarness(t, "", src+"|")
	var seen []string
	for range 30 {
		seen = append(seen, x.marked())
		x.do("edit.moveLineUp")
	}
	if u, _ := x.doc.Hist.Groups(Human); len(u) != 30 {
		t.Fatalf("%d undo steps for 30 presses", len(u))
	}
	for i := 29; i >= 0; i-- {
		x.do("edit.undo")
		if got := x.marked(); got != seen[i] {
			t.Fatalf("undo %d: %q, want %q", 30-i, got, seen[i])
		}
	}
}

// A locked text (the review's rows, a file that cannot be written) is not
// edited by any line command, and says why.
func TestLineCommandsLocked(t *testing.T) {
	for _, cmd := range LineCommands {
		x := lineHarness(t, "", "a\nb|\nc\n")
		x.ed.Locked = "this text is read-only"
		if res, _ := x.ed.Exec(x.host, cmd, Args{}); res != Failed || x.text() != "a\nb\nc\n" || x.ed.msg != x.ed.Locked {
			t.Errorf("%s on a locked text: %v %q %q", cmd, res, x.text(), x.ed.msg)
		}
	}
}

// A comment's marker on a line follows it: moved, copied (it stays on the
// original) and deleted (collapsed: the comment is kept, as on any delete).
func TestLineCommandsKeepAnchors(t *testing.T) {
	spec := func(s, e int) marker.Spec {
		return marker.Spec{Start: s, End: e, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse}
	}
	for _, c := range []struct {
		cmd, before string
		on          string // the text the marker covers, before and after
	}{
		{"edit.moveLineUp", "aa\nbb|\ncc\n", "bb"},
		{"edit.moveLineDown", "aa\nbb|\ncc\n", "bb"},
		{"edit.moveLineDown", "aa\nbb|\ncc", "bb"},
		{"edit.moveLineUp", "aa\nbb\ncc|", "cc"},
		{"edit.copyLineDown", "aa\nbb|\ncc\n", "bb"},
		{"edit.copyLineUp", "aa\nbb|\ncc\n", "bb"},
		{"edit.duplicate", "aa\nbb|\ncc\n", "bb"},
		{"edit.insertLineBelow", "aa\nbb|\ncc\n", "bb"},
		{"edit.insertLineAbove", "aa\nbb|\ncc\n", "bb"},
	} {
		x := lineHarness(t, "", c.before)
		at := strings.Index(x.text(), c.on)
		mk, err := x.doc.Buf.AddMarker(spec(at, at+len(c.on)))
		if err != nil {
			t.Fatal(err)
		}
		x.do(c.cmd)
		s := x.doc.Buf.Snapshot()
		m, ok := s.Marker(mk.ID)
		if !ok || m.Deleted || s.Text().Slice(m.Start, m.End).String() != c.on {
			t.Errorf("%s on %q: the marker on %q is %+v (%q)", c.cmd, c.before, c.on, m, s.Text().Slice(m.Start, m.End).String())
		}
		// and the line under it is the one the caret is on
		if p := s.Text().OffsetToPoint(m.Start).Line; c.cmd == "edit.moveLineUp" || c.cmd == "edit.moveLineDown" {
			if cl := s.Text().OffsetToPoint(x.ed.Selections().Main().Head).Line; cl != p {
				t.Errorf("%s: the marker is on line %d, the caret on %d", c.cmd, p, cl)
			}
		}
	}
	// deleted: the marker collapses and stays (the comment is kept)
	x := lineHarness(t, "", "aa\nbb|\ncc\n")
	mk, _ := x.doc.Buf.AddMarker(spec(3, 5))
	x.do("edit.deleteLine")
	if m, ok := x.doc.Buf.Snapshot().Marker(mk.ID); !ok || m.Start != m.End {
		t.Errorf("a deleted line's marker: %+v %v", m, ok)
	}
}

// An agent edit lands between two presses: the person's undo takes back
// only the person's move; the agent's line stays.
func TestLineMoveAgentBetween(t *testing.T) {
	x := lineHarness(t, "", "a\nb\nc\nd|\n")
	x.do("edit.moveLineUp")
	x.now = x.now.Add(time.Second)
	cs, _ := change.New(len(x.text()), change.Replace{Start: 0, End: 0, Text: "AGENT\n"})
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: x.doc.Buf.Snapshot().Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.do("edit.moveLineUp")
	if got := x.marked(); got != "AGENT\na\nd|\nb\nc\n" {
		t.Fatalf("after: %q", got)
	}
	x.do("edit.undo")
	if got := x.marked(); got != "AGENT\na\nb\nd|\nc\n" {
		t.Fatalf("one undo: %q", got)
	}
	x.do("edit.undo")
	if got := x.marked(); got != "AGENT\na\nb\nc\nd|\n" {
		t.Fatalf("two undos: %q", got)
	}
}

// An agent edit lands between the person's sync and the move's commit:
// the move is still one step of the person's, the selection still on the
// moved line.
func TestLineMoveRacedAgent(t *testing.T) {
	x := lineHarness(t, "", "a\nb\nc|\n")
	x.ed.sync()
	r0 := x.ed.rev
	cs, _ := change.New(len(x.text()), change.Replace{Start: 0, End: 0, Text: "AG\n"})
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: r0, Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.ed.inFrame = true // the editor has not seen it yet
	res := x.ed.moveLines(true)
	x.ed.inFrame = false
	x.ed.sync()
	if got := x.marked(); res != Done || got != "AG\na\nc|\nb\n" {
		t.Fatalf("raced move: %v %q", res, got)
	}
	x.do("edit.undo")
	if got := x.text(); got != "AG\na\nb\nc\n" {
		t.Fatalf("undo: %q", got)
	}
}

// A one-line input binds no line command: VS Code's and JetBrains' keys
// all reach the editor's table in a file, none in the input slot.
func TestLineCommandKeys(t *testing.T) {
	for _, c := range []struct {
		src  Source
		keys map[string]string
	}{
		{vsAfterRekey(),
			map[string]string{"alt-up": "edit.moveLineUp", "alt-down": "edit.moveLineDown",
				"alt-shift-down": "edit.copyLineDown", "alt-shift-up": "edit.copyLineUp", "cmd-shift-k": "edit.deleteLine",
				"cmd-enter": "edit.insertLineBelow", "cmd-shift-enter": "edit.insertLineAbove"}},
		{JetBrainsKeymap, map[string]string{"alt-shift-up": "edit.moveLineUp", "alt-shift-down": "edit.moveLineDown",
			"cmd-d": "edit.duplicate", "cmd-backspace": "edit.deleteLine", "shift-enter": "edit.insertLineBelow", "cmd-alt-enter": "edit.insertLineAbove"}},
	} {
		got := map[string]string{}
		for _, b := range c.src.Bindings {
			for k := range c.keys {
				if b.Keys == k {
					if got[k] != "" {
						t.Errorf("%s: %s bound twice", c.src.Name, k)
					}
					got[k] = b.Command
				}
			}
		}
		for k, want := range c.keys {
			if got[k] != want {
				t.Errorf("%s: %s runs %q, want %q", c.src.Name, k, got[k], want)
			}
		}
		if _, err := NewKeymapLayer(c.src); err != nil {
			t.Errorf("%s: %v", c.src.Name, err)
		}
	}
	// the keys run the commands through the layer
	x := newHarnessDoc(t, func(o buffer.Options) *Document { return NewDocument("a\nb\n", o) })
	l, err := NewKeymapLayer(JetBrainsKeymap)
	if err != nil {
		t.Fatal(err)
	}
	x.ed.Input = l
	x.setSel(0, selection.Caret(2))
	x.ed.Event(x.host, port.KeyEvent{Key: port.KeyUp, Mods: port.ModAlt | port.ModShift})
	if got := x.marked(); got != "|b\na\n" {
		t.Fatalf("JetBrains alt-shift-up: %q", got)
	}
}

// In an excerpt the window's first and last lines are the edges: nothing
// moves past them (the strip says why), nothing outside the window is
// written, and a delete or copy at the last line keeps the line after the
// window as it was.
func TestLineCommandsExcerpt(t *testing.T) {
	type step struct {
		cmd  string
		line int // 0-based line of the caret
		want string
		msg  string
	}
	src := lines(12, "line")
	// lines 5-6, one line of context: 0-based lines 3..6
	for _, c := range []step{
		{"edit.moveLineUp", 3, src, "Cannot move: no line above in this excerpt"},
		{"edit.moveLineDown", 6, src, "Cannot move: no line below in this excerpt"},
		{"edit.moveLineUp", 4, strings.Replace(src, "line 4\nline 5\n", "line 5\nline 4\n", 1), ""},
		{"edit.moveLineUp", 6, strings.Replace(src, "line 6\nline 7\n", "line 7\nline 6\n", 1), ""},
		{"edit.moveLineDown", 5, strings.Replace(src, "line 6\nline 7\n", "line 7\nline 6\n", 1), ""},
		{"edit.moveLineDown", 3, strings.Replace(src, "line 4\nline 5\n", "line 5\nline 4\n", 1), ""},
		{"edit.deleteLine", 6, strings.Replace(src, "line 7\n", "", 1), ""},
		{"edit.deleteLine", 3, strings.Replace(src, "line 4\n", "", 1), ""},
		{"edit.copyLineDown", 6, strings.Replace(src, "line 7\n", "line 7\nline 7\n", 1), ""},
		{"edit.copyLineUp", 3, strings.Replace(src, "line 4\n", "line 4\nline 4\n", 1), ""},
		{"edit.insertLineBelow", 6, strings.Replace(src, "line 7\n", "line 7\n\n", 1), ""},
		{"edit.insertLineAbove", 3, strings.Replace(src, "line 4\n", "\nline 4\n", 1), ""},
	} {
		doc := NewDocument(src, buffer.Options{})
		it, _ := excerptOf(t, 1, doc, offOfLine(doc, 5), offOfLine(doc, 7))
		h := newListHarness(t, it)
		ed := h.l.EditorOf(1)
		if ed.win.First != 3 || ed.win.Last != 6 {
			t.Fatalf("the window is %d-%d", ed.win.First, ed.win.Last)
		}
		at := doc.Buf.Snapshot().Text().LineStart(c.line)
		ed.SelectRange(listHost{h.h}, at, at)
		ed.Exec(listHost{h.h}, c.cmd, Args{})
		if got := doc.Buf.Snapshot().Text().String(); got != c.want || ed.msg != c.msg {
			t.Errorf("%s at line %d: %q (msg %q), want %q (msg %q)", c.cmd, c.line, got, ed.msg, c.want, c.msg)
		}
	}
	// the window's only line deleted: it is left empty, the window keeps it
	doc := NewDocument(src, buffer.Options{})
	it, x := excerptOf(t, 1, doc, offOfLine(doc, 5), offOfLine(doc, 6))
	h := newListHarness(t, it)
	ed := h.l.EditorOf(1)
	at := doc.Buf.Snapshot().Text().LineStart(ed.win.First)
	ed.SelectRange(listHost{h.h}, at, doc.Buf.Snapshot().Text().LineEnd(ed.win.Last))
	ed.Exec(listHost{h.h}, "edit.deleteLine", Args{})
	f, l, ok := x.Lines(doc.Buf.Snapshot())
	if got := doc.Buf.Snapshot().Text().String(); !ok || got != strings.Replace(src, "line 4\nline 5\nline 6\n", "\n", 1) {
		t.Errorf("the whole window deleted: %q (window %d-%d %v)", got, f, l, ok)
	}
}

// R110: a moved line the frame no longer shows undoes on the first press
// and scrolls back to it.
func TestLineMoveUndoOutOfSight(t *testing.T) {
	src := lines(300, "l")
	x := lineHarness(t, "", src)
	tx := x.doc.Buf.Snapshot().Text()
	x.setSel(0, selection.Caret(tx.LineStart(20)))
	x.do("edit.moveLineUp")
	x.setSel(0, selection.Caret(tx.LineStart(280)))
	x.ed.ScrolledVertically()
	x.ed.Exec(x.host, "cursor.docEnd", Args{})
	x.frame()
	x.ed.Exec(x.host, "edit.undo", Args{})
	if x.text() != src {
		t.Fatal("the first press did not undo an out-of-sight line move")
	}
	if x.ed.UndoPending() {
		t.Fatal("R110: UndoPending must be false")
	}
}

// Each press on a 10 MB file is quick (the brief's bar: under 16 ms).
func TestLineCommandsBigFile(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("big input: the full tier")
	}
	src := strings.Repeat("\tfunc a(x int) { return x * 2 } // some words here\n", 10<<20/52)
	x := lineHarness(t, "a.go", src)
	mid := x.doc.Buf.Snapshot().Text().LineStart(100000)
	for _, cmd := range []string{"edit.moveLineUp", "edit.moveLineDown", "edit.duplicate", "edit.copyLineUp", "edit.copyLineDown",
		"edit.deleteLine", "edit.insertLineBelow", "edit.insertLineAbove", "edit.undo"} {
		x.setSel(0, selection.Caret(mid), selection.Caret(mid+5_000_000))
		t0 := time.Now()
		x.ed.Exec(x.host, cmd, Args{})
		if d := time.Since(t0); d > loadbudget.Budget(16*time.Millisecond) {
			t.Errorf("%s took %v", cmd, d)
		} else {
			t.Logf("%s %v", cmd, d)
		}
	}
}

// vsAfterRekey is VSCodeKeymap with VSCodeLineKeysAfterRekey, once.
func vsAfterRekey() Source {
	out := Source{Name: "vscode after the rekey", Bindings: slices.Clone(VSCodeKeymap.Bindings)}
	for _, b := range VSCodeLineKeysAfterRekey {
		if !slices.ContainsFunc(out.Bindings, func(o Binding) bool { return o.Keys == b.Keys }) {
			out.Bindings = append(out.Bindings, b)
		}
	}
	return out
}

// TestLineMoveRefusedOverComment was retired by b-ghost (R90(4) retired):
// a move carries the comments; see TestGhostMoveCarriesComments.
