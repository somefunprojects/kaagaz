package reviewcomp

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of "a patch refuses wherever PatchCap is not ok" (reviewer,
// 2026-12-07), found by the walk (seed 366), reduced. MaxFiles 2: a.go's
// change is its line endings alone (badgeTint counts it), b.go and e.go
// changed lines; e.go waits past the cap. a.go is marked (a patch). Then
// in one reload the agent writes a.go with changed lines (its clean tab
// lagging) and e.go's change becomes its line endings alone. A rebuild
// keeps a.go and b.go live and puts e.go past the cap; the patched reload
// must answer the same, or be refused.
func TestZZPastCapNotOkRevMarkedEndingsThenWrite(t *testing.T) {
	for _, crlfBase := range []bool{false, true} {
		for _, mark := range []bool{false, true} {
			t.Run(fmt.Sprintf("crlfBase=%v/mark=%v", crlfBase, mark), func(t *testing.T) {
				r := &pnrRig{sbRig: &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: 2}}, store: reviewdoc.NewMemStore()}
				r.bufs = &memBuffers{docs: map[string]*view.Document{}}
				base := func(p string) string {
					if crlfBase {
						return pnrCRLF(sbBody(p, false))
					}
					return sbBody(p, false)
				}
				for _, p := range []string{"a.go", "b.go", "e.go"} {
					r.old[p] = base(p)
				}
				r.now["a.go"] = pnrVariant(r.old["a.go"], "endings", 0)
				r.now["b.go"] = sbBody("b.go", true)
				r.now["e.go"] = sbBody("e.go", true)
				for p, s := range r.now {
					r.bufs.docs[p] = view.NewDocument(s, buffer.Options{})
				}
				r.sess = pnrDoc(t, r.store, r.old, r.now)
				r.doc = r.sess.Doc()
				r.patched = New(r.bufs)
				t.Cleanup(r.patched.Close)
				r.patched.Update(r.doc, r.opts)
				r.check("build")
				if mark {
					var a reviewdoc.ContentID
					for _, it := range r.doc.Items {
						if it.NewPath == "a.go" {
							a = it.Content
						}
					}
					if err := r.sess.Mark(a); err != nil {
						t.Fatal(err)
					}
					doc := r.sess.Doc()
					rows, tail, ok := doc.Since(r.patched.Current().Doc.Gen())
					if !ok || !r.patched.Patch(doc, r.opts, Change{Rows: rows, Tail: tail}) {
						r.patched.Update(doc, r.opts)
					}
					r.doc = doc
					r.check("mark a.go")
				}
				r.now["e.go"] = pnrVariant(r.old["e.go"], "endings", 0)
				r.bufs.docs["e.go"] = view.NewDocument(r.now["e.go"], buffer.Options{})
				r.now["a.go"] = sbBody("a.go", true) + "// w2\n" // the tab lags
				r.reloadNow("e.go endings only, a.go written")
				t.Logf("taken %d refused %d", r.taken, r.refused)
			})
		}
	}
}
