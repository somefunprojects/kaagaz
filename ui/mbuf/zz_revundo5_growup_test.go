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

// growUpView: files f0..f3, 30 short lines each, one excerpt each (f2's
// lines 8..9, 1-based), in a List with ViewUndo, rows high, wheeled to the
// end; the person's earlier edit in f2 is on the line just above its
// excerpt (0-based line 6), and the keys are in f2's excerpt.
func growUpView(t *testing.T, rows int) *revView {
	t.Helper()
	texts := map[string]string{}
	var files []string
	for i := range 4 {
		f := fmt.Sprintf("f%d", i)
		var b strings.Builder
		for j := 1; j <= 30; j++ {
			fmt.Fprintf(&b, "%s l%d ab ab\n", f, j)
		}
		texts[f] = b.String()
		files = append(files, f)
	}
	es := []Entry{code("a", "f0", 5, 5), code("b", "f1", 10, 13), code("c", "f1", 34, 34), code("d", "f2", 8, 9), code("e", "f3", 8, 11)}
	v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: files}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	v.m.Set(es)
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo = true
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: 40, Rows: rows})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()
	doc := v.d.docs["f2"]
	snap := doc.Buf.Snapshot()
	at := snap.Text().LineStart(6)
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: "XY"})
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Group: buffer.GroupNew, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	v.l.FocusItem(v.sf, v.item("f2"))
	v.frame()
	for range 10 {
		v.sf.Send(port.ScrollEvent{Delta: port.Point{Y: 400}, Pos: port.Point{X: 50, Y: 10}})
		v.frame()
	}
	return v
}

// Reviewer (rev-undo5). R60a hard requirement: after a press that goes to
// the change, the next press with nothing but frames in between undoes.
// The change is on the line just above an excerpt, so the first press grows
// the excerpt up by that line (TextItem.Reveal) and goes there; in a short
// List the frames after it show other items, not the change (the excerpt's
// editor paints nothing), and the second press only goes there again.
func TestZZRevUndo5ExcerptGrownUpSecondPressGoesAgain(t *testing.T) {
	for _, rows := range []int{1, 2, 3} { // 4 and more pass
		t.Run(fmt.Sprintf("rows=%d", rows), func(t *testing.T) {
			v := growUpView(t, rows)
			if strings.Contains(v.sf.Dump(), "XYf2") {
				t.Fatalf("setup: the change is on the screen:\n%s", v.sf.Dump())
			}
			edited := v.text("f2")
			for press := 1; press <= 4; press++ {
				v.sf.Send(key(false))
				v.frame()
				v.frame()
				if v.text("f2") != edited {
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
		})
	}
}
