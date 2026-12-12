package reviewcomp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZCLBaseHomeFindsUnmaterializedPastCapAndDeletedCopy checks that
// Snapshot.BaseHome finds removed lines in a past-cap copy (>64 files) and in
// a deferred deleted file (>64 deleted files) even before EnsureDoc has run
// (i.e. before the copy was ever scrolled on screen).
func TestZZCLBaseHomeFindsUnmaterializedPastCapAndDeletedCopy(t *testing.T) {
	oldFiles := map[string]string{}
	newFiles := map[string]string{}
	docs := map[string]*view.Document{}
	// 66 modified files -> files past MaxFiles=64 are deferred read-only copies.
	for i := range 66 {
		p := fmt.Sprintf("m%02d.go", i)
		oldFiles[p] = fmt.Sprintf("package p\n\nfunc M%02d() int {\n\t// removed line %02d\n\treturn 1\n}\n", i, i)
		newFiles[p] = fmt.Sprintf("package p\n\nfunc M%02d() int {\n\treturn 2\n}\n", i)
		d := view.NewDocument(newFiles[p], buffer.Options{})
		t.Cleanup(d.Close)
		docs[p] = d
	}
	// 66 deleted files -> deleted files past MaxFiles=64 (b.copiesBuilt>=64) are deferred.
	for i := range 66 {
		p := fmt.Sprintf("d%02d.txt", i)
		oldFiles[p] = fmt.Sprintf("deleted line 1 of %02d\ndeleted line 2 of %02d\n", i, i)
		newFiles[p] = "\x00gone"
	}

	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{MaxFiles: 64})

	// Pick a modified past-cap copy and a deferred deleted file that were NOT materialized yet.
	var modPath, delPath string
	var modOff, delOff int
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Doc != nil || it.Text.EnsureDoc == nil {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri == nil {
			continue
		}
		if ri.NewPath != "" && modPath == "" {
			_, base, ok := ri.BaseFile()
			if ok {
				idx := strings.Index(string(base), "// removed line")
				if idx >= 0 {
					modPath, modOff = ri.OldPath, idx
				}
			}
		}
		if ri.NewPath == "" && delPath == "" {
			_, base, ok := ri.BaseFile()
			if ok && len(base) > 0 {
				delPath, delOff = ri.OldPath, 0
			}
		}
	}
	if modPath == "" || delPath == "" {
		t.Fatalf("premise: expected deferred modified (%q) and deferred deleted (%q) copies", modPath, delPath)
	}

	if _, ok := snap.BaseHome(modPath, modOff); !ok {
		t.Errorf("BaseHome(%q, %d) = false before EnsureDoc on unmaterialized past-cap copy", modPath, modOff)
	}
	if _, ok := snap.BaseHome(delPath, delOff); !ok {
		t.Errorf("BaseHome(%q, %d) = false before EnsureDoc on unmaterialized deferred deleted file", delPath, delOff)
	}
}

// TestZZCLReplacedMaterializedCopyWithDeferredLeavesReleasedInLive checks that
// when a materialized past-cap copy (in s.live) is replaced in a later build by
// a deferred copy (doc == nil, not in b.live), commit must remove the replaced
// excerpt from s.live instead of leaving a released excerpt in s.live that a
// subsequent build reuses via liveAt.
func TestZZCLReplacedMaterializedCopyWithDeferredLeavesReleasedInLive(t *testing.T) {
	makeDoc := func(lastBody string) (*reviewdoc.Doc, map[string]*view.Document) {
		oldFiles := map[string]string{}
		newFiles := map[string]string{}
		docs := map[string]*view.Document{}
		for i := range 3 {
			p := fmt.Sprintf("f%02d.go", i)
			oldFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 1 }\n", i)
			body := fmt.Sprintf("package p\n\nfunc F%02d() int { return 2 }\n", i)
			if i == 2 {
				body = lastBody
			}
			newFiles[p] = body
			d := view.NewDocument(body, buffer.Options{})
			t.Cleanup(d.Close)
			docs[p] = d
		}
		doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
		// Clear Old.Data on f02.go so makeTint uses async Base.Read (baseIn=false until read finishes).
		for _, fc := range doc.Ledger.ChangeSet.Files {
			if fc.NewPath == "f02.go" {
				fc.Old.Size = int64(len(fc.Old.Data))
				fc.Old.Data = nil
			}
		}
		return doc, docs
	}

	v1 := "package p\n\nfunc F02() int { return 20 }\n"
	v2 := "package p\n\nfunc F02() int { return 30 }\n"
	doc1, docs1 := makeDoc(v1)
	doc2, _ := makeDoc(v2)
	doc3, _ := makeDoc(v1)

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	bt := &BaseText{
		Key: "base1",
		Read: func(ctx context.Context, path string, max int64) ([]byte, error) {
			select {
			case <-block:
				return []byte("package p\n\nfunc F02() int { return 1 }\n"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}

	src := New(&memBuffers{docs: docs1})
	t.Cleanup(src.Close)
	opts := Options{MaxFiles: 2, Base: bt}

	// Build 1: f02.go is past MaxFiles=2 -> deferred copy lv1.
	snap1 := src.Update(doc1, opts)
	items1 := findFileTextItems(snap1, "f02.go")
	if len(items1) != 1 || items1[0].Text.Doc != nil || items1[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected 1 deferred copy for f02.go, got %d (doc=%v)", len(items1), items1[0].Text.Doc)
	}
	// Materialize lv1: puts lv1 into s.live with t.baseIn == false (async Read blocked).
	d1 := items1[0].Text.EnsureDoc()
	if d1 == nil {
		t.Fatal("premise: EnsureDoc returned nil")
	}

	// Build 2: f02.go changes to v2. Because t.baseIn == false, priorTint returns nil,
	// so lv2 is deferred (doc == nil). attach puts lv1 in b.replaced, but does not set b.live[k] = nil.
	_ = src.Update(doc2, opts)

	// Build 3: f02.go reverts to v1. liveAt(k) must NOT return the released lv1 from s.live.
	snap3 := src.Update(doc3, opts)
	items3 := findFileTextItems(snap3, "f02.go")
	if len(items3) != 1 {
		t.Fatalf("expected 1 text item for f02.go in build 3, got %d", len(items3))
	}
	ti := items3[0].Text
	if ti.Doc == nil && ti.EnsureDoc != nil {
		ti.EnsureDoc()
	}
	if ti.Doc == nil || ti.Window == nil {
		t.Fatalf("build 3 f02.go has nil doc/window after ensure")
	}
	if _, ok := ti.Window(ti.Doc.Buf.Snapshot()); !ok {
		t.Fatalf("build 3 f02.go reused a released excerpt from s.live: Window() returned ok=false")
	}
}

// TestZZCLMidBuildEnsureStaleCopyNotLeftInLive checks that if a deferred copy
// lv1 from snap1 is materialized mid-build (via EnsureDoc) AFTER a stepped
// build for changed doc2 has already built a new deferred copy lv2 for the same
// slot, commit must not leave stale lv1 (doc1) in s.live shadowing lv2 (doc2).
func TestZZCLMidBuildEnsureStaleCopyNotLeftInLive(t *testing.T) {
	makeDoc := func(body2 string) (*reviewdoc.Doc, map[string]*view.Document) {
		oldFiles := map[string]string{}
		newFiles := map[string]string{}
		docs := map[string]*view.Document{}
		for i := range 6 {
			p := fmt.Sprintf("f%02d.go", i)
			oldFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 1 }\n", i)
			body := fmt.Sprintf("package p\n\nfunc F%02d() int { return 2 }\n", i)
			if i == 2 {
				body = body2
			}
			newFiles[p] = body
			d := view.NewDocument(body, buffer.Options{})
			t.Cleanup(d.Close)
			docs[p] = d
		}
		return buildReviewDocWithDeletes(t, oldFiles, newFiles), docs
	}

	v1 := "package p\n\nfunc F02() int { return 100 }\n"
	v2 := "package p\n\nfunc F02() int { return 200 }\n"
	doc1, docs1 := makeDoc(v1)
	doc2, _ := makeDoc(v2)

	src := New(&memBuffers{docs: docs1})
	t.Cleanup(src.Close)
	opts := Options{MaxFiles: 2}

	snap1 := src.Update(doc1, opts)
	items1 := findFileTextItems(snap1, "f02.go")
	if len(items1) != 1 || items1[0].Text.Doc != nil || items1[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected deferred copy for f02.go in snap1")
	}
	id := items1[0].ID

	// Start stepped build for doc2; step until f02.go has been processed in b.out
	// while the build is still in progress.
	src.Begin(doc2, opts)
	materialized := false
	for !src.Step(tickRow*2, 0) {
		if !materialized && src.bd != nil && src.bd.b.out.liveOf[id] != nil {
			// Now materialize snap1's deferred lv1 while build 2 is still running.
			if items1[0].Text.EnsureDoc() == nil {
				t.Fatal("premise: snap1 EnsureDoc returned nil")
			}
			materialized = true
		}
	}
	if !materialized {
		t.Fatal("premise: build 2 finished before f02.go could be materialized mid-build")
	}

	// After build 2 commits, snap2 must reflect v2, and s.live must NOT retain stale lv1 (v1).
	snap2 := src.Current()
	lv2 := snap2.liveOf(id)
	if lv2 == nil {
		t.Fatal("premise: snap2 missing liveOf for f02.go")
	}
	if live, ok := src.live[lv2.key]; ok && live != lv2 {
		t.Fatalf("commit left stale excerpt in s.live[%q] (doc1) shadowing snap2's lv2 (doc2)", lv2.key)
	}
}

// TestZZCLDroppedBuildDoesNotMutateDeferredCopyBaseOf checks that reusing an
// unmaterialized deferred copy in bindCopy's attach path during a stepped build
// that is later dropped does not mutate prev.baseOf on the live snapshot.
func TestZZCLDroppedBuildDoesNotMutateDeferredCopyBaseOf(t *testing.T) {
	oldFiles := map[string]string{}
	newFiles := map[string]string{}
	docs := map[string]*view.Document{}
	for i := range 6 {
		p := fmt.Sprintf("f%02d.go", i)
		oldFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 1 }\n", i)
		newFiles[p] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 2 }\n", i)
		d := view.NewDocument(newFiles[p], buffer.Options{})
		t.Cleanup(d.Close)
		docs[p] = d
	}
	doc1 := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	doc2 := buildReviewDocWithDeletes(t, oldFiles, newFiles)

	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	// Non-nil KeepRemoved (always set in Workspace) bypasses the fast-reuse branch
	// on line 2654 and enters attach().
	src.KeepRemoved = func(string, int, int) bool { return false }

	opts := Options{MaxFiles: 2}
	snap1 := src.Update(doc1, opts)
	items1 := findFileTextItems(snap1, "f02.go")
	if len(items1) != 1 || items1[0].Text.Doc != nil {
		t.Fatalf("premise: expected deferred copy for f02.go")
	}
	lv1 := snap1.liveOf(items1[0].ID)
	wantBaseOf := lv1.baseOf

	src.Begin(doc2, opts)
	for !src.Step(tickRow*2, 0) {
		if src.bd != nil && src.bd.b.out.liveOf[items1[0].ID] != nil {
			src.Drop()
			break
		}
	}
	if lv1.baseOf != wantBaseOf {
		t.Fatalf("dropped build mutated prev.baseOf on live snapshot's deferred copy (got %p, want %p)", lv1.baseOf, wantBaseOf)
	}
}

// TestZZCLRebuildDoesNotMaterialize64MoreDeletedFilesPerPass checks that
// unchanged reloads of a review with >MaxFiles deleted files keep never-seen
// deleted files deferred and out of s.live instead of eagerly materializing
// 64 more deleted files on every rebuild (because fast-reuse does not count
// reused eager copies against b.copiesBuilt).
func TestZZCLRebuildDoesNotMaterialize64MoreDeletedFilesPerPass(t *testing.T) {
	oldFiles := map[string]string{}
	newFiles := map[string]string{}
	for i := range 200 {
		p := fmt.Sprintf("del%03d.txt", i)
		oldFiles[p] = fmt.Sprintf("line 1 of %03d\nline 2 of %03d\n", i, i)
		newFiles[p] = "\x00gone"
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	opts := Options{MaxFiles: 64}

	src.Update(doc, opts)
	live1 := len(src.live)
	if live1 > 64 {
		t.Fatalf("premise: initial build materialized %d deleted files (> MaxFiles=64)", live1)
	}
	// Three unchanged rebuilds (as happen when live files land from disk or on reload).
	for pass := 2; pass <= 4; pass++ {
		src.Update(doc, opts)
	}
	if len(src.live) > 64 {
		t.Fatalf("after 3 unchanged rebuilds, s.live grew from %d to %d (want <= 64); every rebuild eagerly materializes 64 more never-seen deleted files", live1, len(src.live))
	}
}
