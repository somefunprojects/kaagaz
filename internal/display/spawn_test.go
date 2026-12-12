package display

// In a program, internal/safego hands this package its goroutines
// (SetSpawn); this package's own tests cannot link safego (it imports
// display), so they hand it a plain one.
func init() { SetSpawn(func(fn func()) { go fn() }) }
