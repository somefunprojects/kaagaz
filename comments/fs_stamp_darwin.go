package comments

import (
	"os"
	"syscall"
)

// dirID is a directory's identity on this machine.
type dirID struct{ dev, ino uint64 }

// dirStamp changes whenever an entry is added to, removed from or renamed
// in the directory (ctime moves with every such change and cannot be set
// back; mtime is kept too).
type dirStamp struct{ ctime, mtime syscall.Timespec }

func stampOf(fi os.FileInfo) (dirID, dirStamp, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return dirID{}, dirStamp{}, false
	}
	return dirID{uint64(st.Dev), st.Ino}, dirStamp{st.Ctimespec, st.Mtimespec}, true
}
