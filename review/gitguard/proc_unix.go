//go:build unix

package gitguard

import (
	"errors"
	"os"
	"syscall"
)

// ProcAttr puts each git in a process group of its own, led by git, so
// that a stop also ends what git started (a filter, a hook).
func ProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

// KillGroup kills p's process group, whose id is p's pid. p is ours (we
// started it and recorded it); a p already waited for is left alone, so
// a pid the system has reused is never signalled.
func KillGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	if err := p.Signal(syscall.Signal(0)); errors.Is(err, os.ErrProcessDone) {
		return err
	}
	err := syscall.Kill(-p.Pid, syscall.SIGKILL)
	if err != nil {
		// Not a group leader after all (it could not be made one):
		// the process alone.
		return p.Kill()
	}
	return nil
}
