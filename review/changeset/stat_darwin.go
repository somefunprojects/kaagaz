package changeset

import (
	"io/fs"
	"syscall"
)

// sysStat returns the device, inode number and change time of fi.
func sysStat(fi fs.FileInfo) (dev, ino uint64, ctime int64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), st.Ino, st.Ctimespec.Nano()
	}
	return 0, 0, 0
}
