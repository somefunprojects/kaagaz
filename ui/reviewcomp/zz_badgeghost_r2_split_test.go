package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZBadgeGhostR2SteppedBuildGhostAndCurrentSplitOneChangeIntoTwoDocs:
// When a past-cap file has an unpainted ghost (fc1) and two unpainted current
// items (1-hunk First followed by 2-hunk Second, both for fc2 with the same
// New bytes as fc1), a stepped reload of doc2 splits fc2 across two separate
// owned copy documents:
//  1. Slice 1 builds First via bindCopy's fast path (still unpainted, Doc==nil).
//  2. Mid-build, the ghost paints -> doc1 with src.tints[doc1] = t1(fc1).
//  3. Slice 2 builds 2-hunk Second (misses fast path) -> findCopyDoc(..., false)
//     reuses doc1 and installs t2(fc2) in b.tints[doc1] (not yet in src.tints).
//  4. Before commit, First paints via lv.ensure -> findCopyDoc(..., true) checks
//     src.tints, rejects doc1 (still t1(fc1)), and creates a second copy doc2
//     with src.tints[doc2] = t2'(fc2).
//  5. Commit preserves both b.tints[doc1]=t2(fc2) and s.tints[doc2]=t2'(fc2).
//
// After commit — and even after a subsequent unchanged reload — fc2 remains
// split across two separate owned copy docs and two fileTints.
func TestZZBadgeGhostR2SteppedBuildGhostAndCurrentSplitOneChangeIntoTwoDocs(t *testing.T) {
	// First() has 1 hunk (placed BEFORE Second() in file order), Second() has
	// 2 non-adjacent hunks (so it misses bindCopy's fast path on reload).
	newZ := "package z\n\nfunc First() int {\n\tx := 10\n\treturn x //nolint\n}\n\nfunc Second() int {\n\ta := 10\n\tb := 2\n\tc := 3\n\td := 40\n\treturn a + b + c + d\n}\n"
	old1 := "package z\n\nfunc First() int {\n\tx := 10\n\treturn x\n}\n\nfunc Second() int {\n\ta := 10\n\tb := 2\n\tc := 3\n\td := 40\n\treturn a + b + c + d\n}\n"
	old2 := "package z\r\n\nfunc First() int {\n\tx := 1\n\treturn x //nolint\n}\n\nfunc Second() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\treturn a + b + c + d\n}\n"

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)

	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1

	oldMap1 := map[string]string{"a_cap.go": po4CapOld, "b_mid.go": zzBLMidBig, "z_file.go": old1}
	nowMap := map[string]string{"a_cap.go": po4CapNew, "b_mid.go": l9Mid, "z_file.go": newZ}
	doc1 := buildReviewDocWithDeletes(t, oldMap1, nowMap)

	// Build 1: z_file.go adds //nolint (Decisions, before b_mid.go), past-cap, UNPAINTED.
	src.Update(doc1, opts)
	card1 := po5CardOf(t, src.Current(), "z_file.go")

	// Build 2: base moves old1 -> old2 (same New bytes; //nolint already in base
	// so z_file.go moves after b_mid.go with 1-hunk First then 2-hunk Second).
	// Reader on Build 1's card leaves an unpainted ghost for fc1.
	oldMap2 := map[string]string{"a_cap.go": po4CapOld, "b_mid.go": zzBLMidBig, "z_file.go": old2}
	doc2 := buildReviewDocWithDeletes(t, oldMap2, nowMap)
	opts2 := opts
	opts2.Reader = card1
	src.Update(doc2, opts2)
	if len(src.ghosts) == 0 {
		t.Fatal("premise: expected an unpainted ghost for moved z_file.go")
	}

	snap2 := src.Current()
	curItems := findFileTextItems(snap2, "z_file.go")
	var unpainted []view.Item
	for _, it := range curItems {
		if it.Text.EnsureDoc != nil && it.Text.Doc == nil {
			unpainted = append(unpainted, it)
		}
	}
	if len(unpainted) < 3 {
		t.Fatalf("premise: expected >= 3 unpainted copy windows (1-hunk First + 2-hunk Second), got %d", len(unpainted))
	}
	firstItem := unpainted[0]
	secondItem := unpainted[len(unpainted)-1]
	firstKey := snap2.liveOf(firstItem.ID).key
	secondKey := snap2.liveOf(secondItem.ID).key
	if snap2.ItemOf(firstItem.ID).Content == snap2.ItemOf(secondItem.ID).Content {
		t.Fatal("premise: expected First and Second to be distinct review items")
	}

	curIDs := map[view.ItemID]bool{}
	for _, it := range curItems {
		curIDs[it.ID] = true
	}
	var ghostEnsure func() *view.Document
	for i := range snap2.Len() {
		it := snap2.Item(i)
		if it.Text == nil || curIDs[it.ID] || it.Text.EnsureDoc == nil {
			continue
		}
		if snap2.ItemOf(it.ID) == nil {
			ghostEnsure = it.Text.EnsureDoc
			break
		}
	}
	if ghostEnsure == nil {
		t.Fatal("premise: could not find unpainted ghost TextItem")
	}

	// Build 3: stepped reload of doc2 while ghost stands.
	opts3 := opts
	opts3.Reader = 0
	src.Begin(doc2, opts3)

	// Step until First (1-hunk) is processed by bindCopy fast path, before Second.
	builtFirst := false
	for src.Building() {
		src.Step(1, 0)
		if src.bd != nil && src.bd.b.used[firstKey] && !src.bd.b.used[secondKey] {
			builtFirst = true
			break
		}
	}
	if !builtFirst || !src.Building() {
		t.Fatalf("premise: stepped build did not pause between First (%v) and Second (%v), building=%v",
			src.bd != nil && src.bd.b.used[firstKey], src.bd != nil && src.bd.b.used[secondKey], src.Building())
	}

	// Mid-build 1: paint the ghost (creates doc1 with src.tints[doc1] = t1(fc1)).
	ghostDoc := ghostEnsure()
	if ghostDoc == nil {
		t.Fatal("premise: ghost EnsureDoc returned nil")
	}

	// Step until Second (2-hunk) is built, before commit.
	builtSecond := false
	for src.Building() {
		src.Step(1, 0)
		if src.bd != nil && src.bd.b.used[secondKey] {
			builtSecond = true
			break
		}
	}
	if !builtSecond || !src.Building() {
		t.Fatalf("premise: stepped build did not pause after Second before commit (builtSecond=%v building=%v)", builtSecond, src.Building())
	}

	// Mid-build 2: paint First (live in snap2, unpainted). Its lv.ensure checks
	// src.tints (where doc1 still holds t1(fc1)) and allocates a second doc2.
	firstDoc := firstItem.Text.EnsureDoc()
	if firstDoc == nil {
		t.Fatal("premise: First EnsureDoc returned nil")
	}

	// Finish Build 3 (commits).
	for src.Building() {
		src.Step(1, 0)
	}

	var fc2 *changeset.FileChange
	for _, fc := range doc2.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_file.go" {
			fc2 = fc
			break
		}
	}
	check := func(phase string) {
		afterItems := findFileTextItems(src.Current(), "z_file.go")
		docs := map[*view.Document]bool{}
		src.mu.Lock()
		for _, it := range afterItems {
			if it.Text.Doc != nil && src.tints[it.Text.Doc] != nil {
				docs[it.Text.Doc] = true
			}
		}
		fc2Tints := 0
		for _, tn := range src.tints {
			if tn != nil && tn.owned && sameCopyFC(tn.fc, fc2) {
				fc2Tints++
			}
		}
		src.mu.Unlock()
		if len(docs) != 1 || fc2Tints != 1 {
			t.Errorf("%s: z_file.go current items split across %d copy docs and %d owned tints for fc2 (want 1 and 1)", phase, len(docs), fc2Tints)
		}
	}
	check("after stepped build commit")

	src.Update(doc2, opts3)
	check("after subsequent unchanged reload")
}

// TestZZBadgeGhostR2CopiedToRenamedWithBaseTextHidesTrueBadge: with a real
// BaseText (pinned git base commit, Key != ""), a past-cap copy z_file.go
// starts as Status=Copied from a_src.go (CRLF base -> LF target, badged
// "line endings changed"). Deleting a_src.go turns z_file.go into
// Status=Renamed with the exact same BaseText.Key, OldPath, NewPath, Old.Data
// and New.Data. Because makeTint reuses s.tints[doc] whenever key != "" without
// updating t.fc (which stays Status=Copied), badgeOf's sameCopyFC(t.fc, fc)
// check rejects the reused tint and permanently hides the true
// "line endings changed" badge.
func TestZZBadgeGhostR2CopiedToRenamedWithBaseTextHidesTrueBadge(t *testing.T) {
	root := t.TempDir()
	baseSrc := "package z\r\n\nfunc Shared() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\te := 5\n\tf := 6\n\treturn a + b + c + d + e + f\n}\n"
	modSrc := "package z\r\n\nfunc Shared() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\te := 5\n\tf := 60\n\treturn a + b + c + d + e + f\n}\n"
	copyNew := "package z\n\nfunc Shared() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 40\n\te := 5\n\tf := 6\n\treturn a + b + c + d + e + f\n}\n"

	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a_cap.go", po4CapOld)
	write("a_src.go", baseSrc)
	baseID := gitCommitBase(t, root)

	// Build 1: a_cap.go modified (live slot 1), a_src.go modified (so
	// pairRenames pairs z_file.go as Status=Copied from a_src.go, CRLF -> LF).
	write("a_cap.go", po4CapNew)
	write("a_src.go", modSrc)
	write("z_file.go", copyNew)
	loadDoc := func() *reviewdoc.Doc {
		cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return sess.Doc()
	}
	doc1 := loadDoc()
	var fc1 *changeset.FileChange
	for _, fc := range doc1.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_file.go" {
			fc1 = fc
		}
	}
	if fc1 == nil || fc1.Status != changeset.Copied || fc1.OldPath != "a_src.go" {
		t.Fatalf("premise: doc1 z_file.go = %+v, want Status=Copied OldPath=a_src.go", fc1)
	}

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)

	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	opts.Base = &BaseText{
		Key:  baseID,
		Read: func(context.Context, string, int64) ([]byte, error) { return []byte(baseSrc), nil },
	}

	src.Update(doc1, opts)
	po5PaintCopy(t, src.Current(), "z_file.go")
	settle(t, src, doc1, opts)
	src.Update(doc1, opts)
	if got := po4HeadBadges(src.Current(), "z_file.go"); len(got) == 0 || got[0] != "line endings changed" {
		t.Fatalf("premise: Copied z_file.go badges = %q, want [line endings changed]", got)
	}

	// Build 2: remove a_src.go -> z_file.go becomes Status=Renamed from a_src.go
	// on the exact same baseID and bytes.
	if err := os.Remove(filepath.Join(root, "a_src.go")); err != nil {
		t.Fatal(err)
	}
	doc2 := loadDoc()
	var fc2 *changeset.FileChange
	for _, fc := range doc2.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_file.go" {
			fc2 = fc
		}
	}
	if fc2 == nil || fc2.Status != changeset.Renamed || fc2.OldPath != "a_src.go" {
		t.Fatalf("premise: doc2 z_file.go = %+v, want Status=Renamed OldPath=a_src.go", fc2)
	}

	src.Update(doc2, opts)
	settle(t, src, doc2, opts)
	src.Update(doc2, opts)

	if got := po4HeadBadges(src.Current(), "z_file.go"); len(got) == 0 || got[0] != "line endings changed" {
		t.Errorf("Renamed z_file.go (after Copied on same BaseText.Key) head badges = %q, want [line endings changed] (true badge hidden because makeTint kept stale t.fc=Copied)", got)
	}
}
