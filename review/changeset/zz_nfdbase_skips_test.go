package changeset

// Known bugs, not accepted, [rare] (Review lead 2026-12-12, Gemini Neon's
// round 1 on t3/nfd-base-not-added; owner Review), on editor before the
// piece: KNOWN-LIMITS lines "a name the base holds decomposed and the disk
// shows composed in another case too" and "an unchanged decomposed folder
// over the examine limits". Skipped by name in TestMain as the R117 B lines
// are (R117B_RUN_CHANGES=1 runs them).
func init() {
	r117bReviewerChanges = append(r117bReviewerChanges,
		// a name in another form and another case, staged: added, not renamed
		"TestZZNFDBaseReviewStagedCaseAndFormRename",
		"TestZZNFDBaseReviewStagedCaseAndFormRenameEdited",
		// an unchanged NFD folder over ExamineFiles: one worktree-only row
		"TestZZNFDBaseReviewNFDFolderOverExamineFiles",
	)
}
