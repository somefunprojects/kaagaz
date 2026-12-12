package reviewcomp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestR117BBaseHomeDeletedCutConsistencyBeforeAndAfterEnsure checks that
// Snapshot.BaseHome on an unpainted deleted copy >200 lines (tintRemovedMax)
// agrees with BaseHome after EnsureDoc, both when cut (KeepRemoved == nil)
// and when kept uncut by a base comment (KeepRemoved != nil).
func TestR117BBaseHomeDeletedCutConsistencyBeforeAndAfterEnsure(t *testing.T) {
	oldFiles := map[string]string{}
	newFiles := map[string]string{}
	for i := range 66 {
		p := fmt.Sprintf("d%03d.txt", i)
		var b strings.Builder
		for ln := 1; ln <= 250; ln++ {
			fmt.Fprintf(&b, "gone %03d line %03d\n", i, ln)
		}
		oldFiles[p] = b.String()
		newFiles[p] = "\x00gone"
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)

	t.Run("cut_without_keepRemoved", func(t *testing.T) {
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{MaxFiles: 64})
		items := findFileTextItems(snap, "d065.txt")
		if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected deferred deleted copy for d065.txt")
		}
		ri := snap.ItemOf(items[0].ID)
		_, baseBytes, ok := ri.BaseFile()
		if !ok {
			t.Fatal("premise: missing BaseFile")
		}
		off50 := strings.Index(string(baseBytes), "gone 065 line 050")
		if off50 < 0 {
			t.Fatal("premise: line 50 not found")
		}
		_, before := snap.BaseHome("d065.txt", off50)
		if items[0].Text.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		_, after := snap.BaseHome("d065.txt", off50)
		if before != after || before {
			t.Fatalf("BaseHome(\"d065.txt\", line50): deferred=%v, materialized=%v, want both false (cut to 10 rows)", before, after)
		}
	})

	t.Run("kept_uncut_with_keepRemoved", func(t *testing.T) {
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		src.KeepRemoved = func(path string, _, _ int) bool { return path == "d065.txt" }
		snap := src.Update(doc, Options{MaxFiles: 64})
		items := findFileTextItems(snap, "d065.txt")
		if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected deferred deleted copy for d065.txt")
		}
		ri := snap.ItemOf(items[0].ID)
		_, baseBytes, ok := ri.BaseFile()
		if !ok {
			t.Fatal("premise: missing BaseFile")
		}
		off50 := strings.Index(string(baseBytes), "gone 065 line 050")
		if off50 < 0 {
			t.Fatal("premise: line 50 not found")
		}
		idBefore, before := snap.BaseHome("d065.txt", off50)
		if items[0].Text.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		idAfter, after := snap.BaseHome("d065.txt", off50)
		if !before || !after || idBefore != idAfter {
			t.Fatalf("BaseHome(\"d065.txt\", line50) with KeepRemoved: deferred=(%v,%v), materialized=(%v,%v), want both true and equal",
				idBefore, before, idAfter, after)
		}
	})
}

// TestR117BBaseHomeScalesWith2000Files checks R102: Snapshot.BaseHome is O(1)
// in files per call (lazy per-snapshot basePath index, no full segment scan).
func TestR117BBaseHomeScalesWith2000Files(t *testing.T) {
	measure := func(nDel int) float64 {
		oldFiles := map[string]string{
			"m000.go": "package p\n\nfunc M000() int { return 1 }\n",
			"m001.go": "package p\n\nfunc M001() int { return 1 }\n",
		}
		newFiles := map[string]string{
			"m000.go": "package p\n\nfunc M000() int { return 2 }\n",
			"m001.go": "package p\n\nfunc M001() int { return 2 }\n",
		}
		d0 := view.NewDocument(newFiles["m000.go"], buffer.Options{})
		d1 := view.NewDocument(newFiles["m001.go"], buffer.Options{})
		t.Cleanup(d0.Close)
		t.Cleanup(d1.Close)
		for i := range nDel {
			p := fmt.Sprintf("d%04d.txt", i)
			oldFiles[p] = fmt.Sprintf("deleted line 1 of %s\ndeleted line 2 of %s\n", p, p)
			newFiles[p] = "\x00gone"
		}
		doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
		src := New(&memBuffers{docs: map[string]*view.Document{"m000.go": d0, "m001.go": d1}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{MaxFiles: 64})
		target := fmt.Sprintf("d%04d.txt", nDel-1)
		// Warm lazy basePath index once.
		if _, ok := snap.BaseHome(target, 0); !ok {
			t.Fatalf("premise: BaseHome(%q, 0) = false", target)
		}
		const reps = 50
		t0 := time.Now()
		for range reps {
			_, _ = snap.BaseHome(target, 0)
		}
		return float64(time.Since(t0).Nanoseconds()) / reps
	}
	ns50 := measure(50)
	ns2000 := measure(2000)
	t.Logf("BaseHome per call: 50 files = %.0fns, 2000 files = %.0fns (%.1fx)", ns50, ns2000, ns2000/max(ns50, 1))
	if ns2000 > ns50*8+5000 {
		t.Fatalf("BaseHome scales linearly with changed file count (R102): 50 files = %.0fns, 2000 files = %.0fns (%.1fx)",
			ns50, ns2000, ns2000/max(ns50, 1))
	}
}
