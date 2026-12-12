//go:build unix

package host

import (
	"os"
	"os/exec"
	"strconv"

	"golang.org/x/sys/unix"
)

// PtyForeground is a Terminal.SetForeground for a terminal run on the pty
// whose master is f, with the shell started as the session's leader (as
// pty.Start does): the foreground process group is asked of the pty, and it
// is the shell's when it is the session's own group (the shell at its
// prompt; a program it runs gets a group of its own).
func PtyForeground(f *os.File) func() (pgrp int, shell, ok bool) {
	return func() (int, bool, bool) {
		pg, err := unix.IoctlGetInt(int(f.Fd()), unix.TIOCGPGRP)
		if err != nil || pg <= 0 {
			return 0, false, false
		}
		sid, err := unix.Getsid(pg)
		if err != nil {
			return pg, false, false
		}
		return pg, sid == pg, true
	}
}

// ProgramName names the program process pid runs (see programName), from
// its command line as ps shows it; "" if it cannot be told.
func ProgramName(pid int) string {
	out, err := exec.Command("ps", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return programName(string(out))
}
