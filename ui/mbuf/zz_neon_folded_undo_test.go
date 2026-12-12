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

func newFoldedUndoView(t *testing.T) (*revView, view.ItemID, view.ItemID) {
	t.Helper()
	texts := map[string]string{}
	var es []Entry
	for _, f := range []string{"f0", "f1"} {
		var b strings.Builder
		for j := 1; j <= 20; j++ {
			fmt.Fprintf(&b, "%s line %d\n", f, j)
		}
		texts[f] = b.String()
		es = append(es,
			Entry{Key: "h" + f, Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Role: view.CellPath, Text: f}}}, Of: "c" + f},
			code("c"+f, f, 2, 4),
		)
	}
	v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: []string{"f0", "f1"}}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	v.m.Set(es)
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo = true
	v.l.EnterFile = func(_ port.Host, id view.ItemID) bool {
		fid, ok := v.m.Enter(id)
		if ok {
			v.l.Carry(id, fid)
		}
		return ok
	}
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: 120, Rows: 20})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()
	h0, ok := v.m.ID("hf0")
	if !ok {
		t.Fatal("setup: missing head hf0")
	}
	c1, ok := v.m.ID("cf1")
	if !ok {
		t.Fatal("setup: missing code cf1")
	}
	return v, h0, c1
}

// Same bug in the conflict branch of List.undo: when the newest edit is in a
// folded excerpt and an agent modified the same text, cmd-Z reports
// "the view is not laid out yet" instead of the conflict.
func TestZZNeonUndoFoldedConflict(t *testing.T) {
	v, h0, c1 := newFoldedUndoView(t)
	var notes []string
	v.l.Say = func(s string) { notes = append(notes, s) }

	v.typeAt("f0", 2, "AAA ")
	doc0 := v.d.docs["f0"]
	snap := doc0.Buf.Snapshot()
	idx := strings.Index(snap.Text().String(), "AAA ")
	if idx < 0 {
		t.Fatal("setup: AAA not found")
	}
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: idx, End: idx + 4, Text: "AGENT "})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc0.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !v.m.FoldHead(h0) {
		t.Fatal("setup: FoldHead failed")
	}
	v.l.FocusItem(v.sf, c1)
	v.frame()

	v.sf.Send(key(false))
	v.frame()
	joined := strings.Join(notes, " | ")
	if strings.Contains(joined, "not laid out") {
		t.Fatalf("cmd-Z on folded conflicting edit lied %q instead of reporting conflict", joined)
	}
}
