package reviewcomp

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// PatchCap not ok where an item has changed lines but no part that can
// bind live (a hidden character, or a look-alike letter, on its one
// changed line), builder.item's
// first case (front, 2026-12-07: a patch refuses wherever PatchCap is not
// ok, but for a clean file a reload places while a file waits). The file is
// new to the review in the reload that also sees a saved file (its unsaved
// edits gone since the build) and takes the cap's last free place: a full
// build counts both, so the cap is reached before the last file, which has
// unsaved edits, and calls that one past by its place. A patch that neither
// refuses nor counts the new file keeps the last one "not past".
func TestZZPastCapNotOkHiddenCharNewFileLastPlace(t *testing.T) {
	for _, mark := range []string{"\u200b", "\u0430"} { // a hidden character; a look-alike letter (badgeTint has nothing to say)
		for _, lag := range []bool{false, true} {
			t.Run(fmt.Sprintf("mark=%q/lag=%v", mark, lag), func(t *testing.T) {
				r := &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: 4}}
				r.bufs = &memBuffers{docs: map[string]*view.Document{}}
				for _, p := range []string{"b.go", "c00.go", "c01.go", "z_test.go"} {
					r.old[p], r.now[p] = sbBody(p, false), sbBody(p, true)
					r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				}
				const p = "a0.go" // not in the review at the build
				r.old[p], r.now[p] = sbBody(p, false), sbBody(p, false)
				r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
				r.typeInto("b.go")      // live, not counted at the build
				r.typeInto("z_test.go") // live, not counted; last in the order
				r.patched = New(r.bufs)
				t.Cleanup(r.patched.Close)
				r.patched.Update(r.doc, r.opts)
				r.check("build")
				if r.rows(r.patched.Current()) == "" {
					t.Fatal("premise: nothing shown")
				}
				r.save("b.go") // edits gone: a rebuild counts it
				// the agent writes a0.go: its one changed line has the mark
				r.now[p] = "package p\n\nfunc F_a0_go() int { return 0 } // " + mark + "\n"
				if !lag {
					r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				}
				r.reload("save b.go, a0.go written")
			})
		}
	}
}
