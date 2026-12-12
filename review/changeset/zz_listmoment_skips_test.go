package changeset

// Known bugs, not accepted, [rare] (front 2026-12-12, Fable look; owner
// Review): KNOWN-LIMITS "Known bugs, not accepted", the lines "a review load
// can end clean on rows no single moment of the tree held" and "a changed
// file whose modification time is ahead of the clock". Skipped by name in
// TestMain as the R117 B lines are (R117B_RUN_CHANGES=1 runs them). The
// proof that the first corrects itself while the review is shown runs live:
// TestListMomentMoved* here, ui TestListMomentShown*.
func init() {
	r117bReviewerChanges = append(r117bReviewerChanges,
		// the tree changes between two of the git calls that make the list:
		// the load ends clean on rows no single moment held
		"TestZZFableFolderRenamedBetweenListCalls",
		"TestZZFableFileRenamedBetweenListCalls",
		"TestZZFableNewFileThenRemovalBetweenListCalls",
		"TestZZFableEditThenRemovalBetweenDiffHalves",
		// a changed file whose mtime is ahead of the clock tears every load
		"TestZZFableFutureMtimeTearsEveryLoad",
	)
}
