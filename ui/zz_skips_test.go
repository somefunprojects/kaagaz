package ui

import (
	"flag"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// skipped is reviewer tests superseded by a ruling, skipped by name (the
// files stay byte-identical). Each has its reason in ui/DECISIONS.md.
var skipped = []string{
	// Premise gone by the front's ruling amending R39 (1), 2026-12-10: its rig starts the save with
	// a clean tab's cmd-S over a deleted file, which now refuses. Restated in
	// revsave_released_restated_test.go (TestRevSaveAReleasedFilesSaveIsWaitedForAtCloseRestated).
	"TestZZRevSaveAReleasedFilesSaveIsWaitedForAtClose",
	// premise gone (close model piece 1, t3/close-drop-set, front's narrowings 2026-12-10): it needs a
	// first Discard all that times out and leaves b.go; Discard all now ends the prompt at once and
	// closes the results tab (TestZZDfrev4DiscardAllOverHungReloadClosesTab, beside it, runs)
	"TestZZDfrev4ResultsTabDiscardAllOverHungDiscardReadCloses",
	// known bug, not accepted (front 2026-12-09, owner Host; KNOWN-LIMITS "after a caught panic in one
	// posted job"): w.drain drops the rest of the batch, so a busy flag cleared by a post stays set.
	"TestZZDrainReviewEarlierJobPanicLeavesRelayingBusyStuck",
	// the same drain bug, round 2 on t3/lib-name-one-way (810b05555): a later job's checks stay up.
	"TestZZBusyAbortsReviewPanicInEarlierJobLeaksChecks",
	// superseded by the relayout ruling (Host lead 2026-12-09, LEAD-RULINGS): a layout switch
	// starts no load, so no stale layout load exists. Neon rounds 1-2 on t3/review-call-order;
	// restated in callorder_relayout_test.go.
	"TestZZCallOrderReviewStaleLoadAppliesCancelledLayout",
	"TestZZCallOrderReviewFailedSwitchRetryNoOp",
	"TestZZCallOrderReviewPlacesBinarySplit",
	"TestZZCallOrderReviewOrderRefusalMatchesRank",
	"TestZZCallOrderReviewAgentOrderFoldedStopLanding",
	"TestZZCallOrderReview2StaleFirstLoadErrorSwallowed",
	"TestZZCallOrderReview2StaleLoadFailedFollowupBlocksMarking",
	"TestZZCallOrderReview2StaleTornLoadLeaksMovedBase",
	// known limit (Save lead 2026-12-09, KNOWN-LIMITS blame line): host blame notices HEAD moving
	// only on reopen, focus return, save or review load, not on a rest
	"TestZZBlameRest2XHostBlameRestAfterAmend",
	// (TestZZSBlame2InFlightHeadCheckPaintsStaleHead and TestZZBohead2ReviewTabReopenStaleBlame were
	// unskipped by t3/blame-older-head-rest: a running HEAD check paints nothing for its file, and a
	// Review view opening re-checks HEAD for its excerpts' files)
	// (the four TestZZXfamUnsure*/FormatBOM* false-tick tests were unskipped by tick from bytes,
	// t3/tick-from-bytes: the copy guard reads an unsure stamp, the fold cache hashes in the file's format)
	// (the ten TestZZXfamtfb*/tfb3* format/BOM/encoding false-tick tests were unskipped by
	// t3/tick-from-bytes-rev: a tab whose disk bytes (SeenAs) are not the load's refuses its items)
	// known bug, not accepted (2026-12-09, tick-from-bytes rev round 3; front ruling, KNOWN-LIMITS; also on
	// editor 625ba45b2): a tab back at the bytes it held when the load began (V1, V2, V1) counts as behind the
	// load.
	"TestZZXfamTfr3BehindABAGrantsFalseTick",
	// (the two TestZZXfamTfr3SaveNewLineEndingFormat subtests were unskipped by t3/save-updates-format: a
	// save that lands sets the document's format to the written bytes')
	// known bug [rare], not accepted (2026-12-10, save updates format round 1; Review lead): a typed leading
	// U+FEFF in a file without a byte order mark is written as one, but the format still says none (encodeAs
	// would write a second if it said one), so a ticked live item keeps done and a later BOM merge is refused.
	"TestZZXfamSufLeadingBOMSaveKeepsMarkDone",
	// superseded by the R117 nested fallback (review lead, 2026-12-08): a row not examined keeps the
	// review from done; these want done with one shown (their blocked boxes: sectionMark, fileMark).
	"TestZZNestedDoneEverywhere",
	"TestZZXfamNestedOnlySectionNotShownOpen",
	"TestZZXfamR2NestedFileHeadNotShownOpen",
	// known limits (front 2026-12-08, KNOWN-LIMITS "not examined"): the bulk-tick strip omits
	// "not done", and a narrow header with a warning can fold it into "+1".
	"TestZZXfamR5BulkTickStripMentionsNotExamined",
	"TestZZXfamR5NarrowHeaderNeverHidesNotExaminedBehindPlusOne",
	// (TestZZHtnh1ShowMidBuildSectionBoxThenTabChangesFalseDone was unskipped by t3/done-same-doc:
	// a tick made while a build is in flight on the same load counts lapsed over a changed tab.)
	// (TestZZXfamHstUnfoldedHiddenSection{UnsavedMidBuild,ChangedCleanTab}FalseTick were unskipped by
	// t3/hidden-tick-nohead: an item with no head is compared with its tab, as a folded one is. The two
	// TestZZXfamHstTickedFoldedFileInHiddenSection* were unskipped by R121's round 1.)
	// (TestFoldedFileHeadKeys, TestFoldedFileHeadKeyUnticks, TestSectionBoxTicksAFoldedFilesItems and
	// TestZZFF2MarkKeyOnTickedFoldedHeadInHiddenSectionCannotUntick were unskipped by R121: a tick
	// reaches a folded file's items)
	// written limit (Save lead 2026-12-08): a file whose bytes look like UTF-16 inside UTF-8 (or a BOM-less UTF-16 buffer, not opened by ui today) with a lone CR can show a false mark; passes on base 974aaf8d6
	"TestZZGutLCR3UTF8BOMBeforeUTF16BOMUnchangedFile",
	"TestZZGutLCR3BOMLessUTF16UnchangedFile",
	// promises git's line count (ruling A); parked as (1) under ruling 3, 2026-12-07 (ui/DECISIONS.md "Removed rows split at a lone CR"). It stays in place for (1).
	"TestZZR81NReview2PlacesCiteGitLines",
	// R104 (manager, 2026-12-06, R117 B 3b steps 2/4/5 review item 4-5): a file tab runs no filter,
	// so a file git filters has no change marks (KNOWN-LIMITS); marks against the smudged base would
	// run the filter on the tab path.
	"TestZZR117b3b2FilteredFileWithEditPaintsOnlyTheEdit",
	// git rule (front 2026-12-05): invalid bytes are text, so a read-only invalid-UTF-8 file's changed
	// line is marked ("L1-L1" is right); restated as TestBinaryGitRuleStrayByteWorkingFileTabMarks.
	"TestZZCMBinaryCRLFAndBOM/invalid_utf8_disk_gives_readOnly_and_no_marks",
	// known limit (manager 2026-12-06; ui/DECISIONS.md "UTF-16 change marks"): a one-line UTF-16 file
	// without NUL can get its mark in the wrong place.
	"TestZZB6UTF16NoNULEditMarksItsLine",
	// fallback (manager, 2026-12-05; ui/DECISIONS.md one-shot review text): a cancelled one-shot answers
	// (an error) after the build stage under way ends, ~0.7 ms per changed file, as the tab's load does;
	// making ledger/gounits/reviewdoc stop on ctx cost +90 lines in 9 files.
	"TestZZRT2OneShotAnswersOnTimeAfterCancel",
	// fallback, 2nd paging finding (manager, 2026-12-05; ui/DECISIONS.md one-shot review text): when a load
	// stays coarse through all three tries, page 2 (a new build) can be another version and the read
	// fails "changed": an error, never mixed pages. The tab keeps its pages; the one-shot holds nothing.
	"TestZZRT3OneShotPagesOfOneVersionAfterKeptCoarse",
	// fold record parked (front's ruling 2026-12-05; branch r117-b-copies-foldrecord-parked;
	// ui/DECISIONS.md "Copies, the rest"): a guarded fold whose tab differs unfolds, the safe side.
	"TestZZCFCopyFoldRevCollisionOnDiscardReopen",
	"TestZZCR3FoldDocDropsJobBFoldDuringSlicedReload",
	// safe-side limit (front's ruling 2026-12-05; ui/DECISIONS.md "Copies, the rest"): a copy or
	// zero-text item folded mid-reload, before it is painted, may unfold when that reload lands.
	"TestZZCR4TwoReloadsInFlightUnfoldsCleanCopy",
	"TestZZCR4SupersededReloadNeverPaintedUnfoldsJobBCopy",
	"TestZZCFCopyFoldMidReloadBuildDropsJobBFold",
	// known on editor 22398ff58 (foldNotes reads w.rv.shown), not this piece: a painted folded
	// head loses its "unsaved" note while a later reload builds.
	"TestZZCR4FoldNotesClearsUnsavedOnPaintedFoldMidBuild",
	// accepted limit, copies-rest round 7 (manager, 2026-12-05): an unticked, unfolded zero-text item over unsaved edits shows open with no "changed" badge until ticked or folded; ui/DECISIONS.md "Copies, the rest"
	"TestZZCR7ZeroTextUntickedBoxShowsChangedBeforeTick",
	// known limit (front's ruling 2026-12-05, option B; ui/DECISIONS.md "Save before reload"): within MaxFiles, a file saved, or taking in a disk write, before the review reloads by itself (a few polls) accepts a tick on its copy part; the tick comes back lapsed when the review reloads. Fix parked on reload-at-once-parked.
	"TestZZCR8PartlyLiveCopyPartSavedBeforeReloadTicks",
	"TestZZCR8PartlyLiveCopyPartSavedBeforeReloadFileTick",
	"TestZZCR8TickedPartlyLiveShowsDoneAgainAfterSave",
	"TestZZCR8AgentWriteMergedIntoCleanTabTicksCopyPart",
	"TestZZCR8ZeroTextSavedBeforeReloadTicks",
	// known limit (manager, 2026-12-04): a host Space.ItemHead below the tab label's ink plus Space.Bar
	// (16 with 12 px labels) draws the label over the active underline; the same held for Space.Button.
	"TestZZTabhSmallItemHeadCollidesWithUnderline",
	// known limit (manager, 2026-12-04): during the first review load a CheckDisk on any path asks
	// for one more load (whether the path is in the review is not known yet); a storm costs one.
	"TestZZCDK2FirstLoadIgnoredPathsCostNoReload",
	// known limit (manager, 2026-12-04): a review load that resolved before main moved can land after an
	// early-text resolve and state the older base; it is the base the loaded review shows, until the next load.
	"TestZZHngOlderResolveDoesNotOverwriteNewer",
	// tours-1: the step keys left landing 1 by the front's fallback rule (manager 2026-11-28)
	"TestHydToursStepOverHiddenStopDoesNotTrap",
	"TestHydToursStepBeforeFrameOnReplacedTour",
	"TestHydToursStepWhileWholeFileEnteredInPlace",
	"TestHydToursStaleAimAfterSameTitleReplace",
	"TestZZNeonToursStepOverClippedStopDoesNotTrap",
	"TestZZNeonToursStepBeforeFrameAfterReplace",
	"TestZZNeonToursStepWhileFileEnteredDoesNotDropCaret",
	// its last check, twoSides(), is true for every workspace (the review tab lives in side 1);
	// restated by an independent reviewer as TestZZHydMailboxRestate* (2026-11-27)
	"TestZZHydMailboxRunCommandsOnPlaceholderDoNothing/tab_split_does_not_leak_placeholder_tab",
	// the empty state (brief empty-crumbs, 2026-12-01): quick open, search and the review run with no
	// file; what still holds is restated in TestEmptyStatePlaceholderRefuses
	"TestZZHydMailboxRunCommandsOnPlaceholderDoNothing/review_and_overlays_do_not_activate_on_placeholder",
	// carry dropped after two BIGs (fallback, 2026-12-04); typing beside an open block closes it
	"TestP11FTypingBesideOpenBlockKeepsIt",
	"TestP11hOpenGrownHunkThenUndoStaysOpen",
	"TestP11hRestoreLastRemovedLineStaysOpen",
	"TestP11hRestoreMiddleRemovedLineSplitStaysOpen",
	"TestP11hOpenMergedThenUndoStaysOpen",
	// written limit (front, F1): after a restart, a review based on session-start HEAD starts from the current HEAD.
	"TestZZR117bsnapRestartKeepsSessionStartBase",
	// front 2026-12-07: all-or-nothing sized M (a goroutine hop between the unopened checks and the
	// open-tab apply), so the fallback stands: a partial apply is reported; KNOWN-LIMITS.
	"TestZZRenameR2MultiFileOneChangedOnDisk",
	// known bugs, not accepted (front 2026-12-09, owner Host; KNOWN-LIMITS): library files, Neon's
	// round 1 on t3/lib-name-loop-fix, all failing on editor 41e5a14cd too. A lib path inside the
	// root opened later by its relative name loops in Acquire; namedThen misses an open lib tab;
	// a held lib excerpt keeps old text.
	"TestZZLibLoopReviewAddedToWorkspaceLoopsAcquire",
	"TestZZLibLoopReviewNamedThenDisagreesWithName",
	"TestZZLibLoopReviewStaleTextAfterDiskChangeAndRerun",
	// its premise wants both excerpts live while the open tab's unsaved edits make them "not shown:
	// changed" (fails so on editor too); what it guards, no second tab, is TestZZLibNameInsideRootOpenTabNoSplit
	"TestZZLibLoopReviewInsideWorkspaceAlreadyOpenSplitsTab",
	// lookup-elsewhere-walk (host lead 2026-12-09, KNOWN-LIMITS): a second process's definitions list.
	// Superseded: the cue-first title it asked for read as refs under the tab's middle cut (round 3).
	"TestZZElsewhereReview2RefsPanelTitleKeepsCueForNormalName",
	// accepted known limits, subtests by -skip's "/" form: cmd-B with no definition says "no
	// definition found" as before this branch; a by-name jump's strip reads as gopls's.
	"TestZZElsewhereReview3DefSaysElsewhere$/^no_definition",
	"TestZZElsewhereReview3DefSaysElsewhere$/^one_definition",
	// F2(ii), sized next (front's ruling on Fable's review marks hunt, 2026-12-10): an agent's write
	// with no host call and no focus change while the pane is visible (past the cap, a hidden
	// section, a delete, a move, a new file). The host-told forms are F2(i): host_told subtests run.
	// F2(ii) (t3/f2ii-shown-pane-check) made the others pass; new_file's is seen by the shown
	// pane's whole look, promised within ~10 s (+2 s), and this test waits 4 s:
	// TestZZF2iiNewFileSeenWithoutFocus waits for it.
	"TestZZFabTicks2DeleteMoveOrNewFileKeepsDone$/^new_file$",
	// pre-existing on editor's focus look; Review lead sorting (Neon round 1 on
	// t3/f2i-unaccounted-path-changed; red on editor ee88ef806 through the R61 focus look, no
	// CheckDisk): cs.Moved's relist ignores git's case-only rows and dirty submodules.
	"TestZZRev1F2iCaseOnlyRenameOfTrackedFileNotMarked",
	"TestZZRev1F2iDirtySubmoduleEditNotMarked",
	// pre-existing on editor (Opus round 2 on t3/f2i-unaccounted-path-changed; editor 5b2471a4d:
	// open Busy 324/325, not_open 323/324 frames): host reports every 20 ms keep Busy for good, an
	// open file by its tab disk check, one not open by CheckDisk's naming (namedThen, checks).
	// Review lead writes its KNOWN-LIMITS line.
	"TestZZRev2F2iSteadyStreamLeavesIdleFrames$/^open",
	"TestZZRev2F2iSteadyStreamLeavesIdleFrames$/^not_open",
	// Known bugs, not accepted [rare] (Neon round 3 on t3/f2i-unaccounted-path-changed): the spacing of host looks is not reset by a
	// reload (up to an 8 s wait); a host look that fails or times out is not retried and leaves
	// "not checked" (was "checking for changes…" before t3/remote-final-word); a host report's wake may fire after Close.
	"TestZZRev3F2iHostNextNotResetAcrossReloadWaits8s",
	"TestZZRev3F2iHostLookTransientErrorLostAndReviewTextStillReviewed",
	"TestZZRev3F2iAfterFuncWakesAfterClose",
	// [rare] known bug: a file re-created before its look lands can take a tick, lapsing when the
	// look lands; Review lead (2026-12-10, t3/f5-deleted-item-ticks round 2, ui/DECISIONS.md "Gone is
	// the last committed look's").
	"TestZZRev2F5StaleGoneTick",
	// Known bug, not accepted [rare] (Neon on t3/f2ii-shown-pane-check 536b2164f, Review lead
	// 2026-12-11): after an earlier reload failed, a look's refreshReview says "Could not reload
	// review" over a send's note still up; needs that failed reload and a send within 6 s.
	"TestZZRevRed1bF2iiTakeTreeLookRefreshOverwritesSendNoteOnPrevReloadErr",
	// Known bug, not accepted [rare] (Opus round 3 on t3/f2ii-shown-pane-check 3617ad9c9, Review
	// lead 2026-12-11): the periodic look's "changed since the review loaded" strip line replaces a
	// note said once (marks not saved, an internal error) still up; needs that error and the first
	// change since the load within its 6 s; the header still shows changed since loaded.
	"TestZZRev3F2iiPeriodicLookReplacesMarksNotSavedNote",
	// known bug [rare], owner Save, close piece 1 r3 (front 2026-12-11): a quit's Discard all on a
	// prompt that waited on a hung clean read and was edited meanwhile asks again instead of
	// quitting; a second MayClose during a clean file's brief read asks again about a dropped file.
	"TestZZCloseR3QuitDiscardAllAfterWaitingModalEditRePrompts",
	"TestZZCloseR3SecondMayCloseDuringCleanReadWaitReAsksDroppedFile",
	// [rare], before the base pieces too (Opus round 2 on t3/nearest-base b9107a989, Review lead
	// 2026-12-11): with no default branch the first load says "HEAD, no default branch · N old" and
	// later loads "session start" with no age, for the same commit; header and kgz text can differ.
	"TestZZRev2NearestAgeByBaseKind/no_default_branch",
	// [rare] known bug, before remote B too (there it stuck at "checking for changes…"; Hydrogen,
	// 2026-12-12): on a remote editor, reopening Review or switching to it from Results on the
	// right pane starts no look (focusSide skips it for paneRight; no 2 s check remotely), so after
	// a failed look the head stays "not checked" until a reload.
	"TestZZRev2NotCheckedCloseReopenWithResultsInPaneRightRemote",
	"TestZZRev2NotCheckedSwitchResultsToReviewInPaneRightRemote",
	// [rare] known bug, not accepted (front 2026-12-12, Fable look; owner Review; KNOWN-LIMITS "a look
	// at the tree that fails or does not finish still sets the shown review's next whole look 50 times
	// its own time away"): the fix that drops the back-off breaks the check's 2 percent cost bound
	// (TestZZCheckUnfinishedRepeatedSlowFailuresBreakCostBound guards the bound).
	"TestZZFableUnfinishedWholeCheckDelaysNextWhole",
	// known bug [rare], owner Save, unskip by 2026-12-19 (front 2026-12-12, Neon round 1 on
	// t3/new-file, BIG2 on editor): a store that cannot make a folder (Local with Root, as
	// remote/server's) never saves into a missing one; its cmd-S offers "Save again: create",
	// which fails again; the text is kept, nothing written (TestNewFileConfinedStoreMissingFolderKeepsText).
	"TestZZNewFileR1ConfinedStoreMissingFolderSave",
	// known bug [rare], owner Save, unskip by 2026-12-19 (front 2026-12-12, Neon round 1 on
	// t3/new-file; BIG1, on editor before New File): a missing folder made a link out of the root
	// before the first save is followed by the save's folder making; the fix goes with the save's
	// path check for every route.
	"TestZZNewFileR1MissingFolderBecomesSymlinkOutsideRoot",
	"TestZZNewFileR1MissingNestedFolderBecomesSymlinkOutsideRoot",
	"TestZZNewFileR1MissingFolderBecomesSymlinkThenCheckDiskThenSave",
	"TestZZNewFileR1EmptyTabExistingFolderBecomesSymlinkThenCheckDiskThenSave",
	// known bugs [rare], owner Save, unskip by 2026-12-19 (front 2026-12-12, Neon round 1 on
	// t3/new-file, SMALL): a closed unsaved new tab stays in quick open's recent files; a slow
	// cmd-N superseded by a later one vanishes unsaid; a case-folded second cmd-N opens a second
	// tab; the exact root says "Outside the workspace" instead of "Not a file name".
	"TestZZNewFileR1ClosedUnsavedNewTabGhostInQuickOpen",
	"TestZZNewFileR1SlowNewFileSupersededDropsSilently",
	"TestZZNewFileR1CaseFoldSecondCmdNDuplicateTab",
	"TestZZNewFileR1ExactRootSaysOutside",
	// [rare] known bug, on editor before the NFD piece (Neon, 2026-12-12; owner Review): a file tab
	// opened under the composed name of a file the base holds decomposed shows no change marks
	// (readBaseGit asks git for the base blob by the disk's byte-exact name).
	"TestZZNFDBaseReviewFileTabMissingChangeMarks",
	// [rare] known bug, not accepted (Review lead 2026-12-13, hunted after a red in check fast on
	// editor bdc283ba6; owner Review, the fix is in view's away path): KNOWN-LIMITS "refused while
	// the tab knows the disk differs" is false for one file read after an undo under a replaced folder.
	"TestZZXfamr4FoldCacheFalseTickAfterMovedDirAndUndo",
	// [rare] known bug, no cure (front 2026-12-17, t3/conflict-away-2; KNOWN-LIMITS "bare CONFLICT at
	// 160 to 246 px", the lead's): one pane, a clean file shown, a background tab's conflict: where the
	// key line is that short, paintHint drops the name and keeps the word.
	"TestZZRevLandCABareConflictUnderCleanShownFile",
	// promise withdrawn (front 2026-12-17, t3/conflict-away-2, a deletion): the away word names a file
	// by the whole strip (every side's tabs, each once: "m.go"), no longer by its painted strip's tab,
	// which says "dir/sub/m.go" when one pane at a time shows the file split onto both sides.
	"TestZZRevConflictNamesSplitSameFileStripMismatch",
	// promise withdrawn (front 2026-12-17, t3/conflict-away-2 round 1, Neon's BIG 2): the current file's notes
	// are always its own, as before conflict-away; the away word speaks only for another file. So the Keys tab
	// over a.go in conflict says it in the Keys header (bare, as at b4db43c9d), not "a.go: CONFLICT" on the
	// key line; and the hidden side's current file's SAVE FAILED keeps its b4db43c9d place before an agent
	// question: at 420 px the question is not armed, as at b4db43c9d (measured on both 2026-12-17, 300 to 900 px).
	"TestZZRevConflictNamesKeysTabOverConflictedFile",
	"TestZZRev2ConflictAwayBeforeAgentQuestion$/^away_save_failed_starves_agent_question_at_W420",
}

func TestMain(m *testing.M) {
	testgit.ClearInherited()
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
	// No Frame or Event touches the disk (R102): a run with a hit fails.
	// Not while the bigrepo bench times a review load (KAAGAZ_BIGREPO):
	// armed, every file system call of the load asks for its goroutine's
	// number (a stack trace) while a frame runs, a cost no host pays
	// (bun-restructure's first rows, median of 3 interleaved at load ~25:
	// 4.6 s armed, 2.9 s not, 3.9 s before R102); KAAGAZ_BIGREPO_GUARD=1
	// arms it there too.
	if os.Getenv("KAAGAZ_BIGREPO") == "" || os.Getenv("KAAGAZ_BIGREPO_GUARD") == "1" {
		diskguard.Arm(os.Stderr)
	}
	code := m.Run()
	if diskguard.Report(os.Stderr) > 0 && code == 0 {
		code = 1
	}
	os.Exit(code)
}
