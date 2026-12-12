//go:build race

package reviewdoc

// Under -race only (Linux nightly 2026-12-12, no race report): the race
// detector's instrumentation adds allocations, so an allocation-growth bar
// is not a measure of the code under it (allocs 2.36x vs the 2.3x bar).
// It runs and must pass without -race.
func init() {
	skipped = append(skipped, "TestGrowthMarks")
}
