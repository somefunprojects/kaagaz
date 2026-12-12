package wsfacts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// Tests use real git as the fixture builder and the oracle; the package
// itself never runs it.

func gitEnv() []string {
	return testgit.Env("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main",
		"-c", "core.autocrlf=false", "-c", "commit.gpgsign=false"}, args...)
	cmd := testgit.Command(dir, full...)
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", msg)
	return git(t, dir, "rev-parse", "HEAD")
}

func newRepo(t *testing.T, extra ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	git(t, dir, append([]string{"init", "-q"}, extra...)...)
	return dir
}

func gather(t *testing.T, dir, base string) *Facts {
	t.Helper()
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatalf("changeset.Load: %v", err)
	}
	return Gather(context.Background(), cs)
}

func noProblems(t *testing.T, f *Facts) {
	t.Helper()
	if len(f.Problems) > 0 {
		t.Errorf("problems: %q", f.Problems)
	}
}

func wantUncommitted(t *testing.T, f *Facts, want ...string) {
	t.Helper()
	if !f.UncommittedKnown {
		t.Fatalf("uncommitted unknown; problems %q", f.Problems)
	}
	if want == nil {
		want = []string{}
	}
	got := f.Uncommitted
	if got == nil {
		got = []string{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("Uncommitted = %q, want %q", got, want)
	}
}

func checkTracked(t *testing.T, f *Facts, path string, want bool) {
	t.Helper()
	got, known := f.Tracked(path)
	if !known || got != want {
		t.Errorf("Tracked(%q) = %v, %v; want %v, true", path, got, known, want)
	}
}

// TestWorkingStates covers an untracked file, a staged new file and an
// unstaged change, with the base at HEAD, in index versions 2, 3 and 4.
func TestWorkingStates(t *testing.T) {
	for _, ver := range []string{"2", "3", "4"} {
		t.Run("v"+ver, func(t *testing.T) {
			dir := newRepo(t)
			write(t, dir, "m.txt", "one\n")
			write(t, dir, "keep.txt", "same\n")
			write(t, dir, "gone.txt", "bye\n")
			base := commitAll(t, dir, "c0")
			write(t, dir, "m.txt", "two\n")       // unstaged modification
			write(t, dir, "s.txt", "staged\n")    // staged, not committed
			write(t, dir, "u.txt", "untracked\n") // untracked
			os.Remove(filepath.Join(dir, "gone.txt"))
			git(t, dir, "add", "s.txt")
			want := []string{"gone.txt", "m.txt", "s.txt", "u.txt"}
			if ver == "3" {
				// Version 3 is only written with extended flags.
				write(t, dir, "ita.txt", "intent\n")
				git(t, dir, "add", "-N", "ita.txt")
				want = []string{"gone.txt", "ita.txt", "m.txt", "s.txt", "u.txt"}
			}
			git(t, dir, "update-index", "--index-version", ver)
			if hdr, _ := os.ReadFile(filepath.Join(dir, ".git", "index")); len(hdr) < 8 || fmt.Sprint(hdr[7]) != ver {
				t.Fatalf("index is not version %s", ver)
			}
			f := gather(t, dir, base)
			noProblems(t, f)
			wantUncommitted(t, f, want...)
			checkTracked(t, f, "s.txt", true)
			checkTracked(t, f, "m.txt", true)
			checkTracked(t, f, "gone.txt", true)
			checkTracked(t, f, "u.txt", false)
			if f.Branch != "main" || f.Head != base || f.Detached {
				t.Errorf("branch %q head %q detached %v", f.Branch, f.Head, f.Detached)
			}
			if !f.NoUpstream || !f.UpstreamKnown || f.Ahead != 0 {
				t.Errorf("NoUpstream %v UpstreamKnown %v Ahead %d", f.NoUpstream, f.UpstreamKnown, f.Ahead)
			}
		})
	}
}

// TestModeAndSymlink: a mode-only change and a symlink retarget are
// uncommitted; an unchanged symlink is not.
func TestModeAndSymlink(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "run.sh", "echo\n")
	os.Symlink("run.sh", filepath.Join(dir, "link"))
	os.Symlink("run.sh", filepath.Join(dir, "same"))
	base := commitAll(t, dir, "c0")
	os.Chmod(filepath.Join(dir, "run.sh"), 0o755)
	os.Remove(filepath.Join(dir, "link"))
	os.Symlink("other", filepath.Join(dir, "link"))
	f := gather(t, dir, base)
	noProblems(t, f)
	wantUncommitted(t, f, "link", "run.sh")
}

// TestTrackedMatchesLsFiles compares Tracked with git ls-files over a few
// hundred files in nested directories, for every index version, and with
// intent-to-add and skip-worktree entries.
func TestTrackedMatchesLsFiles(t *testing.T) {
	for _, ver := range []string{"2", "3", "4"} {
		t.Run("v"+ver, func(t *testing.T) {
			dir := newRepo(t)
			var all []string
			for i := range 300 {
				p := fmt.Sprintf("d%d/e%d/f%03d.txt", i%7, i%5, i)
				if i%11 == 0 {
					p = fmt.Sprintf("top%03d", i)
				}
				all = append(all, p)
				write(t, dir, p, fmt.Sprint(i))
			}
			base := commitAll(t, dir, "c0")
			for i := range 40 {
				p := fmt.Sprintf("new/n%02d.txt", i)
				all = append(all, p)
				write(t, dir, p, "n")
			}
			git(t, dir, "add", "new/n0*.txt")
			if ver != "2" {
				git(t, dir, "add", "-N", "new/n10.txt")
				git(t, dir, "update-index", "--skip-worktree", "d1/e1/f001.txt")
			}
			git(t, dir, "update-index", "--index-version", ver)
			tracked := map[string]bool{}
			for _, p := range strings.Split(git(t, dir, "ls-files"), "\n") {
				tracked[p] = true
			}
			if ver == "2" && len(tracked) < 300 {
				t.Fatalf("ls-files gave %d paths", len(tracked))
			}
			f := gather(t, dir, base)
			if !f.IndexKnown {
				t.Fatalf("index unknown: %q", f.Problems)
			}
			for _, p := range all {
				checkTracked(t, f, p, tracked[p])
			}
			checkTracked(t, f, "d1", false)
		})
	}
}

// TestUpstreamAhead: one commit after a push to a bare remote is ahead by
// one.
func TestUpstreamAhead(t *testing.T) {
	dir := newRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t, dir, "init", "-q", "--bare", remote)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "main")
	write(t, dir, "a.txt", "b\n")
	c1 := commitAll(t, dir, "c1")
	f := gather(t, dir, c0)
	noProblems(t, f)
	if f.Upstream != "origin/main" || f.UpstreamID != c0 || !f.UpstreamKnown || f.Ahead != 1 || f.AheadAtLeast || f.NoUpstream {
		t.Errorf("upstream %q id %q known %v ahead %d atLeast %v none %v", f.Upstream, f.UpstreamID, f.UpstreamKnown, f.Ahead, f.AheadAtLeast, f.NoUpstream)
	}
	if f.Head != c1 {
		t.Errorf("Head = %s, want %s", f.Head, c1)
	}
	// Pushed: nothing ahead. A merge from a side branch counts both sides.
	git(t, dir, "push", "-q")
	git(t, dir, "checkout", "-q", "-b", "side", c1)
	write(t, dir, "side.txt", "s\n")
	commitAll(t, dir, "side")
	git(t, dir, "checkout", "-q", "main")
	write(t, dir, "m.txt", "m\n")
	commitAll(t, dir, "main2")
	git(t, dir, "merge", "-q", "--no-edit", "side")
	f = gather(t, dir, c1)
	noProblems(t, f)
	if f.Ahead != 3 || !f.UpstreamKnown {
		t.Errorf("after merge: ahead %d known %v, want 3", f.Ahead, f.UpstreamKnown)
	}
	// A configured upstream whose ref is missing is a problem, not a count.
	git(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
	f = gather(t, dir, c1)
	if f.UpstreamKnown || f.UpstreamID != "" || f.Upstream != "origin/main" || len(f.Problems) == 0 {
		t.Errorf("missing upstream ref: known %v id %q problems %q", f.UpstreamKnown, f.UpstreamID, f.Problems)
	}
}

// TestNoUpstream counts the commits since the base; a detached HEAD has no
// branch and no upstream.
func TestNoUpstream(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	write(t, dir, "a.txt", "c\n")
	c2 := commitAll(t, dir, "c2")
	f := gather(t, dir, c0)
	noProblems(t, f)
	if !f.NoUpstream || !f.UpstreamKnown || f.Ahead != 2 || f.Upstream != "" {
		t.Errorf("none %v known %v ahead %d upstream %q", f.NoUpstream, f.UpstreamKnown, f.Ahead, f.Upstream)
	}
	wantUncommitted(t, f)

	git(t, dir, "checkout", "-q", "--detach")
	f = gather(t, dir, c0)
	noProblems(t, f)
	if f.Branch != "" || !f.Detached || f.Head != c2 || !f.NoUpstream || f.Ahead != 2 {
		t.Errorf("detached: branch %q detached %v head %q none %v ahead %d", f.Branch, f.Detached, f.Head, f.NoUpstream, f.Ahead)
	}

	// A base HEAD does not descend from: not counted, said so.
	git(t, dir, "checkout", "-q", "--orphan", "other")
	write(t, dir, "o.txt", "o\n")
	commitAll(t, dir, "orphan")
	f = gather(t, dir, c0)
	if f.UpstreamKnown || len(f.Problems) == 0 {
		t.Errorf("unrelated base: known %v problems %q", f.UpstreamKnown, f.Problems)
	}
}

// TestBaseBeforeHead: the agent committed some work, left other work
// uncommitted and reverted a committed file in the working tree only. The
// revert equals the base, so it is not in the change set; it must still be
// uncommitted.
func TestBaseBeforeHead(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a0\n")
	write(t, dir, "b.txt", "b0\n")
	write(t, dir, "dir/x.txt", "x0\n")
	write(t, dir, "dir/y.txt", "y0\n")
	base := commitAll(t, dir, "base")
	write(t, dir, "a.txt", "a1\n")
	write(t, dir, "c.txt", "c1\n")
	write(t, dir, "dir/x.txt", "x1\n")
	os.Remove(filepath.Join(dir, "dir/y.txt"))
	commitAll(t, dir, "agent work")
	write(t, dir, "b.txt", "b1\n")     // uncommitted
	write(t, dir, "a.txt", "a0\n")     // reverted in the working tree only
	write(t, dir, "dir/y.txt", "y0\n") // restored in the working tree only
	f := gather(t, dir, base)
	noProblems(t, f)
	// c.txt and dir/x.txt are committed as they are on disk.
	wantUncommitted(t, f, "a.txt", "b.txt", "dir/y.txt")
	if f.Ahead != 1 || !f.NoUpstream {
		t.Errorf("ahead %d none %v", f.Ahead, f.NoUpstream)
	}
}

// TestGarbledIndex: a damaged index leaves the index unknown, with a
// problem; the rest is still read.
func TestGarbledIndex(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "b.txt", "b\n")
	base := commitAll(t, dir, "c0")
	ip := filepath.Join(dir, ".git", "index")
	data, err := os.ReadFile(ip)
	if err != nil {
		t.Fatal(err)
	}
	for name, garble := range map[string]func([]byte) []byte{
		"flipped byte": func(d []byte) []byte { d[70] ^= 0x55; return d },
		"truncated":    func(d []byte) []byte { return d[:len(d)/2] },
		"version 9":    func(d []byte) []byte { d[7] = 9; return d },
		"huge count":   func(d []byte) []byte { d[8] = 0x7f; return d },
		"not an index": func(d []byte) []byte { return []byte("hello\n") },
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(ip, garble(slices.Clone(data)), 0o644); err != nil {
				t.Fatal(err)
			}
			f := gather(t, dir, base)
			if f.IndexKnown || len(f.Problems) == 0 {
				t.Errorf("IndexKnown %v problems %q", f.IndexKnown, f.Problems)
			}
			if _, known := f.Tracked("a.txt"); known {
				t.Error("Tracked known with a garbled index")
			}
			if f.Head != base || !f.UncommittedKnown {
				t.Errorf("head %q uncommitted known %v", f.Head, f.UncommittedKnown)
			}
		})
	}
	// Checksum zeroed (index.skipHash) is accepted.
	d := slices.Clone(data)
	clear(d[len(d)-20:])
	os.WriteFile(ip, d, 0o644)
	if f := gather(t, dir, base); !f.IndexKnown {
		t.Errorf("zero checksum refused: %q", f.Problems)
	}
	// A missing index (fresh repository) is known and empty.
	os.Remove(ip)
	f := gather(t, dir, base)
	checkTracked(t, f, "a.txt", false)
}

// TestSparseIndex: sparse-directory entries track everything under them,
// and files left out of the checkout are not uncommitted.
func TestSparseIndex(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "in/a.txt", "a\n")
	write(t, dir, "out/deep/b.txt", "b\n")
	write(t, dir, "top.txt", "t\n")
	base := commitAll(t, dir, "c0")
	git(t, dir, "sparse-checkout", "set", "--cone", "--sparse-index", "in")
	data, _ := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if !strings.Contains(string(data), "out/\x00") {
		t.Skip("git did not write a sparse index")
	}
	write(t, dir, "in/a.txt", "changed\n")
	f := gather(t, dir, base)
	if !f.IndexKnown {
		t.Fatalf("index unknown: %q", f.Problems)
	}
	checkTracked(t, f, "out/deep/b.txt", true)
	checkTracked(t, f, "in/a.txt", true)
	checkTracked(t, f, "outside.txt", false)
	wantUncommitted(t, f, "in/a.txt")
}

// TestSplitIndex: a split index is not read, and says so.
func TestSplitIndex(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	base := commitAll(t, dir, "c0")
	git(t, dir, "update-index", "--split-index")
	f := gather(t, dir, base)
	if f.IndexKnown || len(f.Problems) != 1 || !strings.Contains(f.Problems[0], "split index") {
		t.Errorf("IndexKnown %v problems %q", f.IndexKnown, f.Problems)
	}
}

// TestLinkedWorktree reads a linked worktree: its own HEAD and index, the
// shared refs and config.
func TestLinkedWorktree(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	base := commitAll(t, dir, "c0")
	wt := filepath.Join(filepath.Dir(dir), filepath.Base(dir)+"-wt")
	t.Cleanup(func() { os.RemoveAll(wt) })
	git(t, dir, "worktree", "add", "-q", "-b", "feature", wt)
	write(t, wt, "a.txt", "changed\n")
	write(t, wt, "new.txt", "new\n")
	write(t, wt, "staged.txt", "s\n")
	git(t, wt, "add", "staged.txt")
	f := gather(t, wt, base)
	noProblems(t, f)
	if f.Branch != "feature" || f.Head != base || !f.NoUpstream {
		t.Errorf("branch %q head %q none %v", f.Branch, f.Head, f.NoUpstream)
	}
	wantUncommitted(t, f, "a.txt", "new.txt", "staged.txt")
	checkTracked(t, f, "staged.txt", true)
	checkTracked(t, f, "new.txt", false)
}

// TestSHA256 reads a SHA-256 repository.
func TestSHA256(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	if err := testgit.Command("", "init", "-q", "--object-format=sha256", t.TempDir()).Run(); err != nil {
		t.Skip("git without SHA-256 support")
	}
	dir := newRepo(t, "--object-format=sha256")
	write(t, dir, "a.txt", "a\n")
	base := commitAll(t, dir, "c0")
	if len(base) != 64 {
		t.Fatalf("not a sha256 id: %s", base)
	}
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	write(t, dir, "u.txt", "u\n")
	git(t, dir, "update-index", "--index-version", "4")
	f := gather(t, dir, base)
	noProblems(t, f)
	wantUncommitted(t, f, "u.txt")
	checkTracked(t, f, "a.txt", true)
	if f.Ahead != 1 {
		t.Errorf("ahead %d", f.Ahead)
	}
}

// TestUnborn: a repository without commits; every file is uncommitted.
func TestUnborn(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "b.txt", "b\n")
	git(t, dir, "add", "a.txt")
	f := gather(t, dir, "HEAD")
	noProblems(t, f)
	if f.Branch != "main" || f.Head != "" || !f.UpstreamKnown || f.Ahead != 0 {
		t.Errorf("branch %q head %q known %v ahead %d", f.Branch, f.Head, f.UpstreamKnown, f.Ahead)
	}
	wantUncommitted(t, f, "a.txt", "b.txt")
	checkTracked(t, f, "a.txt", true)
	checkTracked(t, f, "b.txt", false)
}

// TestConfig: includes are reported, quoting and subsections parsed, and
// a local branch as upstream (remote ".") is counted.
func TestConfig(t *testing.T) {
	c := config{}
	inc := parseConfig("[core]\n\tbare = false\n[branch \"we\\\"ird\"]\n remote = \"origin\" # c\n merge = refs/heads/x ; c\n[include]\n path = x\n", c)
	if !inc || c.get("branch.we\"ird.remote") != "origin" || c.get("branch.we\"ird.merge") != "refs/heads/x" || c.get("core.bare") != "false" {
		t.Errorf("parseConfig: %v %q", inc, c)
	}

	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	git(t, dir, "branch", "base")
	git(t, dir, "branch", "--set-upstream-to=base")
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	write(t, dir, "a.txt", "c\n")
	commitAll(t, dir, "c2")
	// A local upstream (remote ".") is not a pushed copy: no upstream, one
	// Problem naming it, the count since the base.
	f := gather(t, dir, c0)
	if len(f.Problems) != 1 || !strings.Contains(f.Problems[0], "local branch refs/heads/base") {
		t.Errorf("local upstream not reported: %q", f.Problems)
	}
	if f.Upstream != "base" || f.UpstreamID != "" || !f.UpstreamKnown || f.Ahead != 2 || !f.NoUpstream {
		t.Errorf("upstream %q id %q known %v ahead %d none %v", f.Upstream, f.UpstreamID, f.UpstreamKnown, f.Ahead, f.NoUpstream)
	}
	git(t, dir, "config", "include.path", "elsewhere")
	if f := gather(t, dir, c0); len(f.Problems) != 2 || !strings.Contains(f.Problems[0], "includes") {
		t.Errorf("include not reported: %q", f.Problems)
	}
}

// TestAheadBound: past MaxCommits the count is a lower bound, flagged.
func TestAheadBound(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "0")
	c0 := commitAll(t, dir, "c0")
	for i := 1; i <= 12; i++ {
		git(t, dir, "commit", "-q", "--allow-empty", "-m", fmt.Sprint(i))
	}
	old := MaxCommits
	MaxCommits = 5
	defer func() { MaxCommits = old }()
	f := gather(t, dir, c0)
	if !f.AheadAtLeast || !f.UpstreamKnown || f.Ahead < 3 {
		t.Errorf("atLeast %v known %v ahead %d", f.AheadAtLeast, f.UpstreamKnown, f.Ahead)
	}
}

// TestNil: a nil Facts is "not gathered", and Gather of nothing says so.
func TestNil(t *testing.T) {
	var f *Facts
	if tr, known := f.Tracked("a"); tr || known {
		t.Error("nil Tracked")
	}
	if u, known := f.IsUncommitted("a"); u || known {
		t.Error("nil IsUncommitted")
	}
	if g := Gather(context.Background(), nil); len(g.Problems) != 1 || g.IndexKnown || g.UncommittedKnown {
		t.Errorf("Gather(nil) = %+v", g)
	}
}

// TestQuotedProblems: repository text with control characters is quoted.
func TestQuotedProblems(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	base := commitAll(t, dir, "c0")
	git(t, dir, "config", "branch.main.remote", "origin")
	git(t, dir, "config", "branch.main.merge", "refs/tags/\x1b[31mred")
	f := gather(t, dir, base)
	if len(f.Problems) == 0 {
		t.Fatal("no problem for a tag upstream")
	}
	for _, p := range f.Problems {
		if strings.ContainsRune(p, 0x1b) {
			t.Errorf("raw escape in %q", p)
		}
	}
}

func TestVarint(t *testing.T) {
	// git's encode_varint: 0 → 00, 127 → 7f, 128 → 80 00, 16511 → ff 7f.
	for _, c := range []struct {
		in   []byte
		want uint64
	}{{[]byte{0}, 0}, {[]byte{0x7f}, 127}, {[]byte{0x80, 0}, 128}, {[]byte{0xff, 0x7f}, 16511}, {[]byte{0x81, 0}, 256}} {
		if got, n, ok := varint(c.in); !ok || n != len(c.in) || got != c.want {
			t.Errorf("varint(%x) = %d, %d, %v; want %d", c.in, got, n, ok, c.want)
		}
	}
	if _, _, ok := varint([]byte{0x80}); ok {
		t.Error("truncated varint accepted")
	}
}
