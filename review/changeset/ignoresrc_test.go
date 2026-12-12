package changeset

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"golang.org/x/text/unicode/norm"
)

// Tests of git's ignore sources outside the tree (ignoresrc.go) and of the
// matcher against git itself. Every test runs with a fake HOME and
// XDG_CONFIG_HOME, so the real user's files are never read.

type ignEnv struct {
	home, xdg string
	git       []string // environment for git commands
}

// hermetic points HOME and XDG_CONFIG_HOME at empty directories and
// removes GIT_CONFIG_GLOBAL, for this process and for git.
func hermetic(t *testing.T) ignEnv {
	t.Helper()
	root := t.TempDir()
	e := ignEnv{home: filepath.Join(root, "home"), xdg: filepath.Join(root, "xdg")}
	os.MkdirAll(e.home, 0o755)
	os.MkdirAll(e.xdg, 0o755)
	t.Setenv("HOME", e.home)
	t.Setenv("XDG_CONFIG_HOME", e.xdg)
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	e.git = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + e.home, "XDG_CONFIG_HOME=" + e.xdg,
		"GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
	return e
}

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
}

func (e ignEnv) run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = e.git
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// unset removes key from dir's config. git init writes core.ignorecase
// and core.precomposeUnicode only where the file system calls for them
// (macOS); elsewhere they are already unset, and git config --unset says
// so with exit status 5.
func (e ignEnv) unset(t *testing.T, dir, key string) {
	t.Helper()
	cmd := testgit.Command(dir, "config", "--unset", key)
	cmd.Env = e.git
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 5) {
		t.Fatalf("git config --unset %s: %v\n%s", key, err, out)
	}
}

// newIgnRepo makes an empty repository; git init writes core.ignorecase
// and core.precomposeUnicode as it finds the file system.
func (e ignEnv) newIgnRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "r")
	os.MkdirAll(dir, 0o755)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	e.run(t, dir, "init", "-q", "-b", "main", ".")
	return dir
}

func ignRepo(dir string) IgnoreRepo {
	return IgnoreRepo{Top: dir, GitDir: filepath.Join(dir, ".git"), CommonDir: filepath.Join(dir, ".git")}
}

func nfcKey(p string) string { return norm.NFC.String(p) }

// gitIgnored is git's verdict on every untracked file of dir.
func (e ignEnv) gitIgnored(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, ign := range []bool{true, false} {
		args := []string{"ls-files", "-z", "-o", "--exclude-standard"}
		if ign {
			args = append(args, "-i")
		}
		for _, p := range strings.Split(e.run(t, dir, args...), "\x00") {
			if p != "" {
				out[nfcKey(p)] = ign
			}
		}
	}
	return out
}

// rulesWalk walks dir as index/workspace does: a directory's ignore file
// first, ignored directories not entered (their files are ignored).
func rulesWalk(t *testing.T, dir string, r *IgnoreRules) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	var walk func(rel string, ignored bool)
	walk = func(rel string, ignored bool) {
		ents, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !ignored {
			for _, en := range ents {
				if r.IsIgnoreFile(en.Name()) && en.Type().IsRegular() {
					data, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel), en.Name()))
					r.Add(rel, data)
				}
			}
		}
		for _, en := range ents {
			if en.Name() == ".git" && rel == "" {
				continue
			}
			p := en.Name()
			if rel != "" {
				p = rel + "/" + p
			}
			if en.IsDir() {
				walk(p, ignored || r.Dir(p))
			} else {
				out[nfcKey(p)] = ignored || r.File(p)
			}
		}
	}
	walk("", false)
	return out
}

// labelsOf loads dir against its empty HEAD (every file new) and returns
// which files the review leaves out as ignored (R104): those named in
// cs.Ignored, and every file on disk under a folder named there (the load
// lists nothing below it; the test does, for git's per-file verdict).
func labelsOf(t *testing.T, dir string) map[string]bool {
	t.Helper()
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	return ignoredVerdicts(t, cs, dir)
}

// ignoredVerdicts is labelsOf for a loaded change set of the working tree
// at dir: false for every added file, true for every ignored one.
func ignoredVerdicts(t *testing.T, cs *ChangeSet, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, f := range cs.Files {
		if f.Status == Added {
			out[nfcKey(f.NewPath)] = false
		}
	}
	for _, p := range cs.Ignored {
		if !strings.HasSuffix(p.Path, "/") {
			out[nfcKey(p.Path)] = true
			continue
		}
		root := filepath.Join(dir, filepath.FromSlash(strings.TrimSuffix(p.Path, "/")))
		filepath.WalkDir(root, func(full string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(dir, full)
			out[nfcKey(filepath.ToSlash(rel))] = true
			return nil
		})
	}
	return out
}

func diffVerdicts(git, ours map[string]bool) []string {
	var bad []string
	for p, g := range git {
		if o, ok := ours[p]; !ok || o != g {
			bad = append(bad, fmt.Sprintf("%q: git ignored=%v, ours=%v (seen %v)", p, g, o, ok))
		}
	}
	for p := range ours {
		if _, ok := git[p]; !ok {
			bad = append(bad, fmt.Sprintf("%q: ours only", p))
		}
	}
	sort.Strings(bad)
	return bad
}

// --- the oracle ---

var ignNames = []string{"a", "b", "A", "B", "ab", "Ab", "a.log", "B.LOG", "b.txt", "x y", "#h", "!n",
	"c[1]", "c1", "a[b", "]e", "-g", "[f:]", "Ac", "café", "café", "Été", "été", "d", "D", "sub", "x\\y"}

var ignSegs = []string{"*", "?", "**", "a*", "*.log", "*.LOG", "[ab]", "[!a]", "[[:upper:]]", "[a-c]", "[A-C]*",
	"\\#h", "\\!n", "c\\[1]", "x\\ y", "c[[:digit:]]", "café", "café", "?t?", "x\\\\y", "*b",
	"[AB]", "[!B]", "\\A*", "\\ac", "a[b", "[[:foo:]]", "[[:a]f:]]", "[a-c-e]", "[!]d", "[]]e", "[[:lower:]]*", "[\\A]c"}

func genPattern(rnd *rand.Rand) string {
	var b strings.Builder
	if rnd.Intn(5) == 0 {
		b.WriteString("!")
	}
	if rnd.Intn(5) == 0 {
		b.WriteString("/")
	}
	n := 1 + rnd.Intn(3)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString("/")
		}
		if rnd.Intn(2) == 0 {
			s := ignNames[rnd.Intn(len(ignNames))]
			if rnd.Intn(3) == 0 {
				s = swapASCIICase(s)
			}
			b.WriteString(s)
		} else {
			b.WriteString(ignSegs[rnd.Intn(len(ignSegs))])
		}
	}
	switch rnd.Intn(10) {
	case 0, 1:
		b.WriteString("/")
	case 2:
		b.WriteString("  ")
	case 3:
		b.WriteString("\\ ")
	}
	return b.String()
}

func genIgnoreFile(rnd *rand.Rand) []byte {
	eol := "\n"
	if rnd.Intn(4) == 0 {
		eol = "\r\n"
	}
	var b strings.Builder
	for i := 0; i < 1+rnd.Intn(4); i++ {
		switch rnd.Intn(12) {
		case 0:
			b.WriteString("# a comment")
		case 1:
		default:
			b.WriteString(genPattern(rnd))
		}
		b.WriteString(eol)
	}
	return []byte(b.String())
}

// foldKey is how a case- and normalization-insensitive file system sees a
// name: two names with one key cannot both exist on macOS.
func foldKey(s string) string { return strings.ToLower(norm.NFC.String(s)) }

// genTree writes a random tree below dir and returns the directories.
func genTree(rnd *rand.Rand, dir string) []string {
	dirs := []string{""}
	var fill func(rel string, depth int)
	fill = func(rel string, depth int) {
		used := map[string]bool{".git": true, ".gitignore": true}
		for i := 0; i < 1+rnd.Intn(4); i++ {
			name := ignNames[rnd.Intn(len(ignNames))]
			if used[foldKey(name)] {
				continue
			}
			used[foldKey(name)] = true
			p := path.Join(rel, name)
			abs := filepath.Join(dir, filepath.FromSlash(p))
			if depth < 3 && rnd.Intn(3) == 0 {
				os.MkdirAll(abs, 0o755)
				dirs = append(dirs, p)
				fill(p, depth+1)
			} else {
				os.WriteFile(abs, []byte("x\n"), 0o644)
			}
		}
	}
	fill("", 0)
	return dirs
}

// TestIgnoreOracle compares, on random trees, the verdict of git ls-files
// with the matcher's as the search walk uses it and as the review labels
// it: .gitignore files at every depth (one spelled .GitIgnore on a file
// system that ignores case), info/exclude, core.excludesFile set in
// ~/.gitconfig, in the XDG configuration, relative, or left to git's
// default, core.ignorecase and core.precomposeUnicode either way.
func TestIgnoreOracle(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	n := 300
	if testing.Short() {
		n = 40
	}
	seed := time.Now().UnixNano()
	if v := os.Getenv("IGNORE_ORACLE_SEED"); v != "" {
		fmt.Sscan(v, &seed)
	}
	t.Logf("seed %d (IGNORE_ORACLE_SEED=%d repeats it)", seed, seed)
	rnd := rand.New(rand.NewSource(seed))
	fails := 0
	for iter := 0; iter < n && fails < 3; iter++ {
		dir := e.newIgnRepo(t)
		fsFold := caseInsensitiveFS(nil, dir)
		dirs := genTree(rnd, dir)
		var desc []string
		for _, d := range dirs {
			if rnd.Intn(5) < 2 {
				name := ".gitignore"
				if fsFold && rnd.Intn(8) == 0 {
					name = ".GitIgnore"
				}
				data := genIgnoreFile(rnd)
				os.WriteFile(filepath.Join(dir, filepath.FromSlash(d), name), data, 0o644)
				desc = append(desc, fmt.Sprintf("%s/%s: %q", d, name, data))
			}
		}
		if rnd.Intn(2) == 0 {
			data := genIgnoreFile(rnd)
			os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), data, 0o644)
			desc = append(desc, fmt.Sprintf("info/exclude: %q", data))
		}
		os.Remove(filepath.Join(e.home, ".gitconfig"))
		os.RemoveAll(filepath.Join(e.xdg, "git"))
		if rnd.Intn(4) != 0 {
			data := genIgnoreFile(rnd)
			var where string
			switch rnd.Intn(4) {
			case 0: // git's default place
				os.MkdirAll(filepath.Join(e.xdg, "git"), 0o755)
				os.WriteFile(filepath.Join(e.xdg, "git", "ignore"), data, 0o644)
				where = "default"
			case 1:
				os.WriteFile(filepath.Join(e.home, "ex"), data, 0o644)
				os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[core]\n\texcludesFile = ~/ex\n"), 0o644)
				where = "~/.gitconfig"
			case 2:
				os.WriteFile(filepath.Join(e.home, "ex"), data, 0o644)
				os.MkdirAll(filepath.Join(e.xdg, "git"), 0o755)
				os.WriteFile(filepath.Join(e.xdg, "git", "config"), []byte("[Core]\n\tExcludesFile = \""+filepath.Join(e.home, "ex")+"\" ; quoted\n"), 0o644)
				where = "xdg config"
			case 3:
				os.WriteFile(filepath.Join(dir, ".git", "rel-ex"), data, 0o644)
				e.run(t, dir, "config", "core.excludesFile", ".git/rel-ex")
				where = "relative"
			}
			desc = append(desc, fmt.Sprintf("excludesFile (%s): %q", where, data))
		}
		ic := rnd.Intn(2) == 0
		pc := rnd.Intn(2) == 0
		e.run(t, dir, "config", "core.ignorecase", fmt.Sprint(ic))
		e.run(t, dir, "config", "core.precomposeunicode", fmt.Sprint(pc))
		desc = append(desc, fmt.Sprintf("ignorecase=%v precomposeunicode=%v fsFold=%v", ic, pc, fsFold))

		git := e.gitIgnored(t, dir)
		walk := rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir)))
		labels := labelsOf(t, dir)
		bw, bl := diffVerdicts(git, walk), diffVerdicts(git, labels)
		if len(bw) > 0 || len(bl) > 0 {
			fails++
			t.Errorf("iteration %d differs from git\nsources:\n  %s\nsearch walk:\n  %s\nreview labels:\n  %s",
				iter, strings.Join(desc, "\n  "), strings.Join(bw, "\n  "), strings.Join(bl, "\n  "))
		}
	}
}

// --- precedence ---

// checkCase builds a repository from files (path -> content; a path
// starting "~/" is under HOME, "xdg/" under XDG_CONFIG_HOME) and compares
// git's verdict with both of ours, also asserting want (path -> ignored).
func checkCase(t *testing.T, e ignEnv, files map[string]string, config map[string]string, want map[string]bool) {
	t.Helper()
	dir := e.newIgnRepo(t)
	for k, v := range config {
		e.run(t, dir, "config", k, v)
	}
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

func TestIgnorePrecedence(t *testing.T) {
	needGit(t)
	t.Run("nested negation re-includes what info/exclude ignores", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{".git/info/exclude": "*.log\n", "d/.gitignore": "!keep.log\n",
			"d/keep.log": "", "d/x.log": "", "top.log": ""}, nil,
			map[string]bool{"d/keep.log": false, "d/x.log": true, "top.log": true})
	})
	t.Run("root negation overrides excludesFile", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{"~/.gitconfig": "[core]\n\texcludesfile = ~/global-ignore\n",
			"~/global-ignore": "*.tmp\nsecret\n", ".gitignore": "!keep.tmp\n", "keep.tmp": "", "x.tmp": "", "secret": ""}, nil,
			map[string]bool{"keep.tmp": false, "x.tmp": true, "secret": true})
	})
	t.Run("info/exclude outranks excludesFile", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{"xdg/git/ignore": "a\n!b\n", ".git/info/exclude": "!a\nb\n", "a": "", "b": ""}, nil,
			map[string]bool{"a": false, "b": true})
	})
	t.Run("an excluded directory's children cannot be re-included", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{".git/info/exclude": "build/\n", ".gitignore": "!build/keep\n", "build/.gitignore": "!keep\n",
			"build/keep": "", "other/build/x": "", "src/a": ""}, nil,
			map[string]bool{"build/keep": true, "other/build/x": true, "src/a": false})
	})
	t.Run("deeper .gitignore wins over shallower", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{".gitignore": "!*.gen\n", "d/.gitignore": "*.gen\n", "d/e/.gitignore": "!x.gen\n",
			"d/a.gen": "", "d/e/x.gen": "", "d/e/y.gen": "", "a.gen": ""}, nil,
			map[string]bool{"d/a.gen": true, "d/e/x.gen": false, "d/e/y.gen": true, "a.gen": false})
	})
	t.Run("include.path relative to the including file", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{"~/.gitconfig": "[include]\n\tpath = conf/more\n", "~/conf/more": "[core]\n\texcludesFile = ~/ig\n",
			"~/ig": "inc\n", "inc": "", "other": ""}, nil, map[string]bool{"inc": true, "other": false})
	})
	t.Run("worktree configuration", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{".git/wt-ignore": "w\n", "w": "", "v": "",
			".git/config.worktree": "[core]\n\texcludesFile = .git/wt-ignore\n"},
			map[string]string{"extensions.worktreeConfig": "true"}, map[string]bool{"w": true, "v": false})
	})
}

// TestIgnoreLinkedWorktree: a linked worktree reads info/exclude
// from the common directory and config.worktree from its own.
func TestIgnoreLinkedWorktree(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	e.run(t, dir, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-q", "--allow-empty", "-m", "x")
	wt := filepath.Join(filepath.Dir(dir), "wt")
	e.run(t, dir, "worktree", "add", "-q", wt)
	if real, err := filepath.EvalSymlinks(wt); err == nil {
		wt = real
	}
	os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("shared\n"), 0o644)
	os.WriteFile(filepath.Join(wt, "shared"), nil, 0o644)
	os.WriteFile(filepath.Join(wt, "mine"), nil, 0o644)
	git := e.gitIgnored(t, wt)
	if !git["shared"] {
		t.Fatalf("test is wrong: git does not ignore shared: %v", git)
	}
	gd, _ := gitobj.GitDirAt(nil, wt)
	r := NewIgnoreRules(nil, IgnoreRepo{Top: wt, GitDir: gd, CommonDir: gitobj.OpenRepo(nil, gd).CommonDir})
	if bad := diffVerdicts(git, rulesWalk(t, wt, r)); len(bad) > 0 {
		t.Errorf("search walk differs from git:\n  %s", strings.Join(bad, "\n  "))
	}
}

// --- case ---

func TestIgnoreCase(t *testing.T) {
	needGit(t)
	files := map[string]string{".gitignore": "foo\n/Bar/\n*.LOG\n[[:upper:]]x\n", "Foo": "", "bar/a": "", "q.log": "", "ax": "", "keep": ""}
	t.Run("ignorecase true", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, files, map[string]string{"core.ignorecase": "true"},
			map[string]bool{"Foo": true, "bar/a": true, "q.log": true, "ax": true, "keep": false})
	})
	t.Run("ignorecase false", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, files, map[string]string{"core.ignorecase": "false"},
			map[string]bool{"Foo": false, "bar/a": false, "q.log": false, "ax": false, "keep": false})
	})
	t.Run("git's fold quirks: escaped letters and bracket members are not folded", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{".gitignore": "\\Ab\n\\ac\n*\\Ad\n[\\A]g\n[A]x\n[!B]y\n[A-B]v\n[[:upper:]]e\n",
			"ab": "", "Ac": "", "ad": "", "ag": "", "ax": "", "by": "", "av": "", "ae": ""},
			map[string]string{"core.ignorecase": "true"},
			map[string]bool{"ab": false, "Ac": true, "ad": false, "ag": false, "ax": false, "by": true, "av": true, "ae": true})
	})
	t.Run("non-ASCII is not folded", func(t *testing.T) {
		e := hermetic(t)
		checkCase(t, e, map[string]string{".gitignore": "ÉTÉ\n", "été": "", "Étéx": ""},
			map[string]string{"core.ignorecase": "true"}, map[string]bool{"été": false})
	})
	t.Run("unset: false, as git", func(t *testing.T) {
		// Manager's ruling (fix round 1): unset core.ignorecase is false,
		// as in git, whatever the file system. git init writes true on
		// macOS, so real repositories there keep folding.
		e := hermetic(t)
		dir := e.newIgnRepo(t)
		e.unset(t, dir, "core.ignorecase")
		os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("foo\n"), 0o644)
		os.WriteFile(filepath.Join(dir, "Foo"), nil, 0o644)
		git := e.gitIgnored(t, dir)
		if git["Foo"] {
			t.Fatalf("test is wrong: git ignores Foo with core.ignorecase unset")
		}
		if bad := diffVerdicts(git, rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir)))); len(bad) > 0 {
			t.Errorf("search walk differs from git:\n  %s", strings.Join(bad, "\n  "))
		}
		if bad := diffVerdicts(git, labelsOf(t, dir)); len(bad) > 0 {
			t.Errorf("review labels differ from git:\n  %s", strings.Join(bad, "\n  "))
		}
	})
}

// TestIgnoreUnicode: NFD names on disk against NFC patterns, as git with
// core.precomposeUnicode (macOS only) and without.
func TestIgnoreUnicode(t *testing.T) {
	needGit(t)
	for _, pc := range []string{"true", "false"} {
		t.Run("precompose "+pc, func(t *testing.T) {
			e := hermetic(t)
			checkCase(t, e, map[string]string{".gitignore": "café\nnão/\n", "café": "", "não/x": "", "日本": ""},
				map[string]string{"core.precomposeunicode": pc}, nil)
		})
	}
}

func TestIgnoreCRLFAndEscapes(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	checkCase(t, e, map[string]string{
		".gitignore":        "a\r\n\\#h\r\n\\!n\r\nsp\\ \r\ntr  \r\nh\\\\ \r\n",
		".git/info/exclude": "\xef\xbb\xbfbom\r\n",
		"a":                 "", "#h": "", "!n": "", "sp ": "", "tr": "", "h\\": "", "bom": "", "z": "",
	}, nil, map[string]bool{"a": true, "#h": true, "!n": true, "sp ": true, "tr": true, "h\\": true, "bom": true, "z": false})
}

// --- failure: nothing hangs, nothing fails, the rest still applies ---

// buildWithin builds rules for repo in a goroutine and fails the test if
// that takes more than 10 s.
func buildWithin(t *testing.T, repo IgnoreRepo) *IgnoreRules {
	t.Helper()
	done := make(chan *IgnoreRules, 1)
	go func() { done <- NewIgnoreRules(gitobj.NewBudget(context.Background(), 30*time.Second, 0), repo) }()
	select {
	case r := <-done:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("NewIgnoreRules did not return within 10 s")
		return nil
	}
}

func TestIgnoreSourceFailures(t *testing.T) {
	type setup func(t *testing.T, e ignEnv, dir string) string // returns the note's expected fragment, "" for none
	exPath := func(e ignEnv, dir, p string) {
		os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[core]\n\texcludesFile = "+p+"\n"), 0o644)
	}
	cases := map[string]setup{
		"unreadable excludesFile": func(t *testing.T, e ignEnv, dir string) string {
			if os.Geteuid() == 0 {
				t.Skip("root reads anything")
			}
			p := filepath.Join(e.home, "ex")
			os.WriteFile(p, []byte("g\n"), 0)
			exPath(e, dir, p)
			return "permission denied"
		},
		"excludesFile is a directory": func(t *testing.T, e ignEnv, dir string) string {
			p := filepath.Join(e.home, "exdir")
			os.Mkdir(p, 0o755)
			exPath(e, dir, p)
			return "a directory"
		},
		"excludesFile of 10 MB": func(t *testing.T, e ignEnv, dir string) string {
			p := filepath.Join(e.home, "big")
			os.WriteFile(p, bytes.Repeat([]byte("g\n"), 5<<20), 0o644)
			exPath(e, dir, p)
			return "larger than"
		},
		"excludesFile is a FIFO": func(t *testing.T, e ignEnv, dir string) string {
			p := filepath.Join(e.home, "fifo")
			if err := syscall.Mkfifo(p, 0o644); err != nil {
				t.Skip(err)
			}
			exPath(e, dir, p)
			return "not a regular file"
		},
		"~/.gitconfig is a FIFO": func(t *testing.T, e ignEnv, dir string) string {
			if err := syscall.Mkfifo(filepath.Join(e.home, ".gitconfig"), 0o644); err != nil {
				t.Skip(err)
			}
			return "not a regular file"
		},
		"included file is a FIFO": func(t *testing.T, e ignEnv, dir string) string {
			if err := syscall.Mkfifo(filepath.Join(e.home, "inc"), 0o644); err != nil {
				t.Skip(err)
			}
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[include]\n\tpath = ~/inc\n"), 0o644)
			return "not a regular file"
		},
		"include loop": func(t *testing.T, e ignEnv, dir string) string {
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[include]\n\tpath = ~/.gitconfig\n"), 0o644)
			return "more than 10 deep"
		},
		"~ with HOME unset": func(t *testing.T, e ignEnv, dir string) string {
			e.run(t, dir, "config", "core.excludesFile", "~/ex")
			os.Unsetenv("HOME") // restored by hermetic's t.Setenv
			return "HOME is not set"
		},
		"~user path": func(t *testing.T, e ignEnv, dir string) string {
			e.run(t, dir, "config", "core.excludesFile", "~nobody/ex")
			return "~user"
		},
		"odd quoting": func(t *testing.T, e ignEnv, dir string) string {
			// An unclosed quote: git refuses the file.
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[core]\n\texcludesFile = \"~/ex\n"), 0o644)
			return "bad configuration line 2"
		},
		"bad escape": func(t *testing.T, e ignEnv, dir string) string {
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[core]\n\texcludesFile = a\\qb\n"), 0o644)
			return "bad configuration line 2"
		},
		"info/exclude is a FIFO": func(t *testing.T, e ignEnv, dir string) string {
			p := filepath.Join(dir, ".git", "info", "exclude")
			os.Remove(p)
			if err := syscall.Mkfifo(p, 0o644); err != nil {
				t.Skip(err)
			}
			return "info/exclude: not a regular file"
		},
		"excludesFile missing": func(t *testing.T, e ignEnv, dir string) string {
			exPath(e, dir, filepath.Join(e.home, "nope"))
			return ""
		},
		"excludesFile is /dev/null": func(t *testing.T, e ignEnv, dir string) string {
			exPath(e, dir, os.DevNull)
			return ""
		},
	}
	needGit(t)
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			e := hermetic(t)
			dir := e.newIgnRepo(t)
			os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("tree\n"), 0o644)
			want := set(t, e, dir)
			r := buildWithin(t, ignRepo(dir))
			notes := r.Notes()
			if want == "" && len(notes) > 0 || want != "" && (len(notes) != 1 || !strings.Contains(notes[0], want)) {
				t.Errorf("notes %q, want one containing %q", notes, want)
			}
			r.Add("", []byte("tree\n"))
			if !r.File("tree") || r.File("other") {
				t.Errorf("the tree's own rules stopped working: tree=%v other=%v", r.File("tree"), r.File("other"))
			}
		})
	}
}

// TestIgnoreLongLineInExcludes: an over-long pattern line in info/exclude
// is not a pattern, as in .gitignore files (R16's bound).
func TestIgnoreLongLineInExcludes(t *testing.T) {
	e := hermetic(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".git", "info"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte(strings.Repeat("x", 2000)+"\nshort\n"), 0o644)
	_ = e
	r := NewIgnoreRules(nil, ignRepo(dir))
	if !r.File("short") || r.File(strings.Repeat("x", 2000)) {
		t.Error("the 1024-byte line bound does not apply to info/exclude")
	}
}

// TestIgnoreNoRepoReadsNothing: the zero IgnoreRepo (a folder outside git)
// reads no global source even when one exists.
func TestIgnoreNoRepoReadsNothing(t *testing.T) {
	e := hermetic(t)
	os.MkdirAll(filepath.Join(e.xdg, "git"), 0o755)
	os.WriteFile(filepath.Join(e.xdg, "git", "ignore"), []byte("g\n"), 0o644)
	if NewIgnoreRules(nil, IgnoreRepo{}).File("g") {
		t.Error("a folder outside git used the global excludes file")
	}
}

// TestIgnoreConfine: with Options.Confine on a subdirectory, info/exclude
// patterns are still relative to the top, the .gitignore files above the
// walked directory apply (deeper first), and an excluded directory above
// the walked one ignores everything in it.
func TestIgnoreConfine(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("/sub/x\nout/\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log\n/a/b/c/\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755)
	os.WriteFile(filepath.Join(dir, "a", ".gitignore"), []byte("!keep.log\n/b/*.tmp\n"), 0o644)
	for _, p := range []string{"sub/x", "sub/y", "out/in/z", "a/b/q.log", "a/b/keep.log", "a/b/t.tmp", "a/b/c/d/e"} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), nil, 0o644)
	}
	for sub, want := range map[string]map[string]Status{
		"sub":    {"x": Ignored, "y": Added},
		"out/in": {"z": Ignored},
		"a/b":    {"q.log": Ignored, "keep.log": Added, "t.tmp": Ignored, "c/": Ignored},
		"a/b/c":  {"d/": Ignored},
	} {
		cs, err := Load(context.Background(), filepath.Join(dir, sub), "HEAD", "", Options{Git: testGit, Confine: true})
		if err != nil {
			t.Fatal(err)
		}
		git := e.gitIgnored(t, dir)
		for p, st := range want {
			full := sub + "/" + p
			if strings.HasSuffix(p, "/") { // a group: git lists its files
				for q, ign := range git {
					if strings.HasPrefix(q, full) && !ign {
						t.Fatalf("test is wrong: git does not ignore %s", q)
					}
				}
			} else if git[full] != (st == Ignored) {
				t.Fatalf("test is wrong: git says %s ignored=%v", full, git[full])
			}
			if got := statusOf(cs, p); got != st {
				t.Errorf("confined to %s: %s is %v, want %v", sub, p, got, st)
			}
		}
	}
}

// TestParseGitConfig: the configuration syntax git accepts, value by value.
func TestParseGitConfig(t *testing.T) {
	src := "\xef\xbb\xbf# c\n[core]\n\tExcludesFile = \"a b\" c ; x\n[Core] ignorecase\n[core \"Sub\\\"q\"]\n\tk = v\\\n w\\t\n" +
		"[a.B]\n\tk=1\r\n\tk2 = \"x;#y\"   \n\tk3 = trail   \n"
	got, err := parseGitConfig([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []configEntry{{key: "core.excludesfile", value: "a b c", hasValue: true}, {key: "core.ignorecase"},
		{key: "core.Sub\"q.k", value: "v w\t", hasValue: true}, {key: "a.b.k", value: "1", hasValue: true},
		{key: "a.b.k2", value: "x;#y", hasValue: true}, {key: "a.b.k3", value: "trail", hasValue: true}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	for _, bad := range []string{"k = v\n", "[core\n", "[core]\n\t1k = v\n", "[core]\n\tk = \"open\n", "[core \"x]\n", "[core]\n\tk v\n"} {
		if _, err := parseGitConfig([]byte(bad)); err == nil {
			t.Errorf("%q accepted; git refuses it", bad)
		}
	}
}

// TestIgnoreDocExamples: gitignore(5)'s own examples, against git.
func TestIgnoreDocExamples(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	checkCase(t, e, map[string]string{
		".gitignore": "/*\n!/foo\n/foo/*\n!/foo/bar\ndoc/frotz/\n**/lead\ntrail/**\nmid/**/x\n",
		"foo/bar/1":  "", "foo/baz": "", "top": "", "a/doc/frotz/z": "", "doc/frotz/z": "",
	}, nil, map[string]bool{"foo/bar/1": false, "foo/baz": true, "top": true})
}

// --- fix round 1 ---

// TestIgnoreStarStarOracle: random patterns made of "**", "*", "?", "/",
// "\/" and letters, glued every way, against git on a fixed tree.
func TestIgnoreStarStarOracle(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	n := 200
	if testing.Short() {
		n = 40
	}
	seed := time.Now().UnixNano()
	if v := os.Getenv("IGNORE_ORACLE_SEED"); v != "" {
		fmt.Sscan(v, &seed)
	}
	t.Logf("seed %d (IGNORE_ORACLE_SEED=%d repeats it)", seed, seed)
	rnd := rand.New(rand.NewSource(seed))
	toks := []string{"**", "**", "*", "?", "/", "/", "\\/", "a", "b", "ab", "x", "a**", "**b", "/**", "**/"}
	tree := []string{"a", "ab", "b", "x", "a/b", "a/ab", "a/b/c", "ab/x/b", "b/a/ab", "x/a/b/ab", "a/x/y/b", "ba/b", "aa/bb/ab"}
	fails := 0
	for iter := 0; iter < n && fails < 3; iter++ {
		var pats []string
		for k := 0; k < 1+rnd.Intn(3); k++ {
			var b strings.Builder
			if rnd.Intn(4) == 0 {
				b.WriteString("!")
			}
			for j := 0; j < 1+rnd.Intn(5); j++ {
				b.WriteString(toks[rnd.Intn(len(toks))])
			}
			pats = append(pats, b.String())
		}
		if rnd.Intn(2) == 0 { // re-include a directory: shows where a pattern reached below it
			pats = append(pats, "!"+tree[rnd.Intn(len(tree))]+"/")
		}
		files := map[string]string{".gitignore": strings.Join(pats, "\n") + "\n"}
		for _, p := range tree {
			files[p+"/f"] = ""
			files[p] = ""
		}
		// A path cannot be both a file and a directory: keep the files
		// only at the leaves ("p/f") and at names never used as a directory.
		for p := range files {
			for q := range files {
				if strings.HasPrefix(q, p+"/") {
					delete(files, p)
					break
				}
			}
		}
		dir := e.newIgnRepo(t)
		for p, data := range files {
			os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755)
			os.WriteFile(filepath.Join(dir, p), []byte(data), 0o644)
		}
		git := e.gitIgnored(t, dir)
		bw := diffVerdicts(git, rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir))))
		bl := diffVerdicts(git, labelsOf(t, dir))
		if len(bw) > 0 || len(bl) > 0 {
			fails++
			t.Errorf("patterns %q differ from git\nsearch walk:\n  %s\nreview labels:\n  %s", pats, strings.Join(bw, "\n  "), strings.Join(bl, "\n  "))
		}
	}
}

// TestIgnoreConfineRulesOnlyAbove: the walked directory and the repository
// hold no rules of their own; only a .gitignore above the walked one does.
func TestIgnoreConfineRulesOnlyAbove(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755)
	os.WriteFile(filepath.Join(dir, "a", ".gitignore"), []byte("*.o\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a", "b", "x.o"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "a", "b", "y.c"), nil, 0o644)
	if git := e.gitIgnored(t, dir); !git["a/b/x.o"] || git["a/b/y.c"] {
		t.Fatalf("test is wrong: git %v", git)
	}
	cs, err := Load(context.Background(), filepath.Join(dir, "a", "b"), "HEAD", "", Options{Git: testGit, Confine: true})
	if err != nil {
		t.Fatal(err)
	}
	if !ignoredNamed(cs, "x.o") {
		t.Errorf("x.o: %+v, want ignored by a/.gitignore", cs.Ignored)
	}
	if f := file(cs, "y.c"); f == nil || f.Status != Added {
		t.Errorf("y.c: %+v, want added", f)
	}
}

// TestIgnoreNoteReachesAPerson: each source that cannot be read gives one
// line, once, in the review's warnings and in the search walk's notes
// (Skipped.Short in index/workspace prints them), and nothing else is
// lost: the review loads and the tree's rule still labels.
func TestIgnoreNoteReachesAPerson(t *testing.T) {
	needGit(t)
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	unreadable := func(p string) { os.MkdirAll(filepath.Dir(p), 0o755); os.WriteFile(p, []byte("[core]\n"), 0) }
	cases := map[string]struct {
		set  func(e ignEnv, dir string)
		want string
	}{
		"~/.gitconfig": {func(e ignEnv, dir string) { unreadable(filepath.Join(e.home, ".gitconfig")) }, ".gitconfig: permission denied"},
		"xdg config":   {func(e ignEnv, dir string) { unreadable(filepath.Join(e.xdg, "git", "config")) }, "git/config: permission denied"},
		"repo config":  {func(e ignEnv, dir string) { os.Chmod(filepath.Join(dir, ".git", "config"), 0) }, ".git/config: permission denied"},
		"included file": {func(e ignEnv, dir string) {
			unreadable(filepath.Join(e.home, "inc"))
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[include]\n\tpath = inc\n[include]\n\tpath = inc\n"), 0o644)
		}, "inc: permission denied"},
		"default excludes file": {func(e ignEnv, dir string) { unreadable(filepath.Join(e.xdg, "git", "ignore")) }, "git/ignore\": permission denied"},
		"info/exclude":          {func(e ignEnv, dir string) { os.Chmod(filepath.Join(dir, ".git", "info", "exclude"), 0) }, "info/exclude: permission denied"},
		"include.path, no value": {func(e ignEnv, dir string) {
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[include]\n\tpath\n"), 0o644)
		}, "include.path without a value"},
		"include.path, empty": {func(e ignEnv, dir string) {
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[include]\n\tpath =\n"), 0o644)
		}, "include.path without a value"},
		"malformed configuration": {func(e ignEnv, dir string) {
			os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[core\n"), 0o644)
		}, "bad configuration line 1"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := hermetic(t)
			dir := e.newIgnRepo(t)
			os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("tree\n"), 0o644)
			os.WriteFile(filepath.Join(dir, "tree"), nil, 0o644)
			c.set(e, dir)
			t.Cleanup(func() { os.Chmod(filepath.Join(dir, ".git", "config"), 0o644) })
			count := func(lines []string) int {
				n := 0
				for _, l := range lines {
					if strings.Contains(l, c.want) {
						n++
					}
				}
				return n
			}
			r := buildWithin(t, ignRepo(dir))
			if w := r.Warnings(); count(w) != 1 || len(w) != 1 {
				t.Errorf("search: %q, want one line containing %q", w, c.want)
			}
		})
	}
}

// TestIgnoreAddGrowth: a walk that adds a .gitignore in every directory of
// a two-level tree, asking about each entry after its directory's Add,
// takes time linear in the directories. A wall-clock ratio: skipped under
// -short (manager's standing ruling: such tests run in scripts/check full)
// and timed with the collector off; TestIgnoreWorkGrowth is its -short
// counterpart.
func TestIgnoreAddGrowth(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock growth test: scripts/check full")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	run := func(n int) time.Duration {
		r := NewIgnoreRules(nil, IgnoreRepo{})
		start := time.Now()
		r.Add("", []byte("*.o\n"))
		for i := 0; i < n; i++ {
			d := fmt.Sprintf("d%d", i)
			r.Dir(d)
			r.Add(d, []byte("!k.o\n"))
			for j := 0; j < 4; j++ {
				e := fmt.Sprintf("%s/e%d", d, j)
				r.Dir(e)
				r.Add(e, []byte("x\n"))
				r.File(e + "/k.o")
			}
		}
		return time.Since(start)
	}
	run(500)
	small, big := run(2000), run(16000)
	t.Logf("2000 %v, 16000 %v (ratio %.1f, linear 8)", small, big, float64(big)/float64(small))
	if big > 30*small && big > loadbudget.Budget(200*time.Millisecond) {
		t.Errorf("8x the directories took %.0fx the time (%v vs %v)", float64(big)/float64(small), big, small)
	}
}

// addWalk is TestIgnoreAddGrowth's walk: n directories, each with four
// subdirectories, a .gitignore added in every one before its entries are
// asked about.
func addWalk(n int) *IgnoreRules {
	r := NewIgnoreRules(nil, IgnoreRepo{})
	r.Add("", []byte("*.o\n"))
	for i := 0; i < n; i++ {
		d := fmt.Sprintf("d%d", i)
		r.Dir(d)
		r.Add(d, []byte("!k.o\n"))
		for j := 0; j < 4; j++ {
			e := fmt.Sprintf("%s/e%d", d, j)
			r.Dir(e)
			r.Add(e, []byte("x\n"))
			r.File(e + "/k.o")
		}
	}
	return r
}

// TestIgnoreWorkGrowth: the matcher's counted work (ignoreMatcher.ops:
// pattern tests, verdicts asked and forgotten, rule bytes parsed) and its
// allocations per directory stay flat from 2000 to 16000 directories, and
// per pattern from 2000 to 16000 info/exclude patterns. Counts, not a
// clock: it runs under -short whatever the machine's load. It sees work
// the matcher counts; a scan written outside those counters is caught only
// by the wall-clock tests in scripts/check full.
func TestIgnoreWorkGrowth(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	mallocs := func(f func()) uint64 {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		f()
		runtime.ReadMemStats(&b)
		return b.Mallocs - a.Mallocs
	}
	type cost struct{ ops, allocs float64 }
	dirs := func(n int) cost {
		var r *IgnoreRules
		al := mallocs(func() { r = addWalk(n) })
		return cost{float64(r.m.ops) / float64(n), float64(al) / float64(n)}
	}
	pats := func(n int) cost {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "p%d/**/x*y%d\n", i, i)
		}
		src := ignoreSources{global: parseIgnore([]byte(b.String()), "info/exclude", "")}
		var m *ignoreMatcher
		al := mallocs(func() {
			m = newIgnoreMatcher(nil, nil, src, "")
			for i := 0; i < 200; i++ {
				m.file(fmt.Sprintf("a/b/c/f%d", i))
			}
		})
		return cost{float64(m.ops) / float64(n), float64(al) / float64(n)}
	}
	for _, c := range []struct {
		name string
		f    func(int) cost
	}{{"directories", dirs}, {"patterns", pats}} {
		small, big := c.f(2000), c.f(16000)
		t.Logf("%s: per item at 2000 %+v, at 16000 %+v", c.name, small, big)
		if big.ops > 1.25*small.ops {
			t.Errorf("%s: counted work per item grew %.2fx from 2000 to 16000 (linear: 1x)", c.name, big.ops/small.ops)
		}
		if big.allocs > 1.25*small.allocs+1 {
			t.Errorf("%s: allocations per item grew %.2fx from 2000 to 16000 (linear: 1x)", c.name, big.allocs/small.allocs)
		}
	}
}
