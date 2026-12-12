package mbuf

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer (rev-undo5). R60a hard requirement, in an ordinary List (7 rows,
// no wrap, short lines). The person's group is two edits (one press of a
// multi-cursor edit): one on a line f1's excerpt shows, one on the line
// below it. The first press grows the excerpt by that line and goes there;
// the group is 5 rows, the List 7, but the frames after it stop a row or
// two short of its end, and the second press only goes there again.
func TestZZRevUndo5ExcerptGrownDownSecondPressGoesAgain(t *testing.T) {
	texts := map[string]string{}
	var files []string
	for i := range 2 {
		f := fmt.Sprintf("f%d", i)
		var b strings.Builder
		for j := 1; j <= 60; j++ {
			fmt.Fprintf(&b, "%s l%d ab ab ab\n", f, j)
		}
		texts[f] = b.String()
		files = append(files, f)
	}
	es := []Entry{code("a", "f0", 10, 12), code("b", "f0", 47, 49), code("c", "f1", 4, 7), code("d", "f1", 27, 29)}
	v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: files}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	v.m.Set(es)
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo = true
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: 80, Rows: 7})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()

	doc := v.d.docs["f1"]
	snap := doc.Buf.Snapshot()
	tx := snap.Text()
	a, b := tx.LineStart(4), tx.LineStart(8) // 0-based: in the excerpt, and just below it
	cs, err := change.New(tx.Len(), change.Replace{Start: a, End: a + 8, Text: "XY"}, change.Replace{Start: b, End: b, Text: "XY"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Group: buffer.GroupNew, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	v.l.FocusItem(v.sf, v.item("f1"))
	v.frame()
	for range 10 {
		v.sf.Send(port.ScrollEvent{Delta: port.Point{Y: 400}, Pos: port.Point{X: 50, Y: 10}})
		v.frame()
	}
	if strings.Contains(v.sf.Dump(), "XY") {
		t.Fatalf("setup: the change is on the screen:\n%s", v.sf.Dump())
	}
	edited := v.text("f1")
	for press := 1; press <= 4; press++ {
		v.sf.Send(key(false))
		v.frame()
		v.frame()
		if v.text("f1") != edited {
			if press > 2 {
				t.Fatalf("undone only at press %d: the press after going there went there again", press)
			}
			return
		}
		if press == 1 && !v.l.UndoPending() {
			t.Fatal("the first press neither undid nor went there")
		}
	}
	t.Fatalf("four presses, no undo:\n%s", v.sf.Dump())
}
