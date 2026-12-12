//go:build unix

package main

import (
	"os"
	"runtime"

	terminal "github.com/fyne-io/terminal"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
)

// shellRunner returns what runs the person's shell in term, started as a
// terminal app starts it (host.ShellFor: a login shell, the whole
// environment, TERM, in dir), until it ends. The widget's own RunLocalShell
// runs $SHELL as a non-login shell, which never reads the profile files
// where PATH is built. Call it before the window is shown: it listens for
// the widget's first size from here. The shell's dt reaches the editor
// named by ctl (host.Shell.SetControl).
func shellRunner(term *terminal.Terminal, dir string, ctl host.Control) func() error {
	sizes := make(chan terminal.Config, 64)
	term.AddListener(sizes)
	return func() error {
		defer term.RemoveListener(sizes)
		return runShell(term, dir, ctl, sizes)
	}
}

func runShell(term *terminal.Terminal, dir string, ctl host.Control, sizes chan terminal.Config) error {
	cfg := <-sizes // the widget's first layout: the shell starts at its size
	for cfg.Columns <= 2 || cfg.Rows == 0 {
		cfg = <-sizes
	}
	sh := host.ShellFor(runtime.GOOS, os.Environ(), host.UserShell(), dir, host.Executable)
	sh.SetControl(ctl)
	f, cmd, err := host.StartShell(sh, uint16(cfg.Rows), uint16(cfg.Columns))
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case c := <-sizes:
				if c.Columns > 2 && c.Rows > 0 && (c.Columns != cfg.Columns || c.Rows != cfg.Rows) {
					cfg = c
					_ = host.Resize(f, uint16(c.Rows), uint16(c.Columns))
				}
			case <-done:
				return
			}
		}
	}()
	err = term.RunWithConnection(f, f) // returns when the shell's output ends
	close(done)
	_ = f.Close() // hangs up the shell, if it is still there
	_ = cmd.Wait()
	return err
}
