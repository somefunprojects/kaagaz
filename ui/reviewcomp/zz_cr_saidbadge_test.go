package reviewcomp

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func crHeadBadges(snap *Snapshot, path string) []string {
	var out []string
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri == nil || (ri.NewPath != path && ri.OldPath != path) {
			continue
		}
		badge := ""
		for _, c := range it.Head.Cells {
			switch c.Text {
			case "line endings changed", "byte order mark changed", "line endings and byte order mark changed":
				badge = c.Text
			}
		}
		out = append(out, badge)
	}
	return out
}

func crSettleAll(t *testing.T, src *Source, doc *reviewdoc.Doc, opts Options) int {
	t.Helper()
	patches := 0
	for range 10 {
		names := src.SettleTints()
		if len(names) == 0 {
			if !src.TintsBusy() {
				return patches
			}
			time.Sleep(time.Millisecond)
			continue
		}
		patches += len(names)
		if !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
			src.Update(doc, opts)
		}
	}
	return patches
}

// TestZZCRCommitResetsSaidBadgeCausesRepatchStorm checks that resetting
// t.saidBadge = "" for every owned copy tint in Source.commit causes a
// re-patch storm after every full reload: with 200 already-painted copies
// whose heads ALREADY carry their badge ("line endings changed"), every
// reload commit clears saidBadge on all 200 tints and forces SettleTints to
// return and re-patch all 200 files on every commit.
func TestZZCRCommitResetsSaidBadgeCausesRepatchStorm(t *testing.T) {
	const nCopies = 200
	oldFiles := map[string]string{
		"a_cap.go": "package p\n\nfunc Cap() int { return 1 }\n",
	}
	newFiles := map[string]string{
		"a_cap.go": "package p\n\nfunc Cap() int { return 2 } //nolint\n",
	}
	for i := range nCopies {
		p := fmt.Sprintf("z_copy_%03d.go", i)
		// CRLF on the untouched package line so the hunk is ShownAsIs (canTintCopy=true)
		// while the whole-file diff produces the "line endings changed" head badge.
		oldFiles[p] = fmt.Sprintf("package p\r\n\nfunc F%03d() int {\n\treturn 1\n}\n", i)
		newFiles[p] = fmt.Sprintf("package p\n\nfunc F%03d() int {\n\treturn 2\n}\n", i)
	}
	doc1 := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	newFiles2 := make(map[string]string, len(newFiles))
	for k, v := range newFiles {
		newFiles2[k] = v
	}
	newFiles2["a_cap.go"] = "package p\n\nfunc Cap() int { return 3 } //nolint\n"
	doc2 := buildReviewDocWithDeletes(t, oldFiles, newFiles2)

	dCap := view.NewDocument(newFiles["a_cap.go"], buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	opts := Options{MaxFiles: 1}

	snap := src.Update(doc1, opts)
	// Paint all 200 past-cap copies and settle them once.
	painted := 0
	for i := range nCopies {
		p := fmt.Sprintf("z_copy_%03d.go", i)
		items := findFileTextItems(snap, p)
		ensured := false
		for _, it := range items {
			if it.Text != nil && it.Text.EnsureDoc != nil {
				if it.Text.EnsureDoc() == nil {
					t.Fatalf("premise: EnsureDoc failed for %s", p)
				}
				ensured = true
			}
		}
		if !ensured {
			t.Fatalf("premise: expected deferred copy for %s (got %d text items)", p, len(items))
		}
		painted++
	}
	if painted != nCopies {
		t.Fatalf("premise: painted %d, want %d", painted, nCopies)
	}
	crSettleAll(t, src, doc1, opts)

	// Verify all 200 heads carry their badge before reloading.
	for i := range nCopies {
		p := fmt.Sprintf("z_copy_%03d.go", i)
		if hs := crHeadBadges(src.Current(), p); len(hs) == 0 || hs[0] != "line endings changed" {
			t.Fatalf("premise: %s head badges before reload = %q, want [line endings changed]", p, hs)
		}
	}

	// Now run 3 repeated reloads where none of the 200 copies changed.
	// Their heads ALREADY show "line endings changed" right after commit(),
	// so SettleTints() must return 0 files, not all 200.
	totalStorm := 0
	for pass := 1; pass <= 3; pass++ {
		d := doc2
		if pass%2 == 0 {
			d = doc1
		}
		t0 := time.Now()
		snap = src.Update(d, opts)
		tUpdate := time.Since(t0)

		// Confirm the commit already put the badge on the file heads.
		if hs := crHeadBadges(snap, "z_copy_000.go"); len(hs) == 0 || hs[0] != "line endings changed" {
			t.Fatalf("premise: reload %d z_copy_000.go head = %q, want [line endings changed]", pass, hs)
		}

		names := src.SettleTints()
		tPatch0 := time.Now()
		if len(names) > 0 {
			_ = src.Patch(d, opts, Change{Tail: -1, Names: names})
		}
		tPatch := time.Since(tPatch0)
		t.Logf("reload %d: Update=%v SettleTints=%d files redundantPatch=%v", pass, tUpdate, len(names), tPatch)
		totalStorm += len(names)
	}
	if totalStorm > 0 {
		t.Fatalf("commit() wiped saidBadge on already-badged painted copies across 3 reloads, causing SettleTints() to return %d redundant file patches (want 0)", totalStorm)
	}
}
