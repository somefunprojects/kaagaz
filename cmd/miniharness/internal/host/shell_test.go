package host

import (
	"slices"
	"strings"
	"testing"
)

func usableOnly(paths ...string) func(string) bool {
	return func(p string) bool { return slices.Contains(paths, p) }
}

// ShellFor is decided from its inputs alone: argv, environment, directory.
func TestShellForPicksTheShellAsALoginShell(t *testing.T) {
	cases := []struct {
		name, shellEnv, passwd string
		usable                 []string
		want, argv0            string
	}{
		{"$SHELL", "/bin/zsh", "/bin/bash", []string{"/bin/zsh", "/bin/bash"}, "/bin/zsh", "-zsh"},
		{"$SHELL unusable: the account's", "/nope/zsh", "/bin/bash", []string{"/bin/bash"}, "/bin/bash", "-bash"},
		{"$SHELL relative: the account's", "zsh", "/usr/bin/fish", []string{"/usr/bin/fish"}, "/usr/bin/fish", "-fish"},
		{"neither: /bin/sh", "", "", nil, "/bin/sh", "-sh"},
		{"account's unusable: /bin/sh", "", "/gone/zsh", nil, "/bin/sh", "-sh"},
	}
	for _, c := range cases {
		env := []string{"HOME=/h", "PATH=/usr/bin:/bin"}
		if c.shellEnv != "" {
			env = append(env, "SHELL="+c.shellEnv)
		}
		s := ShellFor("linux", env, c.passwd, "/work", usableOnly(c.usable...))
		if s.Path != c.want || !slices.Equal(s.Args, []string{c.argv0}) || s.Dir != "/work" {
			t.Errorf("%s: got %q %q in %q, want %q [%q] in /work", c.name, s.Path, s.Args, s.Dir, c.want, c.argv0)
		}
		if got := lookup(s.Env, "SHELL"); got != c.want {
			t.Errorf("%s: SHELL=%q in its environment, want %q", c.name, got, c.want)
		}
	}
}

func TestShellForEnvironment(t *testing.T) {
	parent := []string{
		"HOME=/Users/p", "USER=p", "SHELL=/bin/zsh", "LANG=fr_FR.UTF-8", "EDITOR=vi",
		"PATH=/Users/p/.local/bin:/usr/bin:/bin",
		"TERM=dumb", "COLORTERM=", "TERM_PROGRAM=vscode", "TERM_SESSION_ID=x", "TMUX=/tmp/t,1,0", "TMUX_PANE=%1",
		"__MISE_ORIG_PATH=/usr/bin", "__MISE_DIFF=abc", "MISE_SHELL=zsh", "MISE_ENV=dev",
		"DIRENV_DIR=-/x", "SHLVL=3", "OLDPWD=/a", "PWD=/b", "_=/usr/bin/env",
		"CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "ANTHROPIC_API_KEY=k",
	}
	s := ShellFor("darwin", parent, "", "/work", usableOnly("/bin/zsh"))
	want := map[string]string{
		"HOME": "/Users/p", "USER": "p", "EDITOR": "vi", "LANG": "fr_FR.UTF-8",
		"PATH": "/Users/p/.local/bin:/usr/bin:/bin", "MISE_ENV": "dev", "ANTHROPIC_API_KEY": "k",
		"TERM": "xterm-256color", "COLORTERM": "truecolor", "SHELL": "/bin/zsh", "PWD": "/work",
	}
	for k, v := range want {
		if got := lookup(s.Env, k); got != v {
			t.Errorf("%s=%q, want %q", k, got, v)
		}
	}
	for _, k := range []string{"TERM_PROGRAM", "TERM_SESSION_ID", "TMUX", "TMUX_PANE", "__MISE_ORIG_PATH", "__MISE_DIFF",
		"MISE_SHELL", "DIRENV_DIR", "SHLVL", "OLDPWD", "_", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT"} {
		for _, kv := range s.Env {
			if strings.HasPrefix(kv, k+"=") {
				t.Errorf("%s inherited from the harness's own shell: %q", k, kv)
			}
		}
	}
	seen := map[string]bool{}
	for _, kv := range s.Env {
		k, _, _ := strings.Cut(kv, "=")
		if seen[k] {
			t.Errorf("%s set twice", k)
		}
		seen[k] = true
	}
}

// A process started from the Dock has launchd's environment: no PATH beyond
// the system's, no locale. The login shell's profile builds PATH from there.
func TestShellForBareEnvironment(t *testing.T) {
	s := ShellFor("darwin", []string{"HOME=/Users/p"}, "/bin/zsh", "/w", usableOnly("/bin/zsh"))
	if got := lookup(s.Env, "PATH"); got != "/usr/bin:/bin:/usr/sbin:/sbin" {
		t.Errorf("darwin PATH=%q", got)
	}
	if got := lookup(s.Env, "LANG"); got != "en_US.UTF-8" {
		t.Errorf("darwin LANG=%q", got)
	}
	l := ShellFor("linux", []string{"HOME=/home/p", "PATH="}, "/bin/bash", "/w", usableOnly("/bin/bash"))
	if got := lookup(l.Env, "PATH"); got != "/usr/local/bin:/usr/bin:/bin" {
		t.Errorf("linux PATH=%q", got)
	}
	if got := lookup(l.Env, "LANG"); got != "" {
		t.Errorf("linux LANG set to %q; only macOS's GUI processes lack one", got)
	}
	if s.Path != "/bin/zsh" || s.Args[0] != "-zsh" {
		t.Errorf("got %q %q", s.Path, s.Args)
	}
}

// R44: terminal-program identity goes by prefix; an agent's GIT_EDITOR and
// GIT_ASKPASS go only when an agent launched the harness; CONDA_* stays.
func TestShellForAgentAndTerminalProgramPrefixes(t *testing.T) {
	base := []string{"HOME=/h", "VSCODE_GIT_IPC_HANDLE=/s", "VSCODE_INJECTION=1", "TERM_PROGRAM_X=y",
		"CONDA_PREFIX=/c", "GIT_EDITOR=true", "GIT_ASKPASS=/a", "CLAUDE_CONFIG_DIR=/cc"}
	plain := ShellFor("linux", base, "/bin/sh", "/w", usableOnly("/bin/sh"))
	agent := ShellFor("linux", append(base, "CLAUDECODE=1"), "/bin/sh", "/w", usableOnly("/bin/sh"))
	for _, s := range []Shell{plain, agent} {
		for _, k := range []string{"VSCODE_GIT_IPC_HANDLE", "VSCODE_INJECTION", "TERM_PROGRAM_X", "CLAUDECODE"} {
			if v := lookup(s.Env, k); v != "" {
				t.Errorf("%s=%q reaches the shell", k, v)
			}
		}
		if lookup(s.Env, "CONDA_PREFIX") != "/c" || lookup(s.Env, "CLAUDE_CONFIG_DIR") != "/cc" {
			t.Errorf("the person's CONDA_PREFIX or CLAUDE_CONFIG_DIR dropped: %q", s.Env)
		}
	}
	if lookup(plain.Env, "GIT_EDITOR") != "true" || lookup(plain.Env, "GIT_ASKPASS") != "/a" {
		t.Errorf("a person's own GIT_EDITOR/GIT_ASKPASS dropped without an agent launcher")
	}
	if lookup(agent.Env, "GIT_EDITOR") != "" || lookup(agent.Env, "GIT_ASKPASS") != "" {
		t.Errorf("an agent launcher's GIT_EDITOR/GIT_ASKPASS reach the shell")
	}
}

// The terminal's kgz reaches this harness's editor: KGZ_* the harness was
// started with (from a kgz window's terminal) are dropped, ours are set.
func TestShellControlEnv(t *testing.T) {
	env := []string{"HOME=/h", "KGZ_SOCKET=/old.sock", "KGZ_SESSION=old", "KGZ_WORKSPACE=old", "KGZ_OTHER=x"}
	s := ShellFor("linux", env, "", "/work", usableOnly())
	s.SetControl(Control{Socket: "/run/kgz-1.sock", Session: "term-1", Workspace: "ws-1"})
	for k, want := range map[string]string{"KGZ_SOCKET": "/run/kgz-1.sock", "KGZ_SESSION": "term-1", "KGZ_WORKSPACE": "ws-1", "KGZ_OTHER": "x"} {
		n := 0
		for _, kv := range s.Env {
			if strings.HasPrefix(kv, k+"=") {
				n++
			}
		}
		if got := lookup(s.Env, k); got != want || n > 1 {
			t.Errorf("%s=%q (%d entries), want %q once", k, got, n, want)
		}
	}
	s = ShellFor("linux", env, "", "/work", usableOnly())
	s.SetControl(Control{}) // no editor served: no KGZ_* at all
	for _, kv := range s.Env {
		if strings.HasPrefix(kv, "KGZ_") && kv != "KGZ_OTHER=x" {
			t.Errorf("%s set with no control", kv)
		}
	}
}
