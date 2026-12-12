//go:build darwin || linux

package embed

import (
	"fmt"
	"syscall"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// stateKey is StateDir's identity for the holders of this process: the
// folder's device and inode (one Stat, nothing listed), so every spelling
// of one folder (a link, another case, NFC or NFD) is one StateDir, as the
// review marks' writer keys it (reviewdoc.rootKey). The path when the
// folder cannot be looked at.
func stateKey(dir string) string {
	if fi, err := diskguard.Stat(dir); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return fmt.Sprintf("dir %d:%d", st.Dev, st.Ino)
		}
	}
	return dir
}
