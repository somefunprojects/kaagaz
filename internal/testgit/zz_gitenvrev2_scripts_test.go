package testgit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Round-2 review (gitenv). The shell half of the guard scan looks only at
// *.sh files. The repo's fixture and measurement scripts have no extension
// (scripts/bigrepo-fixtures, scripts/review-speed, ...), run writing git with
// `git -C <dir>` (checkout, add, commit, reset, worktree add, update-index),
// and do not source scripts/internal/gitenv.sh. `git -C` only changes the
// working directory: an inherited GIT_DIR still picks the repository. (git
// clone does ignore GIT_DIR; checked by hand: the clone lands in its target.)
// Under GIT_DIR=<the shared repo's .git>, bigrepo-fixtures' owner() would
// detach the shared repo's HEAD to 41cd8b88, commit "fixture: generated rows
// (base)" into it, and reset its index; review-speed would add a worktree to it
// and refresh its index.

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// The scan must see a shell script by its shebang, not only by a .sh suffix.
func TestZZGitenvRev2ScanCoversExtensionlessScripts(t *testing.T) {
	root := writeTree(t, map[string]string{
		"scripts/foo-fixtures": "#!/usr/bin/env bash\nset -eu\nt=$1\ngit -C \"$t\" checkout -q --detach \"$2\"\ngit -C \"$t\" commit -q -m fixture\n",
	})
	got, err := scanRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(got, "\n"), "without sourcing scripts/internal/gitenv.sh") {
		t.Fatalf("an extensionless bash fixture script running writing git without gitenv.sh is not reported; findings: %q", got)
	}
}

// The real fixture and measurement scripts that run git must clear the
// inherited GIT_* set. The first two write; the last two only read (a wrong
// HEAD sha in their output labels).
func TestZZGitenvRev2FixtureAndBenchScriptsSourceGitenv(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"scripts/bigrepo-fixtures", // writes: checkout, add, commit, reset via git -C
		"scripts/review-speed",     // writes: worktree add/remove, update-index --refresh
		"scripts/bigrepo-bench",    // reads: rev-parse, diff --quiet
		"scripts/stage2-l0",        // reads: rev-parse
	} {
		t.Run(rel, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), "internal/gitenv.sh") {
				t.Errorf("%s runs git (git -C ...) without sourcing scripts/internal/gitenv.sh; an inherited GIT_DIR picks the repository it acts on", rel)
			}
		})
	}
}

// The command-position check: each script runs git, none sources gitenv.sh.
// None of these forms is in the repo today.
func TestZZGitenvRev2ShellCommandPositionEvasions(t *testing.T) {
	for name, line := range map[string]string{
		"command builtin": `command git init -q "$d"`,
		"xargs":           `printf '%s\n' "$d" | xargs git init -q`,
		"brace group":     `{ git init -q "$d"; }`,
		"while condition": `while git -C "$d" rev-parse; do break; done`,
		"timeout wrapper": `timeout 5 git init -q "$d"`,
		"variable":        `g=git; "$g" init -q "$d"`,
	} {
		t.Run(name, func(t *testing.T) {
			root := writeTree(t, map[string]string{
				"scripts/zz_evade_test.sh": "#!/usr/bin/env bash\nset -eu\nd=$(mktemp -d)\n" + line + "\n",
			})
			got, err := scanRepo(root)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(got, "\n"), "without sourcing scripts/internal/gitenv.sh") {
				t.Errorf("%q runs git without gitenv.sh and is not reported; findings: %q", line, got)
			}
		})
	}
}
