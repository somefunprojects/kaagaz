//go:build !darwin && !cgo

package main

import (
	"fmt"
	"os"
)

// windowMain: this kgz was built without cgo, which the window (Gio) needs
// on this platform. The client commands work.
func windowMain() {
	fmt.Fprintln(os.Stderr, "kgz: this build has no window (built without cgo; on Linux the window needs cgo and the X11/Wayland headers). The client commands work: kgz open, kgz show --refs, kgz review, kgz comment, kgz resolve (kgz open -h).")
	os.Exit(2)
}
