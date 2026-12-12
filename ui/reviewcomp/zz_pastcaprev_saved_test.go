package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// pcrType types text at the end of file p's buffer as the person would:
// unsaved edits (Modified).
func pcrType(t *testing.T, d *view.Document, text string) {
	t.Helper()
	s := d.Buf.Snapshot()
	n := s.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !d.Modified() {
		t.Fatal("premise: typed buffer not Modified")
	}
}

// pcrReload reloads r to its now as the ui does (PatchReload, Update where
// refused), rebuilds r.whole, and returns whether the patch was taken.
func (r *capRepro) pcrReload() bool {
	next := buildReviewDocWithDeletes(r.t, r.old, r.now)
	_, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next))
	if !ok {
		r.patched.Update(next, r.opts)
	}
	r.patchRefuse = append(r.patchRefuse, !ok)
	r.whole.Update(next, r.opts)
	r.doc = next
	return ok
}

func (r *capRepro) pcrCheck(what string) {
	r.t.Helper()
	fresh := New(r.bufs)
	defer fresh.Close()
	nc := r.capRows(fresh.Update(r.doc, r.opts))
	gc, wc := r.capRows(r.patched.Current()), r.capRows(r.whole.Current())
	if gc != wc || gc != nc {
		r.t.Fatalf("%s (patch refused per step %v): past-cap answers differ\npatched:\n%srebuilt:\n%sbrand-new:\n%s", what, r.patchRefuse, gc, wc, nc)
	}
}

// A file whose unsaved edits are saved now counts against the cap; a
// patch that takes it keeps it uncounted (PatchFile: old.counted), so the
// patched builder's count is one short. Two patches later a file with
// unsaved edits placed after the cap's last place is past it in a full
// build, and not past in the patched review.
func TestZZPastCapRevSavedFileUndercounts(t *testing.T) {
	r := &capRepro{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: 4}}
	r.bufs = &memBuffers{docs: map[string]*view.Document{}}
	for i, p := range capReproFiles {
		r.old[p] = capReproBody(i, "unchanged")
		v := "unchanged"
		if i <= 2 { // a0 a1 a2 changed; a3.. not in the review yet
			v = "changed"
		}
		r.now[p] = capReproBody(i, v)
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	// a0 has unsaved edits: live, not counted
	pcrType(t, r.bufs.docs["a0.go"], "// typing\n")
	r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
	r.patched, r.whole = New(r.bufs), New(r.bufs)
	t.Cleanup(func() { r.patched.Close() })
	t.Cleanup(func() { r.whole.Close() })
	r.patched.Update(r.doc, r.opts)
	r.whole.Update(r.doc, r.opts)
	r.pcrCheck("start")

	// 1. a0 saved: its file holds the typed text, the buffer is clean
	r.now["a0.go"] = r.bufs.docs["a0.go"].Buf.Snapshot().Text().String()
	r.bufs.docs["a0.go"] = view.NewDocument(r.now["a0.go"], buffer.Options{})
	r.pcrReload()
	r.pcrCheck("after a0 saved")

	// 2. a3 changed on disk (counted: the cap's last place)
	r.now["a3.go"] = capReproBody(3, "changed")
	r.bufs.docs["a3.go"] = view.NewDocument(r.now["a3.go"], buffer.Options{})
	r.pcrReload()
	r.pcrCheck("after a3 changed")

	// 3. a4 changed on disk, with unsaved edits in its buffer: after the
	// cap's last place
	r.now["a4.go"] = capReproBody(4, "changed")
	r.bufs.docs["a4.go"] = view.NewDocument(r.now["a4.go"], buffer.Options{})
	pcrType(t, r.bufs.docs["a4.go"], "// typing\n")
	r.pcrReload()
	r.pcrCheck("after a4 changed with unsaved edits")
}
