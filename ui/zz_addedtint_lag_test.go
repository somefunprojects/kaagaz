package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// MUST BE TRUE (manager, 2026-12-02): the review reads the change set
// again while the file's document still holds the text before an agent's
// write (the write not yet taken in). A part that only takes lines out,
// bound fresh, has its removed rows drawn above the line the diff puts
// them above: never a line early or late because the document's text is
// not the diff's.
func TestZZAddedTintLagRemovedRowsPlace(t *testing.T) {
	// notes.txt: lines 5-6 changed, 30-32 taken out, 6 put in after 20. The
	// files' store does not poll during the test: the document holds the
	// text before the write until it is told to look, so the lag is made by
	// construction, not by the reload beating the store's poll (R117 B 3b).
	r := newOrderRig(t, func(o *LoopOptions) { o.Store = filestore.Local{Poll: time.Hour} })
	// v2: lines 5-6 as in the base (shorter), and 29-32 taken out: a new
	// item where the last build had 30-32 (bound fresh)
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		if i >= 29 && i <= 32 {
			continue
		}
		fmt.Fprintf(&b, "line %d\n", i)
		if i == 20 {
			for k := 1; k <= 6; k++ {
				fmt.Fprintf(&b, "inserted %d\n", k)
			}
		}
	}
	v2 := b.String()
	if err := os.WriteFile(filepath.Join(r.root, "notes.txt"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()
	snap := r.w.rv.code.src.Current()
	found := false
	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if x.Kind != view.TextWindow || x.Text == nil || x.Text.Window == nil {
			continue
		}
		bs := x.Text.Doc.Buf.Snapshot()
		text := bs.Text()
		win, ok := x.Text.Window(bs)
		if !ok {
			continue
		}
		for _, bl := range win.Blocks {
			// R117 A: the rows are the diff of the document's own text, which
			// still holds line 29: base lines 30-32 (the change set's 29-32
			// only once the write is taken in). Either way above "line 33".
			if bl.Note || bl.BaseLine != 28 && bl.BaseLine != 29 {
				continue
			}
			found = true
			if text.String() == v2 {
				t.Fatal("premise: the document took the write in; the lag is not made")
			}
			if len(bl.Lines) != 32-bl.BaseLine {
				t.Fatalf("premise: %d removed rows from base line %d, want through base line 32", len(bl.Lines), bl.BaseLine+1)
			}
			above := ""
			if bl.Line < text.LineCount() {
				above = strings.TrimSuffix(text.Slice(text.LineStart(bl.Line), text.LineEnd(bl.Line)).String(), "\n")
			}
			if above != "line 33" {
				t.Fatalf("the removed rows of base lines 29-32 are drawn above %q (line %d), not above \"line 33\"", above, bl.Line+1)
			}
		}
	}
	if !found {
		t.Fatal("premise: no live window draws the removed rows of base lines 29-32 (or 30-32)")
	}
}
