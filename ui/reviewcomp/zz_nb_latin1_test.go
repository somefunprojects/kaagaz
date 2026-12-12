package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// nbShownLines counts the buffer lines the item's TextWindows show.
func nbShownLines(snap *Snapshot, it *reviewdoc.Item) (wins, lines int) {
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil {
			continue
		}
		ri := snap.ItemOf(vi.ID)
		if ri == nil || ri.Content != it.Content {
			continue
		}
		wins++
		if vi.Text.Doc == nil && vi.Text.EnsureDoc != nil {
			vi.Text.EnsureDoc()
		}
		if vi.Text.Doc == nil {
			continue
		}
		bs := vi.Text.Doc.Buf.Snapshot()
		if vi.Text.Window == nil {
			lines += bs.Text().LineCount()
			continue
		}
		if w, ok := vi.Text.Window(bs); ok && !w.Hide {
			lines += w.Last - w.First + 1
		}
	}
	return wins, lines
}

// A Latin-1 file edited in one line (Latin-1 on both sides: the file did
// not change kind). The base rule (not UTF-8) is applied to the old side
// only, so the review says "binary → text" (a kind change that did not
// happen) and shows the whole new side, 300 lines, unpainted, where editor
// showed the one changed line with its context. R81a's promise: binary
// files never cost him scrolling.
func TestZZNBLatin1EditNotWholeFileTextSide(t *testing.T) {
	var old, now strings.Builder
	for i := range 300 {
		fmt.Fprintf(&old, "line %d caf\xe9\n", i)
		if i == 150 {
			fmt.Fprintf(&now, "line %d CHANGED caf\xe9\n", i)
		} else {
			fmt.Fprintf(&now, "line %d caf\xe9\n", i)
		}
	}
	oldFiles := map[string]string{"data/notes.txt": old.String()}
	newFiles := map[string]string{"data/notes.txt": now.String()}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	d, err := view.NewDocumentBytes([]byte(now.String()), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"data/notes.txt": d}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc, opts)
	snap := ubSettle(t, src, doc, opts)

	var its []*reviewdoc.Item
	for _, it := range doc.Items {
		if it.NewPath == "data/notes.txt" {
			its = append(its, it)
		}
	}
	if len(its) == 0 {
		t.Fatal("no item for data/notes.txt")
	}
	total := 0
	for _, it := range its {
		head := bbItemHead(snap, it.Content)
		if strings.Contains(head, "binary → text") {
			t.Errorf("head %q says the file became text; both sides are the same Latin-1 text", head)
		}
		wins, lines := nbShownLines(snap, it)
		t.Logf("item head %q: %d windows, %d lines", head, wins, lines)
		total += lines
	}
	if total > 20 {
		t.Errorf("a one-line Latin-1 edit shows %d lines of the file (whole new side, unpainted); want the change and its context", total)
	}
}
