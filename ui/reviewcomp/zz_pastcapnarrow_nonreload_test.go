package reviewcomp

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of the narrow past-cap form (reviewer, 2026-12-07): files read
// with unsaved edits at the build lose them with no reload (the person
// undoes the typing, or saves text the disk already holds: the document
// does not change), then a patch that is not a reload comes (a fold,
// as a mark folds its item). A rebuild counts the files that lost
// their edits, and the cap moves: a clean file after them past it. The
// patched review must answer as the rebuild does. MaxFiles 2..4; one to
// three files losing their edits; the patch on the first item or the last.
func TestZZPastCapNarrowEditsGoneThenFold(t *testing.T) { pcnEditsGoneThenFold(t, false) }

// The same with the last file's clean tab lagging the load (the agent
// wrote it after the tab last read it): its wrong "not past" is a false
// tick, the tab left unguarded.
func TestZZPastCapNarrowEditsGoneThenFoldLagging(t *testing.T) { pcnEditsGoneThenFold(t, true) }

func pcnEditsGoneThenFold(t *testing.T, lagLast bool) {
	for max := 2; max <= 4; max++ {
		for gone := 1; gone <= 3; gone++ {
			for _, foldLast := range []bool{false, true} {
				t.Run(fmt.Sprintf("max=%d/gone=%d/foldLast=%v", max, gone, foldLast), func(t *testing.T) {
					// in the order: the typed files first, then max-1 clean ones
					// (counted at the build: under the cap, none past), then
					// one more clean file to be pushed past
					var typed []string
					for i := range gone {
						typed = append(typed, fmt.Sprintf("c%02d.go", i))
					}
					in := gone + max - 1
					r := newSBRig(t, max, in, typed, nil, nil)
					if lagLast {
						p := fmt.Sprintf("c%02d.go", in-1)
						r.bufs.docs[p] = view.NewDocument(r.old[p], buffer.Options{})
						r.patched.Update(r.doc, r.opts)
						r.check("the last file's tab lags")
					}
					// the typing undone: the tab's text the disk's again
					for _, p := range typed {
						r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
					}
					var it *reviewdoc.Item
					for _, x := range r.doc.Items {
						if x.NewPath != "" && (it == nil || foldLast) {
							it = x
						}
					}
					row := -1
					for i, rw := range r.doc.Rows {
						if ir, ok := rw.(*reviewdoc.ItemRow); ok && ir.Item.Content == it.Content {
							row = i
						}
					}
					if row < 0 {
						t.Fatal("premise: the item's row")
					}
					r.opts.Fold = map[reviewdoc.ContentID]bool{it.Content: true}
					if r.patched.Patch(r.doc, r.opts, Change{Rows: []int{row}, Tail: -1}) {
						r.taken++
					} else {
						r.patched.Update(r.doc, r.opts)
					}
					r.check(fmt.Sprintf("edits gone, %s folded (patch taken %v)", it.NewPath, r.taken == 1))
				})
			}
		}
	}
}
