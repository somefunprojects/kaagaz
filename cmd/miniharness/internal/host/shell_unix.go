//go:build unix

package host

import (
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"

	"github.com/creack/pty"
)

// StartShell starts s on a new pty of rows by cols, as its session's
// leader with the pty as its controlling terminal (what PtyForeground
// expects), and returns the pty's master.
func StartShell(s Shell, rows, cols uint16) (*os.File, *exec.Cmd, error) {
	c := &exec.Cmd{Path: s.Path, Args: s.Args, Env: s.Env, Dir: s.Dir}
	f, err := pty.StartWithSize(c, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		return nil, nil, err
	}
	return f, c, nil
}

// Resize tells the program on the pty f its new size.
func Resize(f *os.File, rows, cols uint16) error {
	return pty.Setsize(f, &pty.Winsize{Rows: rows, Cols: cols})
}

// UserShell is the account's login shell from the user database ("" if it
// cannot be told): Directory Services on macOS, getent (NSS: files, LDAP,
// ...) elsewhere.
func UserShell() string {
	uid := strconv.Itoa(os.Getuid())
	if runtime.GOOS == "darwin" {
		u, err := user.Current()
		if err != nil {
			return ""
		}
		out, err := exec.Command("dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output()
		if err != nil {
			return ""
		}
		_, sh, _ := strings.Cut(strings.TrimSpace(string(out)), ":")
		return strings.TrimSpace(sh)
	}
	out, err := exec.Command("getent", "passwd", uid).Output()
	if err != nil {
		return ""
	}
	f := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(f) < 7 {
		return ""
	}
	return f[6]
}

// Executable reports whether path is a regular file someone may execute.
func Executable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}
