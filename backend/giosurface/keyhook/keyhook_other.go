//go:build !darwin || ios

package keyhook

// Install does nothing on this platform and returns a no-op remover.
func Install(fn Func) (remove func()) { return func() {} }

// SwallowedKeyUps is always zero on this platform.
func SwallowedKeyUps() uint64 { return 0 }

// Revive does nothing where there is no hook.
func Revive() {}
