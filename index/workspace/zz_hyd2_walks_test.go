package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestZZHyd2CollapsedNFDAndCase(t *testing.T) {
	dir := gitRepo(t)
	git(t, dir, "config", "core.ignorecase", "false")
	git(t, dir, "config", "core.precomposeunicode", "true")

	// Tracked NFC file in gen/, stored NFD on disk.
	nfcPath := "gen/caf\u00e9.txt"
	nfdDisk := filepath.Join(dir, "gen", "cafe\u0301.txt")
	put(t, filepath.Join(dir, nfcPath), "tracked-nfc\n")
	// Tracked mixed-case file in gen/ (we'll test case-mismatch on disk).
	put(t, filepath.Join(dir, "gen", "CaseOnly.txt"), "tracked-case\n")
	git(t, dir, "add", nfcPath, "gen/CaseOnly.txt")
	git(t, dir, "commit", "-q", "-m", "init")

	// Replace NFC file on disk with NFD spelling if filesystem didn't already.
	_ = os.Remove(filepath.Join(dir, nfcPath))
	put(t, nfdDisk, "tracked-nfc\n")

	// On a case-insensitive disk (macOS), rename CaseOnly.txt -> caseonly.txt on disk
	// while core.ignorecase=false in git config.
	if runtime.GOOS == "darwin" {
		if err := os.Rename(filepath.Join(dir, "gen", "CaseOnly.txt"), filepath.Join(dir, "gen", "caseonly.txt")); err != nil {
			t.Fatal(err)
		}
	}

	many(t, filepath.Join(dir, "gen"), CollapseOver+5)
	oldIndex(t, dir)

	w := openWS(t, dir)
	s := refreshed(t, w)
	if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" {
		t.Fatalf("Collapsed = %+v; want [gen]", s.Skipped.Collapsed)
	}

	// NFD-on-disk vs NFC-in-index must never hide the tracked file.
	foundCafe := false
	for p := range s.Files {
		if p == "gen/cafe\u0301.txt" || p == nfcPath {
			foundCafe = true
		}
	}
	if !foundCafe {
		t.Fatalf("tracked NFD/NFC file hidden inside collapsed folder")
	}

	if runtime.GOOS == "darwin" {
		// With core.ignorecase=false, caseonly.txt must NOT match CaseOnly.txt.
		if _, ok := s.Files["gen/caseonly.txt"]; ok {
			t.Fatalf("gen/caseonly.txt matched tracked gen/CaseOnly.txt despite core.ignorecase=false")
		}

		// Now enable core.ignorecase=true and touch index so trackedPaths reloads.
		git(t, dir, "config", "core.ignorecase", "true")
		put(t, filepath.Join(dir, "other.txt"), "x\n")
		git(t, dir, "add", "other.txt")
		oldIndex(t, dir)

		s2 := refreshed(t, w)
		if _, ok := s2.Files["gen/caseonly.txt"]; !ok {
			t.Fatalf("gen/caseonly.txt hidden inside collapsed folder when core.ignorecase=true")
		}
	}
}

func TestZZHyd2OpenBelowCollapsedAndSymlink(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "root.txt"), "ok\n")
	git(t, dir, "add", "root.txt")
	git(t, dir, "commit", "-q", "-m", "init")

	// big/ has >2000 untracked files, big/sub/ has >2000, big/sub/deep/ has >2000,
	// and sibling other/ has >2000.
	many(t, filepath.Join(dir, "big"), CollapseOver+5)
	many(t, filepath.Join(dir, "big", "sub"), CollapseOver+5)
	many(t, filepath.Join(dir, "big", "sub", "deep"), CollapseOver+5)
	many(t, filepath.Join(dir, "other"), CollapseOver+5)

	subPath := filepath.Join(dir, "big", "sub")
	for _, tc := range []struct {
		name string
		open string
	}{
		{"direct", subPath},
		{"symlink", func() string {
			sym := filepath.Join(t.TempDir(), "link-to-sub")
			if err := os.Symlink(subPath, sym); err != nil {
				t.Fatal(err)
			}
			return sym
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := openWS(t, tc.open)
			s := refreshed(t, w)
			collapsed := map[string]bool{}
			for _, f := range s.Skipped.Collapsed {
				collapsed[f.Dir] = true
			}
			if collapsed["big"] {
				t.Fatalf("ancestor folder 'big' collapsed when opened at %s", tc.name)
			}
			if collapsed["big/sub"] {
				t.Fatalf("opened folder 'big/sub' collapsed when opened at %s", tc.name)
			}
			if !collapsed["other"] || !collapsed["big/sub/deep"] {
				t.Fatalf("expected 'other' and 'big/sub/deep' to collapse, got %+v", s.Skipped.Collapsed)
			}
		})
	}
}

func TestZZHyd2GitFailureBackoffConcurrentAndRecovery(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "tracked.txt"), "ok\n")
	git(t, dir, "add", "tracked.txt")
	git(t, dir, "commit", "-q", "-m", "init")
	many(t, filepath.Join(dir, "gen"), CollapseOver+5)
	oldIndex(t, dir)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}

	fakeDir := t.TempDir()
	countFile := filepath.Join(fakeDir, "calls")
	failFlag := filepath.Join(fakeDir, "fail")
	if err := os.WriteFile(failFlag, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeGit := filepath.Join(fakeDir, "git")
	script := fmt.Sprintf(`#!/bin/sh
echo x >> %q
if [ -f %q ]; then
  echo "simulated git failure" >&2
  exit 1
fi
exec %q "$@"
`, countFile, failFlag, realGit)
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	w := openWS(t, dir)
	s1 := refreshed(t, w)
	if s1.Skipped.CollapseNote == "" {
		t.Fatalf("expected CollapseNote on git failure, got empty")
	}
	if len(s1.Skipped.Collapsed) != 0 {
		t.Fatalf("expected no collapse on git failure, got %+v", s1.Skipped.Collapsed)
	}
	callsAfterFirst := countLines(t, countFile)
	if callsAfterFirst == 0 {
		t.Fatalf("expected fake git to be called")
	}

	// Concurrent refreshes during the 1-minute back-off must not call git or collapse.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := w.Refresh(context.Background())
			if err != nil {
				t.Errorf("concurrent Refresh error: %v", err)
				return
			}
			if len(s.Skipped.Collapsed) != 0 {
				t.Errorf("concurrent Refresh collapsed during backoff: %+v", s.Skipped.Collapsed)
			}
			if s.Skipped.CollapseNote == "" {
				t.Errorf("concurrent Refresh missing CollapseNote during backoff")
			}
		}()
	}
	wg.Wait()

	if got := countLines(t, countFile); got != callsAfterFirst {
		t.Fatalf("git was called %d -> %d times during backoff", callsAfterFirst, got)
	}

	// Fix git, and advance past the 1-minute backoff.
	if err := os.Remove(failFlag); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.col.gitAt = time.Now().Add(-gitRetry - time.Second)
	w.mu.Unlock()

	s3 := refreshed(t, w)
	if s3.Skipped.CollapseNote != "" {
		t.Fatalf("expected empty CollapseNote after recovery, got %q", s3.Skipped.CollapseNote)
	}
	if len(s3.Skipped.Collapsed) != 1 || s3.Skipped.Collapsed[0].Dir != "gen" {
		t.Fatalf("expected collapse restored after 1m backoff, got %+v", s3.Skipped.Collapsed)
	}
}

func TestZZHyd2GitTimeoutBackoff(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "tracked.txt"), "ok\n")
	git(t, dir, "add", "tracked.txt")
	git(t, dir, "commit", "-q", "-m", "init")
	many(t, filepath.Join(dir, "gen"), CollapseOver+5)
	oldIndex(t, dir)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}

	fakeDir := t.TempDir()
	countFile := filepath.Join(fakeDir, "calls")
	fakeGit := filepath.Join(fakeDir, "git")
	script := fmt.Sprintf(`#!/bin/sh
for a in "$@"; do
  if [ "$a" = "ls-files" ]; then
    echo x >> %q
    sleep 5
    exit 0
  fi
done
exec %q "$@"
`, countFile, realGit)
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	w := openWS(t, dir)
	// 4 s: after the walk, git still gets well over gitFloor of it and is
	// slow (it sleeps 5 s), not starved, so the refresh backs off.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	s1, err := w.Refresh(ctx)
	if err != nil {
		t.Fatalf("Refresh with timed-out git returned error %v; want snapshot with no collapse", err)
	}
	if s1.Skipped.CollapseNote == "" || len(s1.Skipped.Collapsed) != 0 {
		t.Fatalf("expected CollapseNote and no collapse on git timeout, got note=%q collapsed=%+v", s1.Skipped.CollapseNote, s1.Skipped.Collapsed)
	}

	// Next refresh with a normal context during backoff must return fast and not call ls-files.
	start := time.Now()
	s2 := refreshed(t, w)
	if time.Since(start) > 2*time.Second {
		t.Fatalf("Refresh during backoff took %v; blocked on git", time.Since(start))
	}
	if s2.Skipped.CollapseNote == "" || len(s2.Skipped.Collapsed) != 0 {
		t.Fatalf("expected CollapseNote and no collapse during backoff")
	}
	if got := countLines(t, countFile); got != 1 {
		t.Fatalf("ls-files called %d times; want 1", got)
	}
}

func countLines(t *testing.T, p string) int {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line != "" {
			n++
		}
	}
	return n
}
