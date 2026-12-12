package ledger

// Second independent review (review 2). TestReview2Hole* tests FAIL on the
// code as reviewed.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

func r2repo(t *testing.T) string {
	needGit(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main", "."}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.com"}} {
		if out, err := testgit.Command(dir, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "base"}} {
		if out, err := testgit.Command(dir, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	return dir
}

// TestFingerprintCoversIDs: changes outside git's view may carry their bytes
// by id only; the fingerprint, and so a mark, must change with the id.
func TestFingerprintCoversIDs(t *testing.T) {
	f := &changeset.FileChange{Status: changeset.Ignored, NewPath: "out/"}
	a := changeset.Change{Kind: changeset.KindIgnored, Path: "out/run.sh", NewMode: changeset.ModeFile, NewOID: "1111"}
	b := a
	b.NewOID = "2222"
	c := a
	c.Rule = "checkout"
	if Fingerprint(f, &a) == Fingerprint(f, &b) || Fingerprint(f, &a) == Fingerprint(f, &c) {
		t.Fatal("the fingerprint ignores the blob id or the rule")
	}
}

// TestGroupedUnits: since R104 the files of an ignored directory git does
// not track are no unit at all: the change set leaves the directory out and
// names it once (changeset.ChangeSet.Ignored). Before, they were one
// grouped unit.
func TestGroupedUnits(t *testing.T) {
	dir := r2repo(t)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("out/\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "out"), 0o755)
	for _, n := range []string{"a", "b", "c"} {
		os.WriteFile(filepath.Join(dir, "out", n), []byte(n+"\n"), 0o644)
	}
	l := load(t, dir, "HEAD", "")
	for _, u := range l.Units {
		if strings.HasPrefix(u.File.Path(), "out/") {
			t.Errorf("a unit holds %s of the ignored out/", u.File.Path())
		}
	}
	if ig := l.ChangeSet.Ignored; len(ig) != 1 || ig[0].Path != "out/" {
		t.Errorf("out/ not named once as ignored: %+v", ig)
	}
}
