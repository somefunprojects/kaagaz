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

// Breaks Sentence 4 and Sentence 5.
// List.nearest tracks runLast assuming consecutive excerpts of one document
// are always in ascending line order, skipping any excerpt whose target line
// is <= runLast. When a multibuffer lists two excerpts of the same file in
// reverse line order (lines 20..25 before lines 2..8) and the second excerpt
// is folded, cmd-Z skips it completely, gets stuck (Sentence 4), and falsely
// claims the view cannot show the line (Sentence 5).
func TestZZNeonAnchorS4S5FoldedReverseOrderExcerptsStuck(t *testing.T) {
	var b strings.Builder
	for j := 1; j <= 40; j++ {
		fmt.Fprintf(&b, "f0 line %d\n", j)
	}
	v := &revView{t: t, d: newDisk(map[string]string{"f0": b.String()}), now: time.Unix(1_000_000, 0), files: []string{"f0"}}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	// Reverse line order for the same file (allowed for lookup/reference lists).
	v.m.Set([]Entry{
		{Key: "hhi", Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Role: view.CellPath, Text: "f0:21"}}}, Of: "chi"},
		code("chi", "f0", 20, 25),
		{Key: "hlo", Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Role: view.CellPath, Text: "f0:3"}}}, Of: "clo"},
		code("clo", "f0", 2, 8),
	})
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo, v.l.KeepCaret = true, true
	var notes []string
	v.l.Say = func(s string) { notes = append(notes, s) }
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: 80, Rows: 20})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()

	// Edit line 5 inside the second excerpt ("clo"), then fold "clo" and focus "chi".
	clo, ok := v.m.ID("clo")
	if !ok {
		t.Fatal("setup: missing clo")
	}
	chi, ok := v.m.ID("chi")
	if !ok {
		t.Fatal("setup: missing chi")
	}
	hlo, ok := v.m.ID("hlo")
	if !ok {
		t.Fatal("setup: missing hlo")
	}
	v.l.FocusItem(v.sf, clo)
	v.frame()
	_, ed := v.l.Focused()
	at := v.d.docs["f0"].Buf.Snapshot().Text().LineStart(4)
	ed.SelectRange(v.sf, at, at)
	v.sf.Type("AAA ")
	v.frame()
	if !v.m.FoldHead(hlo) {
		t.Fatal("setup: FoldHead failed")
	}
	v.l.FocusItem(v.sf, chi)
	v.frame()

	for range 4 {
		v.sf.Send(key(false))
		v.frame()
		v.frame()
		if !strings.Contains(v.text("f0"), "AAA ") {
			return
		}
	}
	t.Fatalf("Sentence 4 & 5 broken: cmd-Z got stuck on folded reverse-order excerpt; notes=%q", notes)
}
