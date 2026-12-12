package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// sgcapUnsaved gives d an unsaved edit replacing from with to.
func sgcapUnsaved(t *testing.T, d *view.Document, from, to string) {
	t.Helper()
	s0 := d.Buf.Snapshot()
	idx := strings.Index(s0.Text().String(), from)
	if idx < 0 {
		t.Fatalf("premise: %q not in buffer", from)
	}
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: idx, End: idx + len(from), Text: to})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !d.Modified() {
		t.Fatal("premise: document not modified after the edit")
	}
}

// TestZZSGCapUncountedFileFullVsPatchReload: the commit promises pastCap is
// decided by the file's place in the cap order, never by Document state,
// "the same in a full Update and in PatchReload".
//
// 66 changed files f00..f65, MaxFiles 64: f64 and f65 are past the cap.
// f00, first in the order and so inside the cap, is open with unsaved
// edits over its changed line (Buffers.Open, Modified: not counted against
// the cap) so its item cannot bind live and is shown as a copy. The reload
// changes f00 again (same unsaved edit), so PatchReload rebuilds its item.
//
// OverCap answers for f00 from its uncounted File: built whole,
// b.counted >= maxFiles at the moment f00 is reached (0: not past);
// patched, donePast || doneCounted >= maxFiles of the whole last build
// (f64 was past: past). Same doc, two answers; with the tab's text
// differing from the copy, one route refuses the tick and the other lets
// it through.
//
// At the boundary (65 files, f00 uncounted: exactly 64 counted, no file
// past the cap at all) the patch branch still says past, from
// doneCounted >= maxFiles.
func TestZZSGCapUncountedFileFullVsPatchReload(t *testing.T) {
	for _, n := range []int{66, 65} {
		t.Run(fmt.Sprintf("%dFiles", n), func(t *testing.T) { sgcapUncounted(t, n) })
	}
}

func sgcapUncounted(t *testing.T, nFiles int) {
	oldFiles := map[string]string{}
	newFiles := map[string]string{}
	docs := map[string]*view.Document{}
	for i := range nFiles {
		p := fmt.Sprintf("f%02d.go", i)
		oldFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 0 }\n", i)
		newFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d(x int) int { return %d }\n", i, i+1)
		docs[p] = view.NewDocument(newFiles[p], buffer.Options{})
		t.Cleanup(docs[p].Close)
	}
	doc1 := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	newFiles2 := map[string]string{}
	for k, v := range newFiles {
		newFiles2[k] = v
	}
	newFiles2["f00.go"] = "package p\n\nfunc F00(y int) int { return 1 }\n"
	doc2 := buildReviewDocWithDeletes(t, oldFiles, newFiles2)
	var f00 reviewdoc.ContentID
	for _, it := range doc2.Items {
		if it.NewPath == "f00.go" {
			f00 = it.Content
		}
	}
	if f00 == (reviewdoc.ContentID{}) {
		t.Fatal("premise: f00.go item not in doc2")
	}
	// the person's unsaved edit: neither load's line is in the buffer
	sgcapUnsaved(t, docs["f00.go"], "func F00(x int) int { return 1 }", "func F00(z int) int { return 999 }")

	opts := Options{MaxFiles: 64}
	bufs := &memBuffers{docs: docs}

	patched := New(bufs)
	t.Cleanup(patched.Close)
	patched.Update(doc1, opts)
	if _, ok := patched.PatchReload(opts, PlanReload(doc1, doc2)); !ok {
		t.Fatalf("premise: PatchReload refused (%q)", patched.Refusal())
	}

	full := New(bufs)
	t.Cleanup(full.Close)
	full.Update(doc2, opts)

	if !full.Current().IsCopy(f00) || !patched.Current().IsCopy(f00) {
		t.Fatalf("premise: f00.go is not a copy (full %v, patched %v)", full.Current().IsCopy(f00), patched.Current().IsCopy(f00))
	}
	gotFull := full.Current().IsPastCapCopy(f00)
	gotPatched := patched.Current().IsPastCapCopy(f00)
	if gotFull != gotPatched {
		t.Errorf("IsPastCapCopy(f00.go: first in the cap order, open with unsaved edits, shown as a copy): full Update=%v, PatchReload=%v", gotFull, gotPatched)
	}
	if gotPatched {
		t.Errorf("PatchReload calls f00.go (first of %d in the cap order, inside MaxFiles=64) past the cap because its unsaved edits leave it uncounted", nFiles)
	}
}
