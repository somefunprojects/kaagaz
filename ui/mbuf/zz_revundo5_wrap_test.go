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

// Reviewer (rev-undo5). R60a hard requirement: after a press that goes to
// the change, the next press with no person event in between undoes. In a
// List that wraps (the review pane's code view sets Wrap), the person's
// change is in the last line of an excerpt far down whose lines wrap to
// many rows and were never laid out. The first press goes there; the List
// scrolls by those lines' estimated heights (one row each), so the frames
// after it (two here, nothing else in between) do not show the change, and
// the second press only goes there again. Each press lays out a little
// more; here the fifth press undoes (four that only go there).
func TestZZRevUndo5WrappedExcerptSecondPressGoesAgain(t *testing.T) {
	for _, viewUndo := range []bool{true, false} {
		t.Run(fmt.Sprintf("ViewUndo=%v", viewUndo), func(t *testing.T) {
			texts := map[string]string{}
			var es []Entry
			var files []string
			for i := range 6 {
				f := fmt.Sprintf("f%d", i)
				var b strings.Builder
				for j := 1; j <= 30; j++ {
					if i == 5 && j >= 2 && j <= 6 {
						fmt.Fprintf(&b, "%s line %d %s\n", f, j, strings.Repeat("wrap me ", 50))
						continue
					}
					fmt.Fprintf(&b, "%s line %d\n", f, j)
				}
				texts[f] = b.String()
				files = append(files, f)
				es = append(es, code("c"+f, f, 2, 7))
			}
			v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: files}
			v.m = New(v.d)
			t.Cleanup(v.m.Close)
			v.m.Set(es)
			v.l = view.NewList(v.m, font)
			t.Cleanup(v.l.Close)
			v.l.ViewUndo = viewUndo
			v.l.Wrap = true
			v.sf = textsurface.New(v.l, textsurface.Options{Cols: 80, Rows: 20})
			v.sf.Send(port.FocusEvent{Focused: true})
			v.m.Rebuild()
			v.frame()
			v.frame()

			// the person's edit in f5, at the excerpt's last line (a short one
			// under five wrapped ones), made earlier
			doc := v.d.docs["f5"]
			snap := doc.Buf.Snapshot()
			at := snap.Text().LineStart(6)
			cs, _ := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: "XY"})
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Group: buffer.GroupNew, Base: snap.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			if viewUndo {
				v.l.FocusItem(v.sf, v.item("f0"))
			} else {
				v.l.FocusItem(v.sf, v.item("f5")) // its file's undo; the List stays at the top
			}
			v.frame()
			if strings.Contains(v.sf.Dump(), "XYf5") {
				t.Fatalf("setup: the change is on the screen already:\n%s", v.sf.Dump())
			}
			edited := v.text("f5")
			for press := 1; press <= 8; press++ {
				v.sf.Send(key(false))
				v.frame()
				v.frame()
				if v.text("f5") != edited {
					if press > 2 {
						t.Fatalf("undone only at press %d: the press after going there went there again", press)
					}
					return
				}
				if press == 1 && !v.l.UndoPending() {
					t.Fatalf("the first press neither undid nor went there")
				}
			}
			_, ed := v.l.Focused()
			ps, pl := ed.PaintedRows()
			t.Fatalf("eight presses with only frames between, no undo (pending %v, msg %q, painted %v %+v):\n%s", v.l.UndoPending(), ed.Message(), ps != nil, pl, v.sf.Dump())
		})
	}
}
