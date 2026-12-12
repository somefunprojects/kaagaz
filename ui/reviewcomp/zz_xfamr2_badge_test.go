package reviewcomp

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamR2OpenTabFoldedUTF16FullUpdateKeepsStaleBadge: an open-tab file
// starts as UTF-8 CRLF (badged "line endings changed") and is then rewritten
// as UTF-16 and folded on a full Update. Because mbuf.Builder.Read now falls
// back to b.done during a new build, badgeOf receives the previous build's
// UTF-8 CRLF File instead of nil, shadowing mb.Open (the UTF-16 tab) and
// permanently stamping a stale "line endings changed" badge.
func TestZZXfamR2OpenTabFoldedUTF16FullUpdateKeepsStaleBadge(t *testing.T) {
	old, now, bufs := zzR3Docs(t)
	opts := Options{MaxFiles: 7}
	src := New(bufs) // open in a tab
	t.Cleanup(src.Close)

	doc1 := buildReviewDocWithDeletes(t, old, now)
	src.Update(doc1, opts)
	settle(t, src, doc1, opts)
	src.Update(doc1, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "line endings changed" {
		t.Fatalf("premise: a3.go badges %q, want [line endings changed]", got)
	}

	d16, u16 := zzR3UTF16(t)
	bufs.docs["a3.go"] = d16
	now["a3.go"] = u16
	doc2 := buildReviewDocWithDeletes(t, old, now)
	opts.FoldFiles = map[string]bool{"a3.go": true}

	src.Update(doc2, opts)
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc2, opts, Change{Tail: -1, Names: names})
	}
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("open-tab folded a3.go now UTF-16 on full Update, after settle: head badges %q, want none", got)
	}
}

// TestZZXfamR2OpenTabUnfoldedUTF16FullUpdateKeepsStaleBadge: an open-tab
// unfolded file goes from UTF-8 CRLF to UTF-16 ending with '\n' (same final
// NL as base, so bind/badgeTint skip reading the file) on a full Update.
// Because mbuf.Builder.Read now falls back to b.done during a new build,
// badgeOf gets Build 1's UTF-8 CRLF File instead of checking mb.Open (the
// UTF-16 tab), permanently stamping a stale "line endings changed" badge.
func TestZZXfamR2OpenTabUnfoldedUTF16FullUpdateKeepsStaleBadge(t *testing.T) {
	old, now, bufs := zzR3Docs(t)
	opts := Options{MaxFiles: 7}
	src := New(bufs) // open in a tab
	t.Cleanup(src.Close)

	doc1 := buildReviewDocWithDeletes(t, old, now)
	src.Update(doc1, opts)
	settle(t, src, doc1, opts)
	src.Update(doc1, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "line endings changed" {
		t.Fatalf("premise: a3.go badges %q, want [line endings changed]", got)
	}

	u16NL := "\xff\xfe\x01\x4e\x01\x4e\n"
	d16, err := view.NewDocumentBytes([]byte(u16NL), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d16.Close)
	if d16.Buf.Snapshot().Format().Encoding == buffer.UTF8 {
		t.Fatal("premise: buffer is UTF-8")
	}
	bufs.docs["a3.go"] = d16
	now["a3.go"] = u16NL
	doc2 := buildReviewDocWithDeletes(t, old, now)

	src.Update(doc2, opts)
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc2, opts, Change{Tail: -1, Names: names})
	}
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("open-tab unfolded a3.go now UTF-16 (same final NL) on full Update, after settle: head badges %q, want none", got)
	}
}

// TestZZXfamR2SteppedDropReadThenPatchReloadClosedUTF16KeepsStaleBadge: a
// stepped build reads closed UTF-8 CRLF file a3.go into mb.files before being
// dropped via Source.Drop. When a3.go then turns UTF-16 (no final NL) and
// reloads via PatchReload, PatchFile writes the UTF-16 File into mb.done,
// while mb.Read checks mb.files first and returns the dropped build's older
// UTF-8 CRLF File, stamping a stale "line endings changed" badge.
func TestZZXfamR2SteppedDropReadThenPatchReloadClosedUTF16KeepsStaleBadge(t *testing.T) {
	old, now, bufs := zzR3Docs(t)
	opts := Options{MaxFiles: 7}
	src := New(zzBLClosed{bufs})
	t.Cleanup(src.Close)

	doc1 := buildReviewDocWithDeletes(t, old, now)
	src.Update(doc1, opts)
	settle(t, src, doc1, opts)
	src.Update(doc1, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "line endings changed" {
		t.Fatalf("premise: a3.go badges %q, want [line endings changed]", got)
	}

	// Start a stepped build and advance just until a3.go is read into mb.files,
	// then drop the build before it finishes.
	src.Begin(doc1, opts)
	readA3 := false
	for src.Building() {
		src.Step(1, 0)
		if src.bd != nil && src.bd.b.tints[bufs.docs["a3.go"]] != nil {
			readA3 = true
			break
		}
	}
	if !readA3 || !src.Building() {
		t.Fatalf("premise: stepped build did not pause mid-build after reading a3.go (readA3=%v building=%v)", readA3, src.Building())
	}
	src.Drop()

	d16, u16 := zzR3UTF16(t) // no final NL: badgeTint calls PatchFile("a3.go")
	bufs.docs["a3.go"] = d16
	now["a3.go"] = u16
	doc2 := buildReviewDocWithDeletes(t, old, now)

	if _, ok := src.PatchReload(opts, PlanReload(doc1, doc2)); !ok {
		t.Fatalf("premise: PatchReload refused (%q)", src.Refusal())
	}
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc2, opts, Change{Tail: -1, Names: names})
	}
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("closed a3.go CRLF -> UTF-16 via PatchReload after stepped read + Drop: head badges %q, want none", got)
	}
}

// TestZZXfamR2GhostPaintedFirstReloadSplitsCopyIntoTwoDocs: when an unpainted
// past-cap ghost (fc1) paints before its moved current items (fc2, same New
// bytes), src.tintsByFile[fk] holds [doc1(fc1), doc2(fc2)]. On an unchanged
// reload, a 2-hunk item misses bindCopy's fast path and calls
// findCopyDoc(..., sameFC=false), which picks doc1 (index 0) instead of doc2
// and creates a second fileTint for fc2 on doc1, while a 1-hunk item keeps
// doc2 via the fast path. The same FileChange now has two separate owned copy
// docs and tints that disagree (settled=1 on doc2, unsettled/loading=1 on doc1).
func TestZZXfamR2GhostPaintedFirstReloadSplitsCopyIntoTwoDocs(t *testing.T) {
	newZ := "package z\n\nfunc First() int {\n\ta := 10\n\tb := 2\n\tc := 3\n\td := 40\n\treturn a + b + c + d\n}\n\nfunc Second() int {\n\tx := 10\n\treturn x //nolint\n}\n"
	old1 := "package z\n\nfunc First() int {\n\ta := 10\n\tb := 2\n\tc := 3\n\td := 40\n\treturn a + b + c + d\n}\n\nfunc Second() int {\n\tx := 10\n\treturn x\n}\n"
	old2 := "package z\r\n\nfunc First() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\treturn a + b + c + d\n}\n\nfunc Second() int {\n\tx := 1\n\treturn x //nolint\n}\n"

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)

	opts1 := tintOpts(tintTheme())
	opts1.MaxFiles = 1
	opts1.Base = &BaseText{
		Key:  "base-1",
		Read: func(context.Context, string, int64) ([]byte, error) { return []byte(old1), nil },
	}
	oldMap1 := map[string]string{"a_cap.go": po4CapOld, "b_mid.go": zzBLMidBig, "z_file.go": old1}
	nowMap := map[string]string{"a_cap.go": po4CapNew, "b_mid.go": l9Mid, "z_file.go": newZ}
	doc1 := buildReviewDocWithDeletes(t, oldMap1, nowMap)
	for _, fc := range doc1.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_file.go" {
			fc.Old.Data = nil
		}
	}
	// Build 1: z_file.go adds //nolint (Decisions, before b_mid.go), past-cap and UNPAINTED.
	src.Update(doc1, opts1)
	card1 := po5CardOf(t, src.Current(), "z_file.go")

	// Build 2: base moves old1 -> old2 (same New bytes, CRLF -> LF, //nolint
	// already in base so z_file.go moves after b_mid.go; First has 2 non-adjacent
	// hunks and Second has 1 hunk). Reader on Build 1's card leaves an unpainted
	// ghost for fc1 before z_file.go's current items for fc2.
	blockBase2 := make(chan struct{})
	closedGate := false
	t.Cleanup(func() {
		if !closedGate {
			close(blockBase2)
		}
	})
	var gate atomic.Bool
	opts2 := tintOpts(tintTheme())
	opts2.MaxFiles = 1
	opts2.Reader = card1
	opts2.Base = &BaseText{
		Key: "base-2",
		Read: func(ctx context.Context, _ string, _ int64) ([]byte, error) {
			if gate.Load() {
				select {
				case <-blockBase2:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return []byte(old2), nil
		},
	}
	oldMap2 := map[string]string{"a_cap.go": po4CapOld, "b_mid.go": zzBLMidBig, "z_file.go": old2}
	doc2 := buildReviewDocWithDeletes(t, oldMap2, nowMap)
	for _, fc := range doc2.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_file.go" {
			fc.Old.Data = nil
		}
	}
	src.Update(doc2, opts2)
	if len(src.ghosts) == 0 {
		t.Fatal("premise: expected an unpainted ghost for moved z_file.go")
	}

	snap := src.Current()
	curItems := findFileTextItems(snap, "z_file.go")
	curIDs := map[view.ItemID]bool{}
	for _, it := range curItems {
		curIDs[it.ID] = true
	}
	var ghostEnsure func() *view.Document
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Text == nil || curIDs[it.ID] || it.Text.EnsureDoc == nil {
			continue
		}
		if snap.ItemOf(it.ID) == nil {
			ghostEnsure = it.Text.EnsureDoc
			break
		}
	}
	if ghostEnsure == nil {
		t.Fatal("premise: could not find unpainted ghost TextItem")
	}

	// 1. Paint the ghost FIRST (doc1, fc1).
	ghostDoc := ghostEnsure()
	if ghostDoc == nil {
		t.Fatal("premise: ghost EnsureDoc returned nil")
	}
	// 2. Paint all copy-tinted current items SECOND (doc2, fc2) and settle.
	var curDoc *view.Document
	painted := 0
	for _, it := range curItems {
		if it.Text.EnsureDoc == nil {
			continue
		}
		d := it.Text.EnsureDoc()
		if d == nil {
			t.Fatal("premise: current item EnsureDoc returned nil")
		}
		painted++
		if curDoc == nil {
			curDoc = d
		} else if d != curDoc {
			t.Fatalf("premise: current items got different docs %p and %p before reload", curDoc, d)
		}
	}
	if painted < 3 {
		t.Fatalf("premise: expected >= 3 painted current copy windows (2-hunk First + 1-hunk Second), got %d", painted)
	}
	if curDoc == ghostDoc {
		t.Fatal("premise: current item unexpectedly shared ghost doc on paint")
	}
	settle(t, src, doc2, opts2)

	// 3. Unchanged reload of doc2 (as triggered after settle while ghost stands).
	// Gate Base.Read: base-2 is already settled on doc2, so an unchanged reload
	// must reuse doc2 without re-reading base-2 or regressing items to loading.
	gate.Store(true)
	opts2.Reader = 0
	src.Update(doc2, opts2)

	afterItems := findFileTextItems(src.Current(), "z_file.go")
	tintedDocs := map[*view.Document]bool{}
	src.mu.Lock()
	for _, it := range afterItems {
		if it.Text.Doc != nil && src.tints[it.Text.Doc] != nil {
			tintedDocs[it.Text.Doc] = true
		}
	}
	fc2Docs := 0
	fc2Settled, fc2Unsettled := 0, 0
	var fc2 = doc2.Ledger.ChangeSet.Files[0]
	for _, fc := range doc2.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_file.go" {
			fc2 = fc
			break
		}
	}
	for _, tnt := range src.tints {
		if tnt != nil && tnt.owned && sameCopyFC(tnt.fc, fc2) {
			fc2Docs++
			if tnt.baseIn {
				fc2Settled++
			} else {
				fc2Unsettled++
			}
		}
	}
	src.mu.Unlock()
	if len(tintedDocs) != 1 || fc2Docs != 1 {
		t.Errorf("after unchanged reload, z_file.go's current items have %d tinted copy docs and %d owned tints for fc2 (settled=%d, unsettled=%d; want 1 and 1)", len(tintedDocs), fc2Docs, fc2Settled, fc2Unsettled)
	}
	for _, b := range po4HeadBadges(src.Current(), "z_file.go") {
		if b != "line endings changed" {
			t.Errorf("after unchanged reload of settled copy, z_file.go head badge = %q, want %q (all %q)", b, "line endings changed", po4HeadBadges(src.Current(), "z_file.go"))
		}
	}
	closedGate = true
	close(blockBase2)
}
