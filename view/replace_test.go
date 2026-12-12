package view

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// editPoints' one pass agrees with OffsetToPoint, many edits or few, on
// texts of many chunks, with edits at line starts, ends and the text's end.
func TestEditPointsAgree(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 40 {
		var b strings.Builder
		for range r.IntN(20000) {
			switch r.IntN(6) {
			case 0:
				b.WriteString("\n")
			case 1:
				b.WriteString("é")
			default:
				b.WriteByte('a' + byte(r.IntN(3)))
			}
		}
		s := b.String()
		text := rope.FromString(s)
		var eds []change.Replace
		at := 0
		for at < len(s) && len(eds) < 500 {
			a := at + r.IntN(40)
			if a > len(s) {
				break
			}
			z := min(len(s), a+r.IntN(5))
			eds = append(eds, change.Replace{Start: a, End: z})
			at = z
		}
		if n%5 == 0 {
			eds = append(eds, change.Replace{Start: len(s), End: len(s)})
		}
		got := editPoints(text, eds)
		for i, ed := range eds {
			if want := [2]rope.Point{text.OffsetToPoint(ed.Start), text.OffsetToPoint(ed.End)}; got[i] != want {
				t.Fatalf("text %d edit %d %v: %v, want %v", n, i, ed, got[i], want)
			}
		}
	}
}

// Replace refuses a base the text has left (an agent's edit since): stale,
// nothing applied; at the head it is one undo group; a read-only text says
// why typing would not.
func TestReplaceStaleAndOneGroup(t *testing.T) {
	x := newHarness(t, "beta beta\nbeta\n")
	base := x.doc.Buf.Snapshot().Rev()
	if _, err := x.ed.AgentReplace(0, 0, "x"); err != nil {
		t.Fatal(err)
	}
	eds := []change.Replace{{Start: 0, End: 4, Text: "B"}}
	if res := x.ed.Replace(x.host, base, eds, ReplaceOpts{}); !res.Stale || x.ed.Text() != "xbeta beta\nbeta\n" {
		t.Fatalf("stale base: %+v %q", res, x.ed.Text())
	}
	head := x.doc.Buf.Snapshot().Rev()
	eds = []change.Replace{{Start: 1, End: 5, Text: "B"}, {Start: 6, End: 10, Text: "B"}, {Start: 11, End: 15, Text: "B"}}
	if res := x.ed.Replace(x.host, head, eds, ReplaceOpts{}); res.Stale || res.Why != "" || x.ed.Text() != "xB B\nB\n" {
		t.Fatalf("at head: %+v %q", res, x.ed.Text())
	}
	x.do("edit.undo")
	if x.ed.Text() != "xbeta beta\nbeta\n" {
		t.Fatalf("one undo: %q", x.ed.Text())
	}
}
