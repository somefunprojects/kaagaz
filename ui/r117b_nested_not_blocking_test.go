package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Front's ruling: an untracked nested repository is shown and outside the
// count; the review header says so tersely ("1 not examined"), and it is
// not counted as "not markable".
func TestR117bNestedNotExaminedInHeader(t *testing.T) {
	r := newR77(t, nil)
	if err := os.MkdirAll(filepath.Join(r.o.Root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, filepath.Join(r.o.Root, "sub"), "init", "-q")
	r.write("sub/s.txt", "s\n")
	r.write("f1.txt", "two\n")
	r.reload()
	cov, _ := r.w.coverage()
	if !strings.Contains(cov, "1 not examined") || strings.Contains(cov, "not markable") {
		t.Errorf("header %q, want \"1 not examined\" and nothing not markable", cov)
	}
}
