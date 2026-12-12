package main

import (
	"bytes"
	"strings"
	"testing"
)

func dispatchHostask5(cwd string, args ...string) (code int, windowed bool, stdout, stderr string) {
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

// TestZZHostask5DoubleDashAsFlagValueReachesWindow proves that routeMain's raw
// args[len(args)-1] == "--" check misclassifies valid window string flags whose
// value happens to be "--" (which flag.FlagSet.Parse consumes as the flag's
// argument, not as the end-of-flags terminator) as unknown commands.
// It also pins the adjacent cases where a trailing "--" really is the
// end-of-flags terminator with no FILE after a string flag already took its value.
func TestZZHostask5DoubleDashAsFlagValueReachesWindow(t *testing.T) {
	dir := t.TempDir()

	asValue := []struct {
		name string
		args []string
	}{
		{"shots_value", []string{"-shots", "--"}},
		{"double_dash_shots_value", []string{"--shots", "--"}},
		{"demo_then_text_value", []string{"-demo", "-text", "--"}},
		{"demo_then_shots_value", []string{"-demo", "-shots", "--"}},
		{"listen_value", []string{"-listen", "--"}},
		{"font_value", []string{"-font", "--"}},
	}
	for _, tc := range asValue {
		t.Run("flag_value_"+tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := dispatchHostask5(dir, tc.args...)
			if !windowed || code != exitOK || stdout != "" || stderr != "" {
				firstLine, _, _ := strings.Cut(stderr, "\n")
				t.Fatalf("kgz %s: windowed=%v code=%d stdout=%q stderrFirstLine=%q, want window (\"--\" is the flag value, not a trailing separator)",
					strings.Join(tc.args, " "), windowed, code, stdout, firstLine)
			}
		})
	}

	asTerminator := []struct {
		name string
		args []string
	}{
		{"shots_value_then_trailing_terminator", []string{"-shots", "--", "--"}},
		{"shots_flagname_value_then_trailing_terminator", []string{"-shots", "-shots", "--"}},
	}
	for _, tc := range asTerminator {
		t.Run("trailing_terminator_"+tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := dispatchHostask5(dir, tc.args...)
			if windowed {
				t.Fatalf("kgz %s routed to windowMain, want usage refusal", strings.Join(tc.args, " "))
			}
			if code != exitUsage || stdout != "" {
				t.Fatalf("kgz %s: exit %d stdout=%q stderr=%q, want exit %d with empty stdout",
					strings.Join(tc.args, " "), code, stdout, stderr, exitUsage)
			}
			firstLine, _, _ := strings.Cut(stderr, "\n")
			wantArg := strings.Join(tc.args, " ")
			if !strings.Contains(firstLine, wantArg) {
				t.Fatalf("kgz %s: first stderr line %q does not name %q", wantArg, firstLine, wantArg)
			}
		})
	}
}
