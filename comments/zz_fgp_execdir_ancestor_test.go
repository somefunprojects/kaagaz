package comments

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// TestZZFGPExecOnlyDirListsWideAncestor verifies that Canonical on an
// execute-only (0111) directory under a wide grandparent does not list the
// wide grandparent on darwin (truePathParentPlusLeaf is currently gated on
// !fi.IsDir(), so EACCES on a 0111 or 0000 dir falls back to listing all
// ancestors).
func TestZZFGPExecOnlyDirListsWideAncestor(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin only")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores 0111 dir perms")
	}
	tmp := canonTemp(t)
	wide := filepath.Join(tmp, "WideGrand")
	mid := filepath.Join(wide, "Mid")
	execSub := filepath.Join(mid, "ExecSub")
	ok(t, os.MkdirAll(execSub, 0o700))
	for i := 0; i < 200; i++ {
		f, err := os.Create(filepath.Join(wide, fmt.Sprintf("e-%03d", i)))
		ok(t, err)
		f.Close()
	}
	ok(t, os.Chmod(execSub, 0o111))
	t.Cleanup(func() { _ = os.Chmod(execSub, 0o700) })

	var wideLists atomic.Int32
	stop := diskguard.Observe(func(op, path string) {
		if op == "readdir" && path == wide {
			wideLists.Add(1)
		}
	})
	defer stop()

	forgetSpellings()
	got, err := Canonical(filepath.Join(wide, "Mid", "ExecSub"))
	ok(t, err)
	if got != execSub {
		t.Fatalf("Canonical(wide/Mid/ExecSub) = %q, want %q", got, execSub)
	}
	if n := wideLists.Load(); n != 0 {
		t.Errorf("Canonical(wide/Mid/ExecSub) listed wide grandparent %q %d times, want 0", wide, n)
	}
}
