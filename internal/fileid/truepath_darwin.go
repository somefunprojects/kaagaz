//go:build darwin

package fileid

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// truePath resolves the true on-disk spelling (case and Unicode normal form)
// of real (an existing, clean, symlink-resolved absolute path) via one
// fcntl(F_GETPATH) call, avoiding ancestor directory listings.
//
// For a regular file with multiple hard links (Nlink > 1), XNU's vnode name
// cache is shared across links and may return another link's path (R108: two
// names of one file are two documents); in that case, or when open/F_GETPATH
// fails for any reason (e.g. EACCES on a 0111 or 0000 directory/file, ELOOP,
// EOPNOTSUPP, ENOSPC), only the parent is resolved via truePath (walking up
// one level at a time only if the parent also fails, never a full walk) and
// the leaf is spelled through w.spelled.
func (w *walker) truePath(real string) (string, bool, error) {
	if !filepath.IsAbs(real) {
		return "", false, nil
	}
	real = filepath.Clean(real)
	if filepath.Dir(real) == real {
		return real, true, nil
	}
	if d, ok := w.dirs[real]; ok && d.exists && d.err == nil {
		return d.s, true, nil
	}
	fi, err := lstat(real)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return w.truePathParentPlusLeaf(real, false)
		}
		return "", true, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return w.truePathParentPlusLeaf(real, false)
	}
	if !fi.IsDir() {
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Nlink != 1 {
			return w.truePathParentPlusLeaf(real, false)
		}
	}
	got, isDir, ok := fgetpath(real)
	if !ok {
		return w.truePathParentPlusLeaf(real, fi.IsDir())
	}
	if w.keep && isDir {
		w.dirs[real] = spelledDir{s: got, exists: true}
	}
	return got, true, nil
}

func (w *walker) truePathParentPlusLeaf(real string, isDir bool) (string, bool, error) {
	parent := filepath.Dir(real)
	if parent == real {
		return "", false, nil
	}
	pReal, ok, err := w.truePath(parent)
	if !ok || err != nil {
		return "", ok, err
	}
	leaf, exists, err := w.spelled(pReal, filepath.Base(real))
	if err != nil {
		return "", true, err
	}
	if !exists {
		return filepath.Join(pReal, filepath.Base(real)), true, nil
	}
	res := filepath.Join(pReal, leaf)
	if w.keep && isDir {
		w.dirs[real] = spelledDir{s: res, exists: true}
	}
	return res, true, nil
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

func fgetpath(real string) (string, bool, bool) {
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
		return "", false, false
	}
	defer syscall.Close(fd)
	// Always Fstat the open fd before F_GETPATH (even when Lstat saw a dir):
	// closes the dir-swapped-for-hardlink window and the 2->1 unlink-between
	// window.
	isDir, ok := fstatSingleLinkOrDir(fd)
	if !ok {
		return "", false, false
	}
	var buf [1024]byte // MAXPATHLEN (<sys/param.h>)
	for {
		_, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
		runtime.KeepAlive(&buf)
		if e == syscall.EINTR {
			continue
		}
		if e != 0 {
			return "", false, false
		}
		break
	}
	if !isDir {
		// Re-check Nlink after F_GETPATH so a 1->2 link created between the
		// first Fstat and F_GETPATH cannot return the other link's path.
		if _, ok := fstatSingleLinkOrDir(fd); !ok {
			return "", false, false
		}
	}
	i := bytes.IndexByte(buf[:], 0)
	if i <= 0 {
		return "", false, false
	}
	got := filepath.Clean(string(buf[:i]))
	if !filepath.IsAbs(got) {
		return "", false, false
	}
	return got, isDir, true
}
