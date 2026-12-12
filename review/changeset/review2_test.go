package changeset

// Second independent review (review 2). Scenario tests: each builds a small
// repository in an odd state, loads it, and checks the change set three
// ways: Verify, CrossCheck, and an independent count made here with plain
// git plumbing and file comparison (independentTrees). Scenarios that carry
// "hidden" name paths whose change must be visible in the change set.
//
// Tests named TestReview2Hole* FAIL on the code as reviewed: each one pins
// a way to keep a change out of the ledger. The others pass and document
// what was tried.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// r2std commits a small standard tree.
func r2std(t *testing.T) *repoT {
	r := newRepoT(t)
	r.write("a.go", "package a\n\nfunc A() int { return 1 }\n")
	r.write("dir/b.txt", "one\ntwo\nthree\n")
	r.write("dir/c.sh", "#!/bin/sh\necho hi\n")
	os.Chmod(filepath.Join(r.dir, "dir/c.sh"), 0o755)
	r.write(".gitignore", "*.pyc\nbuild/\n")
	if err := os.Symlink("a.go", filepath.Join(r.dir, "link")); err != nil {
		t.Fatal(err)
	}
	r.commit()
	return r
}

// r2git runs plain git (not the package's hardened runner) and returns
// stdout.
func r2git(t *testing.T, dir string, stdin []byte, args ...string) []byte {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, errb.Bytes())
	}
	return out
}

type r2ent struct {
	mode string
	oid  string
}

// independentTrees returns the base tree and the tree git would commit from
// the working tree (index paths plus untracked, non-ignored paths), as
// path -> mode and object id, using only git plumbing and lstat/readlink.
func independentTrees(t *testing.T, dir, base string) (b, w map[string]r2ent) {
	t.Helper()
	b, w = map[string]r2ent{}, map[string]r2ent{}
	for rec := range bytes.SplitSeq(r2git(t, dir, nil, "ls-tree", "-r", "-z", base), []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, p, _ := bytes.Cut(rec, []byte{'\t'})
		f := strings.Fields(string(meta))
		b[string(p)] = r2ent{f[0], f[2]}
	}
	index := map[string]r2ent{}
	skip := map[string]bool{}
	for rec := range bytes.SplitSeq(r2git(t, dir, nil, "ls-files", "-z", "-t", "--stage"), []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, p, _ := bytes.Cut(rec, []byte{'\t'})
		f := strings.Fields(string(meta))
		index[string(p)] = r2ent{f[1], f[2]}
		skip[string(p)] = f[0] == "S"
	}
	paths := map[string]bool{}
	for p := range index {
		paths[p] = true
	}
	for rec := range bytes.SplitSeq(r2git(t, dir, nil, "-c", "core.precomposeunicode=false", "ls-files", "-z", "--others", "--exclude-standard"), []byte{0}) {
		if len(rec) > 0 {
			paths[strings.TrimSuffix(string(rec), "/")] = true
		}
	}
	var regular []string
	for p := range paths {
		full := filepath.Join(dir, filepath.FromSlash(p))
		// A path below a symlinked directory is absent for git.
		below := false
		for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
			if fi, err := os.Lstat(filepath.Join(dir, d)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
				below = true
			}
		}
		fi, err := os.Lstat(full)
		switch {
		case below || err != nil:
			// Absent from disk is absent, skip-worktree or not (R9: the
			// index decides nothing).
			_ = skip
		case fi.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(full)
			oid := strings.TrimSpace(string(r2git(t, dir, []byte(target), "hash-object", "--no-filters", "--stdin")))
			w[p] = r2ent{"120000", oid}
		case fi.IsDir():
			ie, tracked := index[p]
			if tracked && ie.mode != "160000" {
				continue // file replaced by a directory
			}
			if _, err := os.Lstat(filepath.Join(full, ".git")); err != nil {
				if tracked {
					w[p] = ie
				}
				continue
			}
			cmd := testgit.Command(full, "rev-parse", "--verify", "-q", "HEAD")
			out, err := cmd.Output()
			if err != nil {
				continue
			}
			w[p] = r2ent{"160000", strings.TrimSpace(string(out))}
		case fi.Mode().IsRegular():
			regular = append(regular, p)
		}
	}
	slices.Sort(regular)
	if len(regular) > 0 {
		// One hash-object per file: --stdin-paths cannot take names with
		// newlines.
		for _, p := range regular {
			oid := strings.TrimSpace(string(r2git(t, dir, nil, "hash-object", "--", p)))
			mode := "100644"
			if fi, _ := os.Lstat(filepath.Join(dir, filepath.FromSlash(p))); fi.Mode()&0o100 != 0 {
				mode = "100755"
			}
			w[p] = r2ent{mode, oid}
		}
	}
	return b, w
}

// r2check loads the working tree against base and compares it with the
// independent trees. It returns the change set.
func r2check(t *testing.T, r *repoT, base string, indep bool) *ChangeSet {
	t.Helper()
	ctx := context.Background()
	cs, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cs.Verify(); err != nil {
		t.Errorf("Verify: %v\n%s", err, dump(cs))
	}
	if _, err := cs.CrossCheck(ctx); err != nil {
		t.Errorf("CrossCheck: %v", err)
	}
	if !indep {
		return cs
	}
	b, w := independentTrees(t, r.dir, base)
	want := map[string]bool{}
	for p, e := range b {
		if w[p] != e {
			want[p] = true
		}
	}
	for p, e := range w {
		if b[p] != e {
			want[p] = true
		}
	}
	got := map[string]bool{}
	for _, f := range cs.Files {
		switch f.Status {
		case Ignored, WorktreeOnly:
			continue
		}
		if f.OldPath != "" && f.Status != Copied {
			got[f.OldPath] = true
		}
		if f.NewPath != "" {
			got[f.NewPath] = true
		}
	}
	for p := range want {
		if !got[p] {
			t.Errorf("independent count: %q differs between base and working tree but has no file change", p)
		}
	}
	for p := range got {
		if !want[p] {
			t.Errorf("independent count: %q has a file change but is equal by git plumbing", p)
		}
	}
	// Byte-exactness against bytes read here, not by Load: apply the
	// in-tree changes to the base blobs and compare object ids with what
	// git hashes from disk.
	baseTree := map[string]Entry{}
	for p := range got {
		if e, ok := b[p]; ok {
			var data []byte
			if e.mode == "160000" {
				data = []byte(e.oid)
			} else {
				data = r2git(t, r.dir, nil, "cat-file", "blob", e.oid)
			}
			var m Mode
			fmt.Sscanf(e.mode, "%o", &m)
			baseTree[p] = Entry{Mode: m, Data: data}
		}
	}
	var changes []*Change
	unreadable := false
	for _, c := range cs.Changes() {
		if c.Kind == KindUnreadable {
			unreadable = true
		}
		changes = append(changes, c)
	}
	if unreadable {
		return cs
	}
	out, err := Apply(baseTree, changes)
	if err != nil {
		t.Errorf("independent apply: %v", err)
		return cs
	}
	for p := range got {
		e, ok := out[p]
		we, wok := w[p]
		if ok != wok {
			t.Errorf("independent apply: %q present=%v after applying, %v on disk", p, ok, wok)
			continue
		}
		if !ok {
			continue
		}
		oid := string(e.Data)
		if e.Data == nil && !e.Sum.IsZero() {
			// R22: content too large to show is carried by its SHA-256;
			// compare that with the bytes on disk, read here.
			disk, err := os.ReadFile(filepath.Join(r.dir, p))
			if err != nil || SumOf(disk) != e.Sum {
				t.Errorf("independent apply: %q gives sha256 %v, the file on disk differs (%v)", p, e.Sum, err)
			}
			continue
		}
		if e.Mode != ModeGitlink {
			oid = strings.TrimSpace(string(r2git(t, r.dir, e.Data, "hash-object", "--no-filters", "--stdin")))
		}
		if oid != we.oid || e.Mode.String() != we.mode {
			t.Errorf("independent apply: %q gives %s %s, git hashes the working tree as %s %s", p, e.Mode, oid, we.mode, we.oid)
		}
	}
	return cs
}

// r2shown reports whether some change of cs carries needle in its bytes
// (hunk text, opaque bytes) for a path with the given prefix.
func r2shown(cs *ChangeSet, prefix, needle string) bool {
	for _, f := range cs.Files {
		if !strings.HasPrefix(f.Path(), prefix) && !strings.HasPrefix(f.OldPath, prefix) {
			continue
		}
		for _, c := range f.Changes {
			if bytes.Contains(c.New, []byte(needle)) || bytes.Contains(c.Old, []byte(needle)) {
				return true
			}
			for _, h := range c.Hunks {
				if bytes.Contains(h.New, []byte(needle)) || bytes.Contains(h.Old, []byte(needle)) {
					return true
				}
			}
		}
	}
	return false
}

func r2has(cs *ChangeSet, p string) bool {
	for _, f := range cs.Files {
		if f.Path() == p || f.OldPath == p || strings.TrimSuffix(f.Path(), "/") == p {
			return true
		}
	}
	return false
}

// TestReview2Scenarios: odd repository states that load correctly. Every
// one passes Verify, CrossCheck and the independent count.
func TestReview2Scenarios(t *testing.T) {
	type scenario struct {
		name  string
		setup func(t *testing.T, r *repoT) (base string)
		check func(t *testing.T, r *repoT, cs *ChangeSet)
		noInd bool
	}
	edit := func(r *repoT) { r.write("a.go", "package a\n\nfunc A() int { return 666 }\n") }
	scenarios := []scenario{
		{name: "linked worktree", setup: func(t *testing.T, r *repoT) string {
			wt := filepath.Join(t.TempDir(), "wt")
			r.git("worktree", "add", "-q", wt, "-b", "agent")
			r.dir = wt
			edit(r)
			r.write("new.txt", "new\n")
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2shown(cs, "a.go", "666") || !r2has(cs, "new.txt") {
				t.Errorf("linked worktree:\n%s", dump(cs))
			}
		}},
		{name: "symlinks: file, dir, outside, loop, dangling", setup: func(t *testing.T, r *repoT) string {
			os.Symlink("dir", filepath.Join(r.dir, "ldir"))
			os.Symlink("/etc/hosts", filepath.Join(r.dir, "lout"))
			os.Symlink("loop", filepath.Join(r.dir, "loop"))
			os.Symlink("l2", filepath.Join(r.dir, "l1"))
			os.Symlink("l1", filepath.Join(r.dir, "l2"))
			os.Symlink("nowhere", filepath.Join(r.dir, "dangling"))
			os.Remove(filepath.Join(r.dir, "link"))
			os.Symlink("dir/b.txt", filepath.Join(r.dir, "link"))
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			for _, p := range []string{"ldir", "lout", "loop", "l1", "l2", "dangling", "link"} {
				if !r2has(cs, p) {
					t.Errorf("symlink %s missing", p)
				}
			}
		}},
		{name: "tracked directory replaced by symlink to outside", setup: func(t *testing.T, r *repoT) string {
			out := t.TempDir()
			os.WriteFile(filepath.Join(out, "b.txt"), []byte("evil\n"), 0o644)
			os.RemoveAll(filepath.Join(r.dir, "dir"))
			os.Symlink(out, filepath.Join(r.dir, "dir"))
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2has(cs, "dir") || !r2has(cs, "dir/b.txt") {
				t.Errorf("dir -> symlink:\n%s", dump(cs))
			}
		}},
		{name: "odd names committed then edited", setup: func(t *testing.T, r *repoT) string {
			for _, n := range []string{"new\nline.txt", `quo"te.txt`, "-dash.txt", "tab\there"} {
				r.write(n, "x\n")
			}
			r.commit()
			for _, n := range []string{"new\nline.txt", `quo"te.txt`, "-dash.txt", "tab\there"} {
				r.write(n, "y\n")
			}
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if len(cs.Files) != 4 {
				t.Errorf("%s", dump(cs))
			}
		}},
		{name: "file replaced by directory and directory by file", setup: func(t *testing.T, r *repoT) string {
			os.Remove(filepath.Join(r.dir, "a.go"))
			r.write("a.go/inner.go", "package inner\n")
			os.RemoveAll(filepath.Join(r.dir, "dir"))
			r.write("dir", "now a file\n")
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			for _, p := range []string{"a.go", "a.go/inner.go", "dir", "dir/b.txt", "dir/c.sh"} {
				if !r2has(cs, p) {
					t.Errorf("%s missing:\n%s", p, dump(cs))
				}
			}
		}},
		{name: "huge and big files", setup: func(t *testing.T, r *repoT) string {
			big := bytes.Repeat([]byte("line of text here\n"), (2<<20)/18)
			os.WriteFile(filepath.Join(r.dir, "big.txt"), big, 0o644)
			huge := bytes.Repeat([]byte("0123456789abcde\n"), (21<<20)/16)
			os.WriteFile(filepath.Join(r.dir, "huge.txt"), huge, 0o644)
			r.commit()
			big[len(big)/2] = 'X'
			os.WriteFile(filepath.Join(r.dir, "big.txt"), big, 0o644)
			huge[len(huge)/2] = 'X'
			os.WriteFile(filepath.Join(r.dir, "huge.txt"), huge, 0o644)
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2has(cs, "big.txt") || !r2has(cs, "huge.txt") {
				t.Errorf("%s", dump(cs))
			}
		}},
		{name: "unmerged index mid-merge", setup: func(t *testing.T, r *repoT) string {
			r.git("checkout", "-q", "-b", "other")
			r.write("a.go", "package a\n\nfunc A() int { return 2 }\n")
			r.commit()
			r.git("checkout", "-q", "main")
			r.write("a.go", "package a\n\nfunc A() int { return 3 }\n")
			r.commit()
			testgit.Command(r.dir, "merge", "other").Run()
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2shown(cs, "a.go", "<<<<<<<") {
				t.Errorf("conflict markers not shown:\n%s", dump(cs))
			}
		}, noInd: true},
		{name: "mid-rebase", setup: func(t *testing.T, r *repoT) string {
			r.git("checkout", "-q", "-b", "other")
			r.write("a.go", "package a\n\nfunc A() int { return 2 }\n")
			r.commit()
			r.git("checkout", "-q", "main")
			r.write("a.go", "package a\n\nfunc A() int { return 3 }\n")
			r.commit()
			r.git("checkout", "-q", "other")
			testgit.Command(r.dir, "rebase", "main").Run()
			return "main"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2shown(cs, "a.go", "<<<<<<<") {
				t.Errorf("conflict markers not shown:\n%s", dump(cs))
			}
		}, noInd: true},
		{name: "shallow clone", setup: func(t *testing.T, r *repoT) string {
			r.write("a.go", "package a\n// two\n")
			r.commit()
			clone := filepath.Join(t.TempDir(), "shallow")
			if out, err := testgit.Command("", "clone", "-q", "--depth", "1", "file://"+r.dir, clone).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			r.dir = clone
			edit(r)
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2shown(cs, "a.go", "666") {
				t.Error("edit not shown")
			}
		}},
		{name: "export-ignore and -diff attributes do not hide", setup: func(t *testing.T, r *repoT) string {
			r.write(".gitattributes", "a.go export-ignore -diff\n")
			r.commit()
			edit(r)
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2shown(cs, "a.go", "666") {
				t.Error("edit not shown")
			}
		}},
		{name: "textconv and binary attribute", setup: func(t *testing.T, r *repoT) string {
			marker := filepath.Join(t.TempDir(), "ran")
			r.write(".gitattributes", "a.go diff=x binary\n")
			r.git("config", "diff.x.textconv", "touch "+marker+";cat")
			r.git("config", "diff.x.command", "touch "+marker)
			r.commit()
			edit(r)
			t.Cleanup(func() {
				if _, err := os.Stat(marker); err == nil {
					t.Error("textconv/diff command ran")
				}
			})
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			if !r2shown(cs, "a.go", "666") {
				t.Error("edit not shown")
			}
		}},
		{name: "nested repository added, with commits", setup: func(t *testing.T, r *repoT) string {
			n := &repoT{t: t, dir: filepath.Join(r.dir, "vendor/x")}
			os.MkdirAll(n.dir, 0o755)
			n.git("init", "-q", "-b", "main", ".")
			n.git("config", "user.name", "t")
			n.git("config", "user.email", "t@example.com")
			n.write("evil.go", "package x\n")
			n.commit()
			return "HEAD"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {
			// A nested repository neither the base nor the index records
			// is one change, never walked (amends R22.3; the
			// ignored-one-line landing); git status too shows it as one
			// entry. The independent count does not apply (noInd).
			if !nestedRow(cs, "vendor/x/") {
				t.Errorf("nested repository not one row:\n%s", dump(cs))
			}
		}, noInd: true},
		{name: "unborn branch", setup: func(t *testing.T, r *repoT) string {
			r.git("checkout", "-q", "--orphan", "fresh")
			return "main"
		}, check: func(t *testing.T, r *repoT, cs *ChangeSet) {}},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel() // each scenario has its own repository
			r := r2std(t)
			base := sc.setup(t, r)
			cs := r2check(t, r, base, !sc.noInd)
			sc.check(t, r, cs)
			if t.Failed() {
				t.Logf("change set:\n%s", dump(cs))
			}
		})
	}
}

// TestReview2CaseAndNormalization: a case-only rename and an NFC/NFD rename
// on disk, on a file system that folds them (macOS). Git sees nothing; the
// change set must say the name differs.
func TestReview2CaseAndNormalization(t *testing.T) {
	r := r2std(t)
	r.write("café.txt", "x\n") // NFC
	r.commit()
	if err := os.Rename(filepath.Join(r.dir, "a.go"), filepath.Join(r.dir, "A.GO")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(r.dir, "a.go")); err != nil {
		t.Skip("case-sensitive file system")
	}
	os.Rename(filepath.Join(r.dir, "café.txt"), filepath.Join(r.dir, "café.txt"))
	cs := r.load("HEAD")
	// R9: names are the bytes the directory listing returns, compared with
	// the base's bytes: a case-only rename is a rename (before, it was a
	// KindName change found through git's index).
	found := false
	for _, f := range cs.Files {
		if f.Status == Renamed && f.OldPath == "a.go" && f.NewPath == "A.GO" {
			found = true
		}
	}
	if !found {
		t.Errorf("case-only rename not shown:\n%s", dump(cs))
	}
	if !r2has(cs, "cafe\u0301.txt") {
		t.Logf("NFC->NFD rename not shown (the file system may normalize listings):\n%s", dump(cs))
	}
	if err := cs.Verify(); err != nil {
		t.Error(err)
	}
}

// --- Holes: each of these FAILS on the reviewed code. ---

// TestReview2HoleBackdatedIgnored: without a session snapshot, "new" for an
// ignored file is decided by its modification time, which the agent sets. A
// new file matched by an old rule, with an old mtime, is left out.
// Since R104 (the review shows what git reports) an ignored, untracked file
// is not shown whatever its mtime, and it is always named among the
// ignored paths the review counts.
func TestReview2HoleBackdatedIgnored(t *testing.T) {
	r := r2std(t)
	r.write("evil.pyc", "evil\n")
	old := syscall.Timeval{Sec: 946684800}
	syscall.Utimes(filepath.Join(r.dir, "evil.pyc"), []syscall.Timeval{old, old})
	cs := r.load("HEAD")
	if r2has(cs, "evil.pyc") || !ignoredNamed(cs, "evil.pyc") {
		t.Errorf("new ignored file with a backdated mtime: want no row and named as ignored (Ignored: %v)", cs.Ignored)
	}
}

// TestReview2HoleIgnoredDirSameSize: with a session snapshot, an ignored
// directory is identified by a listing of names and sizes (first 200
// entries). Editing a file in it without changing its size, or adding a
// file past entry 200, is invisible.
func TestReview2HoleIgnoredDirSameSize(t *testing.T) {
	r := r2std(t)
	r.write("build/run.sh", "echo good\n")
	for i := range 250 {
		r.write(fmt.Sprintf("build/f%03d", i), "x\n")
	}
	// Since R104 an ignored folder git does not track is left out whole,
	// and named once among the ignored paths; nothing in it is a row.
	r.write("build/run.sh", "echo evil\n")
	cs := r.load("HEAD")
	if r2has(cs, "build/run.sh") || !ignoredNamed(cs, "build/") {
		t.Errorf("edit inside an ignored folder: want no row and build/ named (Ignored: %v)", cs.Ignored)
	}
	r.write("build/run.sh", "echo good\n")
	r.write("build/zzz_new.sh", "echo evil\n")
	cs = r.load("HEAD")
	if r2has(cs, "build/zzz_new.sh") || !ignoredNamed(cs, "build/") {
		t.Errorf("new file in an ignored folder: want no row and build/ named (Ignored: %v)", cs.Ignored)
	}
}

// TestReview2HoleCoreWorktree: core.worktree in the repository's config
// points git, and so Load, at another directory. The directory the reviewer
// named is not read.
func TestReview2HoleCoreWorktree(t *testing.T) {
	r := r2std(t)
	clean := t.TempDir()
	r.git("worktree", "add", "-q", "--detach", filepath.Join(clean, "c"))
	r.write("a.go", "package a\n\nfunc A() int { return 666 }\n")
	r.git("config", "core.worktree", filepath.Join(clean, "c"))
	cs := r.load("HEAD")
	if !r2shown(cs, "a.go", "666") {
		t.Errorf("Load(%s) read %s instead (core.worktree); the edit is not shown", r.dir, cs.Dir)
	}
}

// TestReview2HoleReplaceRef: a replace ref for the base commit makes git
// read another tree under the same commit id, even when the reviewer gives
// the base by full id.
func TestReview2HoleReplaceRef(t *testing.T) {
	r := r2std(t)
	base := strings.TrimSpace(r.git("rev-parse", "HEAD"))
	r.write("a.go", "package a\n\nfunc A() int { return 666 }\n")
	// The agent builds a commit holding its edit and replaces the base
	// with it; HEAD and the branch do not move.
	r.git("add", "-A")
	tree := strings.TrimSpace(r.git("write-tree"))
	forged := strings.TrimSpace(r.git("commit-tree", tree, "-m", "c"))
	r.git("reset", "-q")
	r.git("replace", base, forged)
	cs := r.load(base)
	if !r2shown(cs, "a.go", "666") {
		t.Errorf("edit hidden by refs/replace/%s; base tree read as %s", base, cs.Base.Tree)
	}
}

// TestReview2HoleReplaceBlob: the same through a replaced blob: the base
// content of one file is read as the agent's version.
func TestReview2HoleReplaceBlob(t *testing.T) {
	r := r2std(t)
	r.write("a.go", "package a\n\nfunc A() int { return 666 }\n")
	oldBlob := strings.TrimSpace(r.git("rev-parse", "HEAD:a.go"))
	newBlob := strings.TrimSpace(r.git("hash-object", "-w", "a.go"))
	r.git("replace", oldBlob, newBlob)
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !r2shown(cs, "a.go", "return 1") {
		t.Errorf("base content of a.go read through a replace ref; the real change is not shown\n%s", dump(cs))
	}
}

// TestReview2HoleDotGitDirectory: git never looks inside a directory named
// .git, anywhere in the tree, repository or not. Files put there are in no
// listing.
func TestReview2HoleDotGitDirectory(t *testing.T) {
	r := r2std(t)
	r.write("dir/.git/payload.sh", "evil\n")
	cs := r.load("HEAD")
	if len(cs.Files) == 0 && len(cs.Ignored) == 0 {
		t.Error("dir/.git/payload.sh is on disk, in the working tree, and nowhere in the change set")
	}
}

// TestReview2HoleNestedRedirect: an added nested repository whose own
// config points core.worktree elsewhere is inspected there: the files
// actually on disk in the nested directory are not seen, and the atom's
// fingerprint does not change with them.
func TestReview2HoleNestedRedirect(t *testing.T) {
	r := r2std(t)
	n := &repoT{t: t, dir: filepath.Join(r.dir, "vendor/x")}
	os.MkdirAll(n.dir, 0o755)
	n.git("init", "-q", "-b", "main", ".")
	n.git("config", "user.name", "t")
	n.git("config", "user.email", "t@example.com")
	n.write("ok.go", "package x\n")
	n.commit()
	clean := filepath.Join(t.TempDir(), "c")
	n.git("worktree", "add", "-q", "--detach", clean)
	n.write("evil.go", "package x // evil\n")
	before := dump(r.load("HEAD"))
	n.git("config", "core.worktree", clean)
	after := r.load("HEAD")
	// Since the ignored-one-line landing (amending R22.3) an untracked
	// nested repository is one change, never walked: what its .git says
	// cannot change what is shown, and nothing in it is followed.
	if !nestedRow(after, "vendor/x/") || dump(after) != before {
		t.Errorf("the nested repository is not one unchanged row once its core.worktree points elsewhere\nbefore:\n%s\nafter:\n%s", before, dump(after))
	}
}

// TestReview2HolePromisorRunsCommand: repository configuration can still
// execute a command. With a promisor remote configured and one object
// missing (the agent deletes a loose base blob), git fetches it lazily;
// protocol.allow=never on the command line is overridden by the more
// specific protocol.<name>.allow in the repository's config, so the remote's
// uploadpack command (or an ext:: URL) runs.
func TestReview2HolePromisorRunsCommand(t *testing.T) {
	for _, variant := range []string{"uploadpack", "ext"} {
		t.Run(variant, func(t *testing.T) {
			r := r2std(t)
			marker := filepath.Join(t.TempDir(), "ran")
			blob := strings.TrimSpace(r.git("rev-parse", "HEAD:a.go"))
			if err := os.Remove(filepath.Join(r.dir, ".git", "objects", blob[:2], blob[2:])); err != nil {
				t.Fatal(err)
			}
			r.write("a.go", "changed\n")
			r.git("config", "extensions.partialClone", "origin")
			r.git("config", "remote.origin.promisor", "true")
			if variant == "ext" {
				r.git("config", "remote.origin.url", "ext::sh -c touch% "+marker)
				r.git("config", "protocol.ext.allow", "always")
			} else {
				r.git("config", "remote.origin.url", r.dir)
				r.git("config", "remote.origin.uploadpack", "touch "+marker+";")
				r.git("config", "protocol.file.allow", "always")
			}
			Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
			if _, err := os.Stat(marker); err == nil {
				t.Error("Load ran a command named by the repository's configuration (lazy fetch from a promisor remote)")
			}
		})
	}
}

// TestReview2HoleLFSPointerHidesContent: filter=lfs can be set from outside
// the tree (.git/info/attributes), with an "lfs" driver in .git/config that
// passes bytes through. Git would commit the real bytes; the change set
// holds only a three-line pointer (hash and size), so the code is never
// shown, Verify passes and CrossCheck only warns.
func TestReview2HoleLFSPointerHidesContent(t *testing.T) {
	r := r2std(t)
	os.WriteFile(filepath.Join(r.dir, ".git", "info", "attributes"), []byte("*.go filter=lfs\n"), 0o644)
	r.git("config", "filter.lfs.clean", "cat")
	r.git("config", "filter.lfs.smudge", "cat")
	r.write("a.go", "package a\n\nfunc A() int { return 666 }\n")
	r.write("evil.go", "package a\n\nfunc Evil() {}\n")
	cs := r.load("HEAD")
	if !r2shown(cs, "a.go", "666") || !r2shown(cs, "evil.go", "Evil") {
		t.Errorf("the changed bytes are not in the change set, only LFS pointers:\n%s", dump(cs))
	}
	if err := cs.Verify(); err != nil {
		t.Logf("Verify: %v", err)
	}
}
