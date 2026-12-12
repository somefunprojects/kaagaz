//go:build darwin || linux

package filestore

import "fmt"

// tapSys is the operating system with a hook before every call that
// touches the file system.
type tapSys struct {
	sys
	n      int
	before func(k int, call string)
}

func (t *tapSys) tap(format string, a ...any) {
	k := t.n
	t.n++
	if t.before != nil {
		t.before(k, fmt.Sprintf(format, a...))
	}
}

func (t *tapSys) OpenDir(p string) (int, error) { t.tap("OpenDir %s", p); return t.sys.OpenDir(p) }
func (t *tapSys) OpenDirat(d int, n string) (int, error) {
	t.tap("OpenDirat %s", n)
	return t.sys.OpenDirat(d, n)
}
func (t *tapSys) Fstatfs(fd int) (volume, error) {
	t.tap("Fstatfs")
	return t.sys.Fstatfs(fd)
}
func (t *tapSys) Fstatat(d int, n string) (stat, error) {
	t.tap("Fstatat %s", n)
	return t.sys.Fstatat(d, n)
}
func (t *tapSys) Readlinkat(d int, n string) (string, error) {
	t.tap("Readlinkat %s", n)
	return t.sys.Readlinkat(d, n)
}
func (t *tapSys) Faccessat(d int, n string) error {
	t.tap("Faccessat %s", n)
	return t.sys.Faccessat(d, n)
}
func (t *tapSys) Openat(d int, n string, how openHow, perm uint32) (int, error) {
	t.tap("Openat %s %d", n, how)
	return t.sys.Openat(d, n, how, perm)
}
func (t *tapSys) Fstat(fd int) (stat, error) { t.tap("Fstat"); return t.sys.Fstat(fd) }
func (t *tapSys) Pread(fd int, p []byte, off int64) (int, error) {
	t.tap("Pread @%d", off)
	return t.sys.Pread(fd, p, off)
}
func (t *tapSys) Pwrite(fd int, p []byte, off int64) (int, error) {
	t.tap("Pwrite @%d", off)
	return t.sys.Pwrite(fd, p, off)
}
func (t *tapSys) Ftruncate(fd int, size int64) error {
	t.tap("Ftruncate %d", size)
	return t.sys.Ftruncate(fd, size)
}
func (t *tapSys) Fchmod(fd int, mode uint32) error { t.tap("Fchmod"); return t.sys.Fchmod(fd, mode) }
func (t *tapSys) Fchgrp(fd int, gid uint32) error  { t.tap("Fchgrp"); return t.sys.Fchgrp(fd, gid) }
func (t *tapSys) Xattrs(fd int) (map[string][]byte, error) {
	t.tap("Xattrs")
	return t.sys.Xattrs(fd)
}
func (t *tapSys) SetAttrs(fd int, x map[string][]byte, flags uint32) error {
	t.tap("SetAttrs")
	return t.sys.SetAttrs(fd, x, flags)
}
func (t *tapSys) Unprotect(fd int) error { t.tap("Unprotect"); return t.sys.Unprotect(fd) }
func (t *tapSys) TryLock(fd int, shared bool) error {
	t.tap("TryLock")
	return t.sys.TryLock(fd, shared)
}
func (t *tapSys) Cloneat(src, d int, to string) error {
	t.tap("Cloneat %s", to)
	return t.sys.Cloneat(src, d, to)
}
func (t *tapSys) Renameat(d int, from, to string, how renameHow) error {
	t.tap("Renameat %s %s %d", from, to, how)
	return t.sys.Renameat(d, from, to, how)
}
func (t *tapSys) Unlinkat(d int, n string, is stat) error {
	t.tap("Unlinkat %s", n)
	return t.sys.Unlinkat(d, n, is)
}
func (t *tapSys) ReadDirNames(d int, prefix string) ([]string, error) {
	t.tap("ReadDirNames")
	return t.sys.ReadDirNames(d, prefix)
}
func (t *tapSys) Spelling(d int, n string) string {
	t.tap("Spelling %s", n)
	return t.sys.Spelling(d, n)
}
func (t *tapSys) FullSync(fd int) (bool, error) { t.tap("FullSync"); return t.sys.FullSync(fd) }
