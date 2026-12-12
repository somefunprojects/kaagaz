package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZCRBaseHomeCutDisagreesOn201LinesNoFinalNewline checks Promise 3:
// Snapshot.BaseHome's cut rule must match before and after EnsureDoc.
// cutBytesEnd breaks out of its loop on nl < 0 BEFORE checking lines > maxRows,
// so a removed run of exactly tintRemovedMax+1 (201) lines without a trailing
// newline is left uncut (end) before EnsureDoc, then cut to 10 rows after
// EnsureDoc.
func TestZZCRBaseHomeCutDisagreesOn201LinesNoFinalNewline(t *testing.T) {
	make201NoNL := func(prefix string) string {
		var b strings.Builder
		for ln := 1; ln <= tintRemovedMax+1; ln++ {
			if ln > 1 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "%s line %03d", prefix, ln)
		}
		return b.String() // 201 lines, no trailing '\n'
	}

	t.Run("deleted_file_201_lines_no_final_newline", func(t *testing.T) {
		oldFiles := map[string]string{
			"gone201.txt": make201NoNL("gone"),
		}
		newFiles := map[string]string{
			"gone201.txt": "\x00gone",
		}
		doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{MaxFiles: 64})

		items := findFileTextItems(snap, "gone201.txt")
		if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected 1 deferred deleted copy for gone201.txt, got %d", len(items))
		}
		ri := snap.ItemOf(items[0].ID)
		_, baseBytes, ok := ri.BaseFile()
		if !ok {
			t.Fatal("premise: missing BaseFile")
		}
		off50 := strings.Index(string(baseBytes), "gone line 050")
		if off50 < 0 {
			t.Fatal("premise: line 50 not found")
		}

		idBefore, before := snap.BaseHome("gone201.txt", off50)
		if items[0].Text.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		idAfter, after := snap.BaseHome("gone201.txt", off50)
		if before != after || before {
			t.Fatalf("BaseHome(\"gone201.txt\", line 50) disagreed across EnsureDoc: before=(%v,%v), after=(%v,%v); want both false (201 lines without trailing newline must be cut to 10 rows)",
				idBefore, before, idAfter, after)
		}
	})

	t.Run("past_cap_modified_201_removed_lines_no_final_newline", func(t *testing.T) {
		oldFiles := map[string]string{
			"a_cap.go":  "package p\n\nfunc Cap() int { return 1 }\n",
			"z_mod.txt": "keep header\n" + make201NoNL("removed"),
		}
		newFiles := map[string]string{
			"a_cap.go":  "package p\n\nfunc Cap() int { return 2 } //nolint\n",
			"z_mod.txt": "keep header\nreplacement",
		}
		dCap := view.NewDocument(newFiles["a_cap.go"], buffer.Options{})
		t.Cleanup(dCap.Close)
		dMod := view.NewDocument(newFiles["z_mod.txt"], buffer.Options{})
		t.Cleanup(dMod.Close)
		doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_mod.txt": dMod}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{MaxFiles: 1})

		items := findFileTextItems(snap, "z_mod.txt")
		if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected 1 deferred past-cap copy for z_mod.txt, got %d", len(items))
		}
		ri := snap.ItemOf(items[0].ID)
		_, baseBytes, ok := ri.BaseFile()
		if !ok {
			t.Fatal("premise: missing BaseFile")
		}
		off50 := strings.Index(string(baseBytes), "removed line 050")
		if off50 < 0 {
			t.Fatal("premise: removed line 50 not found")
		}

		idBefore, before := snap.BaseHome("z_mod.txt", off50)
		if items[0].Text.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		idAfter, after := snap.BaseHome("z_mod.txt", off50)
		if before != after || before {
			t.Fatalf("BaseHome(\"z_mod.txt\", line 50) disagreed across EnsureDoc: before=(%v,%v), after=(%v,%v); want both false (201 removed lines without trailing newline must be cut to 10 rows)",
				idBefore, before, idAfter, after)
		}
	})
}
