package gitobj

import (
	"os"
	"os/exec"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// rev-guard: f runs on GuardValue's own goroutine, so a panic in it (a
// parser bug on an untrusted pack or loose object, reached through
// Store.Read or Peel) is outside every recover the caller set up. A load
// wrapped in safego.Call/Run still ends the whole process, and with it the
// editor's unsaved text. A panic in f must come back as an error (or be
// re-raised on the caller's goroutine, where the caller's guard sees it).
//
// The panicking call runs in a child process so the parent test survives.
func TestZZRevGuardPanicInGuardedCallReachesCallerGuard(t *testing.T) {
	if os.Getenv("ZZ_REVGUARD_PANIC_CHILD") == "1" {
		err := safego.Call("load", func() error {
			_, err := GuardValue((*Budget)(nil), func() (int, error) {
				panic("corrupt pack: index out of range")
			})
			return err
		})
		if err == nil {
			os.Exit(3) // the panic vanished and the call claimed success
		}
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestZZRevGuardPanicInGuardedCallReachesCallerGuard$", "-test.count=1")
	cmd.Env = append(os.Environ(), "ZZ_REVGUARD_PANIC_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("a panic in a guarded call escaped the caller's safego.Call and ended the process (%v):\n%s", err, firstLines(out, 6))
	}
}

func firstLines(b []byte, n int) string {
	s := string(b)
	for i, c := 0, 0; i < len(s); i++ {
		if s[i] == '\n' {
			c++
			if c == n {
				return s[:i]
			}
		}
	}
	return s
}
