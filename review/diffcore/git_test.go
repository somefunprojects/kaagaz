package diffcore

import (
	"bytes"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// TestGitDifferential compares Diff with `git diff --no-index --histogram`
// on real Go files, each paired with a version carrying realistic edits:
// moved, inserted and deleted functions, renamed identifiers, reindented
// blocks and changed lines. The files come from GOROOT/src, which every Go
// installation has, and, when present, from the reference checkouts under
// refs/ (git-ignored) as a second corpus.
//
// Exactness is required (checkDiff). Hunk counts are only compared and
// reported: ours align on whitespace-insensitive keys and merge hunks split
// by a lone "}", so they legitimately differ from git's.
func TestGitDifferential(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	n := 400
	if testing.Short() {
		n = 40 // 400 and the refs/ corpus in scripts/check full
	}
	t.Run("goroot", func(t *testing.T) {
		files := corpus(filepath.Join(goroot(t), "src"), n)
		if len(files) == 0 {
			t.Fatal("no Go files under GOROOT/src")
		}
		gitDifferential(t, git, files)
	})
	t.Run("refs", func(t *testing.T) {
		if testing.Short() {
			t.Skip("second corpus; full tier")
		}
		files := corpus(filepath.Join("..", "..", "refs"), 400)
		if len(files) == 0 {
			t.Skip("no refs/ checkout")
		}
		gitDifferential(t, git, files)
	})
}

// goroot returns the Go installation running the tests.
func goroot(t *testing.T) string {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatalf("go env GOROOT: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func gitDifferential(t *testing.T, git string, files []string) {
	dir := t.TempDir()
	env := testgit.Env("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "HOME="+dir)
	pa, pb := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")

	r := rand.New(rand.NewPCG(2026, 11))
	var better, equal, worse, ours, theirs int
	for _, path := range files {
		a, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		b := mutateGo(r, a)
		res := checkDiff(t, a, b, Options{})

		if err := os.WriteFile(pa, a, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pb, b, 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := testgit.CommandPath(git, dir, "diff", "--no-index", "--histogram", "-U0", "--no-color", "--no-ext-diff", "a.go", "b.go")
		cmd.Env = env
		out, err := cmd.Output()
		if ee, ok := err.(*exec.ExitError); err != nil && !(ok && ee.ExitCode() == 1) {
			t.Fatalf("git diff: %v", err)
		}
		n := bytes.Count(out, []byte("\n@@ "))
		ours += len(res.Hunks)
		theirs += n
		switch {
		case len(res.Hunks) < n:
			better++
		case len(res.Hunks) == n:
			equal++
		default:
			worse++
		}
	}
	t.Logf("%d file pairs: hunk count vs git --histogram: %d fewer, %d equal, %d more; total hunks %d vs %d",
		len(files), better, equal, worse, ours, theirs)
}

// corpus returns up to n Go files under root, spread evenly over the sorted
// list of all of them, or none if root does not exist.
func corpus(root string, n int) []string {
	var all []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "vendor" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") {
			all = append(all, path)
		}
		return nil
	})
	if err != nil || len(all) == 0 {
		return nil
	}
	slices.Sort(all)
	var picked []string
	for i := range n {
		picked = append(picked, all[i*len(all)/n])
	}
	return slices.Compact(picked)
}

var identRE = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]{3,}\b`)

// mutateGo applies 1 to 4 realistic edits to a Go source file.
func mutateGo(r *rand.Rand, src []byte) []byte {
	lines := strings.SplitAfter(string(src), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	// funcs returns the [start, end) line ranges of top-level functions.
	funcs := func() [][2]int {
		var fs [][2]int
		for i := 0; i < len(lines); i++ {
			if !strings.HasPrefix(lines[i], "func ") {
				continue
			}
			for j := i; j < len(lines); j++ {
				if strings.HasPrefix(lines[j], "}") {
					fs = append(fs, [2]int{i, j + 1})
					i = j
					break
				}
			}
		}
		return fs
	}
	splice := func(i, j int, ins []string) {
		lines = slices.Concat(lines[:i:i], ins, lines[j:])
	}
	for range 1 + r.IntN(4) {
		fs := funcs()
		switch op := r.IntN(6); {
		case op == 0 && len(fs) > 1: // move a function
			f := fs[r.IntN(len(fs))]
			block := slices.Clone(lines[f[0]:f[1]])
			splice(f[0], f[1], nil)
			to := fs[r.IntN(len(fs))][0]
			to = min(to, len(lines))
			splice(to, to, append(block, "\n"))
		case op == 1: // rename an identifier everywhere
			ids := identRE.FindAllString(strings.Join(lines, ""), -1)
			if len(ids) == 0 {
				continue
			}
			old := ids[r.IntN(len(ids))]
			re := regexp.MustCompile(`\b` + old + `\b`)
			for i := range lines {
				lines[i] = re.ReplaceAllString(lines[i], old+"Renamed")
			}
		case op == 2 && len(lines) > 0: // reindent a block
			i := r.IntN(len(lines))
			for j := i; j < min(len(lines), i+3+r.IntN(20)); j++ {
				if lines[j] != "\n" {
					lines[j] = "\t" + lines[j]
				}
			}
		case op == 3: // insert a function
			at := len(lines)
			if len(fs) > 0 {
				at = fs[r.IntN(len(fs))][0]
			}
			splice(at, at, []string{"func inserted() error {\n", "\tif err := run(); err != nil {\n",
				"\t\treturn err\n", "\t}\n", "\treturn nil\n", "}\n", "\n"})
		case op == 4 && len(fs) > 0: // delete a function
			f := fs[r.IntN(len(fs))]
			splice(f[0], f[1], nil)
		default: // change a few lines
			for range 1 + r.IntN(5) {
				if len(lines) == 0 {
					break
				}
				i := r.IntN(len(lines))
				lines[i] = strings.TrimSuffix(lines[i], "\n") + " // changed\n"
			}
		}
	}
	return []byte(strings.Join(lines, ""))
}
