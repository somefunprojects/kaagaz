package changeset

import (
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

// Reviewer (R104 ignored paths): git is the oracle. On random trees with
// nested .gitignore files, negations, info/exclude and core.excludesFile,
// force-added files and modified tracked files:
//   - every path `git status --porcelain -uall` reports has a row (itself,
//     or a folder row holding it); nothing git reports is hidden;
//   - no path `git ls-files -o -i --exclude-standard` lists is a row, and
//     each is named in cs.Ignored (itself or under a named folder);
//   - every name in cs.Ignored is something git ignores: a file in git's
//     ignored list, a folder all of whose files git ignores and none of
//     which git tracks.

func zzRevGitList(r *repoT, args ...string) []string {
	r.t.Helper()
	out := r.git(append([]string{"-c", "core.quotepath=off"}, args...)...)
	var ps []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			ps = append(ps, norm.NFC.String(p))
		}
	}
	return ps
}

// zzRevStatusPaths is every path git status reports (untracked files one
// by one), with renames split.
func zzRevStatusPaths(r *repoT) []string {
	ents := zzRevGitList(r, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	var out []string
	for _, e := range ents {
		if len(e) < 4 {
			continue
		}
		out = append(out, e[3:])
	}
	return out
}

func zzRevRowFor(cs *ChangeSet, p string) bool {
	for _, f := range cs.Files {
		for _, q := range []string{f.NewPath, f.OldPath} {
			q = norm.NFC.String(q)
			if q == "" {
				continue
			}
			if q == p || strings.HasSuffix(q, "/") && strings.HasPrefix(p, q) {
				return true
			}
		}
	}
	return false
}

func zzRevNamed(cs *ChangeSet, p string) bool {
	for _, x := range cs.Ignored {
		q := norm.NFC.String(x.Path)
		if q == p || strings.HasSuffix(q, "/") && strings.HasPrefix(p, q) {
			return true
		}
	}
	return false
}

var zzRevPatterns = []string{
	"*.o", "!keep.o", "zbuild/", "/za/zx/", "zlogs", "zgen/*", "!zgen/m.txt",
	"**/zx/*.log", "*.log", "!*.txt", "zb/**", "#comment", "m.txt", "zx/",
	"!zbuild/", "/zgen", "z*/n.log", "zcafé/", "zb/*/", "!zb/keep.o", "?.go",
	"**/zdeep/", "!/zlogs", "k.o ", "\\#h.o", "zx/**/k.o", "*.txt", "!zx/",
}

var zzRevDirs = []string{"za", "zb", "zbuild", "zgen", "zlogs", "zx", "zcafé", "zdeep", "zb/zx", "za/zx", "zb/zdeep/zx",
	"zgen/zbuild", "zcafé/zlogs", "zx/zx", "za/zb/zgen", "zbuild/zx"}
var zzRevFiles = []string{"k.o", "m.txt", "keep.o", "n.log", "z.go", "a.go", "#h.o", "q.txt"}

func zzRevRandTree(t *testing.T, rng *rand.Rand) (*repoT, map[string]string) {
	r := newRepoT(t)
	r.git("config", "core.precomposeunicode", "true")
	pick := func(n int) []string {
		var out []string
		for range n {
			out = append(out, zzRevPatterns[rng.Intn(len(zzRevPatterns))])
		}
		return out
	}
	files := map[string]string{}
	put := func(p, s string) {
		r.write(p, s)
		files[p] = s
	}
	put(".gitignore", strings.Join(pick(1+rng.Intn(5)), "\n")+"\n")
	for _, d := range zzRevDirs {
		if rng.Intn(4) == 0 {
			put(d+"/.gitignore", strings.Join(pick(1+rng.Intn(3)), "\n")+"\n")
		}
	}
	os.WriteFile(filepath.Join(r.dir, ".git", "info", "exclude"), []byte(strings.Join(pick(rng.Intn(3)), "\n")+"\n"), 0o644)
	ex := filepath.Join(t.TempDir(), "excludes")
	os.WriteFile(ex, []byte(strings.Join(pick(rng.Intn(3)), "\n")+"\n"), 0o644)
	r.git("config", "core.excludesFile", ex)
	all := []string{}
	for _, d := range append([]string{""}, zzRevDirs...) {
		for _, f := range zzRevFiles {
			if rng.Intn(3) == 0 {
				all = append(all, path.Join(d, f))
			}
		}
	}
	for _, p := range all {
		put(p, "v1 "+p+"\n")
	}
	r.git("add", "-A")
	// force-add some (ignored or not)
	for _, p := range all {
		if rng.Intn(6) == 0 {
			r.git("add", "-f", "--", p)
		}
	}
	r.git("commit", "-q", "--allow-empty", "-m", "c")
	return r, files
}

func zzRevMutate(r *repoT, rng *rand.Rand, files map[string]string, round int) {
	// Manager (2026-11-27): sorted, so "seed N" reproduces one tree (map order varied per run).
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if strings.HasSuffix(p, ".gitignore") {
			continue
		}
		switch rng.Intn(5) {
		case 0:
			r.write(p, fmt.Sprintf("v%d %s\n", round+2, p))
		case 1:
			os.Remove(filepath.Join(r.dir, p))
		}
	}
	for _, d := range append([]string{""}, zzRevDirs...) {
		for _, f := range zzRevFiles {
			p := path.Join(d, f)
			if _, ok := files[p]; !ok && rng.Intn(4) == 0 {
				r.write(p, fmt.Sprintf("new%d %s\n", round, p))
			}
		}
	}
	// sometimes a staged force-add of a new file
	if rng.Intn(2) == 0 {
		p := path.Join(zzRevDirs[rng.Intn(len(zzRevDirs))], "forced.o")
		r.write(p, "forced\n")
		r.git("add", "-f", "--", p)
	}
}

func zzRevCheckOracle(t *testing.T, r *repoT, cs *ChangeSet, label string) {
	t.Helper()
	ign := zzRevGitList(r, "ls-files", "-z", "-o", "-i", "--exclude-standard")
	ignSet := map[string]bool{}
	for _, p := range ign {
		ignSet[p] = true
	}
	tracked := zzRevGitList(r, "ls-files", "-z")
	untrackedNotIgn := zzRevGitList(r, "ls-files", "-z", "-o", "--exclude-standard")
	t.Logf("%s: git ignores %d, status %d, named %d, rows %d", label, len(ign), len(zzRevStatusPaths(r)), len(cs.Ignored), len(cs.Files))
	fails := 0
	fail := func(f string, a ...any) {
		fails++
		if fails <= 8 {
			t.Errorf(label+": "+f, a...)
		}
	}
	for _, p := range zzRevStatusPaths(r) {
		if !zzRevRowFor(cs, p) {
			fail("git status reports %q, the review has no row for it", p)
		}
	}
	for _, p := range ign {
		if zzRevRowFor(cs, p) {
			fail("git ignores %q, the review shows it as a row", p)
		}
		if !zzRevNamed(cs, p) {
			fail("git ignores %q, the review does not name it", p)
		}
	}
	for _, x := range cs.Ignored {
		q := norm.NFC.String(x.Path)
		if !strings.HasSuffix(q, "/") {
			if !ignSet[q] {
				fail("named ignored %q, which git does not list as ignored", q)
			}
			continue
		}
		any := false
		for _, p := range ign {
			any = any || strings.HasPrefix(p, q)
		}
		for _, p := range append(slices.Clone(tracked), untrackedNotIgn...) {
			if strings.HasPrefix(p, q) {
				fail("named ignored folder %q holds %q, which git tracks or shows as untracked", q, p)
			}
		}
		_ = any
	}
	if fails > 0 {
		t.Logf("%s: rows:\n%.3000s\nignored named: %.1000v\ngit ignored: %q", label, dump(cs), cs.Ignored, ign[:min(len(ign), 12)])
		for _, g := range []string{".gitignore"} {
			b, _ := os.ReadFile(filepath.Join(r.dir, g))
			t.Logf("%s: %q", g, b)
		}
	}
}

func TestZZRevIgnoredOracleRandomTrees(t *testing.T) {
	n := 40
	if testing.Short() {
		n = 25
	}
	for seed := 1; seed <= n; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		r, files := zzRevRandTree(t, rng)
		zzRevMutate(r, rng, files, 0)
		cs := r.load("HEAD")
		zzRevCheckOracle(t, r, cs, fmt.Sprintf("seed %d HEAD", seed))
		if t.Failed() {
			return
		}
	}
}
