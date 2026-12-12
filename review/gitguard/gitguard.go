// Package gitguard holds R104's guards for running git (the arguments,
// the environment, a process group of its own) in one place, for
// review/gitlist and for the change set's one read of base blobs
// (Blobs), which cannot import gitlist.
package gitguard

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Args come before every subcommand. Each is a guard (R104 promise 4):
// no pager; no optional locks; pathspecs are literal (a file named "*"
// or ":(glob)x" means itself); replace refs are not followed (they let a
// repository show other content for a base object); no file monitor hook
// runs; paths come back as their bytes, not quoted.
//
// protocol.allow=never (with GIT_NO_LAZY_FETCH=1 in the environment, which
// git reads from 2.44): a blob missing from a partial clone is an error,
// never a fetch over the network.
var Args = []string{"--no-pager", "--no-optional-locks", "--literal-pathspecs", "--no-replace-objects",
	"-c", "core.fsmonitor=false", "-c", "core.quotepath=off", "-c", "protocol.allow=never"}

// Env is the environment for every git call: the process's own, less
// every GIT_* variable that would point git at another repository, index
// or configuration given by whoever started the editor, plus the guards
// that have environment forms.
func Env() []string {
	keep := map[string]bool{"GIT_CONFIG_NOSYSTEM": true, "GIT_CONFIG_GLOBAL": true,
		"GIT_CONFIG_SYSTEM": true, "GIT_EXEC_PATH": true}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "GIT_") && !keep[k] || k == "LC_ALL" || k == "PAGER" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_PAGER=cat", "PAGER=cat",
		"GIT_LITERAL_PATHSPECS=1", "GIT_NO_REPLACE_OBJECTS=1", "LC_ALL=C")
}

// Command is git (a path) run with args after Args, under Env, in a
// process group of its own that a stop (ctx done) kills whole. No shell.
func Command(ctx context.Context, git string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, git, append(append([]string{}, Args...), args...)...)
	cmd.Env = Env()
	cmd.SysProcAttr = ProcAttr()
	cmd.Cancel = func() error { return KillGroup(cmd.Process) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
