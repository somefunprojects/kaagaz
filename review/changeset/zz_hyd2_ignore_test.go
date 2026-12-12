package changeset

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestZZHyd2DoubleStarEscapesAndNegations(t *testing.T) {
	needGit(t)

	cases := []struct {
		name      string
		gitignore string
		files     []string
	}{
		{
			name: "glued_and_whole_element_forms",
			gitignore: strings.Join([]string{
				"a**",
				"**b",
				"a**b",
				"d/x**",
				"d/**y",
				"d/x**y",
				"sub/a**/f",
				"sub/**b/f",
				"sub/a**b/f",
			}, "\n") + "\n",
			files: []string{
				"a-file", "ax-file", "a/z", "ax/z",
				"b-file", "xb", "z/b", "z/xb",
				"ab", "axb", "a/b", "a/x/b",
				"d/x-file", "d/x1-file", "d/x1/z",
				"d/y", "d/1y", "d/1/y",
				"d/xy", "d/x1y", "d/x/y",
				"sub/a/f", "sub/a1/f", "sub/a/1/f",
				"sub/b/f", "sub/1b/f", "sub/1/b/f",
				"sub/ab/f", "sub/a1b/f", "sub/a/b/f",
			},
		},
		{
			name: "escaped_stars_and_escaped_slashes",
			gitignore: strings.Join([]string{
				`\*\*`,
				`\**/b`,
				`a/\**/b`,
				`**\/c`,
				`a/**\/d`,
				`**\/**`,
				`a\**/e`,
			}, "\n") + "\n",
			files: []string{
				"star/**", "*a", "a/star/**",
				"**/b", "x/b", "*/b",
				"a/**/b", "a/*x/b", "a/x/b", "a/b",
				"c", "x/c", "x/y/c",
				"a/d", "a/x/d", "a/x/y/d",
				"top", "p/q-file", "p/q/r",
				"a**/e", "a*x/e", "ax/e", "a/x/e",
			},
		},
		{
			name: "double_star_start_middle_end_with_negations",
			gitignore: strings.Join([]string{
				"**",
				"!keep/",
				"!keep/file",
				"**/gen/**",
				"!**/gen/keep.txt",
				"a/**/b",
				"!a/mid/b",
				"tail/**",
				"!tail/ok",
				"dir/**/",
				"!dir/open/",
				"!dir/open/item",
			}, "\n") + "\n",
			files: []string{
				"drop",
				"keep/file",
				"keep/other",
				"x/gen/a",
				"x/gen/keep.txt",
				"a/b",
				"a/mid/b",
				"a/other/b",
				"tail/ok",
				"tail/no",
				"dir/closed/item",
				"dir/open/item",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := hermetic(t)
			dir := env.newIgnRepo(t)
			if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(tc.gitignore), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, f := range tc.files {
				p := filepath.Join(dir, filepath.FromSlash(f))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			git := env.gitIgnored(t, dir)
			got := rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir)))
			if bad := diffVerdicts(git, got); len(bad) > 0 {
				t.Fatalf("rulesWalk disagreement with git:\n%s", strings.Join(bad, "\n"))
			}
			gotLabels := labelsOf(t, dir)
			if bad := diffVerdicts(git, gotLabels); len(bad) > 0 {
				t.Fatalf("labelsOf disagreement with git:\n%s", strings.Join(bad, "\n"))
			}
		})
	}
}

func TestZZHyd2ConfineDepthsRulesOnlyAbove(t *testing.T) {
	needGit(t)
	env := hermetic(t)
	dir := env.newIgnRepo(t)

	// No .gitignore inside a/b/c/; rules live only in top .gitignore, a/.gitignore,
	// a/b/.gitignore, .git/info/exclude, and core.excludesFile.
	if err := os.WriteFile(filepath.Join(env.home, ".gitconfig"), []byte("[core]\n\texcludesFile = ~/global-ign\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.home, "global-ign"), []byte("*.glob\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("*.excl\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "a", "b", "c", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.top\na/b/c/from-top.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", ".gitignore"), []byte("*.a\n!b/c/keep.top\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "b", ".gitignore"), []byte("*.b\n!c/keep.a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	files := []string{
		"a/b/c/hit.glob",
		"a/b/c/hit.excl",
		"a/b/c/hit.top",
		"a/b/c/from-top.txt",
		"a/b/c/keep.top",
		"a/b/c/hit.a",
		"a/b/c/keep.a",
		"a/b/c/hit.b",
		"a/b/c/sub/open.txt",
	}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	git := env.gitIgnored(t, dir)
	for _, depth := range []string{"a", "a/b", "a/b/c"} {
		t.Run("confine_"+strings.ReplaceAll(depth, "/", "_"), func(t *testing.T) {
			subDir := filepath.Join(dir, filepath.FromSlash(depth))
			cs, err := Load(context.Background(), subDir, "HEAD", "", Options{Git: testGit, Confine: true})
			if err != nil {
				t.Fatal(err)
			}
			// R104: ignored paths are named in cs.Ignored, not rows
			// (edited by the ignored-one-line builder: the representation,
			// not the verdicts, changed).
			got := map[string]bool{}
			for p, ign := range ignoredVerdicts(t, cs, subDir) {
				got[depth+"/"+p] = ign
			}
			for _, f := range files {
				if strings.HasPrefix(f, depth+"/") {
					if got[f] != git[f] {
						t.Errorf("Confine(%s) file %s: got %v, want %v", depth, f, got[f], git[f])
					}
				}
			}
		})
	}
}

func TestZZHyd2UnreadableSourceOneNoteAcrossWalks(t *testing.T) {
	needGit(t)
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	env := hermetic(t)
	dir := env.newIgnRepo(t)

	excl := filepath.Join(dir, ".git", "info", "exclude")
	if err := os.WriteFile(excl, []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(excl, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(excl, 0o644) })

	if err := os.WriteFile(filepath.Join(dir, "a.tmp"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Two review loads (top and confined) must each report the note once, not twice.
	for _, opts := range []Options{{Git: testGit}, {Git: testGit, Confine: true}} {
		cs, err := Load(context.Background(), dir, "HEAD", "", opts)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, w := range cs.Warnings {
			if strings.Contains(w, "info/exclude") {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("Load(%+v) warnings = %q, want exactly 1 note for info/exclude", opts, cs.Warnings)
		}
	}

	// Same IgnoreRepo queried via NewIgnoreRules: Warnings() and Notes() each have 1 entry.
	r := NewIgnoreRules(nil, ignRepo(dir))
	if len(r.Warnings()) != 1 || !strings.Contains(r.Warnings()[0], "info/exclude") {
		t.Fatalf("IgnoreRules.Warnings() = %q, want 1 note", r.Warnings())
	}
	if len(r.Notes()) != 1 || !strings.Contains(r.Notes()[0], "info/exclude") {
		t.Fatalf("IgnoreRules.Notes() = %q, want 1 note", r.Notes())
	}
}

func TestZZHyd2AddOverlappingOrdersAndUnicode(t *testing.T) {
	// Overlapping Add calls in different orders must not leave stale memoized verdicts.
	t.Run("parent_after_child_query", func(t *testing.T) {
		r := NewIgnoreRules(nil, IgnoreRepo{})
		if r.Dir("a/b/c") {
			t.Fatal("initially ignored")
		}
		r.Add("a/b", []byte("!file.txt\n"))
		if r.File("a/b/file.txt") {
			t.Fatal("file.txt should not be ignored")
		}
		r.Add("a", []byte("b/\n"))
		if !r.Dir("a/b") || !r.Dir("a/b/c") || !r.File("a/b/file.txt") {
			t.Fatal("stale verdict after parent Add(\"a\", \"b/\"): expected a/b, a/b/c, a/b/file.txt ignored")
		}
		// Now unignore in parent and verify child recomputes.
		r.Add("a", []byte("!b/\n"))
		if r.Dir("a/b") || r.Dir("a/b/c") || r.File("a/b/file.txt") {
			t.Fatal("stale verdict after clearing parent Add(\"a\", \"!b/\")")
		}
	})

	t.Run("root_after_subtree_queries", func(t *testing.T) {
		r := NewIgnoreRules(nil, IgnoreRepo{})
		if r.Dir("x/y/z") || r.File("x/y/z/f.log") {
			t.Fatal("initially ignored")
		}
		r.Add("x/y", []byte("*.txt\n"))
		r.Add("", []byte("*.log\ny/\n"))
		if !r.Dir("x/y") || !r.Dir("x/y/z") || !r.File("x/y/z/f.log") {
			t.Fatal("stale verdict after root Add(\"\", ...)")
		}
	})

	t.Run("precompose_unicode_nfd_dir_nfc_add", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("git honours core.precomposeUnicode only on macOS (ignoresrc.go reads it there only)")
		}
		env := hermetic(t)
		dir := env.newIgnRepo(t)
		if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n\trepositoryformatversion = 0\n\tprecomposeunicode = true\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := NewIgnoreRules(nil, ignRepo(dir))
		nfd := "cafe\u0301"
		nfc := "caf\u00e9"
		if r.Dir(nfd + "/sub") {
			t.Fatal("initially ignored")
		}
		r.Add(nfc, []byte("sub/\n"))
		if !r.Dir(nfd+"/sub") || !r.Dir(nfc+"/sub") {
			t.Fatalf("stale verdict after Add(NFC) following Dir(NFD): nfd=%v nfc=%v", r.Dir(nfd+"/sub"), r.Dir(nfc+"/sub"))
		}
	})
}

func TestZZHyd2AddLinearityDeepSubtree(t *testing.T) {
	loadbudget.Watch(t)
	run := func(n int) time.Duration {
		r := NewIgnoreRules(nil, IgnoreRepo{})
		start := time.Now()
		for i := 0; i < n; i++ {
			d := fmt.Sprintf("d%d", i)
			r.Dir(d + "/sub/leaf")
			r.Add(d, []byte("sub/\n"))
			r.Dir(d + "/sub/leaf")
		}
		return time.Since(start)
	}
	run(200)
	small, big := run(1000), run(8000)
	t.Logf("1000 %v, 8000 %v (ratio %.1f, linear 8)", small, big, float64(big)/float64(small))
	if big > 30*small && big > loadbudget.Budget(200*time.Millisecond) {
		t.Errorf("8x the directories took %.0fx the time (%v vs %v)", float64(big)/float64(small), big, small)
	}
}

func TestZZHyd2ConfigDetails(t *testing.T) {
	needGit(t)

	t.Run("core_ignorecase_unset_is_case_sensitive", func(t *testing.T) {
		env := hermetic(t)
		dir := env.newIgnRepo(t)
		// Remove ignorecase from .git/config so it is unset.
		if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n\trepositoryformatversion = 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.LOG\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"a.log", "sub/B.LOG"} {
			p := filepath.Join(dir, filepath.FromSlash(f))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		r := NewIgnoreRules(nil, ignRepo(dir))
		got := rulesWalk(t, dir, r)
		if got["a.log"] {
			t.Errorf("core.ignorecase unset: a.log should not match *.LOG")
		}
		if !got["sub/B.LOG"] {
			t.Errorf("core.ignorecase unset: sub/B.LOG should match *.LOG")
		}
	})

	t.Run("empty_include_path_one_note_rest_read", func(t *testing.T) {
		env := hermetic(t)
		dir := env.newIgnRepo(t)
		cfg := "[include]\n\tpath =\n[core]\n\texcludesFile = ~/my-ignore\n"
		if err := os.WriteFile(filepath.Join(env.home, ".gitconfig"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(env.home, "my-ignore"), []byte("*.hit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.hit"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := NewIgnoreRules(nil, ignRepo(dir))
		if w := r.Warnings(); len(w) != 1 || !strings.Contains(w[0], "include.path") {
			t.Fatalf("Warnings = %q, want 1 note about include.path", w)
		}
		if !r.File("a.hit") {
			t.Fatalf("rest of config after empty include.path was not read")
		}
	})

	t.Run("realistic_config_no_notes", func(t *testing.T) {
		env := hermetic(t)
		dir := env.newIgnRepo(t)
		cfg := strings.Join([]string{
			"[user]",
			"\tname = Jane Doe",
			"\temail = jane@example.com",
			"[alias]",
			"\tlg = log --oneline   --graph",
			"[includeIf \"gitdir:~/work/\"]",
			"\tpath = ~/.gitconfig-work",
			"[filter \"lfs\"]",
			"\tsmudge = git-lfs smudge -- %f",
			"[core]",
			"\texcludesFile = ~/.config/git/missing-ignore",
			"[include]",
			"\tpath = ~/.gitconfig.missing",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(env.home, ".gitconfig"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		r := NewIgnoreRules(nil, ignRepo(dir))
		if w := r.Warnings(); len(w) != 0 {
			t.Fatalf("realistic config produced unexpected notes: %q", w)
		}
		// Also verify git config itself parses it cleanly.
		cmd := testgit.Command("", "config", "--list")
		cmd.Dir = dir
		cmd.Env = env.git
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git config --list failed: %v\n%s", err, out)
		}
	})
}
