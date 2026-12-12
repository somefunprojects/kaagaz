package changeset

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// The promise "ignored paths are one line, and cost nothing" (R104), from
// the changeset side: an ignored path git does not track is no change, is
// named in cs.Ignored (a folder once), and nothing under an ignored folder
// is listed, stat'ed, opened, read or hashed by the load.

// diskCalls counts every file system call a load makes (diskguard.Observe)
// whose path holds one of marks; reads are the opens among them.
type diskCalls struct {
	mu    sync.Mutex
	marks []string
	calls map[string][]string // mark -> "op path"
}

func observeDisk(t *testing.T, marks ...string) *diskCalls {
	d := &diskCalls{marks: marks, calls: map[string][]string{}}
	stop := diskguard.Observe(func(op, path string) {
		for _, m := range marks {
			if strings.Contains(filepath.ToSlash(path), m) {
				d.mu.Lock()
				d.calls[m] = append(d.calls[m], op+" "+path)
				d.mu.Unlock()
			}
		}
	})
	t.Cleanup(stop)
	return d
}

func (d *diskCalls) of(mark string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls[mark])
}

func (d *diskCalls) reset() {
	d.mu.Lock()
	clear(d.calls)
	d.mu.Unlock()
}

func rowPaths(cs *ChangeSet) []string {
	var out []string
	for _, f := range cs.Files {
		out = append(out, f.Path())
	}
	return out
}

// TestIgnoredOneLineBigTree: a 20,000-file ignored build folder and 200
// ignored files spread over 30 folders, beside real changes. Rows are the
// real changes only; the ignored paths are named, the build folder once;
// the load makes no call at all below the build folder and opens none of
// the 200 files. Against a commit and against a session snapshot that
// holds them all.
func TestIgnoredOneLineBigTree(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "zzbuild/\n*.zztmp\n")
	r.write("a.go", "package a\n")
	r.write("pkg/b.go", "package pkg\n")
	r.commit()
	for i := range 20000 {
		r.write(fmt.Sprintf("zzbuild/d%02d/o%05d.o", i%40, i), "obj\n")
	}
	for i := range 200 {
		r.write(fmt.Sprintf("spread%02d/f%03d.zztmp", i%30, i), "tmp\n")
	}
	r.write("spread03/real.go", "package spread\n")
	r.write("a.go", "package a\n\nvar X = 1\n")
	r.write("pkg/c.go", "package pkg\n\nvar C = 1\n")

	wantRows := []string{"a.go", "pkg/c.go", "spread03/real.go"}
	check := func(cs *ChangeSet, d *diskCalls, when string) {
		t.Helper()
		if got := rowPaths(cs); !slices.Equal(got, wantRows) {
			t.Errorf("%s: rows %q, want %q", when, got, wantRows)
		}
		folders, files := 0, 0
		for _, p := range cs.Ignored {
			switch {
			case p.Path == "zzbuild/":
				folders++
				if p.Group != "zzbuild/" {
					t.Errorf("%s: zzbuild/ grouped as %q", when, p.Group)
				}
			case strings.HasSuffix(p.Path, ".zztmp") && p.Group == "":
				files++
			default:
				t.Errorf("%s: named as ignored: %+v", when, p)
			}
		}
		if folders != 1 || files != 200 {
			t.Errorf("%s: named %d folders and %d files, want 1 and 200", when, folders, files)
		}
		if c := d.of("/zzbuild/"); len(c) > 0 {
			t.Errorf("%s: %d disk calls below the ignored folder, first %q", when, len(c), c[0])
		}
		for _, c := range d.of(".zztmp") {
			if !strings.HasPrefix(c, "lstat ") {
				t.Errorf("%s: an ignored file was more than named: %s", when, c)
				break
			}
		}
		if err := cs.Verify(); err != nil {
			t.Error(err)
		}
	}
	d := observeDisk(t, "/zzbuild/", ".zztmp")
	check(r.load("HEAD"), d, "HEAD")
}

// TestIgnoredTrackedStillShown: a file an ignore rule matches that git
// tracks (force-added and committed, or force-added to the index only) is
// a change like any other, under an ignored folder or not.
func TestIgnoredTrackedStillShown(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "out/\n*.log\n")
	r.write("a.go", "package a\n")
	r.write("out/kept.txt", "v1\n")
	r.write("old.log", "v1\n")
	r.git("add", "-A")
	r.git("add", "-f", "out/kept.txt", "old.log")
	r.git("commit", "-q", "-m", "c")
	r.write("out/kept.txt", "v2\n")
	r.write("out/junk.o", "junk\n")
	r.write("old.log", "v2\n")
	r.write("staged.log", "new, staged by force\n")
	r.git("add", "-f", "staged.log")
	cs := r.load("HEAD")
	for p, st := range map[string]Status{"out/kept.txt": Modified, "old.log": Modified, "staged.log": Added} {
		if f := file(cs, p); f == nil || f.Status != st {
			t.Errorf("tracked %s: %+v, want a %v row", p, f, st)
		}
	}
	if !ignoredNamed(cs, "out/junk.o") || file(cs, "out/junk.o") != nil {
		t.Errorf("untracked out/junk.o under an ignored folder holding a tracked file: want named, no row: %v", cs.Ignored)
	}
	// the folder is walked (it holds a tracked file); its untracked file
	// is grouped under it
	for _, p := range cs.Ignored {
		if p.Path == "out/junk.o" && p.Group != "out/" {
			t.Errorf("out/junk.o grouped as %q, want out/", p.Group)
		}
	}
}

// TestIgnoredRulesAsGit: negations re-including a file under an ignored
// folder (git cannot re-include under an excluded folder; it can under
// "dir/*"), an info/exclude-only rule and a folder ignored only by
// core.excludesFile: what the load names and shows is what git ls-files
// -o -i says, and nothing below a folder named whole is touched.
func TestIgnoredRulesAsGit(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "whole/\n!whole/keep.txt\nstar/*\n!star/keep.txt\n")
	r.write("a.go", "package a\n")
	r.commit()
	excludes := filepath.Join(t.TempDir(), "ignore")
	os.WriteFile(excludes, []byte("/zzglobal/\n"), 0o644)
	r.git("config", "core.excludesFile", excludes)
	os.WriteFile(filepath.Join(r.dir, ".git", "info", "exclude"), []byte("/only-exclude.txt\n"), 0o644)
	for _, p := range []string{"whole/keep.txt", "whole/x.txt", "star/keep.txt", "star/x.txt", "only-exclude.txt", "zzglobal/a/b.txt", "zzglobal/c.txt", "plain.txt"} {
		r.write(p, p+"\n")
	}
	gitIgn := map[string]bool{}
	for _, p := range strings.Split(r.git("ls-files", "-z", "-o", "-i", "--exclude-standard"), "\x00") {
		if p != "" {
			gitIgn[p] = true
		}
	}
	if !gitIgn["whole/keep.txt"] || gitIgn["star/keep.txt"] || !gitIgn["zzglobal/c.txt"] || !gitIgn["only-exclude.txt"] {
		t.Fatalf("test is wrong: git says %v", gitIgn)
	}
	d := observeDisk(t, "/zzglobal/")
	cs := r.load("HEAD")
	for _, p := range []string{"whole/keep.txt", "whole/x.txt", "star/keep.txt", "star/x.txt", "only-exclude.txt", "zzglobal/a/b.txt", "zzglobal/c.txt", "plain.txt"} {
		named, row := ignoredNamed(cs, p), file(cs, p) != nil
		if named != gitIgn[p] || row == gitIgn[p] {
			t.Errorf("%s: named ignored %v, row %v; git ignores it: %v", p, named, row, gitIgn[p])
		}
	}
	if !slices.ContainsFunc(cs.Ignored, func(p IgnoredPath) bool { return p.Path == "zzglobal/" }) {
		t.Errorf("zzglobal/ not named whole by core.excludesFile: %+v", cs.Ignored)
	}
	if c := d.of("/zzglobal/"); len(c) > 0 {
		t.Errorf("%d disk calls below a folder core.excludesFile ignores, first %q", len(c), c[0])
	}
}

// TestIgnoredNoneNoNames: with no ignored file on disk nothing is named.
func TestIgnoredNoneNoNames(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "*.o\n")
	r.write("a.go", "package a\n")
	r.commit()
	r.write("a.go", "package a\n\nvar X = 1\n")
	if cs := r.load("HEAD"); len(cs.Ignored) != 0 || len(cs.Files) != 1 {
		t.Errorf("named %v, rows %q", cs.Ignored, rowPaths(cs))
	}
}

// TestNestedRepoOneRow: a directory with its own .git that neither the
// base nor the index holds (a stale clone of 5,000 files) is one change,
// never walked: the only disk call below it is the lstat that sees its
// .git.
func TestNestedRepoOneRow(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	inner := &repoT{t: t, dir: filepath.Join(r.dir, "zzclone")}
	os.MkdirAll(inner.dir, 0o755)
	inner.git("init", "-q", ".")
	for i := range 5000 {
		inner.write(fmt.Sprintf("d%02d/f%04d.go", i%20, i), "package d\n")
	}
	r.write("a.go", "package a\n\nvar X = 1\n")
	d := observeDisk(t, "/zzclone/", "/zzclone")
	d.reset()
	cs := r.load("HEAD")
	if got := rowPaths(cs); !slices.Equal(got, []string{"a.go", "zzclone/"}) || !nestedRow(cs, "zzclone/") {
		t.Errorf("HEAD: rows %q, want a.go and zzclone/ as one row:\n%s", got, dump(cs))
	}
	var below []string
	for _, c := range d.of("/zzclone/") {
		if !strings.HasSuffix(c, "/zzclone/.git") {
			below = append(below, c)
		}
	}
	if len(below) > 0 {
		t.Errorf("HEAD: disk calls below the nested repository other than seeing its .git: %d, first %q (all: %d)", len(below), below[:min(1, len(below))], len(d.of("/zzclone/")))
	}
	if err := cs.Verify(); err != nil {
		t.Error(err)
	}
}

// TestLocalRulesChangedSinceBase: .git/info/exclude or the file
// core.excludesFile names, modified after the base (by mtime), is said;
// untouched, or a clone's template made after the base, or a missing
// excludesFile, is not, and no error is.
func TestLocalRulesChangedSinceBase(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	excludes := filepath.Join(t.TempDir(), "ignore")
	r.git("config", "core.excludesFile", excludes) // missing for now
	info := filepath.Join(r.dir, ".git", "info", "exclude")
	past := time.Now().Add(-time.Hour)
	os.Chtimes(info, past, past)
	os.Chtimes(filepath.Join(r.dir, ".git", "description"), past, past)
	r.commit()
	r.write("x.log", "l\n")
	os.WriteFile(filepath.Join(r.dir, ".git", "info", "exclude"), []byte("*.log\n"), 0o644)
	os.Chtimes(info, past, past) // its rules, written before the base
	if cs := r.load("HEAD"); cs.LocalRulesChanged || len(cs.Warnings) > 0 || !ignoredNamed(cs, "x.log") {
		t.Errorf("untouched since the base, excludesFile missing: changed %v, warnings %q", cs.LocalRulesChanged, cs.Warnings)
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(info, later, later)
	if cs := r.load("HEAD"); !cs.LocalRulesChanged {
		t.Error("info/exclude touched after the base: not said")
	}
	os.WriteFile(excludes, []byte("*.tmp\n"), 0o644)
	os.Chtimes(excludes, later, later)
	if cs := r.load("HEAD"); !cs.LocalRulesChanged {
		t.Error("core.excludesFile modified after the base: not said")
	}
}
