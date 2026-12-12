//go:build darwin

package main

import (
	"os"
	"os/exec"
	"testing"

	"github.com/somefunprojects/kaagaz/wire/sock"
)

const tmpleakSockEnv = "DT_TEST_TMPLEAK_SOCK"

// Review of the TMPDIR-leak fix (2026-12-04): withChildTmpDir puts a
// child's TMPDIR inside the parent's t.TempDir (48 + up to 64 + 10 + 4
// bytes before the child adds anything). TestMain's short "h4" lock dir
// ("short: socket paths are limited") then sits under it, so a child that
// serves a control socket, as kgz's window does (serveControl: sock.NewPath,
// sock.Listen), gets a path past macOS's 104 bytes. No child listens today;
// the helper is a trap for the first one that does.
func TestZZTmpleakChildCanListen(t *testing.T) {
	if os.Getenv(tmpleakSockEnv) != "" {
		p, err := sock.NewPath()
		if err != nil {
			os.Stdout.WriteString("newpath: " + err.Error())
			os.Exit(3)
		}
		ln, err := sock.Listen(p)
		if err != nil {
			os.Stdout.WriteString(err.Error())
			os.Exit(3)
		}
		ln.Close()
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestZZTmpleakChildCanListen$")
	cmd.Env = withChildTmpDir(t, append(os.Environ(), tmpleakSockEnv+"=1"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("a child under withChildTmpDir cannot serve a socket: %v\n%s", err, out)
	}
}
