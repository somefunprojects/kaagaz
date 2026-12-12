package filestore

import (
	"errors"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// guardedSys is the host's sys with every call that reaches the file
// system said to diskguard first (R102: none may run on the host's UI
// thread; the guard's tests catch one that does).
type guardedSys struct{ s sys }

func (g guardedSys) OpenDir(path string) (int, error) {
	diskguard.Touch("opendir", path)
	return g.s.OpenDir(path)
}
func (g guardedSys) Mkdirat(dirfd int, name string, perm uint32) error {
	m, ok := g.s.(mkdirer)
	if !ok {
		return errors.ErrUnsupported
	}
	diskguard.Touch("mkdirat", name)
	return m.Mkdirat(dirfd, name, perm)
}
func (g guardedSys) OpenDirat(dirfd int, name string) (int, error) {
	diskguard.Touch("opendirat", name)
	return g.s.OpenDirat(dirfd, name)
}
func (g guardedSys) Fstatfs(fd int) (volume, error) {
	diskguard.Touch("fstatfs", "")
	return g.s.Fstatfs(fd)
}
func (g guardedSys) Fstatat(dirfd int, name string) (stat, error) {
	diskguard.Touch("fstatat", name)
	return g.s.Fstatat(dirfd, name)
}
func (g guardedSys) Readlinkat(dirfd int, name string) (string, error) {
	diskguard.Touch("readlinkat", name)
	return g.s.Readlinkat(dirfd, name)
}
func (g guardedSys) Faccessat(dirfd int, name string) error {
	diskguard.Touch("faccessat", name)
	return g.s.Faccessat(dirfd, name)
}
func (g guardedSys) Openat(dirfd int, name string, how openHow, perm uint32) (int, error) {
	diskguard.Touch("openat", name)
	return g.s.Openat(dirfd, name, how, perm)
}
func (g guardedSys) Fstat(fd int) (stat, error) { diskguard.Touch("fstat", ""); return g.s.Fstat(fd) }
func (g guardedSys) StatPath(path string) (stat, error) {
	ps, ok := g.s.(pathStatter)
	if !ok {
		return stat{}, errors.ErrUnsupported
	}
	diskguard.Touch("stat", path)
	return ps.StatPath(path)
}
func (g guardedSys) Pread(fd int, p []byte, off int64) (int, error) {
	diskguard.Touch("pread", "")
	return g.s.Pread(fd, p, off)
}
func (g guardedSys) Pwrite(fd int, p []byte, off int64) (int, error) {
	diskguard.Touch("pwrite", "")
	return g.s.Pwrite(fd, p, off)
}
func (g guardedSys) Ftruncate(fd int, size int64) error {
	diskguard.Touch("ftruncate", "")
	return g.s.Ftruncate(fd, size)
}
func (g guardedSys) Fchmod(fd int, mode uint32) error {
	diskguard.Touch("fchmod", "")
	return g.s.Fchmod(fd, mode)
}
func (g guardedSys) Fchgrp(fd int, gid uint32) error {
	diskguard.Touch("fchgrp", "")
	return g.s.Fchgrp(fd, gid)
}
func (g guardedSys) Xattrs(fd int) (map[string][]byte, error) {
	diskguard.Touch("xattrs", "")
	return g.s.Xattrs(fd)
}
func (g guardedSys) SetAttrs(fd int, x map[string][]byte, flags uint32) error {
	diskguard.Touch("setattrs", "")
	return g.s.SetAttrs(fd, x, flags)
}
func (g guardedSys) Unprotect(fd int) error {
	diskguard.Touch("unprotect", "")
	return g.s.Unprotect(fd)
}
func (g guardedSys) TryLock(fd int, shared bool) error {
	diskguard.Touch("flock", "")
	return g.s.TryLock(fd, shared)
}
func (g guardedSys) Cloneat(srcfd, dirfd int, to string) error {
	diskguard.Touch("clone", to)
	return g.s.Cloneat(srcfd, dirfd, to)
}
func (g guardedSys) Renameat(dirfd int, from, to string, how renameHow) error {
	diskguard.Touch("rename", to)
	return g.s.Renameat(dirfd, from, to, how)
}
func (g guardedSys) Unlinkat(dirfd int, name string, is stat) error {
	diskguard.Touch("unlink", name)
	return g.s.Unlinkat(dirfd, name, is)
}
func (g guardedSys) ReadDirNames(dirfd int, prefix string) ([]string, error) {
	diskguard.Touch("readdir", prefix)
	return g.s.ReadDirNames(dirfd, prefix)
}
func (g guardedSys) Spelling(dirfd int, name string) string {
	diskguard.Touch("spelling", name)
	return g.s.Spelling(dirfd, name)
}
func (g guardedSys) FullSync(fd int) (bool, error) {
	diskguard.Touch("fsync", "")
	return g.s.FullSync(fd)
}
func (g guardedSys) Close(fd int) error { return g.s.Close(fd) }
func (g guardedSys) Euid() uint32       { return g.s.Euid() }
func (g guardedSys) Rand() uint32       { return g.s.Rand() }
