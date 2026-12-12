package comments

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// TestCanonicalWideAncestorDoesNotList verifies that Canonical resolves a path's
// true on-disk spelling under a 20,000-entry parent directory without listing
// that parent (or any ancestor) on darwin, even on a cold call, and handles
// missing paths, hard links, and 0000 files without listing the wide ancestor.
func TestCanonicalWideAncestorDoesNotList(t *testing.T) {
	base := t.TempDir()
	wide := filepath.Join(base, "WideParent")
	targetReal := filepath.Join(wide, "Proj", "State")
	if err := os.MkdirAll(targetReal, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20000; i++ {
		f, err := os.OpenFile(filepath.Join(wide, fmt.Sprintf("e-%05d.tmp", i)), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}

	fold := foldsCase(t, base)
	baseCanon, err := Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(baseCanon, "WideParent", "Proj", "State")

	query := targetReal
	if fold {
		query = filepath.Join(base, "wideparent", "proj", "state")
	}

	var readdirs atomic.Int32
	var wideReaddirs atomic.Int32
	wideCanon := filepath.Join(baseCanon, "WideParent")
	stop := diskguard.Observe(func(op, path string) {
		if op == "readdir" {
			readdirs.Add(1)
			if path == wide || path == wideCanon || strings.EqualFold(path, wideCanon) {
				wideReaddirs.Add(1)
			}
		}
	})
	defer stop()

	forgetSpellings()
	start := time.Now()
	got, err := Canonical(query)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Canonical(%q): %v", query, err)
	}
	if got != want {
		t.Fatalf("Canonical(%q) = %q, want %q", query, got, want)
	}
	t.Logf("cold Canonical under 20k-entry parent: %v (total readdirs=%d, wide readdirs=%d)", elapsed, readdirs.Load(), wideReaddirs.Load())

	if runtime.GOOS == "darwin" && readdirs.Load() != 0 {
		t.Errorf("Canonical listed %d directories on darwin (wide=%d), want 0", readdirs.Load(), wideReaddirs.Load())
	}

	// Missing path under wide parent: cleaned absolute path, 0 wide listings.
	wideReaddirs.Store(0)
	missing := filepath.Join(wide, "Proj", "NotYet", "comments.jsonl")
	gotMissing, err := Canonical(missing)
	if err != nil {
		t.Fatalf("Canonical(missing): %v", err)
	}
	if !strings.HasSuffix(gotMissing, filepath.Join("NotYet", "comments.jsonl")) {
		t.Errorf("Canonical(missing) = %q", gotMissing)
	}
	if runtime.GOOS == "darwin" && wideReaddirs.Load() != 0 {
		t.Errorf("missing path listed wide parent %d times", wideReaddirs.Load())
	}

	// Hard-linked files under wide parent keep distinct spellings and never list wide parent.
	hlA := filepath.Join(targetReal, "Alpha.go")
	hlB := filepath.Join(targetReal, "Beta.go")
	if err := os.WriteFile(hlA, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(hlA, hlB); err == nil {
		wideReaddirs.Store(0)
		forgetSpellings()
		qA, qB := hlA, hlB
		if fold {
			qA = filepath.Join(base, "wideparent", "proj", "state", "alpha.go")
			qB = filepath.Join(base, "wideparent", "proj", "state", "beta.go")
		}
		gotA, err := Canonical(qA)
		if err != nil {
			t.Fatalf("Canonical(hlA): %v", err)
		}
		gotB, err := Canonical(qB)
		if err != nil {
			t.Fatalf("Canonical(hlB): %v", err)
		}
		if gotA != filepath.Join(want, "Alpha.go") || gotB != filepath.Join(want, "Beta.go") {
			t.Errorf("hard links: got (%q, %q), want (%q, %q)", gotA, gotB, filepath.Join(want, "Alpha.go"), filepath.Join(want, "Beta.go"))
		}
		if runtime.GOOS == "darwin" && wideReaddirs.Load() != 0 {
			t.Errorf("hard links listed wide parent %d times", wideReaddirs.Load())
		}
	}

	// Unreadable 0000 file under wide parent: still resolves without listing wide parent.
	if os.Geteuid() != 0 {
		noRead := filepath.Join(targetReal, "NoRead.go")
		if err := os.WriteFile(noRead, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(noRead, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noRead, 0o600) })
		wideReaddirs.Store(0)
		forgetSpellings()
		qNR := noRead
		if fold {
			qNR = filepath.Join(base, "wideparent", "proj", "state", "noread.go")
		}
		gotNR, err := Canonical(qNR)
		if err != nil {
			t.Fatalf("Canonical(0000): %v", err)
		}
		if gotNR != filepath.Join(want, "NoRead.go") {
			t.Errorf("Canonical(0000) = %q, want %q", gotNR, filepath.Join(want, "NoRead.go"))
		}
		if runtime.GOOS == "darwin" && wideReaddirs.Load() != 0 {
			t.Errorf("0000 file listed wide parent %d times", wideReaddirs.Load())
		}

		// 0000 directory under wide parent: parent F_GETPATH + 1 parent listing, 0 wide listings.
		noAccessDir := filepath.Join(targetReal, "NoAccessDir")
		if err := os.Mkdir(noAccessDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(noAccessDir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noAccessDir, 0o700) })
		wideReaddirs.Store(0)
		forgetSpellings()
		qNAD := noAccessDir
		if fold {
			qNAD = filepath.Join(base, "wideparent", "proj", "state", "noaccessdir")
		}
		gotNAD, err := Canonical(qNAD)
		if err != nil {
			t.Fatalf("Canonical(0000 dir): %v", err)
		}
		if gotNAD != filepath.Join(want, "NoAccessDir") {
			t.Errorf("Canonical(0000 dir) = %q, want %q", gotNAD, filepath.Join(want, "NoAccessDir"))
		}
		if runtime.GOOS == "darwin" && wideReaddirs.Load() != 0 {
			t.Errorf("0000 dir listed wide parent %d times", wideReaddirs.Load())
		}

		// Nested 0111 directories under wide parent: walks up one level at a time, 0 wide listings.
		execA := filepath.Join(targetReal, "ExecA")
		execB := filepath.Join(execA, "ExecB")
		if err := os.MkdirAll(execB, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(execB, 0o111); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(execA, 0o111); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(execA, 0o700)
			_ = os.Chmod(execB, 0o700)
		})
		wideReaddirs.Store(0)
		forgetSpellings()
		gotNested, err := Canonical(execB)
		if err != nil {
			t.Fatalf("Canonical(nested 0111): %v", err)
		}
		if gotNested != filepath.Join(want, "ExecA", "ExecB") {
			t.Errorf("Canonical(nested 0111) = %q, want %q", gotNested, filepath.Join(want, "ExecA", "ExecB"))
		}
		if runtime.GOOS == "darwin" && wideReaddirs.Load() != 0 {
			t.Errorf("nested 0111 dirs listed wide parent %d times", wideReaddirs.Load())
		}
	}
}
