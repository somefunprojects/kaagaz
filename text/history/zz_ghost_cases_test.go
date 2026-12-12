package history

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Cases of b-ghost's promise at the text layer: a comment's marker comes
// back with the text undo, redo and move put back, byte for byte, and
// stays detached when that cannot be told truthfully.

func addComment(t *testing.T, b *buffer.Buffer, quote string) marker.ID {
	t.Helper()
	i := strings.Index(text(b), quote)
	if i < 0 || strings.Count(text(b), quote) != 1 {
		t.Fatalf("quote %q not once in %q", quote, text(b))
	}
	mk, err := b.AddMarker(marker.Spec{Start: i, End: i + len(quote), Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
	if err != nil {
		t.Fatal(err)
	}
	return mk.ID
}

// on reports what text the comment is on, or "" if it is detached.
func on(t *testing.T, b *buffer.Buffer, id marker.ID) string {
	t.Helper()
	snap := b.Snapshot()
	mk, ok := snap.Marker(id)
	if !ok {
		t.Fatalf("marker %d gone", id)
	}
	if mk.Deleted || mk.Start == mk.End {
		return ""
	}
	return snap.Text().Slice(mk.Start, mk.End).String()
}

// onAt is on, and where.
func onAt(t *testing.T, b *buffer.Buffer, id marker.ID) (string, int) {
	t.Helper()
	mk, _ := b.Snapshot().Marker(id)
	return on(t, b, id), mk.Start
}

func cut(t *testing.T, b *buffer.Buffer, s string) {
	t.Helper()
	i := strings.Index(text(b), s)
	if i < 0 {
		t.Fatalf("%q not in %q", s, text(b))
	}
	edit(t, b, human, del(i, i+len(s)))
}

func TestGhostCutUndoRedoUndo(t *testing.T) {
	b, h, c := setup("one\ntwo three\nfour\n")
	id := addComment(t, b, "two three")
	cut(t, b, "two three\n")
	if got := on(t, b, id); got != "" {
		t.Fatalf("after cut: on %q", got)
	}
	c.tick(time.Second)
	gUndo(h, human)
	if got := on(t, b, id); got != "two three" {
		t.Fatalf("after undo: on %q, want back on its text", got)
	}
	gRedo(h, human)
	if got := on(t, b, id); got != "" {
		t.Fatalf("after redo: on %q, want detached again", got)
	}
	gUndo(h, human)
	if got := on(t, b, id); got != "two three" {
		t.Fatalf("after second undo: on %q", got)
	}
}

func TestGhostTypeOverOneEndUndo(t *testing.T) {
	b, h, _ := setup("alpha beta gamma\n")
	id := addComment(t, b, "beta gamma")
	i := strings.Index(text(b), "alpha be")
	edit(t, b, human, change.Replace{Start: i, End: i + len("alpha be"), Text: "Q"})
	if got := on(t, b, id); got != "ta gamma" {
		t.Fatalf("after type-over: on %q", got)
	}
	gUndo(h, human)
	if got := on(t, b, id); got != "beta gamma" {
		t.Fatalf("after undo: on %q, want the full range back", got)
	}
}

func TestGhostDeleteLineAndReplaceUndo(t *testing.T) {
	b, h, c := setup("a1\nb2 héllo 😀\nc3\n")
	id := addComment(t, b, "héllo 😀")
	cut(t, b, "b2 héllo 😀\n")
	c.tick(time.Second)
	gUndo(h, human)
	if got := on(t, b, id); got != "héllo 😀" {
		t.Fatalf("delete line, undo: on %q", got)
	}
	// replace in two places at once (find and replace), one inside the comment
	s := text(b)
	i, j := strings.Index(s, "a1"), strings.Index(s, "llo")
	edit(t, b, human, change.Replace{Start: i, End: i + 2, Text: "ZZ"}, change.Replace{Start: j, End: j + 3, Text: "y"})
	if got := on(t, b, id); got != "héy 😀" {
		t.Fatalf("after replace: on %q", got)
	}
	gUndo(h, human)
	if got := on(t, b, id); got != "héllo 😀" {
		t.Fatalf("replace, undo: on %q", got)
	}
}

// Both ends deleted by two edits of two actors, undone in the other order
// than a stack would.
func TestGhostTwoEndsTwoEditsOtherOrder(t *testing.T) {
	b, h, c := setup("xx abc def yy\n")
	id := addComment(t, b, "abc def")
	cut(t, b, "xx ab") // the person: the start
	c.tick(time.Second)
	turn := b.BeginTurn(agent)
	s := text(b)
	i := strings.Index(s, "ef yy")
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(i, i+len("ef yy"))) // the agent: the end
	b.EndTurn(turn)
	gUndo(h, human) // the person's first: the start comes back, the end is still gone
	if got := on(t, b, id); got != "" && !strings.HasPrefix(got, "abc") {
		t.Fatalf("between: on %q", got)
	}
	gUndoTurn(h, turn)
	if got := on(t, b, id); got != "abc def" || text(b) != "xx abc def yy\n" {
		t.Fatalf("after both undone: on %q in %q", got, text(b))
	}
}

func TestGhostAgentNextToCutThenUndo(t *testing.T) {
	b, h, _ := setup("keep; cut me; keep\n")
	id := addComment(t, b, "cut me")
	cut(t, b, "cut me")
	s := text(b)
	i := strings.Index(s, "; ;")
	edit(t, b, agent, ins(i+1, "  "), ins(i+2, "// "))
	gUndo(h, human)
	got, at := onAt(t, b, id)
	if got != "cut me" || strings.Count(text(b), "cut me") != 1 || text(b)[at:at+6] != "cut me" {
		t.Fatalf("on %q at %d in %q", got, at, text(b))
	}
}

// The agent writes the same bytes elsewhere: the comment comes back on
// the bytes the undo put back, not on the agent's copy.
func TestGhostNotOnAgentsEqualBytes(t *testing.T) {
	b, h, _ := setup("first line\nsecond line\n")
	id := addComment(t, b, "first")
	cut(t, b, "first ")
	edit(t, b, agent, ins(len(text(b)), "first \n"))
	gUndo(h, human)
	got, at := onAt(t, b, id)
	if got != "first" || at != 0 {
		t.Fatalf("on %q at %d in %q", got, at, text(b))
	}
}

// A ghost whose undo group fell off the stack: nothing can bring it back.
func TestGhostGroupTrimmedStaysDetached(t *testing.T) {
	c := newClock()
	b := buffer.New(rope.FromString("aaa bbb ccc\n"), buffer.Options{Now: c.now})
	h := New(b, Options{MaxGroups: 1})
	defer h.Close()
	id := addComment(t, b, "bbb")
	cut(t, b, "bbb ")
	c.tick(time.Second)
	edit(t, b, human, ins(0, "x"))
	gUndo(h, human)
	gUndo(h, human)
	if got := on(t, b, id); got != "" {
		t.Fatalf("on %q", got)
	}
	mk, _ := b.Snapshot().Marker(id)
	if !mk.Deleted {
		t.Fatalf("not marked deleted: %+v", mk)
	}
}

// Past the re-stamp: the sweep carries the ghost.
func TestGhostSurvivesRestamp(t *testing.T) {
	b, h, c := setup("head tail\n")
	id := addComment(t, b, "tail")
	cut(t, b, "tail")
	c.tick(time.Second)
	end := len(text(b))
	for i := range 5000 {
		edit(t, b, agent, ins(end+i, "z"))
	}
	if !waitRestamp(b, id) {
		t.Fatal("no re-stamp")
	}
	gUndo(h, human)
	if got := on(t, b, id); got != "tail" {
		t.Fatalf("on %q", got)
	}
}

// waitRestamp waits (2 s at most) for the buffer's background re-stamp
// to move marker id's stamp past the revision it was made at.
func waitRestamp(b *buffer.Buffer, id marker.ID) bool {
	for range 200 {
		if rev, _, ok := b.Snapshot().Markers().Stamp(id); ok && rev > 1 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestGhostMoveLines(t *testing.T) {
	src := "l1 one\nl2 two\nl3 three\nl4 four\n"
	b, h, c := setup(src)
	two, three := addComment(t, b, "two"), addComment(t, b, "three")
	mv := func(line int, up bool) {
		t.Helper()
		c.tick(time.Second)
		s := text(b)
		ls := lineSpans(s)
		blk := ls[line]
		var edits []change.Replace
		if up {
			nb := ls[line-1]
			edits = []change.Replace{{Start: nb[0], End: nb[1]}, {Start: blk[1], End: blk[1], Text: s[nb[0]:nb[1]]}}
		} else {
			nb := ls[line+1]
			edits = []change.Replace{{Start: blk[0], End: blk[0], Text: s[nb[0]:nb[1]]}, {Start: nb[0], End: nb[1]}}
		}
		cs, err := change.New(len(s), edits...)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Apply(moveTx(human, head(b), cs, edits, s)); err != nil {
			t.Fatal(err)
		}
	}
	mv(1, true) // l2 up past l1: l1 (no comment) jumps down
	if text(b) != "l2 two\nl1 one\nl3 three\nl4 four\n" || on(t, b, two) != "two" {
		t.Fatalf("up: %q, two on %q", text(b), on(t, b, two))
	}
	mv(0, false) // l2 back down: l1 jumps up
	mv(2, false) // l3 down past l4
	if on(t, b, three) != "three" {
		t.Fatalf("down: %q, three on %q", text(b), on(t, b, three))
	}
	mv(0, false) // l1 down past l2: the commented line is the one jumped over
	if text(b) != "l2 two\nl1 one\nl4 four\nl3 three\n" || on(t, b, two) != "two" {
		t.Fatalf("jumped over: %q, two on %q", text(b), on(t, b, two))
	}
	for range 4 {
		gUndo(h, human)
	}
	if text(b) != src || on(t, b, two) != "two" || on(t, b, three) != "three" {
		t.Fatalf("undone: %q, two %q, three %q", text(b), on(t, b, two), on(t, b, three))
	}
	for _, id := range []marker.ID{two, three} {
		mk, _ := b.Snapshot().Marker(id)
		if mk.Deleted {
			t.Fatalf("marker %d still deleted", id)
		}
	}
}

// A line whose comment was cut (a ghost's home) is moved over before the
// cut is undone: the undo still brings the comment back on its text.
func TestGhostMoveOverGhostHome(t *testing.T) {
	b, h, c := setup("a1\nb2 gone\nc3\nd4\n")
	id := addComment(t, b, "gone")
	cut(t, b, " gone")
	c.tick(time.Second)
	s := text(b) // a1\nb2\nc3\nd4\n
	ls := lineSpans(s)
	nb, blk := ls[1], ls[2] // c3 up past b2
	edits := []change.Replace{{Start: nb[0], End: nb[1]}, {Start: blk[1], End: blk[1], Text: s[nb[0]:nb[1]]}}
	cs, _ := change.New(len(s), edits...)
	if _, err := b.Apply(moveTx(human, head(b), cs, edits, s)); err != nil {
		t.Fatal(err)
	}
	c.tick(time.Second)
	gUndo(h, human) // the move
	gUndo(h, human) // the cut
	if text(b) != "a1\nb2 gone\nc3\nd4\n" || on(t, b, id) != "gone" {
		t.Fatalf("%q, on %q", text(b), on(t, b, id))
	}
}

// A comment over several lines, a CRLF file, the first and the last line
// moved: the comments on lines jumped over stay on their text.
func TestGhostMoveCRLFRangeEnds(t *testing.T) {
	src := "top\r\nfirst ü\r\nmid\r\nlast é\r\nend\r\n"
	b, h, c := setup(src)
	span := addComment(t, b, "first ü\r\nmid\r\nlast é")
	topC, endC := addComment(t, b, "top"), addComment(t, b, "end")
	crlfLines := func(s string) [][2]int {
		var out [][2]int
		st := 0
		for i := 0; i+1 < len(s); i++ {
			if s[i] == '\r' && s[i+1] == '\n' {
				out = append(out, [2]int{st, i + 2})
				st = i + 2
			}
		}
		return out
	}
	mv := func(line int, up bool) {
		c.tick(time.Second)
		s := text(b)
		ls := crlfLines(s)
		blk := ls[line]
		var edits []change.Replace
		if up {
			nb := ls[line-1]
			edits = []change.Replace{{Start: nb[0], End: nb[1]}, {Start: blk[1], End: blk[1], Text: s[nb[0]:nb[1]]}}
		} else {
			nb := ls[line+1]
			edits = []change.Replace{{Start: blk[0], End: blk[0], Text: s[nb[0]:nb[1]]}, {Start: nb[0], End: nb[1]}}
		}
		cs, _ := change.New(len(s), edits...)
		if _, err := b.Apply(moveTx(human, head(b), cs, edits, s)); err != nil {
			t.Fatal(err)
		}
	}
	mv(1, true)  // "first ü" up past "top": the top of the file
	mv(3, false) // "last é" down past "end": the bottom
	if on(t, b, topC) != "top" || on(t, b, endC) != "end" {
		t.Fatalf("%q: top %q end %q", text(b), on(t, b, topC), on(t, b, endC))
	}
	gUndo(h, human)
	gUndo(h, human)
	if text(b) != src || on(t, b, span) != "first ü\r\nmid\r\nlast é" || on(t, b, topC) != "top" || on(t, b, endC) != "end" {
		t.Fatalf("undone: %q span %q", text(b), on(t, b, span))
	}
}

// Duplicate: the copy carries no comment, the original keeps its own.
func TestGhostDuplicateCopyHasNone(t *testing.T) {
	b, _, _ := setup("x\nnote this\ny\n")
	id := addComment(t, b, "note this")
	i := strings.Index(text(b), "y\n")
	edit(t, b, human, ins(i, "note this\n"))
	if got, at := onAt(t, b, id); got != "note this" || at != 2 {
		t.Fatalf("on %q at %d", got, at)
	}
}

// An agent rewrites text the person's undo would have to take out: the undo
// is refused whole (R60), and the comment on the person's deleted text
// stays detached; nothing is put back, nothing guessed.
func TestGhostUndoRefusedStaysDetached(t *testing.T) {
	b, h, _ := setup("keep foo bar keep\n")
	id := addComment(t, b, "foo bar")
	i := strings.Index(text(b), "foo bar")
	edit(t, b, human, change.Replace{Start: i, End: i + 7, Text: "X"})
	edit(t, b, agent, change.Replace{Start: i, End: i + 1, Text: "Y"})
	res, _ := h.Undo(human)
	if len(res.Conflicts) == 0 || strings.Contains(text(b), "foo") {
		t.Fatalf("premise: the undo was not refused: %q", text(b))
	}
	if got := on(t, b, id); got != "" {
		t.Fatalf("on %q", got)
	}
}

// Three deep: type over the start, cut the new start, cut the rest; three
// undos step back through each state just before the edit undone.
func TestGhostUndoThreeDeep(t *testing.T) {
	b, h, c := setup("alpha beta gamma delta\n")
	id := addComment(t, b, "beta gamma delta")
	var states []string
	step := func(f func()) {
		states = append(states, on(t, b, id))
		f()
		c.tick(time.Second)
	}
	step(func() {
		i := strings.Index(text(b), "alpha be")
		edit(t, b, human, change.Replace{Start: i, End: i + len("alpha be"), Text: "Q"})
	})
	step(func() { cut(t, b, "Qta") })
	step(func() { cut(t, b, " gamma delta") })
	if got := on(t, b, id); got != "" {
		t.Fatalf("all cut: on %q", got)
	}
	for k := len(states) - 1; k >= 0; k-- {
		gUndo(h, human)
		if got := on(t, b, id); got != states[k] {
			t.Fatalf("undo %d: on %q, want %q", len(states)-k, got, states[k])
		}
	}
}
