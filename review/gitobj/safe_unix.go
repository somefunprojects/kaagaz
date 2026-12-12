//go:build unix

package gitobj

import (
	"os"
	"syscall"
)

// openFlags open without blocking and without following a symlink at the
// last path element: opening a FIFO nobody writes to returns at once, and
// the type check after the open then refuses it.
const openFlags = os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW

const openFlagsFollow = os.O_RDONLY | syscall.O_NONBLOCK
