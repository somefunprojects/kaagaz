package reviewcomp

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// R117 A's promise, "through ghosts": every row the review paints as
// removed is a removed row of ONE whole-file diff of (base, buffer now).
// The agent reverts a.go to its base text and the review reloads with the
// reader on a.go's item: the item stays as a ghost showing the file as it
// is now. diff(base, now) is empty, so no row of the ghost may be red; the
// ghost still paints the old load's focus block ("x := 1 // OLD") as a
// removed row (Removed set to nil: its focus's own rows).
func TestZZR117LastGhostPaintsRedNotInDiff(t *testing.T) {
	oldA := "package a\n\nfunc A() int {\n\tx := 1 // OLD\n\ty := 2 // KEEP\n\treturn x + y\n}\n"
	newA := "package a\n\nfunc A() int {\n\tx := 9 // NEW\n\ty := 2 // KEEP\n\treturn x + y\n}\n"
	oldFiles, new1, new2 := map[string]string{"a.go": oldA}, map[string]string{"a.go": newA}, map[string]string{"a.go": oldA}
	for i := 1; i <= 2; i++ {
		n := fmt.Sprintf("z%d.go", i)
		oldFiles[n] = fmt.Sprintf("package z%d\n\nfunc F%d() int { return 1 }\n", i, i)
		new1[n] = fmt.Sprintf("package z%d\n\nfunc F%d() int { return 2 }\n", i, i)
		new2[n] = new1[n]
	}
	doc1, doc2 := buildReviewDocMulti(t, oldFiles, new1, true), buildReviewDocMulti(t, oldFiles, new2, true)
	docs := map[string]*view.Document{}
	for name, body := range new1 {
		d := view.NewDocument(body, buffer.Options{})
		t.Cleanup(d.Close)
		docs[name] = d
	}
	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc1, opts)
	var id view.ItemID
	cur := src.Current()
	for i := range cur.Len() {
		if it := cur.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == docs["a.go"] {
			id = it.ID
		}
	}
	if id == 0 {
		t.Fatal("premise: a.go's excerpt not shown")
	}
	// the agent writes the base back; the buffer takes it in
	vd := docs["a.go"]
	bs := vd.Buf.Snapshot()
	ch, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: bs.Text().Len(), Text: oldA})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	opts.Reader = id
	src.Update(doc2, opts)
	if len(src.ghosts) != 1 || len(src.ghosts[0].lives) == 0 {
		t.Fatalf("premise: no ghost of a.go's item (%d ghosts)", len(src.ghosts))
	}
	snap := vd.Buf.Snapshot()
	if snap.Text().String() != oldA {
		t.Fatal("premise: the buffer is not the base text")
	}
	for _, lv := range src.ghosts[0].lives {
		win, ok := lv.Window(snap)
		if !ok {
			continue
		}
		for _, b := range win.Blocks {
			if !b.Note {
				t.Errorf("the ghost paints %d removed row(s) %q above line %d; diff(base, buffer now) removes nothing", len(b.Lines), b.Lines, b.Line)
			}
		}
	}
}
