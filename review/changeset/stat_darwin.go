package changeset

import (
	"io/fs"
	"syscall"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// sysStat returns the device, inode number and change time of fi.
func sysStat(fi fs.FileInfo) (dev, ino uint64, ctime int64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), st.Ino, st.Ctimespec.Nano()
	}
	return 0, 0, 0
}

var links = func(p string) uint64 {
	if fi, err := diskguard.Lstat(p); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return uint64(st.Nlink)
		}
	}
	return 0
}
