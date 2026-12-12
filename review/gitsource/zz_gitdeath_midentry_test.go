package gitsource

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Nightly 2026-12-12 (Linux, TestConcurrentWriter): git diff killed by
// SIGBUS (a file truncated under its mmap) part way through an entry ended
// the load with "git diff answered in an unexpected form (its output ended
// part way through an entry)". It is a file changed under git's list:
// listed again, then torn, never git's list's error. A git on PATH writes
// half an entry and kills itself with SIGBUS for the diff calls, and runs
// the real git otherwise.
func TestZZLoadGitSIGBUSMidEntry(t *testing.T) {
	dir := rev2WarnRepo(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	z := strings.Repeat("1", 40)
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = --raw ]; then\n" +
		"    printf ':100644 100644 " + z + " " + z + " M\\0a.txt\\0:100644 1006'\n" +
		"    kill -BUS $$\n  fi\ndone\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cs, err := rev2Load(t, dir)
	if err != nil {
		t.Fatalf("Load: %v; want listed again and torn, never git's list's error", err)
	}
	if !cs.Torn {
		t.Errorf("not torn, though every list died of SIGBUS")
	}
}
