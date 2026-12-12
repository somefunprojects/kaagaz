//go:build !linux || android

package synth

// Drag: only on Linux (zz_linuxreview4_linux.go); the self-test's check
// that needs it is skipped elsewhere (embed/fyne's
// TestZZLinuxReview4OpenAfterTerminalSelectionLosesTheKeyboard runs
// everywhere).
func Drag(uintptr, float64, float64, float64, float64) bool { return false }
