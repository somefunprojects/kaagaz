package reviewcomp

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamUnfoldedClosedUTF16SameFinalNLKeepsStaleBadge: a closed (no tab)
// unfolded file goes from UTF-8 CRLF to UTF-16 ending with '\n' (matching
// base's final newline, so EndsCause is ShownAsIs and causesOf reports only
// "invalid UTF-8"). bind sees len(cand)==0 and calls badgeTint, which returns
// false without reading the file. badgeOf then sees mb.Read==nil and
// mb.Open==nil, falls back to the earlier build's UTF-8 CRLF tint document,
// and permanently stamps "line endings changed" on the unfolded header. Commit
// drops the old tint so SettleTints never clears it.
func TestZZXfamUnfoldedClosedUTF16SameFinalNLKeepsStaleBadge(t *testing.T) {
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
		t.Errorf("unfolded closed a3.go now UTF-16 (same final NL), after settle: head badges %q, want none", got)
	}
}

// TestZZXfamOpenTabUTF16PatchReloadKeepsStaleBadge: an open-tab file goes from
// UTF-8 CRLF to UTF-16 and reloads via PatchReload. Because badgeOf checks
// mb.Read before mb.Open, and mb.files still holds the previous build's UTF-8
// CRLF File during a patch, badgeOf ignores the open UTF-16 tab and stamps a
// permanent stale "line endings changed" badge on the header.
func TestZZXfamOpenTabUTF16PatchReloadKeepsStaleBadge(t *testing.T) {
	old, now, bufs := zzR3Docs(t)
	opts := Options{MaxFiles: 7}
	src := New(bufs) // open in a tab (Open returns bufs.docs[p])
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

	if _, ok := src.PatchReload(opts, PlanReload(doc1, doc2)); !ok {
		t.Fatalf("premise: PatchReload refused (%q)", src.Refusal())
	}
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc2, opts, Change{Tail: -1, Names: names})
	}
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("open-tab a3.go now UTF-16 via PatchReload, after settle: head badges %q, want none", got)
	}
}

// TestZZXfamOpenLFUnfoldedLookAlikeKeepsStaleBadge: an open-tab, unfolded,
// valid UTF-8 file goes from CRLF back to LF (matching base endings!) with a
// look-alike letter (Cyrillic 'а'). Because causesOf reports "look-alike
// letters", bind skips it and badgeTint returns false without updating the
// tint; badgeOf borrows Build 1's stale CRLF tint from s.tints, commit drops
// it, and SettleTints never fires: the 100% LF file permanently shows
// "line endings changed".
func TestZZXfamOpenLFUnfoldedLookAlikeKeepsStaleBadge(t *testing.T) {
	old, now, bufs := zzR3Docs(t)
	opts := Options{MaxFiles: 7}
	src := New(bufs)
	t.Cleanup(src.Close)

	doc1 := buildReviewDocWithDeletes(t, old, now)
	src.Update(doc1, opts)
	settle(t, src, doc1, opts)
	src.Update(doc1, opts)
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "line endings changed" {
		t.Fatalf("premise: a3.go badges %q, want [line endings changed]", got)
	}

	lfLookAlike := "package p\n\nfunc F3() int { return 1 } // p\u0430y\n"
	dLF := view.NewDocument(lfLookAlike, buffer.Options{})
	t.Cleanup(dLF.Close)
	bufs.docs["a3.go"] = dLF
	now["a3.go"] = lfLookAlike
	doc2 := buildReviewDocWithDeletes(t, old, now)

	src.Update(doc2, opts)
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc2, opts, Change{Tail: -1, Names: names})
	}
	if got := cbrBadges(src.Current(), "a3.go"); len(got) != 1 || got[0] != "" {
		t.Errorf("open-tab unfolded 100%% LF file (with look-alike), after settle: head badges %q, want none", got)
	}
}

// TestZZXfamTwoItemLiveFileBaseMovesToLFKeepsStaleBadge: a 2-item live file
// whose Item 1 is a fallbackCopy (look-alike letters) and Item 2 binds live
// starts with CRLF base vs LF target ("line endings changed"). When the base
// changes to LF (matching target, no endings change), Item 1 emits fileHead
// before Item 2 calls tintFor, borrowing the old tint's badge from s.tints.
// Item 2 then creates a fresh tint t2 with badge == "" and saidBadge == "".
// SettleTints sees t2.badge() == t2.saidBadge and never updates the header,
// leaving a live, unfolded, settled LF file permanently badged
// "line endings changed".
func TestZZXfamTwoItemLiveFileBaseMovesToLFKeepsStaleBadge(t *testing.T) {
	oldCRLF := "package z\r\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
	oldLF := "package z\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
	newLF := "package z\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 10\n}\n"

	doc1 := buildReviewDocWithDeletes(t, map[string]string{"z_file.go": oldCRLF}, map[string]string{"z_file.go": newLF})
	doc2 := buildReviewDocWithDeletes(t, map[string]string{"z_file.go": oldLF}, map[string]string{"z_file.go": newLF})

	dLive := po4Doc(t, []byte(newLF))
	src := New(&memBuffers{docs: map[string]*view.Document{"z_file.go": dLive}})
	t.Cleanup(src.Close)

	opts1 := tintOpts(tintTheme())
	opts1.Base = &BaseText{
		Key:  "base-crlf",
		Read: func(context.Context, string, int64) ([]byte, error) { return []byte(oldCRLF), nil },
	}
	src.Update(doc1, opts1)
	settle(t, src, doc1, opts1)
	if got := badgeInHead(src.Current(), "z_file.go"); got != "line endings changed" {
		t.Fatalf("premise: doc1 head badge = %q, want %q", got, "line endings changed")
	}

	opts2 := tintOpts(tintTheme())
	opts2.Base = &BaseText{
		Key:  "base-lf",
		Read: func(context.Context, string, int64) ([]byte, error) { return []byte(oldLF), nil },
	}
	src.Update(doc2, opts2)
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc2, opts2, Change{Tail: -1, Names: names})
	}
	if got := badgeInHead(src.Current(), "z_file.go"); got != "" {
		t.Errorf("2-item live file after base moved CRLF -> LF and settle: head badge = %q, want empty", got)
	}
}

// TestZZXfamDroppedBuildThenPatchReloadClosedUTF16KeepsStaleBadge: after a
// stepped build starts (mb.Begin resets mb.files to a fresh empty map) and is
// dropped (Source.Drop leaves mb.files detached from mb.done), PatchReload of
// a closed file turning CRLF -> UTF-16 writes the new UTF-16 File into mb.done
// via PatchFile, while badgeOf calls mb.Read which reads the empty mb.files.
// badgeOf falls back to the old UTF-8 CRLF tint document and stamps a stale
// "line endings changed" badge even for the no-final-NL UTF-16 case 44baa72b8
// targeted.
func TestZZXfamDroppedBuildThenPatchReloadClosedUTF16KeepsStaleBadge(t *testing.T) {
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

	// Start and drop a stepped build: detaches mb.files from mb.done.
	src.Begin(doc1, opts)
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
		t.Errorf("closed a3.go CRLF -> UTF-16 via PatchReload after Begin+Drop: head badges %q, want none", got)
	}
}
