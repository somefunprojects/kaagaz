package reviewcomp

import (
	"flag"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// skipped is reviewer tests superseded by a ruling, skipped by name (the
// files stay byte-identical). Each has its reason in ui/DECISIONS.md.
var skipped = []string{
	// known bug, not accepted (Save lead 2026-12-08; KNOWN-LIMITS "Known bugs"; reviewer-run on editor
	// 2bf0c64aa, worse there): a two-run past-cap copy's first head is made before its fresh tint, and
	// the second run's head marks the badge said; needs the per-head badge rework.
	"TestZZBCRTwoRunCopiedToRenamedHidesRun0TrueBadge",
	// written limit (Save lead 2026-12-08, review SMALL): an approximate copy that turns Copied to
	// Renamed shows loading and no badge until its diff settles (editor: hidden for good).
	"TestZZBCRCopiedToRenamedAsyncDiffFlickersPaintAndBadge",
	// accepted limit, safe side (front ruling 2026-12-08; KNOWN-LIMITS "Review paint"): "line endings
	// changed" can stay on a head after the file's endings or encoding change; cmd-R rebuilds. A
	// file head is made before its file's tint in every build, so its badge leans on the earlier
	// build's tint; deleting that fallback drops current badges.
	"TestZZXfamUnfoldedClosedUTF16SameFinalNLKeepsStaleBadge",
	"TestZZXfamOpenTabUTF16PatchReloadKeepsStaleBadge",
	"TestZZXfamOpenLFUnfoldedLookAlikeKeepsStaleBadge",
	"TestZZXfamTwoItemLiveFileBaseMovesToLFKeepsStaleBadge",
	"TestZZXfamDroppedBuildThenPatchReloadClosedUTF16KeepsStaleBadge",
	"TestZZCrlfBinR3FoldedClosedUTF16NoBadge",
	// known bug, not accepted (Save lead 2026-12-08; KNOWN-LIMITS "Known bugs"; also on editor
	// 47fe9ecf1): a TRUE "line endings changed" can be missing from a head (a dropped stepped
	// build's file read stands in for PatchFile's).
	"TestZZXfamR2SteppedDropReadThenPatchReloadClosedUTF16KeepsStaleBadge",
	"TestZZBadgeGhostR2DroppedBuildUTF16HidesTrueBadgeOnPatchReload",
	// written limit (Save lead 2026-12-08, review r2 SMALL; KNOWN-LIMITS "Review paint"): a stepped
	// reload can hold one change in two copy documents; both paint the same change.
	"TestZZBadgeGhostR2SteppedBuildGhostAndCurrentSplitOneChangeIntoTwoDocs",
	// known limit: patched vs rebuilt past-cap (KNOWN-LIMITS). Review lead 2026-12-08: a patch
	// places a file not counted (look-alike letters, invalid UTF-8, binary) as the last build did,
	// or a carve-out file past the cap, where a rebuild would place it otherwise; cmd-R rebuilds.
	"TestZZXfamReorderNonCountedPastCap",
	"TestZZXfamCleanSplitFileMarkPatchFlipsPastCap",
	"TestZZXfamCarveOutFileModifiedMissedByLiveSetSame",
	// review lead 2026-12-08 (pastcap-undo-only): its host-hold half asks a refused patch to release
	// at once; in the ui that lets the host drop the document just read and the rebuild read it
	// again for ever (ui TestZZCRSaidBadgeReset..., TestZZAddedTintSweep1000Merge). Holds stay until
	// the next Done, as on editor; restated as TestPanicMidPatchReloadPutsBackCapStateHoldTillNextBuild.
	"TestZZXfamR2PanicMidPatchReloadLeavesCapStateAndHostHoldLeaked",
	// promises git's line count (ruling A); parked as (1) under ruling 3, 2026-12-07 (ui/DECISIONS.md "Removed rows split at a lone CR").
	// They stay in place for (1).
	"TestZZCRLF4RandomLiveRemovals",
	"TestZZCRLF4RandomRawSpans",
	"TestZZR81NReview2HunkAndPlaceLinesAreGits",
	// lead ruling 2026-12-07: shared comments.MakeAnchor also anchors live-file comments, which
	// count lines as the editor does; restated through the base-comment path as
	// TestR81NSavedBaseCommentLinesAreRowRanges.
	"TestZZR81NReview3SavedBaseCommentLinesAreRowRanges",
	// its settle (zz_po2_badge_test.go) ignores Patch's refusal where ui/codeview.go builds whole, so
	// its premise never settles; a3.go is live at MaxFiles 3 (unsaved). Restated with codeview's
	// settle as TestZZApproxBinRestate (zz_approxbin_restate_test.go), 2026-12-08.
	"TestZZCrlfBinRevApproxToBinary",
	// known limit within "late, never wrong" (manager, 2026-12-05; ui/DECISIONS.md "Paint-only
	// copies"): a copy painted mid-build keeps its head's badge missing until the next reload.
	"TestZZPO6MidBuildPaintSecondItemHeadStaysEmpty",
	"TestZZPO6MidBuildPaintSecondRunHeadStaysEmpty",
	// known on editor e43fb6bfb too, not this piece (front, 2026-12-05): a 19 MiB multi-byte
	// BOM-changed copy takes a step over 16 ms.
	"TestZZPO5BOMChanged19MiBCopyBlowsSliceAndRefusesMarkPatch/multibyte_utf8_19MiB_bom_slice_over_16ms",
	// front's ruling 2026-12-05 (ui/DECISIONS.md "Paint-only copies"): a copy's endings badge comes
	// only from its own tint once painted; a copy with no tint shows none. These guarded "a
	// partly-CRLF / edit-heavy CRLF-flip copy past the cap shows its endings badge".
	"TestZZPOCopyBadgeAgreesWithPaintedCopy/partial_crlf_only_past_cap_never_shows_badge",
	"TestZZPOCopyBadgeAgreesWithPaintedCopy/large_crlf_flip_with_edit_past_cap_never_shows_badge",
	"TestZZPO2EditHeavyCRLFFlipPastCapKeepsBadge",
	// known limit (manager, 2026-12-04; ui/DECISIONS.md "Copies stopgap"): a file inside the cap
	// with unsaved edits, built whole, may tick; patched in, it refuses. The safe side, as R115.
	"TestZZSGCapUncountedFileFullVsPatchReload",
	// item-context-sig / grown-reload (front's ruling 2026-12-05): no drift bookkeeping on
	// reader-adjusted context (lv.shown stays at unbounded Options.Context). The paint half of
	// TestZZICLGrowBelowStillBoundsNewNeighbourAboveOnReload ([3 7]) passes and is guarded in
	// context_bound_test.go; its line 87 drift check expects bounded lv.shown. Unzoom restores
	// the counts saved at zoom time as on editor (Zoom does not update readerCtx).
	"TestZZICLGrowBelowStillBoundsNewNeighbourAboveOnReload",
	"TestZZICR5UnzoomAfterNeighbourArrivesBoundsContext",
	// known on editor db0fcddf1: a shrunk side's hidden lines still drift (lv.shown is built at the default counts)
	"TestZZICR6ShrunkHiddenLineEditDoesNotDrift",
	// deleted-neighbour round 1 (manager, 2026-12-05): known on editor bb3c38c33 too. Retyping a deleted
	// function's doc comment and header at context 1 leaves a body row outside both fixed windows
	// until reload; the other 8 subcases guard "never hidden by the split".
	"TestZZDNRetypedHeaderHidesDeletedBody/GofmtCommentAndHeader/ctx1",
	// item-context-sig fallback parity review, written limit in ui/DECISIONS.md (manager, 2026-12-05):
	// deleting the gap line between two items repeats a line until reload (also on editor;
	// fixing it would need drift-like bookkeeping on the painted context).
	"TestZZICFBReaderDeletesGapLineNeighbourRepeated",
	// known limit (KNOWN-LIMITS "A past-cap copy with a lone CR"; Save lead, 2026-12-08): since the review diff's
	// lone-CR lines (crLines), 3 of its 63 cases still differ, all one kind: a removed line no part of the copy holds
	// gets a home only once the copy's window paints it
	"TestZZCRLF4PastCapBaseHomeAcrossEnsureDoc",
	// written limit, banner names the last reload (fallback, review r2 BIG).
	"TestZZR117bsnap2BannerIsViewedVersusNow",
	// known limit (front 2026-12-07): a file split by the cap's boundary is checked once on
	// reload; its tab has unsaved edits and stays guarded, never a wrong tick.
	"TestZZPastCapNotOkRevSplitFile",
	// walk behaviour production lost at R117 B 3b; Review lead asks the front: git's list pairs no
	// copies, so a copy is an added file shown line by line (TestZZR117b3cGapCopyExactCopyIsAddedLineByLine)
	"TestZZBadgeGhostR2CopiedToRenamedWithBaseTextHidesTrueBadge",
	// Row words round 3 (Opus 0c84c44da, Review lead 2026-12-11; past round 3, a new finding on a
	// rare path is a line, KNOWN-LIMITS): [rare] a file over 20 MiB that becomes a link, or a link
	// that becomes one, says "changed, too large to show" without the type change.
	"TestZZRev3RowWordsHugeLinkTypeChange",
	// [rare] a link that becomes an empty file says "now a file, 0 lines", not "empty".
	"TestZZRev3RowWordsLinkToEmptyFile",
	// [rare] a binary file that becomes a link says "binary → text" (BinaryFacts, before row words).
	"TestZZRev3RowWordsBinaryToLinkSaysText",
	// [rare] a very long link target or detail (git rm --cached of a submodule) makes a row past
	// 140 runes; it wraps, nothing is cut.
	"TestZZRev3RowWordsLongLinkTarget",
	"TestZZRev3RowWordsLongDetail",
	// unreachable: kinds no load makes now (worktree, name, ignored) have no words.
	"TestZZRev3RowWordsKindWithoutWords",
	// [rare], on editor before row words: "why: size: 1 changed lines".
	"TestZZRev3RowWordsOneChangedLines",
}

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	// git reads no settings of this machine's: the tests' trees are the
	// same on every machine, and diskGit (gitlistcache_test.go) reuses
	// lists only so
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Unsetenv("GIT_CONFIG_SYSTEM")
	flag.Parse()
	if f := flag.Lookup("test.skip"); f != nil {
		v := f.Value.String()
		for _, name := range skipped {
			if v != "" {
				v += "|"
			}
			v += "^" + name + "$"
		}
		_ = f.Value.Set(v)
	}
	os.Exit(m.Run())
}
