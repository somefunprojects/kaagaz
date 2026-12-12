package fileid

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestZZFGPExecOnlyDirRootListsWideAncestor verifies that fileid.New on an
// execute-only (0111) directory under a wide grandparent does not list the
// wide grandparent on darwin (truePathParentPlusLeaf is currently gated on
// !fi.IsDir(), so EACCES on a 0111 or 0000 dir falls back to listing all
// ancestors).
func TestZZFGPExecOnlyDirRootListsWideAncestor(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin only")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores 0111 dir perms")
	}
	base := t.TempDir()
	realBase := New(base).real
	wide := filepath.Join(realBase, "WideGrand")
	mid := filepath.Join(wide, "Mid")
	execSub := filepath.Join(mid, "ExecSub")
	if err := os.MkdirAll(execSub, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		f, err := os.Create(filepath.Join(wide, fmt.Sprintf("e-%03d", i)))
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	if err := os.Chmod(execSub, 0o111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(execSub, 0o700) })

	var listed []string
	oldReadDir := readDir
	readDir = func(d string) ([]os.DirEntry, error) {
		listed = append(listed, d)
		return oldReadDir(d)
	}
	defer func() { readDir = oldReadDir }()

	n := New(filepath.Join(wide, "Mid", "ExecSub"))
	if n.real != execSub {
		t.Fatalf("New(wide/Mid/ExecSub).real = %q, want %q", n.real, execSub)
	}
	for _, d := range listed {
		if d == wide {
			t.Errorf("New(wide/Mid/ExecSub) listed wide grandparent %q", wide)
		}
	}
}
