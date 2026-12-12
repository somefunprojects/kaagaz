// not run when written: an independent reviewer wrote it without a Go toolchain; a manager runs it.

package reviewcomp

// Second review of R103 Stage 0 part 3b, promise 2 at the edge of what a
// document remembers (reviewdoc.sinceMax, 64 marks): a pane that shows a
// document k marks behind the newest (a mark key held while frames were
// not taken, a bulk of marks between two frames) and is patched in one
// call with the union Since gives equals a full build, for k = 1, 63, 64,
// and at k = 65 either Since says it does not know (the pane builds whole)
// or its answer is whole too. Marks, unmarks, "unread" and bulk marks of a
// file mixed, on 64, 65 and 130 files (around MaxFiles' 64 live files).

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func TestZZRev2PatchManyMarksBehind(t *testing.T) {
	for _, n := range []int{64, 65, 130} {
		for _, behind := range []int{1, 63, 64, 65} {
			t.Run(fmt.Sprintf("%d files, %d marks behind", n, behind), func(t *testing.T) {
				fx := newFixture(t, n, 2)
				sess := fx.sess
				patched, whole := New(fx.bufs), New(fx.bufs)
				t.Cleanup(patched.Close)
				t.Cleanup(whole.Close)
				o := Options{Fold: map[reviewdoc.ContentID]bool{}, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}}
				r := rand.New(rand.NewSource(int64(n*100 + behind)))
				doc0 := sess.Doc()
				patched.Update(doc0, o)
				// behind documents made (a mark that changes nothing makes none)
				made := 0
				for m := 0; made < behind; m++ {
					if m > 50*behind {
						t.Fatalf("premise: %d documents made by marks, want %d", made, behind)
					}
					prev := sess.Doc().Gen()
					items := sess.Doc().Items
					it := items[r.Intn(len(items))]
					var err error
					switch k := r.Intn(8); {
					case k < 3:
						err = sess.Mark(it.Content)
					case k < 4:
						err = sess.Mark(it.Content)
					case k < 6:
						if it.State == reviewdoc.Reviewed {
							err = sess.Unmark(it.Content)
						} else {
							err = sess.Mark(it.Content)
						}
					default:
						var bulk []reviewdoc.ContentID
						for _, x := range items {
							if x.NewPath == it.NewPath && x.OldPath == it.OldPath {
								bulk = append(bulk, x.Content)
							}
						}
						_, err = sess.MarkAll(bulk)
					}
					if err != nil {
						t.Fatalf("mark %d: %v", m, err)
					}
					if sess.Doc().Gen() != prev {
						made++
					}
				}
				doc := sess.Doc()
				rows, tail, ok := doc.Since(doc0.Gen())
				if behind > 64 && !ok {
					return // the pane builds whole: nothing to compare (an answer, if any, is held to the same below)
				}
				if !ok {
					t.Fatalf("%d marks behind: Since does not know what changed (a document remembers 64)", behind)
				}
				if !patched.Patch(doc, o, Change{Rows: rows, Tail: tail}) {
					t.Fatalf("%d marks behind: the patch was refused: %q", behind, patched.Refusal())
				}
				whole.Update(doc, o)
				got, want := dumpShown(patched.Current()), dumpShown(whole.Current())
				if got != want {
					gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
					for i := range min(len(gl), len(wl)) {
						if gl[i] != wl[i] {
							t.Fatalf("%d files, %d marks behind, patched in one call: line %d differs:\npatched %s\nwhole   %s", n, behind, i, gl[i], wl[i])
						}
					}
					t.Fatalf("%d files, %d marks behind: %d lines patched, %d whole", n, behind, len(gl), len(wl))
				}
			})
		}
	}
}
