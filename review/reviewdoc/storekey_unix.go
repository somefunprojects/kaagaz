//go:build darwin || linux

package reviewdoc

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// rootKey is the identity of the marks file name in the folder root holds,
// for its writer: the folder's device and inode (one fstat, nothing
// listed) and the file's name, so every spelling of one folder (a symbolic
// link, another case, NFC or NFD, embed's resolved StateDir or ui's
// canonical one, local or not) has one writer. ok is false when root is
// nil or the folder cannot be looked at.
func rootKey(root *os.Root, name string) (key string, ok bool) {
	if root == nil {
		return "", false
	}
	diskguard.Touch("stat", root.Name())
	fi, err := root.Stat(".")
	if err != nil {
		return "", false
	}
	st, isUnix := fi.Sys().(*syscall.Stat_t)
	if !isUnix {
		return "", false
	}
	return fmt.Sprintf("dir %d:%d/%s", st.Dev, st.Ino, filepath.Base(name)), true
}

// folderGone reports whether the folder root holds is no longer the one
// at the path it was opened on: removed (Linux: no link; macOS still counts
// a removed folder's links), moved, or not to be looked at. A removed
// folder's inode number may be given to a folder made later (its key):
// that folder's writer must not be this one.
func folderGone(root *os.Root) bool {
	diskguard.Touch("stat", root.Name())
	fi, err := root.Stat(".")
	if err != nil {
		return true
	}
	if st, isUnix := fi.Sys().(*syscall.Stat_t); isUnix && st.Nlink == 0 {
		return true
	}
	pf, err := diskguard.Stat(root.Name())
	return err != nil || !sameFolder(fi, pf)
}

// sameFolder reports whether a and b are one folder: one device and inode,
// and on darwin one birth time (an inode number may be reused; Linux says
// a removed folder has no link).
func sameFolder(a, b os.FileInfo) bool {
	if !os.SameFile(a, b) {
		return false
	}
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	return !ok1 || !ok2 || (sa.Nlink != 0 && sb.Nlink != 0 && sameBirth(sa, sb))
}
