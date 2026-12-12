// Package testgit configures git invocations in tests so that:
//
//  1. git 2.54+ does not launch detached `git maintenance run --auto` or
//     `git gc --auto` processes that repack loose objects mid-test; and
//  2. inherited GIT_* environment variables (GIT_DIR, GIT_WORK_TREE,
//     GIT_INDEX_FILE, GIT_OBJECT_DIRECTORY, GIT_COMMON_DIR, GIT_NAMESPACE,
//     etc., as exported by `git bisect run` or git hooks) cannot steer test
//     fixtures or child processes into the caller's repository.
//
// Rule: every test and test fixture in this repo that spawns git must go
// through Command, CommandContext, CommandPath, or CommandPathContext (which
// set cmd.Env via Env), and never overwrite cmd.Env with raw os.Environ().
// Every Go test package in the repository calls ClearInherited() first in
// TestMain. Shell scripts mentioning git source scripts/internal/gitenv.sh;
// interpreter scripts (python, perl, ruby, node) mentioning git clear GIT_*
// and carry a `gitenv: cleared` comment. Product code (including
// cmd/miniharness) uses review/gitguard instead of this package.
//
// Both Env and ClearInherited drop every GIT_* variable except
// GIT_CONFIG_NOSYSTEM, GIT_CONFIG_GLOBAL, GIT_CONFIG_SYSTEM and GIT_EXEC_PATH,
// the same set review/gitguard.Env() keeps.
//
// Only tests import this package.
package testgit

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// dropGitEnv reports whether env key should be stripped when sanitizing
// inherited GIT_* variables. It keeps the same four variables as
// review/gitguard.Env().
func dropGitEnv(key string) bool {
	if runtime.GOOS == "windows" {
		key = strings.ToUpper(key)
	}
	if !strings.HasPrefix(key, "GIT_") {
		return false
	}
	switch key {
	case "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_EXEC_PATH":
		return false
	default:
		return true
	}
}

// Env returns os.Environ() with every GIT_* variable removed except
// GIT_CONFIG_NOSYSTEM, GIT_CONFIG_GLOBAL, GIT_CONFIG_SYSTEM and GIT_EXEC_PATH,
// followed by any explicit extra entries.
func Env(extra ...string) []string {
	raw := os.Environ()
	env := make([]string, 0, len(raw)+len(extra))
	for _, kv := range raw {
		k, _, _ := strings.Cut(kv, "=")
		if dropGitEnv(k) {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// ClearInherited removes from this process's environment every GIT_* variable
// except GIT_CONFIG_NOSYSTEM, GIT_CONFIG_GLOBAL, GIT_CONFIG_SYSTEM and
// GIT_EXEC_PATH. Call it from TestMain so tests, fixtures, and any
// subprocesses they spawn (built binaries, helper scripts) cannot inherit
// steering variables from git bisect or git hooks.
func ClearInherited() {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if dropGitEnv(k) {
			_ = os.Unsetenv(k)
		}
	}
}

// Args prepends -c gc.auto=0 and -c maintenance.auto=false to args.
func Args(args ...string) []string {
	out := make([]string, 0, 4+len(args))
	out = append(out, "-c", "gc.auto=0", "-c", "maintenance.auto=false")
	return append(out, args...)
}

// Command returns an *exec.Cmd for git running in dir (when non-empty)
// with automatic gc and maintenance disabled and Env() applied.
func Command(dir string, args ...string) *exec.Cmd {
	return CommandPath("git", dir, args...)
}

// CommandContext is Command with a context.
func CommandContext(ctx context.Context, dir string, args ...string) *exec.Cmd {
	return CommandPathContext(ctx, "git", dir, args...)
}

// CommandPath is Command using an explicit git executable path (for tests that
// resolved git via LookPath before modifying PATH).
func CommandPath(git, dir string, args ...string) *exec.Cmd {
	cmd := exec.Command(git, Args(args...)...)
	cmd.Dir = dir
	cmd.Env = Env()
	return cmd
}

// CommandPathContext is CommandPath with a context.
func CommandPathContext(ctx context.Context, git, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, git, Args(args...)...)
	cmd.Dir = dir
	cmd.Env = Env()
	return cmd
}
