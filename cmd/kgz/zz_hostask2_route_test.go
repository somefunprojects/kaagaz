package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestZZHostask2UnknownFlagWithSlashOrFileNeverReachesWindowMain proves that
// unknown leading flags still reach windowMain (routeWindow) instead of
// refusing with client usage and exit 2 when:
//   - the single flag argument contains '/' (e.g. "kgz --socket=/tmp/kgz.sock",
//     "kgz --workspace=/repo/wt", "kgz -f=./a.go"), or
//   - a regular file with the same name exists in cwd (e.g. "kgz -" when ./-
//     exists, which in real windowMain passes flag.Parse as a positional arg
//     and opens a standalone window, or "kgz -bogus" when ./-bogus exists).
func TestZZHostask2UnknownFlagWithSlashOrFileNeverReachesWindowMain(t *testing.T) {
	emptyDir := t.TempDir()
	withDashFiles := t.TempDir()
	for _, name := range []string{"-", "-bogus"} {
		if err := os.WriteFile(filepath.Join(withDashFiles, name), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name string
		cwd  string
		arg  string
	}{
		{"unknown_flag_socket_path", emptyDir, "--socket=/tmp/kgz.sock"},
		{"unknown_flag_workspace_path", emptyDir, "--workspace=/repo/wt"},
		{"unknown_short_flag_rel_path", emptyDir, "-f=./a.go"},
		{"single_dash_with_dash_file", withDashFiles, "-"},
		{"unknown_flag_with_matching_file", withDashFiles, "-bogus"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, windowed, stdout, stderr := runDispatch(tc.cwd, tc.arg)
			if windowed {
				t.Fatalf("kgz %s routed to windowMain, want unknown-command refusal", tc.arg)
			}
			if code != exitUsage || stdout != "" {
				t.Fatalf("kgz %s: exit %d stdout=%q stderr=%q, want exit %d with empty stdout", tc.arg, code, stdout, stderr, exitUsage)
			}
			if !strings.Contains(stderr, "unknown command") || !strings.Contains(stderr, "kgz open") {
				t.Fatalf("kgz %s: stderr missing unknown command + usage:\n%s", tc.arg, stderr)
			}
		})
	}
}
