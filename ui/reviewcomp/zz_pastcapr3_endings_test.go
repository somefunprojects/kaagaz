package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Review round 3 of the narrow past-cap form (reviewer, 2026-12-07): a
// file whose change is its line endings alone (badgeTint: no line of it
// bound live, its head's badge) new to the review in a reload while no
// place is free. A full build counts it (badgeTint reads it: Builder.File)
// in the document's order; in the Code section it comes before the Tests
// section's files, so each of those moves one place towards the cap. A
// patch whose PatchCap is not ok for it must refuse, not call it past and
// go on: else the patch keeps the last test file live, its clean tab
// lagging the agent's write, where a rebuild puts it past the cap (a false
// tick).

func TestZZPastCapR3EndingsOnlyNewFile(t *testing.T) {
	for _, max := range []int{1, 2, 3} {
		for _, lag := range []bool{false, true} {
			t.Run(fmt.Sprintf("max=%d/lag=%v", max, lag), func(t *testing.T) {
				r := &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: max}}
				r.bufs = &memBuffers{docs: map[string]*view.Document{}}
				for i := range max { // exactly at the cap, in the Tests section
					p := fmt.Sprintf("c%02d_test.go", i)
					r.old[p], r.now[p] = sbBody(p, false), sbBody(p, true)
					tab := r.now[p]
					if lag {
						tab = r.old[p]
					}
					r.bufs.docs[p] = view.NewDocument(tab, buffer.Options{})
				}
				// a0.go, in the Code section: CRLF endings, unchanged
				const p = "a0.go"
				crlf := strings.ReplaceAll(sbBody(p, false), "\n", "\r\n")
				r.old[p], r.now[p] = crlf, crlf
				r.bufs.docs[p] = view.NewDocument(crlf, buffer.Options{})
				r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
				r.patched = New(r.bufs)
				t.Cleanup(r.patched.Close)
				r.patched.Update(r.doc, r.opts)
				r.check("build")
				// the agent rewrites a0.go with LF endings: in the review, its endings alone
				r.now[p] = sbBody(p, false)
				r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				r.reload("a0.go's endings change")
			})
		}
	}
}
