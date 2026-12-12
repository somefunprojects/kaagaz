package fileid

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestNewWideAncestorDoesNotList verifies that fileid.New, Names.Name, and
// EntryOf resolve true on-disk spellings under a 20,000-entry parent directory
// without listing that parent (or any ancestor) on darwin, including for
// missing files, hard links, and symlinks pointing outside the workspace.
func TestNewWideAncestorDoesNotList(t *testing.T) {
	base := t.TempDir()
	wide := filepath.Join(base, "WideParent")
	proj := filepath.Join(wide, "Proj")
	write(t, filepath.Join(proj, "Dir", "a.go"), "package a\n")
	for i := 0; i < 20000; i++ {
		f, err := os.OpenFile(filepath.Join(wide, fmt.Sprintf("e-%05d.tmp", i)), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}

	folds := caseInsensitive(t, base)
	baseReal := New(base).real
	if baseReal == "" {
		t.Fatal("New(base).real is empty")
	}
	wantRoot := filepath.Join(baseReal, "WideParent", "Proj")
	wideReal := filepath.Join(baseReal, "WideParent")

	queryRoot := proj
	queryFile := "Dir/a.go"
	if folds {
		queryRoot = filepath.Join(base, "wideparent", "proj")
		queryFile = "dir/A.go"
	}

	var listedDirs []string
	oldReadDir := readDir
	readDir = func(d string) ([]os.DirEntry, error) {
		listedDirs = append(listedDirs, d)
		return oldReadDir(d)
	}
	t.Cleanup(func() { readDir = oldReadDir })

	checkNoWide := func(what string) {
		t.Helper()
		if runtime.GOOS != "darwin" {
			return
		}
		for _, d := range listedDirs {
			if d == wide || d == wideReal || strings.EqualFold(d, wideReal) {
				t.Errorf("%s listed wide ancestor %q", what, d)
			}
		}
	}

	start := time.Now()
	n := New(queryRoot)
	newElapsed := time.Since(start)
	newLists := len(listedDirs)
	if n.real != wantRoot {
		t.Fatalf("New(%q).real = %q, want %q", queryRoot, n.real, wantRoot)
	}
	if runtime.GOOS == "darwin" && newLists != 0 {
		t.Errorf("fileid.New listed %v on darwin, want none", listedDirs)
	}

	listedDirs = nil
	gotName, err := n.Name(queryFile)
	nameLists := len(listedDirs)
	if err != nil {
		t.Fatalf("Name(%q): %v", queryFile, err)
	}
	if gotName != "Dir/a.go" {
		t.Fatalf("Name(%q) = %q, want Dir/a.go", queryFile, gotName)
	}
	if runtime.GOOS == "darwin" && nameLists != 0 {
		t.Errorf("Names.Name listed %v on darwin, want none", listedDirs)
	}

	listedDirs = nil
	entryPath := filepath.Join(queryRoot, filepath.FromSlash(queryFile))
	e, ok := EntryOf(entryPath)
	entryLists := len(listedDirs)
	if !ok || e.Real != filepath.Join(wantRoot, "Dir", "a.go") {
		t.Fatalf("EntryOf(%q) = (%+v, %v), want Real=%q", entryPath, e, ok, filepath.Join(wantRoot, "Dir", "a.go"))
	}
	if runtime.GOOS == "darwin" && entryLists != 0 {
		t.Errorf("EntryOf listed %v on darwin, want none", listedDirs)
	}

	// Missing file under existing wrong-case dir: 0 listings on darwin.
	listedDirs = nil
	missingQuery := "Dir/newfile.go"
	if folds {
		missingQuery = "dir/newfile.go"
	}
	if got := name(t, n, missingQuery); got != "Dir/newfile.go" {
		t.Errorf("Name(%q) = %q, want Dir/newfile.go", missingQuery, got)
	}
	if runtime.GOOS == "darwin" && len(listedDirs) != 0 {
		t.Errorf("Name(missing) listed %v on darwin, want none", listedDirs)
	}

	// Hard links keep distinct names (R108) and never list wide ancestor.
	hlA := filepath.Join(proj, "Dir", "Alpha.go")
	hlB := filepath.Join(proj, "Dir", "Beta.go")
	write(t, hlA, "x\n")
	if err := os.Link(hlA, hlB); err == nil {
		listedDirs = nil
		qA, qB := "Dir/Alpha.go", "Dir/Beta.go"
		if folds {
			qA, qB = "dir/alpha.go", "dir/beta.go"
		}
		if gotA, gotB := name(t, n, qA), name(t, n, qB); gotA != "Dir/Alpha.go" || gotB != "Dir/Beta.go" {
			t.Errorf("hard links: got (%q, %q), want (Dir/Alpha.go, Dir/Beta.go)", gotA, gotB)
		}
		checkNoWide("hard links")
	}

	// Symlink pointing outside workspace keeps its link spelling and never lists wide ancestor.
	out := filepath.Join(t.TempDir(), "ext.go")
	write(t, out, "ext\n")
	if err := os.Symlink(out, filepath.Join(proj, "OutLink.go")); err == nil {
		listedDirs = nil
		qOut := "OutLink.go"
		if folds {
			qOut = "outlink.go"
		}
		if got := name(t, n, qOut); got != "OutLink.go" {
			t.Errorf("Name(%q) = %q, want OutLink.go", qOut, got)
		}
		checkNoWide("outside symlink")
	}

	// 0000 directory and nested 0111 directories under wide parent never list wide ancestor.
	if os.Geteuid() != 0 {
		noAccessDir := filepath.Join(proj, "Dir", "NoAccessDir")
		if err := os.MkdirAll(noAccessDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(noAccessDir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noAccessDir, 0o700) })
		listedDirs = nil
		qNAD := noAccessDir
		if folds {
			qNAD = filepath.Join(base, "wideparent", "proj", "dir", "noaccessdir")
		}
		if got := New(qNAD).real; got != filepath.Join(wantRoot, "Dir", "NoAccessDir") {
			t.Errorf("New(0000 dir).real = %q, want %q", got, filepath.Join(wantRoot, "Dir", "NoAccessDir"))
		}
		checkNoWide("0000 dir")

		execA := filepath.Join(proj, "Dir", "ExecA")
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
		listedDirs = nil
		_ = New(execB)
		checkNoWide("nested 0111 dirs")
	}

	t.Logf("fileid.New under 20k-entry parent: %v (newLists=%d, nameLists=%d, entryLists=%d)", newElapsed, newLists, nameLists, entryLists)
}
