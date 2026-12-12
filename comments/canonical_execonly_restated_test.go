package comments

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Restated from TestZZHydCanonExecuteOnlyParentNotCached (manager, 2026-12-04): under an
// execute-only parent, Canonical never caches a wrong spelling. On darwin F_GETPATH gives the
// true case even while the parent cannot be listed; elsewhere it falls back to the requested
// spelling. Both give the stored spelling once the parent is readable again.
func TestCanonExecuteOnlyParentRestated(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores 0111 dir perms")
	}
	tmp := canonTemp(t)
	execDir := filepath.Join(tmp, "Exec")
	ok(t, os.MkdirAll(filepath.Join(execDir, "Sub"), 0o700))
	ok(t, os.Chmod(execDir, 0o111))
	t.Cleanup(func() { _ = os.Chmod(execDir, 0o700) })

	q := filepath.Join(execDir, "Sub")
	if foldsCase(t, tmp) {
		q = filepath.Join(execDir, "sub")
	}
	want := q
	if runtime.GOOS == "darwin" {
		want = filepath.Join(execDir, "Sub")
	}
	// the listing oracle of checkCanon cannot read this parent, so compare directly
	if got, err := Canonical(q); err != nil || got != want {
		t.Fatalf("unreadable parent: Canonical(%q) = %q, %v; want %q", q, got, err, want)
	}

	ok(t, os.Chmod(execDir, 0o700))
	checkCanon(t, "readable again", q, filepath.Join(execDir, "Sub"))
}
