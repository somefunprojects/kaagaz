//go:build !unix

package gitguard

import (
	"os"
	"syscall"
)

func ProcAttr() *syscall.SysProcAttr { return nil }

// KillGroup kills p; without process groups, what git started may live on.
func KillGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return p.Kill()
}
