package comments

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
)

// rev-ghost: a draft over three lines (R56b); the middle line moves down
// one (move line: the line below is taken out and put back above it, a
// self Restore, as view's moveLines sends it). The Book must not report
// the draft on "aa\ncc" (text it was never on): Orphaned, or on its own
// text.
func TestRevGhostBookMoveInsideDraft(t *testing.T) {
	src := "aa\nbb\ncc\ndd\n"
	b, buf, _ := ghostSetup(t, src)
	d := must(b.Add("a.go", sel(buf, 0, 8), "these three", Human))(t)
	edits := []change.Replace{{Start: 3, End: 3, Text: "cc\n"}, {Start: 6, End: 9}}
	cs, err := change.New(len(src), edits...)
	if err != nil {
		t.Fatal(err)
	}
	at, _ := cs.MapPos(3, 0, change.Simple)
	if _, err := buf.Apply(buffer.Tx{Actor: 1, Base: buf.Snapshot().Rev(), Changes: cs, Group: buffer.GroupNew,
		Restores: []marker.Restore{{From: 6, To: 9, At: at}}}); err != nil {
		t.Fatal(err)
	}
	if str(buf) != "aa\ncc\nbb\ndd\n" {
		t.Fatalf("premise: %q", str(buf))
	}
	v, _ := b.Get(d.ID)
	if v.Status != Orphaned && str(buf)[v.Start:v.End] != "aa\nbb\ncc" {
		t.Fatalf("moved: draft %v on %q, made on %q", v.Status, str(buf)[v.Start:v.End], "aa\nbb\ncc")
	}
}

// rev-ghost: a comment on an empty line; the last line moves up past it
// (the empty line goes to the file's end). Admitted: detached. It must not
// be Current on the line that moved up into its place.
func TestRevGhostBookEmptyLineMovedToEnd(t *testing.T) {
	src := "aa\n\nbb"
	b, buf, h := ghostSetup(t, src)
	c := must(b.Add("a.go", sel(buf, 3, 3), "why empty?", Human))(t)
	// as view's moveLines sends it: "\n" (the empty line's break) out, and
	// back after bb, with its break first
	edits := []change.Replace{{Start: 3, End: 4}, {Start: 6, End: 6, Text: "\n"}}
	cs, err := change.New(len(src), edits...)
	if err != nil {
		t.Fatal(err)
	}
	at, _ := cs.MapPos(6, 0, change.Simple)
	if _, err := buf.Apply(buffer.Tx{Actor: 1, Base: buf.Snapshot().Rev(), Changes: cs, Group: buffer.GroupNew,
		Restores: []marker.Restore{{From: 3, To: 4, At: at + 1}}}); err != nil {
		t.Fatal(err)
	}
	if str(buf) != "aa\nbb\n" {
		t.Fatalf("premise: %q", str(buf))
	}
	v, _ := b.Get(c.ID)
	if v.Status != Orphaned && v.Start < len(str(buf)) {
		t.Errorf("moved: the empty line's comment is %v at %d (%q): on line bb", v.Status, v.Start, str(buf)[v.Start:])
	}
	must(hUndo(h)(1))(t)
	v, _ = b.Get(c.ID)
	if v.Status == Orphaned || v.Start != 3 {
		t.Errorf("undone: %v at %d in %q", v.Status, v.Start, str(buf))
	}
}
