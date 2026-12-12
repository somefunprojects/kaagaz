package reviewcomp

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZSGFixPatchReloadPastCapNonBindableDisagreesWithRebuild checks Q5:
// When a review is already past MaxFiles=64 and a reload adds a new past-cap
// file whose line hunk has a cause (e.g. final newline changed, so
// !hasBindablePart), PatchReload takes the !ok && !hasBindablePart branch in
// builder.item without setting pastCap=true (and without refusing the patch),
// leaving Snapshot.IsPastCapCopy == false. A full Update on the exact same doc
// checks b.pastCap before causesOf and sets Snapshot.IsPastCapCopy == true.
func TestZZSGFixPatchReloadPastCapNonBindableDisagreesWithRebuild(t *testing.T) {
	oldFiles := map[string]string{}
	newFiles := map[string]string{}
	docs := map[string]*view.Document{}
	for i := range 66 {
		p := fmt.Sprintf("f%02d.go", i)
		oldFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 0 }\n", i)
		newFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d(x int) int { return %d }\n", i, i+1)
		docs[p] = view.NewDocument(newFiles[p], buffer.Options{})
	}
	// Extra test file (SectionTests, ordered after all 66 SectionCode files)
	// unchanged in doc1, then modified in doc2 with a hidden character (\u200b)
	// on the changed line: EndsKept()==true so hasLinePart=true, while causesOf
	// gives "hidden characters" so hasBindablePart=false.
	oldFiles["z_end_test.go"] = "package p\n\nfunc TestZ() { _ = 0 }\n"
	newFiles["z_end_test.go"] = "package p\n\nfunc TestZ() { _ = 0 }\n"
	docs["z_end_test.go"] = view.NewDocument("package p\n\nfunc TestZ() { _ = 1 } // \u200b\n", buffer.Options{})

	doc1 := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	newFiles2 := map[string]string{}
	for k, v := range newFiles {
		newFiles2[k] = v
	}
	newFiles2["z_end_test.go"] = "package p\n\nfunc TestZ() { _ = 1 } // \u200b\n"
	doc2 := buildReviewDocWithDeletes(t, oldFiles, newFiles2)

	var zContent reviewdoc.ContentID
	for _, it := range doc2.Items {
		if it.NewPath == "z_end_test.go" {
			zContent = it.Content
			break
		}
	}
	if zContent == (reviewdoc.ContentID{}) {
		t.Fatal("premise: z_end_test.go item not in doc2")
	}

	opts := Options{MaxFiles: 64}
	patched := New(&memBuffers{docs: docs})
	t.Cleanup(patched.Close)
	patched.Update(doc1, opts)

	plan := PlanReload(doc1, doc2)
	if _, ok := patched.PatchReload(opts, plan); !ok {
		t.Fatalf("premise: PatchReload refused (%q)", patched.Refusal())
	}

	full := New(&memBuffers{docs: docs})
	t.Cleanup(full.Close)
	full.Update(doc2, opts)

	gotPatched := patched.Current().IsPastCapCopy(zContent)
	gotFull := full.Current().IsPastCapCopy(zContent)
	if gotPatched != gotFull {
		t.Errorf("IsPastCapCopy(z_end_test.go): PatchReload=%v, full Update=%v (PatchReload dropped pastCap on !hasBindablePart past-cap file)", gotPatched, gotFull)
	}
}
