//go:build !darwin && !linux

package filestore

import (
	"errors"
	"time"
)

// noSys is the file access of a system Local has not been written for:
// every call fails, so every read and save is refused with that reason.
type noSys struct{}

func hostSys() sys { return noSys{} }

var errNoSys = errors.ErrUnsupported

func (noSys) OpenDir(string) (int, error)                      { return -1, errNoSys }
func (noSys) OpenDirat(int, string) (int, error)               { return -1, errNoSys }
func (noSys) Fstatfs(int) (volume, error)                      { return volume{}, errNoSys }
func (noSys) Fstatat(int, string) (stat, error)                { return stat{}, errNoSys }
func (noSys) Readlinkat(int, string) (string, error)           { return "", errNoSys }
func (noSys) Faccessat(int, string) error                      { return errNoSys }
func (noSys) Openat(int, string, openHow, uint32) (int, error) { return -1, errNoSys }
func (noSys) Fstat(int) (stat, error)                          { return stat{}, errNoSys }
func (noSys) Pread(int, []byte, int64) (int, error)            { return 0, errNoSys }
func (noSys) Pwrite(int, []byte, int64) (int, error)           { return 0, errNoSys }
func (noSys) Ftruncate(int, int64) error                       { return errNoSys }
func (noSys) Fchmod(int, uint32) error                         { return errNoSys }
func (noSys) Fchgrp(int, uint32) error                         { return errNoSys }
func (noSys) Xattrs(int) (map[string][]byte, error)            { return nil, errNoSys }
func (noSys) SetAttrs(int, map[string][]byte, uint32) error    { return errNoSys }
func (noSys) Unprotect(int) error                              { return errNoSys }
func (noSys) TryLock(int, bool) error                          { return errNoSys }
func (noSys) Cloneat(int, int, string) error                   { return errNoSys }
func (noSys) Renameat(int, string, string, renameHow) error    { return errNoSys }
func (noSys) Unlinkat(int, string, stat) error                 { return errNoSys }
func (noSys) ReadDirNames(int, string) ([]string, error)       { return nil, errNoSys }
func (noSys) Spelling(_ int, name string) string               { return name }
func (noSys) FullSync(int) (bool, error)                       { return false, errNoSys }
func (noSys) Close(int) error                                  { return nil }
func (noSys) Euid() uint32                                     { return 0 }
func (noSys) Rand() uint32                                     { return uint32(time.Now().UnixNano()) }
