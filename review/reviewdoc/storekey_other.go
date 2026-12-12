//go:build !darwin && !linux

package reviewdoc

import "os"

// rootKey has no folder identity here: writers are keyed by path.
func rootKey(root *os.Root, name string) (string, bool) { return "", false }

// folderGone: no identity here (writers are keyed by path).
func folderGone(root *os.Root) bool { return false }

// sameFolder: os.SameFile here.
func sameFolder(a, b os.FileInfo) bool { return os.SameFile(a, b) }
