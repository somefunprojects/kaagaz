//go:build race

package reviewcomp

// Under -race only (Linux nightly 2026-12-12 and a timed -race run on the Linux test machine
// the same day: 1311 s for the package, no race report). Each runs and must
// pass without -race.
func init() {
	skipped = append(skipped,
		// Wall-clock budgets: the race detector slows every memory access
		// several times over, so a single Step's budget is not a measure of
		// the code under it (438 ms vs 40 ms; 229 ms vs 50 ms).
		"TestZZPO3Single20MiBCopyBlowsBuildSlice",
		"TestZZTint2R102ShiftedTargetOffSyncScanFreezesUI",
		// Long equivalence and count runs (seconds under -race on the Linux test machine): they
		// compare results and count work, they do not race; together 908 s
		// of the package's 1311 s, and the nightly's -race pass has one
		// 45 m cap for every package (Machinery, 2026-12-12).
		"TestZZRevInplaceEquivReloadsAcrossCap",         // 397
		"TestZZPatchEquivalence",                        // 112
		"TestZZRevInplaceLookupsControlWhole",           // 108
		"TestZZRevInplaceLookupsBoundedOver1000Reloads", // 98
		"TestZZPatchReloadEquivalence",                  // 76
		"TestZZPastCapNarrowWalk",                       // 67
		"TestZZRevInplaceEquivSlicedBuildInterleaved",   // 50
	)
}
