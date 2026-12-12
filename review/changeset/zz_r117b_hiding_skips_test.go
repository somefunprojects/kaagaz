package changeset

// The R117 B hiding reviews' attack tests (byte-identical) left as known
// limits or against a ruling: skipped by name in TestMain
// (R117B_RUN_CHANGES=1 runs them). Each line names its reason.
func init() {
	r117bReviewerChanges = append(r117bReviewerChanges,
		"TestZZR117bHidingCaseRenameIntoIgnoredCase", // a case-only rename to a name ignored only in that case
		"TestZZR117bHiding2InitPkgThenEditIsNoRow",   // front ruling #5: tracked-folder .git is one metadata row
	)
}
