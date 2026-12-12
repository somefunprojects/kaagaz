//go:build !darwin && !linux

package changeset

import "io/fs"

// sysStat returns the device, inode number and change time of fi where the
// platform provides them; here it does not: torn-read detection relies on
// size, modification time and mode alone, and the stat cache is never used
// (it needs the change time).
func sysStat(fi fs.FileInfo) (dev, ino uint64, ctime int64) { return 0, 0, 0 }

var links func(string) uint64 // nil: the form step is off (no identity, no link count)
