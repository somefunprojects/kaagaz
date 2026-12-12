//go:build !unix

package fileid

import "os"

// devIno: no device and inode on this system.
func devIno(os.FileInfo) (dev, ino uint64, ok bool) { return 0, 0, false }

// Linked: no link count on this system.
func Linked(os.FileInfo) bool { return false }
