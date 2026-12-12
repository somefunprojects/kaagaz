package reviewdoc

import "syscall"

// sameBirth: no birth time in Stat_t here; a removed folder has no link
// (sameFolder looks at that).
func sameBirth(a, b *syscall.Stat_t) bool { return true }
