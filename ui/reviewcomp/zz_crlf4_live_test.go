package reviewcomp

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Open question (a), end to end: a live item of a file with mixed raw
// endings; runs removed by edits since the load paint as base blocks whose
// bytes are the rows shown, which RowRange quotes and BaseHome finds.
func TestZZCRLF4RandomLiveRemovals(t *testing.T) {
	rng := rand.New(rand.NewSource(44))
	for iter := 0; iter < 120; iter++ {
		lines := crlf4Lines(rng, 8+rng.Intn(8))
		for i := range lines {
			lines[i] = fmt.Sprintf("L%d", i) + lines[i] // distinct rows: no ambiguous alignment
		}
		pre := ""
		if iter%3 == 0 {
			pre = string(bom)
		}
		oldText := pre + strings.Join(lines, "")
		mid := len(lines) / 2
		// the changed line ends in LF or CRLF (a lone CR there makes the
		// item no live excerpt, on editor too)
		lines[mid] = fmt.Sprintf("L%d", mid) + crlf4Ends[iter%2]
		nl := append([]string{}, lines...)
		nl[mid] = "CHANGED" + nl[mid]
		newText := pre + strings.Join(nl, "")
		t.Run(fmt.Sprintf("%d", iter), func(t *testing.T) {
			doc, _, _ := buildReviewDocSplit(t, "f.txt", oldText, newText, false)
			vd, err := view.NewDocumentBytes([]byte(newText), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(vd.Close)
			src := New(&memBuffers{docs: map[string]*view.Document{"f.txt": vd}})
			t.Cleanup(src.Close)
			if it := findFileTextItems(src.Update(doc, tintOpts(tintTheme())), "f.txt"); len(it) != 1 || it[0].Text.Window == nil {
				t.Skip("premise: no live excerpt (a lone CR at the change's edge)")
			}
			// remove a run of whole raw lines near the change
			// (above or below the changed line, never it: the item keeps its focus)
			n := 1 + rng.Intn(2)
			lo, hi := mid-n, mid
			if rng.Intn(2) == 0 {
				lo, hi = mid+1, min(len(nl), mid+1+n)
			}
			bs := vd.Buf.Snapshot()
			st := bs.Text().String()
			a := strings.Index(st, nl[lo])
			z := len(st)
			if hi < len(nl) {
				z = strings.Index(st, nl[hi])
			}
			if a < 0 || z < a {
				t.Skip("premise")
			}
			ch, err := change.New(bs.Text().Len(), change.Replace{Start: a, End: z})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
				t.Fatal(err)
			}
			snap := src.Current()
			items := findFileTextItems(snap, "f.txt")
			if len(items) != 1 {
				t.Fatalf("premise: %d items", len(items))
			}
			blks := snap.BaseBlocks(items[0].ID, vd.Buf.Snapshot())
			if len(blks) == 0 {
				t.Fatalf("base %q, buffer %q: no base blocks", oldText, vd.Buf.Snapshot().Text().String())
			}
			for _, b := range blks {
				s, e, first, _, ok := b.RowRange(0, len(b.Rows)-1)
				if !ok || s != b.Start || e != b.End {
					t.Errorf("base %q: block %d rows %q at %d..%d (%q): RowRange %d..%d ok=%v",
						oldText, b.Key, b.Rows, b.Start, b.End, b.Text[b.Start:b.End], s, e, ok)
					continue
				}
				if want := bytes.Count(b.Text[:b.Start], []byte{'\n'}); first != want {
					t.Errorf("block %d first line %d, git's %d", b.Key, first, want)
				}
				for r := range b.Rows {
					rs, _, _, _, ok := b.RowRange(r, r)
					if !ok {
						continue
					}
					if _, ok := snap.BaseHome("f.txt", rs); !ok {
						t.Errorf("base %q: BaseHome(row %d of block %d at byte %d) = false", oldText, r, b.Key, rs)
					}
				}
			}
		})
	}
}
