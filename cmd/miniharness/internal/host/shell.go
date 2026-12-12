package host

import (
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/wire/sock"
)

// Shell is how the terminal's shell is started: the program, its argv
// (argv[0] included), its environment and its working directory.
type Shell struct {
	Path string
	Args []string
	Env  []string
	Dir  string
}

// ShellFor decides how to start the person's shell the way a terminal app
// does, so that what runs in a terminal of theirs runs here (agents too):
//
//   - the program is $SHELL, else the account's login shell (passwdShell,
//     from the user database; "" if unknown), else /bin/sh; a candidate
//     counts only if it is an absolute path that usable accepts;
//   - it runs as a login shell (argv[0] "-zsh", as login(1) and macOS's
//     Terminal start it): it reads the profile files (/etc/zprofile's
//     path_helper on macOS, ~/.zprofile, ~/.bash_profile, ~/.profile), which
//     is where PATH is built; a process started from the Dock or Finder has
//     launchd's short PATH, and a shell that skips them never gets the rest;
//   - with the harness's whole environment, less what belongs to the shell
//     or terminal the harness was itself started from (its session state
//     would be taken by the new shell's startup files as their own: mise's
//     and direnv's hook state, SHLVL, a tmux or another terminal's identity,
//     an agent session's state and, when an
//     agent launched the harness, its GIT_EDITOR and GIT_ASKPASS: R44), plus TERM, COLORTERM, SHELL and PWD;
//     PATH defaults to the system's short one when unset, and on macOS LANG
//     to UTF-8 when no locale is set (Terminal sets one; a GUI process has
//     none);
//   - in dir.
//
// goos is runtime.GOOS. It is a pure function: StartShell runs its answer.
func ShellFor(goos string, env []string, passwdShell, dir string, usable func(string) bool) Shell {
	path := "/bin/sh"
	for _, c := range []string{lookup(env, "SHELL"), passwdShell} {
		if filepath.IsAbs(c) && usable(c) {
			path = c
			break
		}
	}
	agent := lookup(env, "CLAUDECODE") != ""
	out := make([]string, 0, len(env)+6)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "" || inherited(k) || agent && agentGit(k) {
			continue
		}
		out = append(out, kv)
	}
	set := func(k, v string) {
		for i, kv := range out {
			if strings.HasPrefix(kv, k+"=") {
				out = append(out[:i], out[i+1:]...)
				break
			}
		}
		out = append(out, k+"="+v)
	}
	if lookup(out, "PATH") == "" {
		if goos == "darwin" {
			set("PATH", "/usr/bin:/bin:/usr/sbin:/sbin") // launchd's
		} else {
			set("PATH", "/usr/local/bin:/usr/bin:/bin")
		}
	}
	if goos == "darwin" && lookup(out, "LANG") == "" && lookup(out, "LC_ALL") == "" && lookup(out, "LC_CTYPE") == "" {
		set("LANG", "en_US.UTF-8")
	}
	set("TERM", "xterm-256color")
	set("COLORTERM", "truecolor")
	set("SHELL", path)
	set("PWD", dir)
	return Shell{Path: path, Args: []string{"-" + filepath.Base(path)}, Env: out, Dir: dir}
}

// Control names the editor a terminal's kgz reaches (wire/sock): the
// socket it serves on, the terminal's session, the host's workspace id.
type Control struct{ Socket, Session, Workspace string }

// SetControl sets c in the shell's environment as KGZ_SOCKET, KGZ_SESSION
// and KGZ_WORKSPACE, an empty field left unset. ShellFor already dropped
// the KGZ_* the harness was itself started with (inherited): a harness
// launched from a kgz terminal must not send its kgz to that terminal's
// editor.
func (s *Shell) SetControl(c Control) {
	for _, kv := range [][2]string{{sock.EnvSocket, c.Socket}, {sock.EnvSession, c.Session}, {sock.EnvWorkspace, c.Workspace}} {
		if kv[1] != "" {
			s.Env = append(s.Env, kv[0]+"="+kv[1])
		}
	}
}

// inherited reports whether k is state of the shell or terminal the
// harness was started from, not of the person's environment: a new shell
// must not inherit it.
//
// R44: what describes the launching process goes by prefix (mise's and
// direnv's hook state, a terminal program's identity, an agent session:
// CLAUDECODE, CLAUDE_CODE_*, CLAUDE_PID, CLAUDE_AGENT_SDK_*, AI_AGENT);
// the person's configuration stays (ANTHROPIC_*, CLAUDE_CONFIG_DIR,
// EDITOR, CONDA_*), and any variable not named here stays too.
func inherited(k string) bool {
	for _, p := range []string{
		"__MISE_",                 // mise activate's hook state (__MISE_ORIG_PATH, __MISE_DIFF, ...)
		"DIRENV_",                 // direnv's hook state
		"TERM_PROGRAM", "VSCODE_", // the terminal program the harness was started in
		"CLAUDE_CODE_", "CLAUDE_AGENT_SDK_", // an agent session's state, socket and token
	} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	switch k {
	case "MISE_SHELL",
		"SHLVL", "OLDPWD", "PWD", "_",
		"TERM", "COLORTERM", "LINES", "COLUMNS",
		"TERM_SESSION_ID",
		"LC_TERMINAL", "LC_TERMINAL_VERSION", "ITERM_SESSION_ID", "ITERM_PROFILE",
		"KITTY_WINDOW_ID", "KITTY_PID", "WEZTERM_PANE", "ALACRITTY_WINDOW_ID",
		"TMUX", "TMUX_PANE", "STY", "WINDOW",
		"CLAUDECODE", "CLAUDE_PID", "AI_AGENT",
		// the editor and terminal of the dt window or harness this one was
		// started from (SetControl sets ours)
		sock.EnvSocket, sock.EnvSession, sock.EnvWorkspace:
		return true
	}
	return false
}

// agentGit reports whether k is a git hook an agent session sets for its
// own use (an editor or password prompt that answers to the agent); it is
// dropped only when the harness was launched by an agent (CLAUDECODE set),
// since a person may set them too.
func agentGit(k string) bool { return k == "GIT_EDITOR" || k == "GIT_ASKPASS" }

// lookup is k's value in env (the last one wins, as in exec), "" if unset.
func lookup(env []string, k string) string {
	v := ""
	for _, kv := range env {
		if rest, ok := strings.CutPrefix(kv, k+"="); ok {
			v = rest
		}
	}
	return v
}
