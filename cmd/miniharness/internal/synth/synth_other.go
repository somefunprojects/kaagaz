//go:build !darwin && !linux

package synth

// Only macOS and Linux (X11) have the editor's native view; elsewhere the
// self-test finds no views and fails at its first check.

const (
	Shift   = 1 << 17
	Control = 1 << 18
	Option  = 1 << 19
	Command = 1 << 20
)

type View struct {
	X, Y, W, H float64
	Hidden     bool
}

func Views(uintptr) []View                { return nil }
func ContentWidth(uintptr) float64        { return 0 }
func Click(uintptr, float64, float64)     {}
func Key(uintptr, string, uint16, uint64) {}
func KeyInfo(uintptr) (bool, string)      { return false, "" }
func ScreenLocked() bool                  { return false }
func Elsewhere() (func(), bool)           { return func() {}, false }
