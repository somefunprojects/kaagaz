//go:build linux && !android

package main

import "os"

// forceX11 makes Fyne use X11 (on a Wayland session: XWayland). The
// editor's view is an X11 child window of the host's and cannot live in a
// native Wayland window (note 11, "Linux embedding"). Gio is kept off
// Wayland at build time: -tags nowayland. Read by Fyne when the app starts
// its driver, so this runs before app.New.
func forceX11() { os.Setenv("FYNE_PLATFORM", "x11") }
