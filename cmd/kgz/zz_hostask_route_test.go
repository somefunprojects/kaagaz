package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runDispatch(cwd string, args ...string) (code int, windowed bool, stdout, stderr string) {
	var out, errb bytes.Buffer
	env := clientEnv{
		getenv: func(string) string { return "" },
		cwd:    cwd,
		stdin:  strings.NewReader(""),
		stdout: &out,
		stderr: &errb,
		dir:    cwd,
	}
	code = dispatch(args, env, func() { windowed = true })
	return code, windowed, out.String(), errb.String()
}

// TestZZHostaskRouteMultiArgUnknownSubcommand proves that unknown subcommands
// followed by arguments (e.g. "kgz comments a.go:1 fix" at a repo root that has
// a comments/ directory, "kgz files foo" when files exists, or "kgz review.text --all")
// currently route to windowMain instead of printing usage and exiting 2.
// Standalone windowMain accepts at most one positional FILE, never multiple args.
func TestZZHostaskRouteMultiArgUnknownSubcommand(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "comments"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "files"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
	}{
		{"comments_dir_with_args", []string{"comments", "a.go:1", "fix this"}},
		{"existing_file_with_extra_arg", []string{"files", "extra"}},
		{"dotted_typo_with_flag", []string{"review.text", "--all"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := runDispatch(dir, tc.args...)
			if windowed {
				t.Fatalf("kgz %s started windowMain, want unknown-command refusal", strings.Join(tc.args, " "))
			}
			if code != exitUsage || stdout != "" {
				t.Fatalf("kgz %s: exit %d stdout=%q stderr=%q, want exit %d", strings.Join(tc.args, " "), code, stdout, stderr, exitUsage)
			}
			if !strings.Contains(stderr, "unknown command") || !strings.Contains(stderr, "kgz open") {
				t.Fatalf("kgz %s: stderr missing unknown command + usage:\n%s", strings.Join(tc.args, " "), stderr)
			}
		})
	}
}

// TestZZHostaskRouteRefTypoAndNonPathArgsNeverOpenWindow checks inputs that are
// never valid standalone file arguments yet currently route to windowMain:
//   - "kgz a.go:10" (omitted "open"; filepath.Ext returns ".go:10")
//   - "kgz -" and "kgz -- unknown" (leading "-" bypasses routeUnknown)
//   - "kgz rev\iew" on POSIX (backslash treated as path separator)
func TestZZHostaskRouteRefTypoAndNonPathArgsNeverOpenWindow(t *testing.T) {
	emptyDir := t.TempDir()
	cases := []struct {
		name string
		args []string
	}{
		{"ref_without_open", []string{"a.go:10"}},
		{"single_dash", []string{"-"}},
		{"double_dash_unknown", []string{"--", "unknown"}},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name string
			args []string
		}{"backslash_typo_posix", []string{`rev\iew`}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, windowed, _, stderr := runDispatch(emptyDir, tc.args...)
			if windowed {
				t.Fatalf("kgz %s started windowMain instead of refusing", strings.Join(tc.args, " "))
			}
			if code != exitUsage || !strings.Contains(stderr, "unknown command") {
				t.Fatalf("kgz %s: exit %d stderr=%q, want exit %d with unknown command", strings.Join(tc.args, " "), code, stderr, exitUsage)
			}
		})
	}
}

// TestZZHostaskRouteDottedSubcommandTypoNeverOpensWindow checks that dotted
// subcommand typos (such as "kgz review.text" or missing "kgz tour.md") do not
// launch a standalone editor window on a nonexistent file.
func TestZZHostaskRouteDottedSubcommandTypoNeverOpensWindow(t *testing.T) {
	emptyDir := t.TempDir()
	for _, arg := range []string{"review.text", "tour.md"} {
		t.Run(arg, func(t *testing.T) {
			code, windowed, stdout, stderr := runDispatch(emptyDir, arg)
			if windowed {
				t.Fatalf("kgz %s (missing in cwd) started windowMain, want unknown-command refusal", arg)
			}
			if code != exitUsage || stdout != "" || !strings.Contains(stderr, "unknown command") {
				t.Fatalf("kgz %s: exit %d stdout=%q stderr=%q, want exit %d with unknown command", arg, code, stdout, stderr, exitUsage)
			}
		})
	}
}
