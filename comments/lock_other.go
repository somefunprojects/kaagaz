//go:build !unix

package comments

import "os"

// No advisory lock on this platform: one process per sidecar is the
// caller's job (see DECISIONS.md).
func lockFile(*os.File) error { return nil }

func unlockFile(*os.File) {}
