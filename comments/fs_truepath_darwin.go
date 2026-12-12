//go:build darwin

package comments

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// truePath resolves the true on-disk spelling (case and Unicode normal form)
// of real (an existing, clean, symlink-resolved absolute path) using one
// fcntl(F_GETPATH) call, without listing any ancestor directory.
//
// For a regular file with multiple hard links (Nlink > 1), XNU's vnode name
// cache is shared across links and may return another link's path; in that
// case, or when open/F_GETPATH fails for any reason (e.g. EACCES on a 0111
// or 0000 directory/file, ELOOP, EOPNOTSUPP, ENOSPC), only the parent is
// resolved via truePath (walking up one level at a time only if the parent
// also fails, never a full walk) and the final component falls back to onDisk
// in that parent.
func truePath(real string) (string, bool) {
	if !filepath.IsAbs(real) {
		return "", false
	}
	real = filepath.Clean(real)
	if filepath.Dir(real) == real {
		return real, true
	}
	fi, err := diskguard.Lstat(real)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return truePathParentPlusLeaf(real)
	}
	if !fi.IsDir() {
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Nlink != 1 {
			return truePathParentPlusLeaf(real)
		}
	}
	got, ok := fgetpath(real)
	if !ok {
		return truePathParentPlusLeaf(real)
	}
	return got, true
}

func truePathParentPlusLeaf(real string) (string, bool) {
	parent := filepath.Dir(real)
	if parent == real {
		return "", false
	}
	pReal, ok := truePath(parent)
	if !ok {
		return "", false
	}
	pInfo, err := diskguard.Lstat(pReal)
	if err != nil {
		pInfo = nil
	}
	leaf, _ := onDisk(pReal, pInfo, filepath.Base(real))
	return filepath.Join(pReal, leaf), true
}

func fstatSingleLinkOrDir(fd int) (isDir, ok bool) {
	var st syscall.Stat_t
	for {
		err := syscall.Fstat(fd, &st)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return false, false
		}
		break
	}
	if st.Mode&syscall.S_IFMT == syscall.S_IFDIR {
		return true, true
	}
	return false, st.Nlink == 1
}

func fgetpath(real string) (string, bool) {
	diskguard.Touch("open", real)
	var fd int
	var err error
	for {
		fd, err = syscall.Open(real, syscall.O_EVTONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return "", false
	}
	defer syscall.Close(fd)
	// Always Fstat the open fd before F_GETPATH (even when Lstat saw a dir):
	// closes the dir-swapped-for-hardlink window and the 2->1 unlink-between
	// window.
	isDir, ok := fstatSingleLinkOrDir(fd)
	if !ok {
		return "", false
	}
	var buf [1024]byte // MAXPATHLEN (<sys/param.h>)
	for {
		_, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
		runtime.KeepAlive(&buf)
		if e == syscall.EINTR {
			continue
		}
		if e != 0 {
			return "", false
		}
		break
	}
	if !isDir {
		// Re-check Nlink after F_GETPATH so a 1->2 link created between the
		// first Fstat and F_GETPATH cannot return the other link's path.
		if _, ok := fstatSingleLinkOrDir(fd); !ok {
			return "", false
		}
	}
	i := bytes.IndexByte(buf[:], 0)
	if i <= 0 {
		return "", false
	}
	got := filepath.Clean(string(buf[:i]))
	if !filepath.IsAbs(got) {
		return "", false
	}
	return got, true
}
