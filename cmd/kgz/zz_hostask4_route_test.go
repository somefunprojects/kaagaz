package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func dispatchHostask4(cwd string, args ...string) (code int, windowed bool, stdout, stderr string) {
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

// TestZZHostask4DoubleDashWithoutTargetNeverReachesWindowMain proves that a
// bare "--" (alone or after valid window flags, with no FILE following it)
// reaches runWindow instead of printing usage to stderr and exiting 2.
// flag.FlagSet.Parse consumes "--" as end-of-flags and leaves fs.Args() empty,
// which routeMain treats the same as flags with no trailing arguments.
func TestZZHostask4DoubleDashWithoutTargetNeverReachesWindowMain(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		args []string
	}{
		{"bare_double_dash", []string{"--"}},
		{"bool_flag_then_double_dash", []string{"-demo", "--"}},
		{"value_flag_then_double_dash", []string{"-size", "16", "--"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := dispatchHostask4(dir, tc.args...)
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

// TestZZHostask4LegitimateWindowFlagsAndTargets checks that legitimate window
// flag combinations still reach runWindow while invalid flag values and
// missing values are refused with usage on stderr and exit 2.
func TestZZHostask4LegitimateWindowFlagsAndTargets(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.go", "-dashfile"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	valid := []struct {
		name string
		args []string
	}{
		{"demo", []string{"-demo"}},
		{"shots_dir", []string{"-shots", "DIR"}},
		{"demo_text_live", []string{"-demo", "-text", "DIR", "-live"}},
		{"bench_file", []string{"-bench", "a.go"}},
		{"bare_file", []string{"-bare", "a.go"}},
		{"acp_cmd", []string{"-acp", "opencode acp"}},
		{"listen_off_file", []string{"-listen", "off", "a.go"}},
		{"keys_jetbrains_dot", []string{"-keys", "jetbrains", "."}},
		{"help_short", []string{"-h"}},
		{"help_long", []string{"--help"}},
		{"explicit_dash_file", []string{"./-dashfile"}},
		{"bare_explicit_dash_file", []string{"-bare", "./-dashfile"}},
	}
	for _, tc := range valid {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := dispatchHostask4(dir, tc.args...)
			if !windowed || code != exitOK || stdout != "" || stderr != "" {
				t.Fatalf("kgz %s: windowed=%v code=%d stdout=%q stderr=%q, want window", strings.Join(tc.args, " "), windowed, code, stdout, stderr)
			}
		})
	}

	invalid := []struct {
		name string
		args []string
	}{
		{"bad_float_size", []string{"-size=abc"}},
		{"bad_int_wrapindent", []string{"-wrapindent=abc"}},
		{"bad_duration_agentdelay", []string{"-agentdelay=abc"}},
		{"bad_bool_demo", []string{"-demo=abc"}},
		{"missing_value_size", []string{"-size"}},
	}
	for _, tc := range invalid {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := dispatchHostask4(dir, tc.args...)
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
