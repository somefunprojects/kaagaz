package changeset_test

import (
	"strings"
	"testing"
)

// R117 B 3b step 4 review (Opus 5.5, reviewer): a submodule is one row
// whose words say what git says of it, never walked.

// zzSubFix is a repository whose base holds the submodule "sub" (two
// files), and the submodule's own fixture.
func zzSubFix(t *testing.T) (*walkFix, *walkFix) {
	t.Helper()
	s := newWalkFix(t)
	s.write("s.txt", "s\n")
	s.write("t.txt", "t\n")
	s.commit()
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", s.dir, "sub")
	f.commit()
	return f, s
}

func zzSubRow(t *testing.T, f *walkFix, p string) string {
	t.Helper()
	cs := f.load()
	var all []string
	for _, fc := range cs.Files {
		all = append(all, row(fc)+" ["+details(fc)+"]"+strings.Join(fc.Labels, ","))
	}
	t.Logf("rows: %q\ngit status:\n%s", all, f.git("status", "--porcelain=v2", "--ignore-submodules=none"))
	if len(cs.Files) != 1 {
		t.Fatalf("rows %q, want the submodule %s as one row", all, p)
	}
	if got := strings.TrimSuffix(cs.Files[0].Path(), "/"); got != p {
		t.Fatalf("row %q, want %s", all[0], p)
	}
	return all[0]
}

// A submodule with only an untracked file inside: one row that says so,
// and not "modified content".
func TestZZR117b3b2SubmoduleUntrackedOnly(t *testing.T) {
	f, _ := zzSubFix(t)
	f.write("sub/new.txt", "n\n")
	said := zzSubRow(t, f, "sub")
	if !strings.Contains(said, "untracked content") || strings.Contains(said, "modified content") {
		t.Errorf("sub with an untracked file inside says %q", said)
	}
}

// A new commit and edits inside: one row naming both.
func TestZZR117b3b2SubmoduleNewCommitAndDirty(t *testing.T) {
	f, _ := zzSubFix(t)
	f.git("-C", "sub", "commit", "-q", "--allow-empty", "-m", "x")
	f.write("sub/s.txt", "edited\n")
	said := zzSubRow(t, f, "sub")
	if !strings.Contains(said, "another commit") || !strings.Contains(said, "modified content") {
		t.Errorf("sub at a new commit with an edit says %q", said)
	}
}

// The submodule's folder removed from disk: one deleted row, no files
// of it listed.
func TestZZR117b3b2SubmoduleMissing(t *testing.T) {
	f, _ := zzSubFix(t)
	f.remove("sub")
	said := zzSubRow(t, f, "sub")
	if !strings.HasPrefix(said, "deleted") {
		t.Errorf("a removed submodule reads %q, want a deleted row", said)
	}
}

// A submodule added since the base (staged), with an edit inside: one
// added row; it must not say it is "at another commit than the base's"
// (the base has no submodule there).
func TestZZR117b3b2SubmoduleAddedSinceBase(t *testing.T) {
	s := newWalkFix(t)
	s.write("s.txt", "s\n")
	s.commit()
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", s.dir, "sub2")
	f.write("sub2/s.txt", "edited\n")
	cs := f.load()
	var all []string
	for _, fc := range cs.Files {
		all = append(all, row(fc)+" ["+details(fc)+"]")
	}
	t.Logf("rows %q", all)
	for _, r := range all {
		if strings.Contains(r, "sub2/s.txt") {
			t.Errorf("a file inside the new submodule is listed: %q", r)
		}
		if strings.Contains(r, "sub2") && strings.Contains(r, "than the base's") {
			t.Errorf("a submodule the base does not hold reads %q", r)
		}
	}
}

// A nested submodule (inside sub) with an edit: the outer row says
// "modified content"; nothing inside either is listed.
func TestZZR117b3b2SubmoduleNested(t *testing.T) {
	in := newWalkFix(t)
	in.write("i.txt", "i\n")
	in.commit()
	s := newWalkFix(t)
	s.write("s.txt", "s\n")
	s.commit()
	s.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", in.dir, "inner")
	s.commit()
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", s.dir, "sub")
	f.git("-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init", "--recursive")
	f.commit()
	f.write("sub/inner/i.txt", "edited\n")
	said := zzSubRow(t, f, "sub")
	if !strings.Contains(said, "modified content") {
		t.Errorf("sub with an edit in its own submodule says %q", said)
	}
}
