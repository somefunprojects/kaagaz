//go:build !darwin && !linux

package fyneembed

import "fyne.io/fyne/v2"

// Only macOS and Linux (X11) have the native view (backend/giosurface):
// elsewhere the pane never attaches and shows its placeholder.
type otherWindow struct{}

func newNative(fyne.Window) native { return otherWindow{} }

func (otherWindow) handle() uintptr       { return 0 }
func (otherWindow) contentWidth() float32 { return 0 }
func (otherWindow) isKey() bool           { return true }
func (otherWindow) x11() bool             { return false }

// layoutChar: no layout to ask here; keyName falls back to the US layout.
func layoutChar(uint16) (string, bool) { return "", false }
