//go:build !darwin || ios

package giosurface

import (
	"gioui.org/app"
	"gioui.org/io/system"
)

// observeTerminate: on these platforms an application ends when its window
// closes or the process is signalled (Quit); there is no separate
// termination to hear of.
func observeTerminate() {}

// copyOut: no clipboard that outlives the process is reached from here (an
// X11 selection ends with its owner), so the last take stops at a copy.
var copyOut = func(string) bool { return false }

// askQuit asks the window to close: Gio takes that behind the input the
// window system queued before it.
func askQuit(w *app.Window) {
	ownClose.Store(true) // not the person's close: the client is not asked
	w.Perform(system.ActionClose)
}

// sendQueued: no platform queue ahead of Gio's here.
func sendQueued() {}

func hookKeys() {} // the key hook is macOS's (view_darwin.go)
