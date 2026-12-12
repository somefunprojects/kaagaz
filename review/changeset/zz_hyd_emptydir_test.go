package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHydEmptyDirIgnoredRoundTrip(t *testing.T) {
	hydGitEnv(t)
	r := newRepoT(t)
	r.write(".gitignore", "*.o\nign/\n")
	r.write("sub/.gitignore", "*.bak\n")
	r.commit()

	// Add an info/exclude rule after commit, then populate ignored files before snapshot.
	exclPath := filepath.Join(r.dir, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclPath, []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Empty directories -> now hold only ignored files/dirs (root .gitignore, info/exclude, nested .gitignore).
	// Dropped snapshot-only subcases: was/ (was/x.o), wasexcl/ (wasexcl/y.tmp),
	// sub/wasbak/ (sub/wasbak/z.bak), and deep/ (deep/a.o, deep/sub/b.o), which
	// held only ignored files in the base snapshot and became empty on disk. A git
	// commit records no empty directories and no untracked/ignored files, so those
	// base-to-empty transitions cannot be represented on a git fixture.
	for _, d := range []string{"plain", "withsub", "sub/empty", "excl", "nest/a/b"} {
		if err := os.MkdirAll(filepath.Join(r.dir, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.write("plain/a.o", "a\n")
	r.write("withsub/ign/f.txt", "f\n")
	r.write("sub/empty/x.bak", "bak\n")
	r.write("excl/t.tmp", "tmp\n")
	r.write("nest/a/b/c.o", "c\n")

	st := r.git("status", "--porcelain", "-u", "--ignored")
	for _, line := range strings.Split(strings.TrimSpace(st), "\n") {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "!! ") {
			t.Fatalf("expected only ignored entries in git status, got:\n%s", st)
		}
	}

	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.Files) != 0 {
		t.Fatalf("expected no rows for ignored-only directories, got:\n%s", dump(cs))
	}
	for _, p := range []string{"plain/a.o", "withsub/ign/", "sub/empty/x.bak", "excl/t.tmp", "nest/a/b/c.o"} {
		if !ignoredNamed(cs, p) {
			t.Errorf("expected %s in cs.Ignored, got %+v", p, cs.Ignored)
		}
	}
}

func TestHydEmptyDirRealChangesNotHidden(t *testing.T) {
	hydGitEnv(t)
	r := newRepoT(t)
	r.write(".gitignore", "*.o\n")
	r.write("tracked/keep.txt", "keep\n")
	r.write("untracked/note.txt", "note\n")
	r.git("add", "-A")
	r.commit()

	r.write("wasign/x.o", "x\n")
	for _, d := range []string{"mixed", "nestdel/a/b", "nestadd/a", "tofile", "tosym"} {
		if err := os.MkdirAll(filepath.Join(r.dir, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Directory gains an ignored file AND a non-ignored file.
	r.write("mixed/a.o", "a\n")
	r.write("mixed/real.txt", "real\n")

	// 2. Non-ignored files in base -> deleted, only ignored file remains.
	if err := os.Remove(filepath.Join(r.dir, "tracked", "keep.txt")); err != nil {
		t.Fatal(err)
	}
	r.write("tracked/t.o", "t\n")
	if err := os.Remove(filepath.Join(r.dir, "untracked", "note.txt")); err != nil {
		t.Fatal(err)
	}
	r.write("untracked/u.o", "u\n")

	// 3. Nested empty dir deleted while parent gains an ignored file (no row for the ignored file).
	// Dropped snapshot-only assertion: "nestdel/a/b/": WorktreeOnly (a git commit
	// records no empty directories, so nestdel/a/b/ cannot exist in the base commit).
	// Likewise untracked/note.txt above is committed to the base rather than left
	// untracked at base time because a git commit records no untracked files.
	if err := os.Remove(filepath.Join(r.dir, "nestdel", "a", "b")); err != nil {
		t.Fatal(err)
	}
	r.write("nestdel/a/i.o", "i\n")

	// 4. Empty dir gains a new non-ignored empty subdir AND an ignored file.
	if err := os.MkdirAll(filepath.Join(r.dir, "nestadd", "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("nestadd/a/i.o", "i\n")

	// 5. Empty dir turned into a file or symlink; dir with only ignored file turned into a file.
	if err := os.Remove(filepath.Join(r.dir, "tofile")); err != nil {
		t.Fatal(err)
	}
	r.write("tofile", "now a file\n")
	if err := os.Remove(filepath.Join(r.dir, "tosym")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("mixed/real.txt", filepath.Join(r.dir, "tosym")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(r.dir, "wasign")); err != nil {
		t.Fatal(err)
	}
	r.write("wasign", "now a file\n")

	// Compare non-ignored presence with git status --porcelain --ignored.
	st := r.git("status", "--porcelain", "-u", "--ignored")
	if !strings.Contains(st, "?? mixed/real.txt") || !strings.Contains(st, "!! mixed/a.o") {
		t.Fatalf("unexpected git status for mixed:\n%s", st)
	}
	if !strings.Contains(st, " D tracked/keep.txt") || !strings.Contains(st, "!! tracked/t.o") {
		t.Fatalf("unexpected git status for tracked:\n%s", st)
	}
	if !strings.Contains(st, "?? tofile") || !strings.Contains(st, "?? tosym") || !strings.Contains(st, "?? wasign") {
		t.Fatalf("unexpected git status for replaced dirs:\n%s", st)
	}

	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}

	wantStatus := map[string]Status{
		"mixed/real.txt":     Added,
		"tracked/keep.txt":   Deleted,
		"untracked/note.txt": Deleted,
		"tofile":             Added,
		"tosym":              Added,
		"wasign":             Added,
	}
	for p, want := range wantStatus {
		f := file(cs, p)
		if f == nil {
			t.Errorf("missing row for %s (want %v);\n%s", p, want, dump(cs))
			continue
		}
		if f.Status != want {
			t.Errorf("%s: got status %v, want %v", p, f.Status, want)
		}
	}
	for _, ign := range []string{"mixed/a.o", "tracked/t.o", "untracked/u.o", "nestdel/a/i.o", "nestadd/a/i.o"} {
		if f := file(cs, ign); f != nil {
			t.Errorf("ignored file %s should not have a row, got %v", ign, f.Status)
		}
	}
}
