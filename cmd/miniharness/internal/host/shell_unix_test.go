//go:build unix

package host

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The shell ShellFor starts reads the person's profile (login shell), so a
// command its PATH names is found on the very first line, and a line typed
// before the shell is ready is neither lost nor run before the profile
// finished: the pty holds it for the shell. The profile sleeps first, so
// the input surely arrives early.
func TestStartShellReadsTheProfileBeforeEarlyInput(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "mhprobe"), []byte("#!/bin/sh\nprintf '%s-%s\\n' PROBE OK\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	profile := "sleep 1\nPATH=\"$HOME/bin:$PATH\"; export PATH\nprintf '%s-%s\\n' PROFILE DONE\n"
	for _, f := range []string{".zprofile", ".bash_profile", ".profile"} { // zsh, bash, sh/dash
		if err := os.WriteFile(filepath.Join(home, f), []byte(profile), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{".zshrc", ".bashrc"} {
		if err := os.WriteFile(filepath.Join(home, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The harness's environment as a GUI process has it: the system's short
	// PATH, and none of the person's own startup redirections.
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "HOME", "PATH", "ZDOTDIR", "BASH_ENV", "ENV", "HISTFILE":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "HOME="+home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin")
	sh := ShellFor(runtime.GOOS, env, UserShell(), home, Executable)
	t.Logf("shell %s %q", sh.Path, sh.Args)

	f, cmd, err := StartShell(sh, 24, 80)
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer f.Close()
	// At once: the shell is still in its profile's sleep.
	if _, err := io.WriteString(f, "mhprobe\recho ZERO=$0\rexit\r"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	read := make(chan struct{})
	go func() {
		io.Copy(&out, f) // until the shell exits (EIO on Linux)
		close(read)
	}()
	select {
	case <-read:
	case <-time.After(30 * time.Second):
		f.Close()
		<-read
		t.Fatalf("the shell did not exit; output:\n%q", out.String())
	}
	o := out.String()
	done, probe := strings.Index(o, "PROFILE-DONE"), strings.Index(o, "PROBE-OK")
	switch {
	case probe < 0:
		t.Fatalf("the command the profile's PATH names was not run from the first line:\n%q", o)
	case done < 0 || done > probe:
		t.Fatalf("the first line ran before the profile finished:\n%q", o)
	case strings.Contains(o, "not found"):
		t.Fatalf("a command was not found:\n%q", o)
	case !strings.Contains(o, "ZERO=-"):
		t.Fatalf("not a login shell ($0 has no leading -):\n%q", o)
	}
}
