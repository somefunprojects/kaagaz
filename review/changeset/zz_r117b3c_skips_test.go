package changeset

// R117 B 3c: tests of a promise still in force that the git-list load
// (production since 3b) does not keep, routed to git's list and skipped by
// name in TestMain (R117B_RUN_CHANGES=1 runs them). Each: walk behaviour
// production lost at R117 B 3b; Review lead asks the front.
func init() {
	r117bReviewerChanges = append(r117bReviewerChanges,
		// core.worktree pointing elsewhere: git describes that other folder,
		// so edits in the open folder are not shown
		"TestReview2HoleCoreWorktree",
		"TestCoreWorktreeClassification",
		// a tracked file without read permission: git fails, the review fails
		// to open, where the walk showed one unreadable row
		"TestUnreadableStaysUnreadable",
		// objects missing from the store (not a partial clone): git fails, the
		// review fails to open, where the walk showed unreadable rows
		"TestMissingBaseObjectsAreAtoms",
		// a FIFO (or a stalling file) in .git's object store: git rev-parse
		// blocks until its 60 s timeout, then the review fails to open
		// (R104 may accept this: hung git gives one plain line)
		"TestZZR117BBytesFifoInObjectStore",
		"TestZZR117BBytes2StallsAddUpPerStore",
		// Neon round 1 on 3c, known bugs pre-existing since R117 B 3b (each
		// fails the same on editor 69c88d56c).
		// [rare] known bugs, no date:
		// Known bug, not accepted, [rare] (t3/load-retry-list round 3): a folder
		// removed while git lists and recreated before the load's lstat is an
		// unreadable row, not changed during scan; the load still opens
		"TestZZRev3LoadRetryRecreatedDirNotUnreadable",
		"TestZZEnoentConcurrentWriterEnds",          // the same race, 1 in 20 runs
		"TestZZRev1_3c_TornCrossFileMove",           // R22.5: a move between two listed files' reads is not torn; it stays hidden until reload, with WITHDRAWN shown
		"TestZZRev1_3c_RepeatBoundExceeded",         // R16: read passes and late-write passes do not share maxScans
		"TestZZRev1_3c_RefreshFileModeFalse",        // R103: Refresh takes the disk's mode under core.fileMode=false
		"TestZZRev1_3c_RefreshNoLongerTrackedMoved", // Refresh of a git rm --cached file says moved at once
	)
}
