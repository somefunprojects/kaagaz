package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// Reviewer tests (ignore-rules-complete): git's verdict from
// git ls-files is the oracle; checkCase (ignoresrc_test.go) compares both
// of ours with it and asserts the stated git verdict first.

// A trailing "**" glued to other text ("d/a**") is an ordinary "*" in
// git's wildmatch: it does not match across "/". Only "**" preceded by "/"
// or at the start matches everything below.
func TestZZRevGluedTrailingStarStar(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	checkCase(t, e, map[string]string{
		".gitignore": "d/a**\n!d/ab/\n",
		"d/ab/c":     "", "d/ax": "",
	}, nil, map[string]bool{"d/ab/c": false, "d/ax": true})
}

// Config syntax git accepts around core.excludesFile; each config puts
// "*.tmp" in force (or not) for x.tmp.
func TestZZRevConfigForms(t *testing.T) {
	needGit(t)
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{"include chain with relative paths", map[string]string{
			"~/.gitconfig": "[include]\n\tpath = inc/one\n", "~/inc/one": "[include]\n\tpath = two\n",
			"~/inc/two": "[core]\n\texcludesFile = ~/ex\n"}, true},
		{"subsection is not core", map[string]string{"~/.gitconfig": "[core \"x\"]\n\texcludesFile = ~/ex\n"}, false},
		{"legacy dotted subsection is not core", map[string]string{"~/.gitconfig": "[core.x]\n\texcludesFile = ~/ex\n"}, false},
		{"upper case section and key", map[string]string{"~/.gitconfig": "[CORE]\n\tEXCLUDESFILE = ~/ex\n"}, true},
		{"CRLF", map[string]string{"~/.gitconfig": "[core]\r\n\texcludesFile = ~/ex\r\n"}, true},
		{"inline ; comment", map[string]string{"~/.gitconfig": "[core]\n\texcludesFile = ~/ex ; c\n"}, true},
		{"inline # comment", map[string]string{"~/.gitconfig": "[core]\n\texcludesFile = ~/ex# c\n"}, true},
		{"key on the header line", map[string]string{"~/.gitconfig": "[core] excludesFile = ~/ex\n"}, true},
		{"continuation", map[string]string{"~/.gitconfig": "[core]\n\texcludesFile = ~/e\\\nx\n"}, true},
		{"quoted with escapes", map[string]string{"~/.gitconfig": "[core]\n\texcludesFile = \"~/e x\\\"q\"\n",
			"~/e x\"q": "*.tmp\n"}, true},
		{"include in a subsection is not an include", map[string]string{
			"~/.gitconfig": "[include \"x\"]\n\tpath = inc\n", "~/inc": "[core]\n\texcludesFile = ~/ex\n"}, false},
		{"later file wins: repo config clears it", map[string]string{
			"~/.gitconfig": "[core]\n\texcludesFile = ~/ex\n", ".git/config": "[core]\n\texcludesFile = /nonexistent-zz\n"}, false},
		{"include order: value after the include wins", map[string]string{
			"~/.gitconfig": "[include]\n\tpath = inc\n[core]\n\texcludesFile = /nonexistent-zz\n", "~/inc": "[core]\n\texcludesFile = ~/ex\n"}, false},
		{"include order: included value after wins", map[string]string{
			"~/.gitconfig": "[core]\n\texcludesFile = /nonexistent-zz\n[include]\n\tpath = inc\n", "~/inc": "[core]\n\texcludesFile = ~/ex\n"}, true},
		{"repo config include relative to .git", map[string]string{
			".git/config": "[include]\n\tpath = shared\n", ".git/shared": "[core]\n\texcludesFile = ~/ex\n"}, true},
		{"xdg config and ~/.gitconfig: ~/.gitconfig wins", map[string]string{
			"xdg/git/config": "[core]\n\texcludesFile = ~/ex\n", "~/.gitconfig": "[core]\n\texcludesFile = /nonexistent-zz\n"}, false},
		{"empty value disables the default", map[string]string{
			"~/.gitconfig": "[core]\n\texcludesFile =\n", "xdg/git/ignore": "*.tmp\n"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := hermetic(t)
			files := map[string]string{"x.tmp": "", "y": ""}
			if _, ok := c.files["~/e x\"q"]; !ok {
				files["~/ex"] = "*.tmp\n"
			}
			for k, v := range c.files {
				files[k] = v
			}
			// .git/config is replaced whole: keep what git init wrote.
			if v, ok := files[".git/config"]; ok {
				delete(files, ".git/config")
				dir := e.newIgnRepo(t)
				old, _ := os.ReadFile(filepath.Join(dir, ".git", "config"))
				os.WriteFile(filepath.Join(dir, ".git", "config"), append(old, v...), 0o644)
				checkCaseIn(t, e, dir, files, map[string]bool{"x.tmp": c.want, "y": false})
				return
			}
			checkCase(t, e, files, nil, map[string]bool{"x.tmp": c.want, "y": false})
		})
	}
}

// checkCaseIn is checkCase on an existing repository.
func checkCaseIn(t *testing.T, e ignEnv, dir string, files map[string]string, want map[string]bool) {
	t.Helper()
	for p, data := range files {
		var abs string
		switch {
		case strings.HasPrefix(p, "~/"):
			abs = filepath.Join(e.home, p[2:])
		case strings.HasPrefix(p, "xdg/"):
			abs = filepath.Join(e.xdg, p[4:])
		default:
			abs = filepath.Join(dir, filepath.FromSlash(p))
		}
		os.MkdirAll(filepath.Dir(abs), 0o755)
		if err := os.WriteFile(abs, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := e.gitIgnored(t, dir)
	for p, w := range want {
		if g, ok := git[nfcKey(p)]; !ok || g != w {
			t.Fatalf("test is wrong: git says %q ignored=%v (seen %v), want %v", p, g, ok, w)
		}
	}
	if bad := diffVerdicts(git, rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir)))); len(bad) > 0 {
		t.Errorf("search walk differs from git:\n  %s", strings.Join(bad, "\n  "))
	}
	if bad := diffVerdicts(git, labelsOf(t, dir)); len(bad) > 0 {
		t.Errorf("review labels differ from git:\n  %s", strings.Join(bad, "\n  "))
	}
}

// Patterns: forms the random oracle does not generate.
func TestZZRevPatternForms(t *testing.T) {
	needGit(t)
	cases := []struct {
		name string
		gi   string
		want map[string]bool
	}{
		{"dir/** keeps the dir: a negation re-includes", "a/**\n!a/keep\n", map[string]bool{"a/keep": false, "a/x": true}},
		{"**/name/ at any depth", "**/bld/\n", map[string]bool{"bld/x": true, "p/q/bld/x": true, "p/bld": false}},
		{"a/**/ only dirs below", "a/**/\n", map[string]bool{"a/f": false, "a/d/f": true}},
		{"no re-include under an excluded dir", "a/\n!a/b/c\n", map[string]bool{"a/b/c": true}},
		{"* !*/ !*.go", "*\n!*/\n!*.go\n", map[string]bool{"x/y.go": false, "x/y.c": true, "z.go": false}},
		{"trailing lone backslash", "q\\\n", map[string]bool{"q": false}},
		{"escaped trailing spaces", "s\\ \\ \n", map[string]bool{"s  ": true}},
		{"leading escaped space", "\\ lead\n", map[string]bool{" lead": true}},
		{"class with trailing dash", "[a-]x\n", map[string]bool{"-x": true, "ax": true, "bx": false}},
		{"mid ** glued", "a**b/c\n", map[string]bool{"axb/c": true, "ax/yb/c": false}},
		{"escaped slash", "m\\/n\n", map[string]bool{"m/n": true}},
		{"tab is not trimmed", "t\t\n", map[string]bool{"t\t": true, "t": false}},
		{"/** alone", "/**\n!keep\n", map[string]bool{"keep": false, "d/keep": true, "o": true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := hermetic(t)
			files := map[string]string{".gitignore": c.gi}
			for p := range c.want {
				files[p] = ""
			}
			checkCase(t, e, files, nil, c.want)
		})
	}
}

// A symlinked .gitignore inside the tree is not followed by git; a
// symlinked info/exclude and excludesFile are.
func TestZZRevSymlinkedSources(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	os.WriteFile(filepath.Join(dir, "real-gi"), []byte("a\n"), 0o644)
	os.Symlink("real-gi", filepath.Join(dir, ".gitignore"))
	os.WriteFile(filepath.Join(e.home, "real-ex"), []byte("b\n"), 0o644)
	os.Symlink(filepath.Join(e.home, "real-ex"), filepath.Join(e.home, "ex"))
	os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[core]\n\texcludesFile = ~/ex\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "real-info"), []byte("c\n"), 0o644)
	os.Remove(filepath.Join(dir, ".git", "info", "exclude"))
	os.Symlink(filepath.Join(dir, "real-info"), filepath.Join(dir, ".git", "info", "exclude"))
	for _, p := range []string{"a", "b", "c"} {
		os.WriteFile(filepath.Join(dir, p), nil, 0o644)
	}
	git := gitIgnoredStdout(t, e, dir)
	if git["a"] || !git["b"] || !git["c"] {
		t.Fatalf("test is wrong: git %v", git)
	}
	if bad := diffVerdicts(git, rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir)))); len(bad) > 0 {
		t.Errorf("search walk differs from git:\n  %s", strings.Join(bad, "\n  "))
	}
	if bad := diffVerdicts(git, labelsOf(t, dir)); len(bad) > 0 {
		t.Errorf("review labels differ from git:\n  %s", strings.Join(bad, "\n  "))
	}
}

// gitIgnoredStdout is gitIgnored reading stdout only: git's warnings on
// stderr would otherwise be read as paths.
func gitIgnoredStdout(t *testing.T, e ignEnv, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, ign := range []bool{true, false} {
		args := []string{"ls-files", "-z", "-o", "--exclude-standard"}
		if ign {
			args = append(args, "-i")
		}
		cmd := testgit.Command("", args...)
		cmd.Dir, cmd.Env = dir, e.git
		b, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		for _, p := range strings.Split(string(b), "\x00") {
			if p != "" {
				out[nfcKey(p)] = ign
			}
		}
	}
	return out
}

// The walked tree is a submodule: .git is a file pointing into the outer
// repository's .git/modules; its info/exclude and config live there.
func TestZZRevSubmoduleRoot(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	outer := e.newIgnRepo(t)
	sub := filepath.Join(outer, "sub")
	os.MkdirAll(sub, 0o755)
	os.MkdirAll(filepath.Join(outer, ".git", "modules"), 0o755)
	e.run(t, outer, "init", "-q", "-b", "main", "--separate-git-dir", filepath.Join(outer, ".git", "modules", "sub"), sub)
	gd := filepath.Join(outer, ".git", "modules", "sub")
	os.WriteFile(filepath.Join(gd, "info", "exclude"), []byte("ex1\n"), 0o644)
	e.run(t, sub, "config", "core.excludesFile", "rel-ex")
	os.WriteFile(filepath.Join(sub, "rel-ex"), []byte("ex2\n"), 0o644)
	for _, p := range []string{"ex1", "ex2", "keep"} {
		os.WriteFile(filepath.Join(sub, p), nil, 0o644)
	}
	git := e.gitIgnored(t, sub)
	if !git["ex1"] || !git["ex2"] || git["keep"] {
		t.Fatalf("test is wrong: git %v", git)
	}
	if bad := diffVerdicts(git, labelsOf(t, sub)); len(bad) > 0 {
		t.Errorf("review labels differ from git:\n  %s", strings.Join(bad, "\n  "))
	}
	repo := IgnoreRepo{Top: sub, GitDir: gd, CommonDir: gd}
	if bad := diffVerdicts(git, rulesWalk(t, sub, NewIgnoreRules(nil, repo))); len(bad) > 0 {
		t.Errorf("search walk differs from git:\n  %s", strings.Join(bad, "\n  "))
	}
}

// A source that cannot be read is skipped "with a note" (promise 3). The
// review's place for such a note is ChangeSet.Warnings: a reviewer reading
// the review must learn that the ignored label was computed without
// info/exclude.
func TestZZRevUnreadableSourceReachesReview(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	info := filepath.Join(dir, ".git", "info", "exclude")
	os.Remove(info)
	os.Mkdir(info, 0o755) // a directory: not readable as a file
	os.WriteFile(filepath.Join(dir, "x"), nil, 0o644)
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		// git's own refusal is the one plain line the person reads (R104)
		if strings.Contains(err.Error(), "exclude") {
			return
		}
		t.Fatal(err)
	}
	for _, w := range cs.Warnings {
		if strings.Contains(w, "exclude") {
			return
		}
	}
	t.Errorf("info/exclude is a directory; the review says nothing about it: Warnings %q", cs.Warnings)
}

// HOME is a regular file: nothing under it exists, the editor still opens.
func TestZZRevHomeIsAFile(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	h := filepath.Join(t.TempDir(), "homefile")
	os.WriteFile(h, []byte("x"), 0o644)
	t.Setenv("HOME", h)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("a\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a"), nil, 0o644)
	r := NewIgnoreRules(nil, ignRepo(dir))
	if n := r.Notes(); len(n) != 0 {
		t.Errorf("HOME a file: notes %q (git is silent: the files are missing)", n)
	}
	if got := rulesWalk(t, dir, r); !got["a"] {
		t.Errorf("a not ignored: %v", got)
	}
}
