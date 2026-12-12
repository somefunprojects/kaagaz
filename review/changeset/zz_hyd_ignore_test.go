package changeset

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func runGitCheck(t *testing.T, env ignEnv, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := testgit.Command("", args...)
	cmd.Dir = dir
	cmd.Env = env.git
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	}
	t.Fatalf("git %v: %v\n%s", args, err, out)
	return "", -1
}

// compareWithGit compares NewIgnoreRules against `git ls-files -o -i --exclude-standard`
// and `git ls-files -o --exclude-standard` in dir.
func compareWithGit(t *testing.T, env ignEnv, dir string, repo IgnoreRepo) {
	t.Helper()
	git := env.gitIgnored(t, dir)
	got := rulesWalk(t, dir, NewIgnoreRules(nil, repo))
	if bad := diffVerdicts(git, got); len(bad) > 0 {
		t.Fatalf("disagreement with git:\n%s", strings.Join(bad, "\n"))
	}
}

func TestZZHydConfigQuotingAndWhitespace(t *testing.T) {
	needGit(t)

	cases := []struct {
		name   string
		config string
		file   string
	}{
		{
			name:   "empty_quote_prefix_keeps_space",
			config: "[core]\n\texcludesFile = \"\" ignore\n",
			file:   " ignore",
		},
		{
			name:   "unquoted_tab_preserved",
			config: "[core]\n\texcludesFile = a\tb\n",
			file:   "a\tb",
		},
		{
			name:   "continuation_leading_spaces",
			config: "[core]\n\texcludesFile = a\\\n    b\n",
			file:   "a    b",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := hermetic(t)
			dir := env.newIgnRepo(t)
			exPath := filepath.Join(dir, tc.file)
			if err := os.WriteFile(exPath, []byte("*.hit\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "x.hit"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(env.home, ".gitconfig"), []byte(tc.config), 0o644); err != nil {
				t.Fatal(err)
			}
			out, code := runGitCheck(t, env, dir, "config", "--get", "core.excludesFile")
			t.Logf("git config --get core.excludesFile (code=%d): %q", code, strings.TrimSuffix(out, "\n"))
			compareWithGit(t, env, dir, ignRepo(dir))
		})
	}
}

func TestZZHydConfigEmptyExcludesFileDisablesDefault(t *testing.T) {
	needGit(t)
	env := hermetic(t)
	dir := env.newIgnRepo(t)

	if err := os.MkdirAll(filepath.Join(env.xdg, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.xdg, "git", "ignore"), []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, ".gitconfig"), []byte("[core]\n\texcludesFile =\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.tmp"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	compareWithGit(t, env, dir, ignRepo(dir))
}

func TestZZHydPatternsAndClasses(t *testing.T) {
	needGit(t)
	env := hermetic(t)
	dir := env.newIgnRepo(t)

	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n\trepositoryformatversion = 0\n\tignorecase = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gitignore := strings.Join([]string{
		"a/***/b",
		"d/**/",
		"space\\   ",
		"cls-[A]",
		"negcls-[!A]",
		"range-[A-Z]",
		"posix-[[:upper:]]",
		"rbrack-[]a]",
		"negrbrack-[!]]",
		"esc-\\A",
		"trail\\",
		"double//slash",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(gitignore), 0o644); err != nil {
		t.Fatal(err)
	}

	files := []string{
		"a/b",
		"a/x/b",
		"a/x/y/b",
		"d/f.txt",
		"d/sub/f.txt",
		"space ",
		"cls-a",
		"cls-A",
		"negcls-a",
		"negcls-A",
		"negcls-b",
		"range-a",
		"range-A",
		"posix-a",
		"posix-A",
		"rbrack-]",
		"rbrack-a",
		"negrbrack-]",
		"negrbrack-a",
		"esc-a",
		"esc-A",
		"trail\\",
		"double/slash",
	}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	compareWithGit(t, env, dir, ignRepo(dir))
}

func TestZZHydIncludePathAndSubsections(t *testing.T) {
	needGit(t)
	env := hermetic(t)
	dir := env.newIgnRepo(t)

	if err := os.MkdirAll(filepath.Join(env.home, "inc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, "inc", "ex1"), []byte("*.one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, "inc", "ex2"), []byte("*.two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, "inc", "sub.cfg"), []byte("[CORE]\n\tEXCLUDESFILE = ~/inc/ex2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitconfig := strings.Join([]string{
		"[Core]",
		"\texcludesFile = ~/inc/ex1",
		"[remote \"Origin.Main\"]",
		"\turl = https://example.com/a\\\"b",
		"[INCLUDE]",
		"\tPATH = inc/sub.cfg",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(env.home, ".gitconfig"), []byte(gitconfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.one"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.two"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}

	compareWithGit(t, env, dir, ignRepo(dir))
}

func TestZZHydNegationPrecedenceAcrossSources(t *testing.T) {
	needGit(t)
	env := hermetic(t)
	dir := env.newIgnRepo(t)

	if err := os.WriteFile(filepath.Join(env.home, "global-ign"), []byte("*.log\n!keep-global.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, ".gitconfig"), []byte("[core]\n\texcludesFile = ~/global-ign\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("!a.log\nb.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("!b.log\nc.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", ".gitignore"), []byte("!c.log\n!a.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, f := range []string{"a.log", "b.log", "c.log", "d.log", "keep-global.log", "sub/a.log", "sub/b.log", "sub/c.log", "sub/d.log"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(f)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	compareWithGit(t, env, dir, ignRepo(dir))
}

// TestZZHydConfineUsesAboveGitignore: Load with Confine=true in a subdirectory
// that has no .gitignore of its own (and no info/exclude or excludesFile) must
// still label files ignored by a parent .gitignore.
func TestZZHydConfineUsesAboveGitignore(t *testing.T) {
	needGit(t)
	env := hermetic(t)
	dir := env.newIgnRepo(t)

	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "keep.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run(t, dir, "-c", "user.name=t", "-c", "user.email=t@e", "add", ".gitignore", "sub/keep.txt")
	env.run(t, dir, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-q", "-m", "init")

	if err := os.WriteFile(filepath.Join(sub, "app.log"), []byte("log\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cs, err := Load(context.Background(), sub, "HEAD", "", Options{Git: testGit, Confine: true})
	if err != nil {
		t.Fatal(err)
	}
	// R104: an ignored path is named in cs.Ignored, not a row (edited by
	// the ignored-one-line builder).
	if st := statusOf(cs, "app.log"); st != Ignored {
		t.Fatalf("app.log status = %v, want Ignored (named in cs.Ignored)", st)
	}
}
