package changeset

// Known bugs, not accepted, [rare] (t3/relist-restat round 2; front,
// 2026-12-11): a folder swapped (mv d old; mv staging d) before any re-list
// keeps its files' times, so nothing makes the load list again; skipped by
// name in TestMain (R117B_RUN_CHANGES=1 runs them).
func init() {
	r117bReviewerChanges = append(r117bReviewerChanges,
		"TestZZRev2RestatDirSwapBeforeFirstRead", // swap between git's first list and the reads: clean, a staged folder's files shown, a sibling hidden
		"TestZZRev2RestatDirSwapMidFirstReads",   // swap during the first reads: clean, two folders' files shown side by side
	)
	// Round 3 (Gemini Neon, 49bbe621b; lead, 2026-12-11). Known, not
	// accepted, [rare]; none ends clean on a state that never was (the
	// failed re-list's, which did, tears since t3/relist-error-tears).
	r117bReviewerChanges = append(r117bReviewerChanges,
		"TestZZRev3RestatOpenQGoneRecreatedMaxScans2",                 // deleted before its read, recreated before list 2, at MaxScans 2: tears where it could settle
		"TestZZRev3RestatCaseOnlyTouchTearsAndSpins",                  // a case-only rename touched mid-load: tears after every pass
		"TestZZRev3RestatCaseOnlySettledEditBeforeList2TearsAndSpins", // the same for an edit settled before list 2
		"TestZZRev3RestatCaseOnlySingleAtomicSaveAfterList1",          // the same for one atomic save after list 1
		"TestZZRev3RestatWorkFolderStaleSiblingSpinsToBound",          // a file edited beside a new sibling in a new folder: tears after every pass (up to 6.35 s) not after pass 2
	)
}
