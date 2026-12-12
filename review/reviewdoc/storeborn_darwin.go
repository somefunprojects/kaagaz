package reviewdoc

import "syscall"

// sameBirth: one birth time (an inode number may be reused).
func sameBirth(a, b *syscall.Stat_t) bool { return a.Birthtimespec == b.Birthtimespec }
