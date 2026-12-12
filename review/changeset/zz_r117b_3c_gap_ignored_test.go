package changeset_test

import (
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// R117 B 3c gaps, ignored rows: the walk's promises of
// ignoredline_test.go (TestIgnoredTrackedStillShown,
// TestIgnoredRulesAsGit, TestLocalRulesChangedSinceBase), loaded through
// the production path (walkFix.load: BaseBlobs gitguard.Blobs, Git
// gitsource.Git).

// gap3cIgnoredLine is the one line the review says of cs's ignored paths,
// as the person reads it (reviewdoc's IgnoredRow through claim).
func gap3cIgnoredLine(cs *changeset.ChangeSet) string {
	return claim.IgnoredNotShown(len(cs.Ignored), reviewdoc.IgnoredGroups(cs.Ignored), 5, time.Time{}, cs.LocalRulesChanged,
		func(s string) string { return s })
}

func gap3cIgnoredAt(cs *changeset.ChangeSet, p string) *changeset.IgnoredPath {
	for i := range cs.Ignored {
		if cs.Ignored[i].Path == p {
			return &cs.Ignored[i]
		}
	}
	return nil
}

// TestZZR117b3cGapIgnoredGroupUnderTrackedFolder: an untracked file under
// a folder an ignore rule matches but which holds a tracked file is
// grouped under that folder (the walk's Group "out/"), so the line says
// "out/ (1)", not "1 other file".
func TestZZR117b3cGapIgnoredGroupUnderTrackedFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "out/\n*.log\n")
	f.write("a.go", "package a\n")
	f.write("out/kept.txt", "v1\n")
	f.git("add", "-A")
	f.git("add", "-f", "out/kept.txt")
	f.git("commit", "-q", "-m", "c")
	f.write("out/kept.txt", "v2\n")
	f.write("out/junk.o", "junk\n")
	cs := f.load()
	if fc := fileAt(cs, "out/kept.txt"); fc == nil || fc.Status != changeset.Modified {
		t.Fatalf("tracked out/kept.txt: %v, want modified", rows(cs))
	}
	ip := gap3cIgnoredAt(cs, "out/junk.o")
	if ip == nil {
		t.Fatalf("out/junk.o not named ignored: %+v", cs.Ignored)
	}
	line := gap3cIgnoredLine(cs)
	if ip.Group != "out/" {
		t.Errorf("out/junk.o grouped as %q, want out/; the person reads %q", ip.Group, line)
	}
}

// TestZZR117b3cGapIgnoredTemplateNotChanged: a fresh clone (info/exclude
// written with description, both after the base's commit) loaded for the
// first time in the session does not say "local git settings changed".
// The old test said it after touching info/exclude earlier in the same
// session; that later touch is the session's settings record (settings.go,
// ruled), not this promise.
func TestZZR117b3cGapIgnoredTemplateNotChanged(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.go", "package a\n")
	f.commit()
	later := time.Now().Add(time.Minute)
	info := f.abs(".git/info/exclude")
	if err := os.WriteFile(info, []byte("*.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(info, later, later)
	os.Chtimes(f.abs(".git/description"), later, later)
	f.write("x.log", "l\n")
	cs := f.load()
	if cs.LocalRulesChanged {
		t.Errorf("a template info/exclude written with description is said changed: %q", gap3cIgnoredLine(cs))
	}
	if gap3cIgnoredAt(cs, "x.log") == nil {
		t.Errorf("x.log not named ignored: %+v", cs.Ignored)
	}
	// touched again after the session's first load: said (the session's
	// record, settings.go), as the walk said a touch after the base
	later2 := later.Add(time.Minute)
	os.Chtimes(info, later2, later2)
	if cs := f.load(); !cs.LocalRulesChanged {
		t.Error("info/exclude touched after the session's first load: not said")
	}
}
