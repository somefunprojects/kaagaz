//go:build !unix

package workspace

import (
	"io/fs"
	"os"
	"path/filepath"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Without openat the reads go by path: each component is opened without
// following a symlink at its last element, but an intermediate component
// swapped for a link between two calls is followed (a Doubt in
// DECISIONS.md). Unix builds use fsys_unix.go.

func keyOf(fi fs.FileInfo) statKey {
	dev, ino, ctime := changeset.SysStat(fi)
	return statKey{size: fi.Size(), mtime: fi.ModTime().UnixNano(), ctime: ctime, dev: dev, ino: ino}
}

func kindOf(fi fs.FileInfo) kind {
	switch m := fi.Mode(); {
	case m.IsRegular():
		return kindFile
	case m.IsDir():
		return kindDir
	case m&fs.ModeSymlink != 0:
		return kindSymlink
	}
	return kindSpecial
}

func openRootDir(id ID) (*os.File, error) {
	fi, err := diskguard.Lstat(id.Root)
	if err != nil || !fi.IsDir() {
		return nil, ErrWorkspaceChanged
	}
	if dev, ino, _ := changeset.SysStat(fi); dev != id.Dev || ino != id.Ino {
		return nil, ErrWorkspaceChanged
	}
	return gitobj.OpenDir(id.Root)
}

func statAt(dir *os.File, name string) (kind, statKey, error) {
	fi, err := diskguard.Lstat(filepath.Join(dir.Name(), name))
	if err != nil {
		return 0, statKey{}, err
	}
	return kindOf(fi), keyOf(fi), nil
}

func openDirAt(dir *os.File, name string) (*os.File, error) {
	return gitobj.OpenDir(filepath.Join(dir.Name(), name))
}

func dupDir(dir *os.File) (*os.File, error) {
	return openDirAt(dir, ".")
}

func openFileAt(dir *os.File, name string) (*os.File, statKey, error) {
	f, fi, err := gitobj.OpenRegular(filepath.Join(dir.Name(), name), false)
	if err != nil {
		return nil, statKey{}, err
	}
	return f, keyOf(fi), nil
}

func fileKey(f *os.File) (statKey, error) {
	fi, err := f.Stat()
	if err != nil {
		return statKey{}, err
	}
	return keyOf(fi), nil
}
