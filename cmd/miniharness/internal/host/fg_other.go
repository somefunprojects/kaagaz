//go:build !unix

package host

import "os"

// PtyForeground is unknown here: Submit never presses enter.
func PtyForeground(*os.File) func() (pgrp int, shell, ok bool) {
	return func() (int, bool, bool) { return 0, false, false }
}

// ProgramName is unknown here.
func ProgramName(int) string { return "" }
