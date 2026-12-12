package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// R117 deleted-files ruling (front, 2026-12-04), condition 1:
// An agent-order stop on base: lines inside a deleted file lands and highlights
// those removed rows. When those lines are past row 10 in a cut deleted file
// (>200 lines), it opens the cut run first, brings the target rows into view,
// highlights them, and clears the highlight on the next keystroke.
func TestR117BDeletedFileAgentOrderBaseStopLandsOpensCutAndHighlights(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	var gone strings.Builder
	for i := 1; i <= 250; i++ {
		fmt.Fprintf(&gone, "gone line %03d\n", i)
	}
	files := map[string]string{
		"keep.txt": "keep 1\nkeep 2\n",
		"gone.txt": gone.String(),
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("keep 1\nkeep 2 edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "keep.txt", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.size = port.Point{X: 1100, Y: 400} // short viewport so row 50 of 250 requires scrolling
	s.settle()
	s.until("review loaded", func() bool { return l.W.CodeView() && len(l.W.ReviewItems()) >= 2 && !l.W.Busy() })
	for range 3 {
		s.frame()
	}

	// Verify gone.txt is initially cut to 10 rows + note ("⋯ 240 more removed lines").
	snap := l.W.ReviewComposite()
	var goneDocID = func() (int, bool) {
		for i := range snap.Len() {
			x := snap.Item(i)
			if it := snap.ItemOf(x.ID); it != nil && it.OldPath == "gone.txt" && x.Text != nil && x.Text.Window != nil {
				bs := x.Text.Doc.Buf.Snapshot()
				w, ok := x.Text.Window(bs)
				if ok && len(w.Blocks) == 2 && w.Blocks[1].Note {
					return len(w.Blocks[0].Lines), true
				}
			}
		}
		return 0, false
	}
	if shown, cut := goneDocID(); !cut || shown != 10 {
		t.Fatalf("premise: gone.txt should start cut at 10 rows, got cut=%v shown=%d", cut, shown)
	}

	// Set an agent order citing base:gone.txt:50-55 (well past row 10).
	r := &orderRig{foldRig: foldRig{t: t, l: l, w: l.W, s: s}, root: root, ctl: NewControl(l.W, wire.NewHub(nil))}
	if _, err := r.order("base:gone.txt:50-55\nkeep.txt:2\n"); err != nil {
		t.Fatal(err)
	}
	msg, _ := r.step(CmdCallNext)
	if !strings.Contains(msg, "1/2 base:gone.txt:50-55") {
		t.Fatalf("step onto base:gone.txt:50-55: msg=%q", msg)
	}

	// Cut run must now be open (all 250 lines) and highlighted at 0-based rows [49, 55).
	if l.W.rv.here == nil || l.W.rv.here.doc == nil || l.W.rv.here.block == 0 || l.W.rv.here.from != 49 || l.W.rv.here.to != 55 {
		t.Fatalf("base stop highlight = %+v, want doc!=nil block!=0 from=49 to=55", l.W.rv.here)
	}
	snap = l.W.ReviewComposite()
	foundOpen, foundHL := false, false
	for i := range snap.Len() {
		x := snap.Item(i)
		if it := snap.ItemOf(x.ID); it != nil && it.OldPath == "gone.txt" && x.Text != nil && x.Text.Window != nil {
			bs := x.Text.Doc.Buf.Snapshot()
			w, ok := x.Text.Window(bs)
			if !ok || len(w.Blocks) != 1 || len(w.Blocks[0].Lines) != 250 {
				t.Fatalf("gone.txt cut run did not open: ok=%v blocks=%d", ok, len(w.Blocks))
			}
			foundOpen = true
			if w.Blocks[0].Highlight == [2]int{49, 55} {
				foundHL = true
			}
		}
	}
	if !foundOpen || !foundHL {
		t.Fatalf("deleted file base stop: foundOpen=%v foundHL=%v", foundOpen, foundHL)
	}
	// Verify the canvas actually paints the highlighted target line ("gone line 050")
	// inside the short viewport after opening the cut run.
	s.c.keep = true
	s.frame()
	if !strings.Contains(strings.Join(s.c.texts, ""), "gone line 050") {
		t.Fatalf("target row 'gone line 050' not revealed in viewport after opening cut run; got:\n%s", strings.Join(s.c.texts, ""))
	}
	// Highlight clears on the next keystroke.
	l.W.Event(s.h, port.Stroke{Key: port.KeyDown})
	if l.W.rv.here != nil {
		t.Fatalf("highlight stayed after keystroke: %+v", l.W.rv.here)
	}
	for i := range snap.Len() {
		x := snap.Item(i)
		if it := snap.ItemOf(x.ID); it != nil && it.OldPath == "gone.txt" && x.Text != nil && x.Text.Window != nil {
			w, _ := x.Text.Window(x.Text.Doc.Buf.Snapshot())
			if len(w.Blocks) > 0 && w.Blocks[0].Highlight != ([2]int{}) {
				t.Fatalf("block highlight stayed after keystroke: %v", w.Blocks[0].Highlight)
			}
		}
	}
}
