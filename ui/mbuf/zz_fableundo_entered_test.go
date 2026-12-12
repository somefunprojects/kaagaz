package mbuf

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// fableEntered is a wrapping multibuffer (as the product's are: ui sets
// List.Wrap) cols x rows over six files of 30 lines, three of four of them
// wrapping over several rows, with f1 entered whole.
func fableEntered(t *testing.T, cols, rows int) *revView {
	t.Helper()
	texts := map[string]string{}
	var es []Entry
	var files []string
	for i := range 6 {
		f := fmt.Sprintf("f%d", i)
		var b strings.Builder
		for j := 1; j <= 30; j++ {
			fmt.Fprintf(&b, "%s line %d %s\n", f, j, strings.Repeat("word ", j%4*12))
		}
		texts[f], files = b.String(), append(files, f)
		es = append(es, code("c"+f, f, 2, 4))
	}
	v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: files}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	v.m.Set(es)
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo, v.l.Wrap = true, true
	v.l.EnterFile = func(_ port.Host, id view.ItemID) bool {
		fid, ok := v.m.Enter(id)
		if ok {
			v.l.Carry(id, fid)
		}
		return ok
	}
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: cols, Rows: rows})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()
	id := v.item("f1")
	v.l.FocusItem(v.sf, id)
	v.frame()
	fid, ok := v.m.Enter(id)
	if !ok {
		t.Fatal("setup: f1 not entered")
	}
	v.l.Carry(id, fid)
	for range 3 {
		v.frame()
	}
	return v
}
