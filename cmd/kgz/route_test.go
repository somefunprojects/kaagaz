package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMainDispatchRoutesCommandsAndFiles checks that unknown subcommands print
// usage to stderr and exit non-zero without starting the standalone window,
// while known client commands, flags, empty args, existing files/directories,
// explicit paths, and missing files with extensions route appropriately.
func TestMainDispatchRoutesCommandsAndFiles(t *testing.T) {
	emptyDir := t.TempDir()
	withFilesDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(withFilesDir, "files"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(withFilesDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	run := func(cwd string, args ...string) (code int, windowed bool, stdout, stderr string) {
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

	// 1. Unknown subcommands: exit 2, stderr names the command and prints usage, no window.
	for _, cmd := range []string{"files", "revew"} {
		t.Run("unknown_"+cmd, func(t *testing.T) {
			code, windowed, stdout, stderr := run(emptyDir, cmd)
			if windowed {
				t.Fatalf("kgz %s started windowMain", cmd)
			}
			if code != exitUsage {
				t.Fatalf("kgz %s: exit %d, want %d", cmd, code, exitUsage)
			}
			if stdout != "" {
				t.Fatalf("kgz %s: unexpected stdout %q", cmd, stdout)
			}
			for _, want := range []string{"unknown command", cmd, "kgz open", "kgz tour", "kgz review"} {
				if !strings.Contains(stderr, want) {
					t.Fatalf("kgz %s: stderr missing %q:\n%s", cmd, want, stderr)
				}
			}
		})
	}

	// 2. Known client command with missing argument: kgz tour -> exit 2, usage on stderr, no window.
	t.Run("tour_no_file", func(t *testing.T) {
		code, windowed, stdout, stderr := run(emptyDir, "tour")
		if windowed {
			t.Fatal("kgz tour started windowMain")
		}
		if code != exitUsage || stdout != "" {
			t.Fatalf("kgz tour: exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "expects one FILE") || !strings.Contains(stderr, "kgz tour FILE") {
			t.Fatalf("kgz tour stderr:\n%s", stderr)
		}
	})

	// 3. Existing explicit relative path: kgz ./files -> standalone window.
	t.Run("dot_slash_files_exists", func(t *testing.T) {
		code, windowed, _, stderr := run(withFilesDir, "./files")
		if !windowed || code != exitOK || stderr != "" {
			t.Fatalf("kgz ./files: windowed=%v code=%d stderr=%q", windowed, code, stderr)
		}
	})

	// 4. Bare name matching an existing file in cwd: kgz files -> standalone window.
	t.Run("bare_files_exists", func(t *testing.T) {
		code, windowed, _, stderr := run(withFilesDir, "files")
		if !windowed || code != exitOK || stderr != "" {
			t.Fatalf("kgz files (exists): windowed=%v code=%d stderr=%q", windowed, code, stderr)
		}
	})

	// 5. Missing bare filename (even with extension): unknown command with hint to use ./FILE.
	t.Run("missing_newfile_hint", func(t *testing.T) {
		code, windowed, stdout, stderr := run(emptyDir, "newfile.go")
		if windowed {
			t.Fatal("kgz newfile.go (missing) started windowMain")
		}
		if code != exitUsage || stdout != "" {
			t.Fatalf("kgz newfile.go: exit %d stdout=%q stderr=%q", code, stdout, stderr)
		}
		for _, want := range []string{"unknown command", "to open a new file: kgz ./newfile.go", "kgz open"} {
			if !strings.Contains(stderr, want) {
				t.Fatalf("kgz newfile.go: stderr missing %q:\n%s", want, stderr)
			}
		}
	})

	// 5b. Explicit path containing '/': missing file or directory opens standalone.
	for _, arg := range []string{"./newfile.go", "/abs/x", "./subdir", ".", ".."} {
		t.Run("standalone_path_"+arg, func(t *testing.T) {
			code, windowed, _, stderr := run(withFilesDir, arg)
			if !windowed || code != exitOK || stderr != "" {
				t.Fatalf("kgz %s: windowed=%v code=%d stderr=%q", arg, windowed, code, stderr)
			}
		})
	}

	// 5c. Bare directory name in cwd: unknown command (must use ./subdir).
	t.Run("bare_dir_refused", func(t *testing.T) {
		code, windowed, _, stderr := run(withFilesDir, "subdir")
		if windowed || code != exitUsage || !strings.Contains(stderr, "unknown command") {
			t.Fatalf("kgz subdir: windowed=%v code=%d stderr=%q", windowed, code, stderr)
		}
	})

	// 6. Known flags: kgz -h, kgz -demo, kgz -size=16 -> windowMain; unknown flag -> unknown command.
	for _, args := range [][]string{{"-h"}, {"--help"}, {"-demo"}, {"-size=16"}} {
		t.Run("known_flag_"+args[0], func(t *testing.T) {
			code, windowed, _, stderr := run(emptyDir, args...)
			if !windowed || code != exitOK || stderr != "" {
				t.Fatalf("kgz %v: windowed=%v code=%d stderr=%q", args, windowed, code, stderr)
			}
		})
	}
	t.Run("unknown_flag", func(t *testing.T) {
		code, windowed, _, stderr := run(emptyDir, "-bogus")
		if windowed || code != exitUsage || !strings.Contains(stderr, "unknown command") {
			t.Fatalf("kgz -bogus: windowed=%v code=%d stderr=%q", windowed, code, stderr)
		}
	})

	// 7. No args: kgz alone -> standalone window (demo workspace).
	t.Run("no_args", func(t *testing.T) {
		code, windowed, _, stderr := run(emptyDir)
		if !windowed || code != exitOK || stderr != "" {
			t.Fatalf("kgz alone: windowed=%v code=%d stderr=%q", windowed, code, stderr)
		}
	})
}
