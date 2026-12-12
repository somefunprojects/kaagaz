//go:build (!darwin && !linux) || ios || android

package giosurface

import "github.com/somefunprojects/kaagaz/port"

// NewView has no implementation on this platform yet: it returns a view
// that is already done, with Err() == ErrUnsupported. Its methods are safe
// to call and do nothing.
// macOS (view_darwin.go) and Linux on X11 (view_linux.go) have views.
func NewView(client port.Client, opt ViewOptions) *View {
	v := newView(opt)
	v.finish(ErrUnsupported)
	return v
}

// OnMainThread reports whether the caller is on the platform's main thread.
// Always false on platforms without embedded views.
func OnMainThread() bool { return false }

// WindowActive: no embedded views on this platform (view_linux.go says what
// it answers on Linux). Always false.
func WindowActive(parent uintptr) bool { return false }

func viewsOf(uintptr) []*View { return nil }

func framePx(n, scale float32) int { return int(n*scale + 0.5) }
