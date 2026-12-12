package changeset_test

import (
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B hiding #2: on a disk that ignores case (core.ignorecase), git
// takes A.GO for the tracked a.go; the review lists again with case kept.
// Ignore rules stay git's: a name ignored only in another case (RUN.LOG
// under *.log) is still ignored, never a new row.

func caseFolds(t *testing.T, f *walkFix) {
	t.Helper()
	// exit status 1: not set (git init on a disk that keeps case writes none)
	cmd := testgit.Command(f.dir, "config", "--get", "core.ignorecase")
	cmd.Env = cleanEnv()
	out, _ := cmd.Output()
	if strings.TrimSpace(string(out)) != "true" {
		t.Skip("core.ignorecase is not set: the disk keeps case")
	}
}

func TestR117bHidingIgnoredInAnotherCaseStaysIgnored(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write(".gitignore", "*.log\n")
	f.write("a.go", "package a\n")
	f.commit()
	f.write("RUN.LOG", "noise\n")
	f.write("b.go", "package a\n")
	if out := f.git("status", "--porcelain"); strings.Contains(out, "RUN.LOG") {
		t.Fatalf("premise: git does not ignore RUN.LOG: %q", out)
	}
	cs := f.load()
	wantRows(t, cs, "added b.go")
}

func TestR117bHidingCaseRenameBesideAnEdit(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("a.go", "package a\n")
	f.write("b.go", "package b\n")
	f.commit()
	f.move("a.go", "A.go")
	f.write("b.go", "package b\n\nvar B = 1\n")
	cs := f.load()
	if fc := fileAt(cs, "A.go"); fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "a.go" {
		t.Errorf("A.go is not a.go renamed: %q", rows(cs))
	}
	if fc := fileAt(cs, "b.go"); fc == nil || fc.Status != changeset.Modified {
		t.Errorf("b.go's edit is not shown: %q", rows(cs))
	}
	if p := f.moved(cs); p != "" {
		t.Errorf("Moved right after the load: %q", p)
	}
	if _, err := os.Stat(f.abs("a.go")); err != nil {
		t.Skip("the disk keeps case after all")
	}
}
