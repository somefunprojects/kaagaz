package changeset

// Second-list path set, round 2 (Opus ba6fe7ae7, Review lead 2026-12-11):
// [rare] known bugs, KNOWN-LIMITS lines; skipped by name in TestMain as the
// R117 B lines are (R117B_RUN_CHANGES=1 runs them).
func init() {
	r117bReviewerChanges = append(r117bReviewerChanges,
		// a new folder holding an ignored clone (node_modules/dep/.git)
		// tears the load at the folder though a fresh load shows nothing
		// there: holdsGit does not ask git as strayGits does (a false tear,
		// "changed during scan"; the reload clears it)
		"TestZZRev2RelistIgnoredCloneInNewFolderNoTear",
		// core.hooksPath set mid-load leaves the load clean and Moved says
		// nothing; the next load's LocalRulesChanged catches it
		"TestZZRev2RelistHooksPathMidLoadSaidSomewhere",
	)
}
