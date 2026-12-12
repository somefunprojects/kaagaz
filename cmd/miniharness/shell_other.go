//go:build !unix

package main

import (
	"os"

	terminal "github.com/fyne-io/terminal"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// shellRunner runs the widget's own shell (no pty of ours here), which
// takes this process's environment: the launcher's DT_* are replaced by
// ctl's (R44), an empty field unset.
func shellRunner(term *terminal.Terminal, dir string, ctl host.Control) func() error {
	for k, v := range map[string]string{sock.EnvSocket: ctl.Socket, sock.EnvSession: ctl.Session, sock.EnvWorkspace: ctl.Workspace} {
		if v == "" {
			os.Unsetenv(k)
		} else {
			os.Setenv(k, v)
		}
	}
	return term.RunLocalShell
}
