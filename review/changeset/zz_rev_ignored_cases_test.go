package changeset

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"golang.org/x/text/unicode/norm"
)

// Reviewer (R104 ignored paths, R22.3 nested repositories): targeted cases,
// each against git as the oracle (zzRevCheckOracle).

func zzRevRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "protocol.file.allow=always"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// A registered submodule whose content changed: git status says " M sub";
// the review must show the change, never "its own git repository; not
// shown". Its own ignored files (sub/.gitignore: zbuild/) are not rows.
func TestZZRevIgnoredRegisteredSubmodule(t *testing.T) {
	up := newRepoT(t)
	up.write("lib.go", "package lib\n")
	up.write(".gitignore", "zbuild/\n")
	up.commit()
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	zzRevRun(t, r.dir, "submodule", "add", "-q", up.dir, "sub")
	zzRevRun(t, r.dir, "commit", "-q", "-m", "sub")
	r.write("sub/lib.go", "package lib\n\nvar Changed = 1\n")
	for i := range 50 {
		r.write(fmt.Sprintf("sub/zbuild/o%02d.o", i), "obj\n")
	}
	st := r.git("status", "--porcelain")
	if !strings.Contains(st, " sub") {
		t.Fatalf("test is wrong: git status %q", st)
	}
	cs := r.load("HEAD")
	if nestedRow(cs, "sub/") {
		t.Errorf("a registered submodule git reports as modified is one row 'its own git repository; not shown':\n%s", dump(cs))
	}
	if !zzRevRowFor(cs, "sub/lib.go") && !zzRevRowFor(cs, "sub") {
		t.Errorf("the change inside the registered submodule is hidden:\n%s", dump(cs))
	}
	for _, f := range cs.Files {
		if strings.Contains(f.Path(), "zbuild/") {
			t.Errorf("a file the submodule's own .gitignore ignores is a row: %s", f.Path())
			break
		}
	}
}

// A symlink (not ignored) pointing into an ignored folder: git reports it
// as untracked; it is a row, and its target folder stays unwalked. A
// symlink named like a dir-only pattern ("zbuild/") is not a directory to
// git: untracked, a row.
func TestZZRevIgnoredSymlinks(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "zbuild/\nzout/\n")
	r.write("a.go", "package a\n")
	r.commit()
	for i := range 200 {
		r.write(fmt.Sprintf("zbuild/o%03d.o", i), "obj\n")
	}
	os.Symlink("zbuild", filepath.Join(r.dir, "tobuild"))
	os.Symlink("zbuild/o001.o", filepath.Join(r.dir, "tofile"))
	os.Symlink("a.go", filepath.Join(r.dir, "zout")) // "zout/" is dir-only: a symlink is no dir
	d := observeDisk(t, "/zbuild/")
	cs := r.load("HEAD")
	zzRevCheckOracle(t, r, cs, "symlinks")
	for _, p := range []string{"tobuild", "tofile", "zout"} {
		if file(cs, p) == nil {
			t.Errorf("symlink %s (git: untracked) has no row:\n%s", p, dump(cs))
		}
	}
	if c := d.of("/zbuild/"); len(c) > 0 {
		t.Errorf("%d disk calls below the ignored folder via a symlink, first %q", len(c), c[0])
	}
}

// A nested repository inside an ignored folder: counted under the folder,
// no row, nothing below touched. An ignored folder inside an untracked
// nested repository: one nested row, nothing below the nested repository
// touched but its .git lstat.
func TestZZRevIgnoredNestedRepoCombos(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "zvendor/\n")
	r.write("a.go", "package a\n")
	r.commit()
	in1 := filepath.Join(r.dir, "zvendor", "dep")
	os.MkdirAll(in1, 0o755)
	zzRevRun(t, in1, "init", "-q", ".")
	os.WriteFile(filepath.Join(in1, "x.go"), []byte("package x\n"), 0o644)
	in2 := filepath.Join(r.dir, "zclone")
	os.MkdirAll(in2, 0o755)
	zzRevRun(t, in2, "init", "-q", ".")
	os.WriteFile(filepath.Join(in2, ".gitignore"), []byte("zbuild/\n"), 0o644)
	os.MkdirAll(filepath.Join(in2, "zbuild"), 0o755)
	os.WriteFile(filepath.Join(in2, "zbuild", "o.o"), []byte("o\n"), 0o644)
	d := observeDisk(t, "/zvendor/", "/zclone/")
	cs := r.load("HEAD")
	zzRevCheckOracle(t, r, cs, "nested")
	if !nestedRow(cs, "zclone/") {
		t.Errorf("zclone/ not one nested row:\n%s", dump(cs))
	}
	if zzRevRowFor(cs, "zvendor/dep/x.go") || !zzRevNamed(cs, "zvendor/dep/x.go") {
		t.Errorf("nested repo inside an ignored folder: rows\n%s\nnamed %v", dump(cs), cs.Ignored)
	}
	if c := d.of("/zvendor/"); len(c) > 0 {
		t.Errorf("disk calls below zvendor/: %q", c[0])
	}
	for _, c := range d.of("/zclone/") {
		if !strings.HasSuffix(c, "/zclone/.git") {
			t.Errorf("disk call below the nested repository: %q", c)
			break
		}
	}
}

// A force-added file under an ignored folder, staged but not committed,
// with a split index (core.splitIndex: the entry lives in the index's
// delta or its shared part) and with an index of version 4: git status
// says "A  zout/forced.txt"; the review must show it.
func TestZZRevIgnoredForceAddedIndexFormats(t *testing.T) {
	for _, mode := range []string{"v4", "split", "split-shared"} {
		t.Run(mode, func(t *testing.T) {
			r := newRepoT(t)
			r.write(".gitignore", "zout/\n")
			r.write("a.go", "package a\n")
			r.commit()
			switch mode {
			case "v4":
				r.git("update-index", "--index-version", "4")
			case "split", "split-shared":
				r.git("config", "core.splitIndex", "true")
				r.git("config", "splitIndex.maxPercentChange", "100")
				r.git("update-index", "--split-index")
			}
			r.write("zout/forced.txt", "forced\n")
			r.write("zout/junk.o", "junk\n")
			r.git("add", "-f", "zout/forced.txt")
			if mode == "split-shared" {
				// rewrite the shared part so the entry is in it
				r.git("update-index", "--split-index")
				r.git("config", "splitIndex.maxPercentChange", "0")
				r.git("update-index", "--split-index")
			}
			st := r.git("status", "--porcelain")
			if !strings.Contains(st, "A  zout/forced.txt") {
				t.Fatalf("test is wrong: %q", st)
			}
			cs := r.load("HEAD")
			zzRevCheckOracle(t, r, cs, mode)
			if file(cs, "zout/forced.txt") == nil {
				t.Errorf("%s: a staged force-added file under an ignored folder is hidden; warnings %q\nnamed %v", mode, cs.Warnings, cs.Ignored)
			}
		})
	}
}

// macOS: core.ignorecase (git init sets it on a case-insensitive volume)
// and core.precomposeUnicode. "ZBuild/" on disk is ignored by "zbuild/";
// a folder created with a decomposed name ("zcafé") is ignored by
// the composed "zcafé/". git is the oracle; skipped where git disagrees
// (a case-sensitive volume).
func TestZZRevIgnoredFoldedNames(t *testing.T) {
	r := newRepoT(t)
	r.git("config", "core.ignorecase", "true")
	r.git("config", "core.precomposeunicode", "true")
	r.write(".gitignore", "zbuild/\nzcafé/\n*.ZLOG\n")
	r.write("a.go", "package a\n")
	r.commit()
	for i := range 20 {
		r.write(fmt.Sprintf("ZBuild/o%02d.o", i), "o\n")
		r.write(fmt.Sprintf("zcafé/f%02d.txt", i), "f\n")
	}
	r.write("x.zlog", "log\n")
	r.write("é-new.go", "package x\n") // a plain new file, non-ASCII
	r.write(norm.NFD.String("zdécor/n.go"), "package d\n")
	d := observeDisk(t, "/ZBuild/", "/zcafe")
	cs := r.load("HEAD")
	zzRevCheckOracle(t, r, cs, "folded")
	if c := d.of("/ZBuild/"); len(c) > 0 {
		t.Errorf("disk calls below ZBuild/: %q", c[0])
	}
	nfdIgnored := false // git composes names only with core.precomposeUnicode on macOS
	for _, p := range zzRevGitList(r, "ls-files", "-z", "-o", "-i", "--exclude-standard") {
		nfdIgnored = nfdIgnored || strings.HasPrefix(norm.NFC.String(p), "zcaf\u00e9/")
	}
	for _, c := range d.of("/zcafe") {
		if !nfdIgnored {
			break
		}
		if strings.Contains(c, "/f0") {
			t.Errorf("disk calls below the NFD-named ignored folder: %q", c)
			break
		}
	}
}

// git's default core.excludesFile is $XDG_CONFIG_HOME/git/ignore (TestMain
// points XDG_CONFIG_HOME at a temp dir); a folder ignored only there is
// counted, not rows, and not walked.
func TestZZRevIgnoredXDGDefaultExcludes(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	os.MkdirAll(filepath.Join(xdg, "git"), 0o755)
	os.WriteFile(filepath.Join(xdg, "git", "ignore"), []byte("zxdg/\n.DS_Store\n"), 0o644)
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	for i := range 30 {
		r.write(fmt.Sprintf("zxdg/f%02d", i), "x\n")
	}
	r.write("sub/.DS_Store", "ds\n")
	d := observeDisk(t, "/zxdg/")
	cs := r.load("HEAD")
	zzRevCheckOracle(t, r, cs, "xdg")
	if c := d.of("/zxdg/"); len(c) > 0 {
		t.Errorf("disk calls below a folder the default excludes file ignores: %q", c[0])
	}
}

// The review run from a subdirectory of the repository (the walked dir is
// "pkg"): anchored rules of the top .gitignore and info/exclude apply with
// the prefix; force-added files under ignored folders still show.
func TestZZRevIgnoredFromSubdir(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "/pkg/zgen/\npkg/*.o\n")
	os.WriteFile(filepath.Join(r.dir, ".git", "info", "exclude"), []byte("/pkg/zex/\n"), 0o644)
	r.write("pkg/a.go", "package a\n")
	r.write("pkg/zgen/kept.go", "package g\n")
	r.git("add", "-A")
	r.git("add", "-f", "pkg/zgen/kept.go")
	r.git("commit", "-q", "-m", "c")
	r.write("pkg/zgen/kept.go", "package g\n\nvar K = 1\n")
	r.write("pkg/zgen/junk.go", "package g\n")
	r.write("pkg/x.o", "o\n")
	r.write("pkg/zex/y.txt", "y\n")
	r.write("pkg/new.go", "package a\n")
	cs, err := Load(context.Background(), filepath.Join(r.dir, "pkg"), "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	for _, f := range cs.Files {
		rows[f.Path()] = true
	}
	if !rows["pkg/zgen/kept.go"] || !rows["pkg/new.go"] {
		t.Errorf("from pkg/: want rows zgen/kept.go and new.go:\n%s", dump(cs))
	}
	for _, p := range []string{"pkg/zgen/junk.go", "pkg/x.o", "pkg/zex/y.txt"} {
		if rows[p] || !zzRevNamed(cs, p) {
			t.Errorf("from pkg/: %s should be named ignored, no row; named %v", p, cs.Ignored)
		}
	}
}

// A tracked file (in the index, not in the snapshot's repo base) under an
// ignored folder, deleted after a session snapshot: git status says " D";
// the review against the snapshot shows the deletion.
func TestZZRevIgnoredSnapshotTrackedDeleted(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "zout/\n")
	r.write("a.go", "package a\n")
	r.write("zout/kept.txt", "v1\n")
	r.git("add", "-A")
	r.git("add", "-f", "zout/kept.txt")
	r.git("commit", "-q", "-m", "c")
	r.write("zout/junk.o", "j\n")
	os.Remove(filepath.Join(r.dir, "zout", "kept.txt"))
	os.Remove(filepath.Join(r.dir, "zout", "junk.o"))
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if f := file(cs, "zout/kept.txt"); f == nil || f.Status != Deleted {
		t.Errorf("tracked file under an ignored folder deleted: %+v\n%s", f, dump(cs))
	}
	// Vacuous on a git base: an untracked ignored file is never in the base commit.
	if file(cs, "zout/junk.o") != nil {
		t.Errorf("an ignored untracked file deleted is a row")
	}
}

// Untracking a committed file under an ignored folder (git rm --cached,
// the usual "stop tracking build output"), then changing it: git status says
// "D  zout/kept.txt"; the review must not hide both.
func TestZZRevIgnoredSnapshotUntrackedAfterSnapshot(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "zout/\n")
	r.write("a.go", "package a\n")
	r.write("zout/kept.txt", "v1\n")
	r.git("add", "-A")
	r.git("add", "-f", "zout/kept.txt")
	r.git("commit", "-q", "-m", "c")
	r.git("rm", "-q", "--cached", "zout/kept.txt")
	r.write("zout/kept.txt", "v2 changed\n")
	if st := r.git("status", "--porcelain"); !strings.Contains(st, "D  zout/kept.txt") {
		t.Fatalf("test is wrong: %q", st)
	}
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if file(cs, "zout/kept.txt") == nil {
		t.Errorf("a file the base held, changed and untracked since (git: D), is hidden; named %v", cs.Ignored)
	}
}

// A directory holding a stray, empty ".git" directory (not a repository:
// git status -uall lists its files as untracked) is walked as git walks
// it, or at least never claimed to be "its own git repository".
func TestZZRevIgnoredNotARepoDotGit(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	os.MkdirAll(filepath.Join(r.dir, "zstray", ".git"), 0o755)
	r.write("zstray/new.go", "package s\n")
	st := zzRevStatusPaths(r)
	if !strings.Contains(strings.Join(st, "\n"), "zstray/new.go") {
		t.Skipf("git treats zstray as a repository here: %q", st)
	}
	cs := r.load("HEAD")
	if nestedRow(cs, "zstray/") {
		t.Errorf("zstray/ (an empty .git dir, not a repository; git lists zstray/new.go) is claimed to be its own git repository")
	}
}

// A new, untracked (not ignored) folder holding an ignored folder: the
// usual new web app, web/src/app.ts beside web/node_modules/ (ignored by
// "node_modules/"). git status -uall lists web/.gitignore-free content:
// web/src/app.ts. The ignored folder is not touched (no disk call below
// it), and it does not count towards the new folder's examine limit: the
// new folder's real file is a row with its content, not "content unknown".
func TestZZRevIgnoredInsideNewFolder(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "node_modules/\n")
	r.write("a.go", "package a\n")
	r.commit()
	r.write("web/src/app.ts", "export const x = 1\n")
	for i := range 300 {
		r.write(fmt.Sprintf("web/node_modules/m%03d/index.js", i), "x\n")
	}
	d := observeDisk(t, "/node_modules/")
	r.load("HEAD") // default limits: the 300 ignored files are far below them
	if c := d.of("/node_modules/"); len(c) > 0 {
		t.Errorf("default limits: %d disk calls below an ignored folder inside a new folder, first %q", len(c), c[0])
	}
	d.reset()
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit, ExamineFiles: 100})
	if err != nil {
		t.Fatal(err)
	}
	if c := d.of("/node_modules/"); len(c) > 0 {
		t.Errorf("%d disk calls below an ignored folder inside a new folder, first %q", len(c), c[0])
	}
	if !r2shown(cs, "web/src/app.ts", "export const x") {
		t.Errorf("web/src/app.ts (git: untracked, 1 file) is not shown with its content; the ignored node_modules/ counted towards the limit:\n%s", dump(cs))
	}
	zzRevCheckOracle(t, r, cs, "new folder")
}

// A nested repository inside a new, untracked folder is never walked
// (promise: "never walked"), also not by the new folder's size count.
func TestZZRevNestedRepoInsideNewFolder(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.commit()
	r.write("web/src/app.ts", "export const x = 1\n")
	in := filepath.Join(r.dir, "web", "zclone")
	os.MkdirAll(in, 0o755)
	zzRevRun(t, in, "init", "-q", ".")
	for i := range 300 {
		os.WriteFile(filepath.Join(in, fmt.Sprintf("f%03d.go", i)), []byte("package c\n"), 0o644)
	}
	d := observeDisk(t, "/zclone/")
	cs := r.load("HEAD")
	if !nestedRow(cs, "web/zclone/") {
		t.Errorf("web/zclone/ not one nested row:\n%.2000s", dump(cs))
	}
	var below []string
	for _, c := range d.of("/zclone/") {
		if !strings.HasSuffix(c, "/zclone/.git") {
			below = append(below, c)
		}
	}
	if len(below) > 0 {
		t.Errorf("%d disk calls below a nested repository inside a new folder, first %q", len(below), below[0])
	}
}
