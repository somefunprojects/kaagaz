package reviewcomp

import (
	"context"
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func po5PaintCopy(t *testing.T, snap *Snapshot, path string) {
	t.Helper()
	its := findFileTextItems(snap, path)
	if len(its) == 0 {
		t.Fatalf("premise: no text items for %s", path)
	}
	for _, it := range its {
		if it.Text.Doc == nil && it.Text.EnsureDoc != nil {
			it.Text.EnsureDoc()
		}
	}
}

func po5CardOf(t *testing.T, snap *Snapshot, path string) view.ItemID {
	t.Helper()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadItem {
			continue
		}
		if ri := snap.ItemOf(it.ID); ri != nil && (ri.NewPath == path || ri.OldPath == path) {
			return it.ID
		}
	}
	t.Fatalf("premise: no item card for %s", path)
	return 0
}

// TestZZPO5GhostStaleTintPoisonsNewHeadBadge: badgeOf checks b.tintsByFile[fk]
// without verifying t.key == key && sameCopyFC(t.fc, fc). When a painted copy
// moves down on a reload while the reader stands on it, b.ghost runs before the
// file's new item and inserts the ghost's old tint (t1, for fc1) into
// b.tintsByFile[fk]. The file's new head (for fc2, whose line endings/BOM no
// longer differ) then reads t1 from b.tintsByFile[fk] and displays a false
// badge. Even after painting the new copy and running SettleTints + rebuild,
// the ghost still populates b.tintsByFile[fk][0] ahead of the new tint, so the
// false badge never clears.
//
// Promise: a copy's head never shows a false or stale badge, before or after
// paint, including when a ghost stands for an earlier change of the same file.
func TestZZPO5GhostStaleTintPoisonsNewHeadBadge(t *testing.T) {
	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)

	// Build 1: a_cap.go (Decisions #1 -> takes the 1 live slot), z_file.go
	// (Decisions #2 -> BEFORE b_mid.go in Routine, with CRLF->LF on package
	// line and an LF edit in Z() so canTintCopy is true), b_mid.go (Routine).
	old1 := map[string]string{
		"a_cap.go":  po4CapOld,
		"b_mid.go":  "package mid\n\nfunc mid() int {\n\treturn 1\n}\n",
		"z_file.go": "package z\r\n\nfunc zf() int {\n\treturn 1\n}\n",
	}
	new1 := map[string]string{
		"a_cap.go":  po4CapNew,
		"b_mid.go":  "package mid\n\nfunc mid() int {\n\treturn 2\n}\n",
		"z_file.go": "package z\n\nfunc zf() int {\n\treturn 2 //nolint\n}\n",
	}
	// Build 2: z_file.go drops //nolint (moves AFTER b_mid.go, leaving a ghost
	// before b_mid.go) and restores CRLF on package line so the new change has
	// NO line-ending badge.
	new2 := map[string]string{
		"a_cap.go":  po4CapNew,
		"b_mid.go":  "package mid\n\nfunc mid() int {\n\treturn 2\n}\n",
		"z_file.go": "package z\r\n\nfunc zf() int {\n\treturn 3\n}\n",
	}

	doc1 := buildReviewDocWithDeletes(t, old1, new1)
	doc2 := buildReviewDocWithDeletes(t, old1, new2)

	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	past := tintOpts(tintTheme())
	past.MaxFiles = 1

	src.Update(doc1, past)
	po5PaintCopy(t, src.Current(), "z_file.go")
	settle(t, src, doc1, past)
	if got := po4HeadBadges(src.Current(), "z_file.go"); len(got) == 0 || got[0] != "line endings changed" {
		t.Fatalf("premise: painted copy badge on doc1 = %q, want %q", got, "line endings changed")
	}

	// Reload with Reader on z_file.go's card so its old copy stays as a ghost
	// above b_mid.go while z_file.go's new item moves below b_mid.go.
	pastWithReader := past
	pastWithReader.Reader = po5CardOf(t, src.Current(), "z_file.go")
	src.Update(doc2, pastWithReader)
	if len(src.ghosts) == 0 {
		t.Fatal("premise: expected a ghost for moved z_file.go")
	}

	if got := po4HeadBadges(src.Current(), "z_file.go"); len(got) == 0 || got[0] != "" {
		t.Errorf("unpainted new head after ghost: got %q, want empty (stale ghost tint leaked)", got)
	}

	// Paint the new copy and settle: the false badge still never clears.
	po5PaintCopy(t, src.Current(), "z_file.go")
	settle(t, src, doc2, pastWithReader)
	if got := po4HeadBadges(src.Current(), "z_file.go"); len(got) == 0 || got[0] != "" {
		t.Errorf("painted and settled new head after ghost: got %q, want empty (false badge never cleared)", got)
	}
}

// TestZZPO5UnsavedLiveFilePastCapCallsCopyBadgeFalseBadge: item() sets
// st.pastCap = pastCap || it.NewPath == "" || b.s.mb.OverCap(it.NewPath, b.patch).
// OverCap ignores Modified(), so an open unsaved (modified) live file positioned
// past MaxFiles — or even at position 0 during a Patch when other files reached
// MaxFiles — gets st.pastCap == true. When its first item cannot bind live
// (e.g. a look-alike letters hunk without a Hidden/endings cause), fileHead calls
// badgeOf(..., pastCap=true), which runs copyBadge(fc) on a LIVE head. If the
// unsaved live buffer removed the disk's BOM, the live tint (owned=false) starts
// saidBadge="" while its badge is "", so SettleTints never clears the false
// "byte order mark changed" badge.
//
// Promise: live file heads never call copyBadge, matching editor e43fb6bfb,
// and never show a false badge that disagrees with the live buffer.
func TestZZPO5UnsavedLiveFilePastCapCallsCopyBadgeFalseBadge(t *testing.T) {
	const B = "\xef\xbb\xbf"

	// Item 1 (One, with //nolint -> Decisions, first item of the file) has a
	// Cyrillic look-alike letter (cause="look-alike letters", NOT
	// Hidden/endsCause, so badgeTint does not create a tint). Item 2 (two) is a
	// normal bindable edit. On disk, a BOM was added on the package line; the
	// user's unsaved live buffer has NO BOM.
	oldSrc := "package z\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
	diskSrc := B + "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 2\n}\n"
	bufSrc := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 2\n}\n"

	t.Run("unsaved_live_past_cap_position", func(t *testing.T) {
		// a_cap.go has an exported signature change + //nolint so it ranks
		// before z_file.go and fills the 1 counted live slot.
		capOld := "package cap\n\nfunc Cap() int {\n\treturn 1\n}\n"
		capNew := "package cap\n\nfunc Cap(x int) int {\n\treturn x //nolint\n}\n"
		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		dLive := po4Doc(t, []byte(bufSrc))
		sgcapUnsaved(t, dLive, "return 2\n}\n", "return 99\n}\n")

		doc := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_file.go": oldSrc},
			map[string]string{"a_cap.go": capNew, "z_file.go": diskSrc},
		)

		// Control: live inside MaxFiles (matches editor e43fb6bfb).
		ctl := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.go": dLive}})
		t.Cleanup(ctl.Close)
		opts := tintOpts(tintTheme())
		ctl.Update(doc, opts)
		settle(t, ctl, doc, opts)
		want := badgeInHead(ctl.Current(), "z_file.go")
		if want != "" {
			t.Fatalf("premise: live control head = %q, want empty", want)
		}

		// Same unsaved live file with MaxFiles=1 (a_cap.go takes the 1 counted slot;
		// z_file.go is Modified so it stays live, NOT a copy, yet OverCap is true).
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.go": dLive}})
		t.Cleanup(src.Close)
		past := opts
		past.MaxFiles = 1
		src.Update(doc, past)
		settle(t, src, doc, past)
		if got := badgeInHead(src.Current(), "z_file.go"); got != want {
			t.Errorf("unsaved live file past MaxFiles position: head says %q, want %q (OverCap forced copyBadge on live head)", got, want)
		}
	})

	t.Run("unsaved_live_position_0_on_mark_patch", func(t *testing.T) {
		dCap := view.NewDocument(po4CapNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		dLive := po4Doc(t, []byte(bufSrc))
		sgcapUnsaved(t, dLive, "return 2\n}\n", "return 99\n}\n")

		doc := buildReviewDocWithDeletes(t,
			map[string]string{
				"a_unsaved.go": oldSrc,
				"b_cap.go":     po4CapOld,
				"c_past.go":    "package c\n\nfunc c() int { return 1 }\n",
			},
			map[string]string{
				"a_unsaved.go": diskSrc,
				"b_cap.go":     po4CapNew,
				"c_past.go":    "package c\n\nfunc c() int { return 2 }\n",
			},
		)
		sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), doc.Ledger, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		doc0 := sess.Doc()
		var firstA reviewdoc.ContentID
		for _, it := range doc0.Items {
			if it.NewPath == "a_unsaved.go" {
				firstA = it.Content
				break
			}
		}
		if firstA == (reviewdoc.ContentID{}) {
			t.Fatal("premise: no item for a_unsaved.go")
		}
		if err := sess.Mark(firstA); err != nil {
			t.Fatal(err)
		}
		doc1 := sess.Doc()
		rows, tail, ok := doc1.Since(doc0.Gen())
		if !ok {
			t.Fatal("premise: Since failed")
		}

		src := New(&memBuffers{docs: map[string]*view.Document{"a_unsaved.go": dLive, "b_cap.go": dCap}})
		t.Cleanup(src.Close)
		past := tintOpts(tintTheme())
		past.MaxFiles = 1
		src.Update(doc0, past)
		settle(t, src, doc0, past)
		if got := badgeInHead(src.Current(), "a_unsaved.go"); got != "" {
			t.Fatalf("premise: position-0 unsaved live head before Patch = %q, want empty", got)
		}

		if !src.Patch(doc1, past, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("premise: Patch refused (%q)", src.Refusal())
		}
		settle(t, src, doc1, past)
		if got := badgeInHead(src.Current(), "a_unsaved.go"); got != "" {
			t.Errorf("position-0 unsaved live head after mark Patch = %q, want empty (OverCap(_, true) flipped st.pastCap)", got)
		}
	})
}

// TestZZPO5LiveHeadSameBaseReloadLosesBadge: with Options.Base set (the normal
// git-backed review case where key != ""), makeTint reuses an existing live
// fileTint on reload without updating t.fc. badgeOf then checks
// sameCopyFC(t.fc, fc) on b.s.tintsByFile[fk] even for live tints (owned=false),
// rejecting the file's own live tint whenever disk bytes changed since the tint
// was created:
//   - On a 2-item live file whose Item 1 does not bind live (look-alike letters) and
//     Item 2 binds live, Item 1 emits fileHead before Item 2 calls tintFor, so
//     badgeOf misses s.tints and emits ""; Item 2 then reuses t with its old
//     saidBadge, so SettleTints never re-patches and the badge is lost forever.
//   - On FoldFile after a reload under the same Base.Key, foldedRow calls
//     badgeOf with empty b.tints, misses s.tints, and drops the live badge.
//
// Promise: live file heads match editor e43fb6bfb.
func TestZZPO5LiveHeadSameBaseReloadLosesBadge(t *testing.T) {
	t.Run("two_item_live_file_reload_loses_badge_forever", func(t *testing.T) {
		oldSrc := "package z\r\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
		new1 := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 10\n}\n"
		new2 := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 20\n}\n"

		doc1 := buildReviewDocWithDeletes(t,
			map[string]string{"z_file.go": oldSrc},
			map[string]string{"z_file.go": new1},
		)
		doc2 := buildReviewDocWithDeletes(t,
			map[string]string{"z_file.go": oldSrc},
			map[string]string{"z_file.go": new2},
		)
		dLive := po4Doc(t, []byte(new1))
		src := New(&memBuffers{docs: map[string]*view.Document{"z_file.go": dLive}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{
			Key:  "pinned-base-sha",
			Read: func(context.Context, string, int64) ([]byte, error) { return []byte(oldSrc), nil },
		}

		src.Update(doc1, opts)
		settle(t, src, doc1, opts)
		if got := badgeInHead(src.Current(), "z_file.go"); got != "line endings changed" {
			t.Fatalf("premise: doc1 live head = %q, want %q", got, "line endings changed")
		}

		// Edit live buffer to match new2 (same *view.Document).
		sgcapUnsaved(t, dLive, "return 10", "return 20")
		src.Update(doc2, opts)
		settle(t, src, doc2, opts)
		if got := badgeInHead(src.Current(), "z_file.go"); got != "line endings changed" {
			t.Errorf("live head after same-base reload = %q, want %q (sameCopyFC rejected live tint in s.tints)", got, "line endings changed")
		}
	})

	t.Run("fold_live_file_after_same_base_reload_drops_badge", func(t *testing.T) {
		o1 := "a\r\nb\r\nc\r\n"
		n1 := "a\nb_v1\nc\n"
		n2 := "a\nb_v2\nc\n"
		doc1 := buildReviewDocWithDeletes(t, map[string]string{"z_file.txt": o1}, map[string]string{"z_file.txt": n1})
		doc2 := buildReviewDocWithDeletes(t, map[string]string{"z_file.txt": o1}, map[string]string{"z_file.txt": n2})

		dLive := po4Doc(t, []byte(n1))
		src := New(&memBuffers{docs: map[string]*view.Document{"z_file.txt": dLive}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{
			Key:  "pinned-base-sha",
			Read: func(context.Context, string, int64) ([]byte, error) { return []byte(o1), nil },
		}

		src.Update(doc1, opts)
		settle(t, src, doc1, opts)
		if got := badgeInHead(src.Current(), "z_file.txt"); got != "line endings changed" {
			t.Fatalf("premise: doc1 live head = %q, want %q", got, "line endings changed")
		}

		sgcapUnsaved(t, dLive, "b_v1", "b_v2")
		src.Update(doc2, opts)
		settle(t, src, doc2, opts)
		if got := badgeInHead(src.Current(), "z_file.txt"); got != "line endings changed" {
			t.Fatalf("premise: doc2 live head = %q, want %q", got, "line endings changed")
		}

		foldOpts := opts
		foldOpts.FoldFiles = map[string]bool{"z_file.txt": true}
		if !src.FoldFile(foldOpts, "z_file.txt") {
			t.Fatalf("premise: FoldFile refused (%q)", src.Refusal())
		}
		if got := badgeInHead(src.Current(), "z_file.txt"); got != "line endings changed" {
			t.Errorf("folded live head after same-base reload = %q, want %q (as on editor e43fb6bfb)", got, "line endings changed")
		}
	})
}

// TestZZPO5TwoRunsPatchLeavesOtherHeadStale: when a file is split into two runs
// (two fileHeads, sharing one fileKey in Source.headBadge and one fileTint),
// painting one copy creates t with t.saidBadge = "". If a mark Patch rebuilds
// only Run 1 before SettleTints runs, Run 1's badgeOf sets t.saidBadge =
// t.badge() and s.headBadge[fk] = t.badge(), while Run 0's fileHead is never
// rebuilt. SettleTints then sees t.badge() == t.saidBadge and returns empty,
// leaving Run 0's head stale ("") forever.
//
// Promise: all heads of a file settle to its painted tint's badge; no head
// remains stale forever.
func TestZZPO5TwoRunsPatchLeavesOtherHeadStale(t *testing.T) {
	// Order in Code section:
	//   1. a_cap.go (Decisions #1, live slot)
	//   2. b_file.go One() (Decisions #2 -> Run 0, past cap)
	//   3. m_mid.go M() (Decisions #3, past cap)
	//   4. b_file.go two() (Routine -> Run 1, past cap)
	doc := buildReviewDocWithDeletes(t,
		map[string]string{
			"a_cap.go":  po4CapOld,
			"b_file.go": "package b\r\n\nfunc One() int {\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n",
			"m_mid.go":  "package m\n\nfunc M() int {\n\treturn 1\n}\n",
		},
		map[string]string{
			"a_cap.go":  po4CapNew,
			"b_file.go": "package b\n\nfunc One() int {\n\treturn 2 //nolint\n}\n\nfunc two() int {\n\treturn 2\n}\n",
			"m_mid.go":  "package m\n\nfunc M() int {\n\treturn 2 //nolint\n}\n",
		},
	)
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), doc.Ledger, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc0 := sess.Doc()

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	past := tintOpts(tintTheme())
	past.MaxFiles = 1
	src.Update(doc0, past)

	heads0 := po4HeadBadges(src.Current(), "b_file.go")
	if len(heads0) < 2 {
		t.Fatalf("premise: want >= 2 runs (fileHeads) for b_file.go, got %d (%q)", len(heads0), heads0)
	}

	// Paint the copy (creates t with t.saidBadge = "", t.badge() = "line endings changed").
	po5PaintCopy(t, src.Current(), "b_file.go")

	// Before SettleTints runs, mark the second item (Run 1) so Patch rebuilds
	// only Run 1's segment.
	var bItems []*reviewdoc.Item
	for _, it := range doc0.Items {
		if it.NewPath == "b_file.go" {
			bItems = append(bItems, it)
		}
	}
	if len(bItems) < 2 {
		t.Fatalf("premise: want >= 2 items for b_file.go, got %d", len(bItems))
	}
	if err := sess.Mark(bItems[1].Content); err != nil {
		t.Fatal(err)
	}
	doc1 := sess.Doc()
	rows, tail, ok := doc1.Since(doc0.Gen())
	if !ok {
		t.Fatal("premise: Since failed")
	}
	if !src.Patch(doc1, past, Change{Rows: rows, Tail: tail}) {
		t.Fatalf("premise: mark Patch refused (%q)", src.Refusal())
	}

	// Now settle: every head of b_file.go must show "line endings changed".
	settle(t, src, doc1, past)
	heads := po4HeadBadges(src.Current(), "b_file.go")
	for i, h := range heads {
		if h != "line endings changed" {
			t.Errorf("run %d head badge = %q, want %q (all runs: %q)", i, h, "line endings changed", heads)
		}
	}
}

// TestZZPO5SteppedBuildCommitAfterPaintSettleLosesBadge: while a sliced reload
// build is in progress (having already built b_copy.go's unpainted head as ""),
// painting b_copy.go on the currently shown snapshot and running SettleTints +
// Patch updates t.saidBadge = "line endings changed" (without marking the build
// stale because cur.Doc == ns.Doc). When the sliced build finishes and commits,
// commit() carries t into s.tints without resetting t.saidBadge to b.headBadge[fk]
// (""). Subsequent SettleTints sees t.badge() == t.saidBadge and never patches
// the newly committed "" head.
//
// Promise: a painted copy's head badge is never lost permanently across a
// reload between paint and settle.
func TestZZPO5SteppedBuildCommitAfterPaintSettleLosesBadge(t *testing.T) {
	old1 := map[string]string{
		"a_cap.go":  po4CapOld,
		"b_copy.go": "package b\r\n\nfunc B() int {\n\treturn 1\n}\n",
	}
	new1 := map[string]string{
		"a_cap.go":  po4CapNew,
		"b_copy.go": "package b\n\nfunc B() int {\n\treturn 2\n}\n",
	}
	// Pad with many files after b_copy.go so a stepped build passes b_copy.go
	// before committing.
	for i := range 40 {
		p := fmt.Sprintf("z_pad_%02d.txt", i)
		old1[p] = "old\n"
		new1[p] = "new\n"
	}
	new2 := map[string]string{}
	for k, v := range new1 {
		new2[k] = v
	}
	new2["z_pad_39.txt"] = "newer\n"

	doc1 := buildReviewDocWithDeletes(t, old1, new1)
	doc2 := buildReviewDocWithDeletes(t, old1, new2)

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	past := tintOpts(tintTheme())
	past.MaxFiles = 1
	src.Update(doc1, past)

	// Begin a sliced reload of doc2 and step until b_copy.go's row has been
	// built (with headBadge[b_copy.go] == ""), but before the build commits.
	src.Begin(doc2, past)
	passedCopy := false
	for !src.Step(256, 0) {
		if src.bd != nil && src.bd.done["b_copy.go"] {
			passedCopy = true
			break
		}
	}
	if !passedCopy || !src.Building() {
		t.Fatal("premise: sliced build did not pause after building b_copy.go")
	}

	// Paint b_copy.go on the currently shown snapshot (doc1) and settle it.
	po5PaintCopy(t, src.Current(), "b_copy.go")
	settle(t, src, doc1, past)
	if got := badgeInHead(src.Current(), "b_copy.go"); got != "line endings changed" {
		t.Fatalf("premise: doc1 head after paint+settle = %q, want %q", got, "line endings changed")
	}

	// Finish the sliced build of doc2 and settle again.
	for !src.Step(0, 0) {
	}
	settle(t, src, doc2, past)
	if got := badgeInHead(src.Current(), "b_copy.go"); got != "line endings changed" {
		t.Errorf("doc2 head after mid-build paint+settle and commit = %q, want %q (t.saidBadge was stale after commit)", got, "line endings changed")
	}
}
