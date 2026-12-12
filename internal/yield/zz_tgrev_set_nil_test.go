package yield

import "testing"

// Set(t, nil) stores a non-nil pointer to a nil func and sets on=true
// (yield.go:45-50), so the next Point panics in fire() (yield.go:26) instead
// of failing t or being a no-op.
func TestZZTgrevSetNilDoesNotPanic(t *testing.T) {
	ft := &fakeT{}
	remove := Set(ft, nil)
	defer remove()
	if !ft.failed {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Point panicked after Set(t, nil): %v", r)
			}
		}()
		Point("x")
	}
}
