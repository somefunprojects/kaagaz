package changeset

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// Reviewer tests, batch 2 (ignore-rules-complete).

// Confine below an ignored directory that a deeper negation re-opens:
// git's verdict for files under the confined folder.
func TestZZRevConfineAboveNegation(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	files := map[string]string{
		".gitignore":   "/p/*\n!/p/q/\n",
		"p/.gitignore": "*.o\n!keep.o\n",
		"p/q/a.o":      "", "p/q/keep.o": "", "p/q/z": "", "p/r/z": "",
	}
	os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("/p/q/z\n"), 0o644)
	for p, d := range files {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(d), 0o644)
	}
	git := e.gitIgnored(t, dir)
	cs, err := Load(context.Background(), filepath.Join(dir, "p", "q"), "HEAD", "", Options{Git: testGit, Confine: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a.o", "keep.o", "z"} {
		got := statusOf(cs, p) == Ignored // R104: named in cs.Ignored (edited by the ignored-one-line builder)
		if got != git["p/q/"+p] {
			t.Errorf("confined to p/q: %s ignored=%v, git %v", p, got, git["p/q/"+p])
		}
	}
}

// core.precomposeUnicode unset on macOS: git's verdict on an NFD name
// against an NFC pattern.
func TestZZRevPrecomposeUnset(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	e.unset(t, dir, "core.precomposeunicode")
	nfc := "café"
	nfd := norm.NFD.String(nfc)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(nfc+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, nfd), nil, 0o644)
	git := e.gitIgnored(t, dir)
	if bad := diffVerdicts(git, rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir)))); len(bad) > 0 {
		t.Errorf("search walk differs from git:\n  %s", strings.Join(bad, "\n  "))
	}
	if bad := diffVerdicts(git, labelsOf(t, dir)); len(bad) > 0 {
		t.Errorf("review labels differ from git:\n  %s", strings.Join(bad, "\n  "))
	}
}

// Loading a repository's subdirectory (Confine: true): labels use
// info/exclude and the .gitignore above the subdirectory's root.
func TestZZRevSnapshotOfSubdir(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("/s/inf\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("abv\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "s"), 0o755)
	os.WriteFile(filepath.Join(dir, "s", "keep"), nil, 0o644)
	e.run(t, dir, "add", ".gitignore", "s/keep")
	e.run(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "base")
	for _, p := range []string{"inf", "abv", "new"} {
		os.WriteFile(filepath.Join(dir, "s", p), nil, 0o644)
	}
	cs, err := Load(context.Background(), filepath.Join(dir, "s"), "HEAD", "", Options{Git: testGit, Confine: true})
	if err != nil {
		t.Fatal(err)
	}
	git := e.gitIgnored(t, dir)
	for _, p := range []string{"inf", "abv", "new"} {
		f := file(cs, p)
		got := statusOf(cs, p) == Ignored // R104: named in cs.Ignored (edited by the ignored-one-line builder)
		if got != git["s/"+p] {
			t.Errorf("confined load of s: %s ignored=%v, git %v (%+v)", p, got, git["s/"+p], f)
		}
	}
}

// Growth: the work of building and querying the rules is linear in the
// number of patterns and in the number of directories with a .gitignore.
// A walk adds each directory's .gitignore (IgnoreRules.Add) then asks
// about its entries; Add drops the memo below the directory.
func TestZZRevGrowthDirsWithIgnoreFiles(t *testing.T) {
	loadbudget.Watch(t)
	run := func(n int) time.Duration {
		r := NewIgnoreRules(nil, IgnoreRepo{})
		start := time.Now()
		for i := 0; i < n; i++ { // every directory is asked about; one in eight has a .gitignore
			d := fmt.Sprintf("d%d", i)
			r.Dir(d)
			if i%8 == 0 {
				r.Add(d, []byte("*.o\n"))
			}
			r.File(d + "/x.c")
		}
		return time.Since(start)
	}
	run(1000)
	small, big := run(5000), run(40000)
	t.Logf("5000 dirs %v, 40000 dirs %v (ratio %.1f, linear 8)", small, big, float64(big)/float64(small))
	if big > 30*small && big > loadbudget.Budget(200*time.Millisecond) {
		t.Errorf("40000 directories (one in eight with a .gitignore) took %v, 5000 took %v: %.0fx for 8x the input", big, small, float64(big)/float64(small))
	}
}

func TestZZRevGrowthPatterns(t *testing.T) {
	loadbudget.Watch(t)
	// Manager (2026-11-26, standing ruling for the R103 stream): a wall-clock ratio test
	// flakes under a loaded machine; it runs in scripts/check full. TestIgnoreWorkGrowth
	// covers the same growth in -short by counting work.
	if testing.Short() {
		t.Skip("wall-clock growth ratio: scripts/check full tier")
	}
	e := hermetic(t)
	_ = e
	run := func(n int) time.Duration {
		dir := t.TempDir()
		gd := filepath.Join(dir, ".git")
		os.MkdirAll(filepath.Join(gd, "info"), 0o755)
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "p%d/**/x*y%d\n", i, i)
		}
		os.WriteFile(filepath.Join(gd, "info", "exclude"), []byte(b.String()), 0o644)
		start := time.Now()
		r := NewIgnoreRules(nil, IgnoreRepo{Top: dir, GitDir: gd})
		for i := 0; i < 200; i++ {
			r.File(fmt.Sprintf("a/b/c/f%d", i))
		}
		return time.Since(start)
	}
	run(500)
	small, big := run(2000), run(16000)
	t.Logf("2000 patterns %v, 16000 %v (ratio %.1f, linear 8)", small, big, float64(big)/float64(small))
	if big > 30*small && big > loadbudget.Budget(200*time.Millisecond) {
		t.Errorf("superlinear in patterns: %v vs %v", big, small)
	}
}

func TestZZRevGrowthDepth(t *testing.T) {
	run := func(depth int) time.Duration {
		r := NewIgnoreRules(nil, IgnoreRepo{})
		start := time.Now()
		d := ""
		for i := 0; i < depth; i++ {
			if d == "" {
				d = "d"
			} else {
				d += "/d"
			}
			r.Add(d, []byte("*.o\n!k.o\n"))
			r.Dir(d)
			r.File(d + "/x.c")
		}
		return time.Since(start)
	}
	// Information only: git's own matching is quadratic per path in depth
	// (each level's list compares its base), so cubic over a chain is
	// git-like; depth is bounded by path length in practice.
	run(50)
	small, big := run(100), run(400)
	t.Logf("depth 100 %v, depth 400 %v (ratio %.1f for 4x)", small, big, float64(big)/float64(small))
}

// A .gitignore that is a directory (top and nested): git reads no rules
// from it and lists its files like any other.
func TestZZRevGitignoreIsADirectory(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	for _, p := range []string{".gitignore/x", "s/.gitignore/y", "s/z", "a.o"} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte("*\n"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("*.o\n"), 0o644)
	git := gitIgnoredStdout(t, e, dir)
	if !git["a.o"] || git["s/z"] {
		t.Fatalf("test is wrong: git %v", git)
	}
	if bad := diffVerdicts(git, rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir)))); len(bad) > 0 {
		t.Errorf("search walk differs from git:\n  %s", strings.Join(bad, "\n  "))
	}
	if bad := diffVerdicts(git, labelsOf(t, dir)); len(bad) > 0 {
		t.Errorf("review labels differ from git:\n  %s", strings.Join(bad, "\n  "))
	}
}
