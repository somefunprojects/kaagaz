package changeset_test

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// These tests measure against the design's performance targets (D4) and
// run the loader on real repositories. They log numbers and check
// correctness; they do not fail on time, which depends on the machine.

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	// No background maintenance: a detached `git gc --auto` still writing
	// below .git made the test's cleanup fail now that loads are quick.
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func goroot(t *testing.T) string {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// editLines changes about one line in every n of src, keeping the rest.
func editLines(rng *rand.Rand, src []byte, n int) ([]byte, int) {
	lines := bytes.SplitAfter(src, []byte("\n"))
	changed := 0
	for i := range lines {
		if rng.IntN(n) == 0 {
			lines[i] = fmt.Appendf(nil, "\t// edited %d %d\n", i, rng.Uint32())
			changed++
		}
	}
	return bytes.Join(lines, nil), changed
}

type measured struct {
	files, changes, hunks int
	load, verify          time.Duration
}

func measure(t *testing.T, dir, base, target string, o changeset.Options) measured {
	t.Helper()
	ctx := context.Background()
	if target == "" {
		o.Git = gitsource.Git
	}
	start := time.Now()
	cs, err := changeset.Load(ctx, dir, base, target, o)
	if err != nil {
		t.Fatal(err)
	}
	m := measured{files: len(cs.Files), load: time.Since(start)}
	start = time.Now()
	if err := cs.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	m.verify = time.Since(start)
	for _, c := range cs.Changes() {
		m.changes++
		if c.Kind == changeset.KindHunk {
			m.hunks++
		}
	}
	if _, err := cs.CrossCheck(ctx); err != nil {
		t.Fatalf("CrossCheck: %v", err)
	}
	return m
}

// TestPerformance500Files: 500 Go files from GOROOT, every one edited
// (about one line in eight), loaded working tree against HEAD. Target
// (D4): load + diff + verify of a 500-file change set with about 60k
// changed lines in 600 ms.
func TestPerformance500Files(t *testing.T) {
	if testing.Short() {
		t.Skip("performance")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q", ".")
	var files []string
	filepath.WalkDir(filepath.Join(goroot(t), "src"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") && !strings.Contains(p, "testdata") && len(files) < 500 {
			if fi, err := d.Info(); err == nil && fi.Size() > 4000 && fi.Size() < 200_000 {
				files = append(files, p)
			}
		}
		return nil
	})
	if len(files) < 500 {
		t.Fatalf("only %d GOROOT files", len(files))
	}
	for i, p := range files {
		data, _ := os.ReadFile(p)
		dst := filepath.Join(dir, fmt.Sprintf("d%02d", i%50), fmt.Sprintf("f%03d.go", i))
		os.MkdirAll(filepath.Dir(dst), 0o755)
		os.WriteFile(dst, data, 0o644)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	rng := rand.New(rand.NewPCG(1, 1))
	total, changed := 0, 0
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
			data, _ := os.ReadFile(p)
			out, n := editLines(rng, data, 8)
			changed += n
			total += bytes.Count(data, []byte("\n"))
			os.WriteFile(p, out, 0o644)
		}
		return nil
	})
	m := measure(t, dir, "HEAD", "", changeset.Options{})
	m2 := measure(t, dir, "HEAD", "", changeset.Options{}) // warm
	t.Logf("500 files, %d lines, %d changed: %d files, %d changes (%d hunks); cold load %v + verify %v; warm load %v + verify %v (target 600 ms)",
		total, changed, m.files, m.changes, m.hunks, m.load.Round(time.Millisecond), m.verify.Round(time.Millisecond),
		m2.load.Round(time.Millisecond), m2.verify.Round(time.Millisecond))
}

// TestPerformanceLargeFile: one 100k-line file, 5% of lines changed, and
// then every line changed. Targets (D4): 120 ms for 5%; the worst case is
// deadline-bounded, coarse but exact, in 2 s.
func TestPerformanceLargeFile(t *testing.T) {
	if testing.Short() {
		t.Skip("performance")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q", ".")
	var src []byte
	var corpus [][]byte
	filepath.WalkDir(filepath.Join(goroot(t), "src", "net"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
			data, _ := os.ReadFile(p)
			corpus = append(corpus, bytes.SplitAfter(data, []byte("\n"))...)
		}
		return nil
	})
	for i := 0; bytes.Count(src, []byte("\n")) < 100_000; i++ {
		src = append(src, corpus[i%len(corpus)]...)
	}
	os.WriteFile(filepath.Join(dir, "big.go"), src, 0o644)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	rng := rand.New(rand.NewPCG(2, 2))
	for _, c := range []struct {
		name  string
		every int
	}{{"5% changed", 20}, {"all changed", 1}} {
		out, n := editLines(rng, src, c.every)
		os.WriteFile(filepath.Join(dir, "big.go"), out, 0o644)
		m := measure(t, dir, "HEAD", "", changeset.Options{Deadline: 2 * time.Second})
		t.Logf("100k-line file, %s (%d lines, %d bytes): %d hunks; load %v, verify %v",
			c.name, n, len(out), m.hunks, m.load.Round(time.Millisecond), m.verify.Round(time.Millisecond))
	}
}

// TestReferenceRepositories copies reference checkouts from refs/ (optional,
// git-ignored) into a temporary directory, never touching refs/, makes
// scripted edits of every kind there, and loads and checks the change set.
// $KAAGAZ_BIG=1 adds microsoft_vscode (about 20k files).
func TestReferenceRepositories(t *testing.T) {
	if testing.Short() {
		t.Skip("copies repositories")
	}
	names := []string{"golang_tools", "helix-editor_helix"}
	if os.Getenv("KAAGAZ_BIG") != "" {
		names = append(names, "microsoft_vscode")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			src := filepath.Join("..", "..", "refs", name)
			if _, err := os.Stat(filepath.Join(src, ".git")); err != nil {
				t.Skip("no refs/" + name)
			}
			dir := filepath.Join(t.TempDir(), name)
			if out, err := exec.Command("cp", "-R", src, dir).CombinedOutput(); err != nil {
				t.Fatalf("cp: %v %s", err, out)
			}
			tracked := strings.Split(strings.TrimRight(git(t, dir, "ls-files", "-z"), "\x00"), "\x00")
			var text []string
			for _, p := range tracked {
				fi, err := os.Lstat(filepath.Join(dir, p))
				if err == nil && fi.Mode().IsRegular() && fi.Size() > 200 && fi.Size() < 100_000 {
					text = append(text, p)
				}
			}
			slices.Sort(text)
			rng := rand.New(rand.NewPCG(3, 3))
			unchangedLoad := measure(t, dir, "HEAD", "", changeset.Options{Deadline: 2 * time.Second})
			if unchangedLoad.files != 0 {
				t.Fatalf("a fresh copy differs from HEAD in %d files", unchangedLoad.files)
			}
			edits := map[string]int{}
			for i, p := range text {
				full := filepath.Join(dir, p)
				data, err := os.ReadFile(full)
				if err != nil || bytes.IndexByte(data, 0) >= 0 {
					continue
				}
				switch {
				case i%25 == 0:
					out, _ := editLines(rng, data, 10)
					os.WriteFile(full, out, 0o644)
					edits["modify"]++
				case i%97 == 1 && edits["rename"] < 5:
					os.MkdirAll(filepath.Join(dir, "moved"), 0o755)
					os.Rename(full, filepath.Join(dir, "moved", fmt.Sprintf("%d-%s", i, filepath.Base(p))))
					edits["rename"]++
				case i%97 == 2 && edits["delete"] < 5:
					os.Remove(full)
					edits["delete"]++
				case i%97 == 3 && edits["eol"] < 2 && !bytes.Contains(data, []byte("\r")):
					os.WriteFile(full, bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")), 0o644)
					edits["eol"]++
				case i%97 == 4 && edits["chmod"] < 2:
					os.Chmod(full, 0o755)
					edits["chmod"]++
				case i%97 == 5 && edits["copy"] < 3:
					out, _ := editLines(rng, data, 30)
					os.WriteFile(filepath.Join(dir, fmt.Sprintf("copy-%d-%s", i, filepath.Base(p))), out, 0o644)
					edits["copy"]++
				}
			}
			os.WriteFile(filepath.Join(dir, "added.bin"), []byte("\x00\x01binary"), 0o644)
			m := measure(t, dir, "HEAD", "", changeset.Options{Deadline: 2 * time.Second})
			cs, err := changeset.Load(context.Background(), dir, "HEAD", "", changeset.Options{Git: gitsource.Git, Deadline: 2 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			status := map[string]int{}
			for _, f := range cs.Files {
				status[f.Status.String()]++
			}
			t.Logf("%s: %d tracked files; edits %v; %d changed files %v; %d changes (%d hunks); load %v (unchanged tree: %v), verify %v",
				name, len(tracked), edits, m.files, status, m.changes, m.hunks, m.load.Round(time.Millisecond),
				unchangedLoad.load.Round(time.Millisecond), m.verify.Round(time.Millisecond))
			if status["renamed"] < edits["rename"] {
				t.Errorf("%d renames found, %d made", status["renamed"], edits["rename"])
			}
		})
	}
}

// TestVSCodeTimings ($KAAGAZ_BIG=1, refs/microsoft_vscode present) times
// Load on a copy of vscode (about 21,000 files): unchanged, and with 2,000
// changed files (1,700 edited, 150 deleted, 150 added), each twice (there
// is no stat cache, R16).
func TestVSCodeTimings(t *testing.T) {
	if os.Getenv("KAAGAZ_BIG") == "" {
		t.Skip("set KAAGAZ_BIG=1")
	}
	src := filepath.Join("..", "..", "refs", "microsoft_vscode")
	if _, err := os.Stat(filepath.Join(src, ".git")); err != nil {
		t.Skip("no refs/microsoft_vscode")
	}
	dir := filepath.Join(t.TempDir(), "vscode")
	if out, err := exec.Command("cp", "-Rc", src, dir).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
	ctx := context.Background()
	timeLoad := func(name string, o changeset.Options) *changeset.ChangeSet {
		start := time.Now()
		o.Git = gitsource.Git
		cs, err := changeset.Load(ctx, dir, "HEAD", "", o)
		if err != nil {
			t.Fatal(err)
		}
		inView := 0
		for _, f := range cs.Files {
			if f.Status != changeset.WorktreeOnly && f.Status != changeset.Ignored {
				inView++
			}
		}
		t.Logf("%-34s %4d file changes (%4d in git's view), %6d atoms: %v", name, len(cs.Files), inView, len(cs.Changes()), time.Since(start).Round(time.Millisecond))
		return cs
	}
	cs := timeLoad("unchanged", changeset.Options{})
	timeLoad("unchanged (again)", changeset.Options{})
	if err := cs.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	var files []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(p, "/.git/") && strings.HasSuffix(p, ".ts") {
			files = append(files, p)
		}
		return nil
	})
	slices.Sort(files)
	for i, p := range files[:1850] {
		if i < 1700 {
			f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString("\n// edited\n")
			f.Close()
		} else {
			os.Remove(p)
		}
	}
	for i := range 150 {
		os.MkdirAll(filepath.Join(dir, "zz_new", fmt.Sprint(i%10)), 0o755)
		os.WriteFile(filepath.Join(dir, "zz_new", fmt.Sprint(i%10), fmt.Sprintf("n%d.txt", i)), fmt.Appendf(nil, "new %d\n", i), 0o644)
	}
	cs = timeLoad("2,000 changed", changeset.Options{})
	timeLoad("2,000 changed (again)", changeset.Options{})
	start := time.Now()
	if err := cs.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	t.Logf("verify, 2,000 changed: %v", time.Since(start).Round(time.Millisecond))
}
