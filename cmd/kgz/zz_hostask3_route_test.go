package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func dispatchHostask3(cwd string, args ...string) (code int, windowed bool, stdout, stderr string) {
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

// TestZZHostask3KnownFlagFollowedByUnknownFlagNeverReachesWindowMain proves
// that routeMain stops inspecting args after args[0] is a known window flag,
// so a known flag followed by an unknown flag still routes to windowMain
// instead of printing usage to stderr and exiting 2.
func TestZZHostask3KnownFlagFollowedByUnknownFlagNeverReachesWindowMain(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		args []string
	}{
		{"bool_flag_then_unknown", []string{"-demo", "-bogus"}},
		{"value_flag_then_unknown", []string{"-size", "16", "-bogus"}},
		{"equals_value_flag_then_double_dash_unknown", []string{"-size=16", "--unknown"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := dispatchHostask3(dir, tc.args...)
			if windowed {
				t.Fatalf("kgz %s routed to windowMain, want usage refusal", strings.Join(tc.args, " "))
			}
			if code != exitUsage || stdout != "" {
				t.Fatalf("kgz %s: exit %d stdout=%q stderr=%q, want exit %d with empty stdout", strings.Join(tc.args, " "), code, stdout, stderr, exitUsage)
			}
			if !strings.Contains(stderr, "usage:") || !strings.Contains(stderr, "kgz open") {
				t.Fatalf("kgz %s: stderr missing usage:\n%s", strings.Join(tc.args, " "), stderr)
			}
		})
	}
}

// TestZZHostask3KnownFlagFollowedByInvalidTargetNeverReachesWindowMain proves
// that a known window flag followed by a typo, bare missing filename, client
// subcommand, "-", "--", or extra positional arguments routes to windowMain
// (where windowMain actually opens a standalone window on "-size 16 revew",
// "-size 16 review", "-font Go Mono", "-size 16 -", or "-size 16 -- revew").
func TestZZHostask3KnownFlagFollowedByInvalidTargetNeverReachesWindowMain(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.go", "b.go", "-"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name string
		args []string
	}{
		{"value_flag_then_typo", []string{"-size", "16", "revew"}},
		{"live_flag_then_missing_bare_file", []string{"-live", "newfile.go"}},
		{"value_flag_then_client_subcommand", []string{"-size", "16", "review"}},
		{"unquoted_font_leaves_positional_typo", []string{"-font", "Go", "Mono"}},
		{"value_flag_then_single_dash_with_dash_file", []string{"-size", "16", "-"}},
		{"value_flag_then_double_dash_typo", []string{"-size", "16", "--", "revew"}},
		{"value_flag_then_two_existing_files", []string{"-size", "16", "a.go", "b.go"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := dispatchHostask3(dir, tc.args...)
			if windowed {
				t.Fatalf("kgz %s routed to windowMain, want usage refusal", strings.Join(tc.args, " "))
			}
			if code != exitUsage || stdout != "" {
				t.Fatalf("kgz %s: exit %d stdout=%q stderr=%q, want exit %d with empty stdout", strings.Join(tc.args, " "), code, stdout, stderr, exitUsage)
			}
			if !strings.Contains(stderr, "usage:") || !strings.Contains(stderr, "kgz open") {
				t.Fatalf("kgz %s: stderr missing usage:\n%s", strings.Join(tc.args, " "), stderr)
			}
		})
	}
}
