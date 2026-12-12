//go:build !darwin

package front

// footprint is not read off macOS: Options.MemLimit does nothing there.
func footprint(pid int) (uint64, bool) { return 0, false }
