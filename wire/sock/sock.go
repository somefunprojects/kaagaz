// Package sock is the Unix-socket transport of package wire, one socket per
// editor instance, and how a program in a terminal finds that instance:
// KGZ_SOCKET names the socket, KGZ_SESSION the terminal's session (the host
// sets both in each terminal it makes). Without KGZ_SOCKET, Discover looks for
// the one live editor of this user.
//
// Only this package knows that sockets exist; the protocol is the same over
// any stream a host supplies.
package sock

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// The environment of a terminal a host made.
const (
	EnvSocket  = "KGZ_SOCKET"
	EnvSession = "KGZ_SESSION"
	// EnvWorkspace is the host's id of the workspace the terminal belongs
	// to: kgz states it in the handshake, and an editor of another
	// workspace refuses it (wire.Workspace).
	EnvWorkspace = "KGZ_WORKSPACE"
)

// maxPath is the longest socket path the platforms take (macOS: 104 bytes
// with the terminating zero).
const maxPath = 103

// ErrNoInstance: no editor was found.
var ErrNoInstance = errors.New("no kgz editor is running")

// Dir is this user's directory for editor sockets: $XDG_RUNTIME_DIR/kaagaz
// when that is set, else kaagaz-UID under the temporary directory. It is
// created 0700 and refused if another user owns it or others can enter it.
func Dir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	name := "kaagaz"
	if base == "" {
		base, name = os.TempDir(), "kaagaz-"+strconv.Itoa(os.Getuid())
	}
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	if err := checkOwner(fi); err != nil {
		return "", fmt.Errorf("%s: %w", dir, err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s can be entered by other users (mode %v); refusing to put sockets there", dir, fi.Mode().Perm())
	}
	return dir, nil
}

// NewPath returns a socket path for a new instance in Dir: kgz-PID.sock,
// and kgz-PID-N.sock for the Nth after it in this process (a host with two
// embedded editors).
func NewPath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	name := "kgz-" + strconv.Itoa(os.Getpid())
	if n := made.Add(1) - 1; n > 0 {
		name += "-" + strconv.FormatInt(n, 10)
	}
	return filepath.Join(dir, name+".sock"), nil
}

var made atomic.Int64 // NewPath's paths so far

// Listener is a wire.Listener on a Unix socket.
type Listener struct {
	l    *net.UnixListener
	path string
}

// Listen listens on path (mode 0600). A socket file that no one answers on
// is removed first; one that answers is another instance and is refused.
func Listen(path string) (*Listener, error) {
	if len(path) > maxPath {
		return nil, fmt.Errorf("socket path too long (%d bytes, at most %d): %s", len(path), maxPath, path)
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if live(path) {
			return nil, fmt.Errorf("another editor is listening on %s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return &Listener{l: l, path: path}, nil
}

// Accept implements wire.Listener.
func (l *Listener) Accept() (io.ReadWriteCloser, error) { return l.l.Accept() }

// Close implements wire.Listener; it removes the socket file.
func (l *Listener) Close() error { return l.l.Close() }

// Addr implements wire.Listener: the socket's path.
func (l *Listener) Addr() string { return l.path }

// Dial connects to the socket at path. A path longer than a socket
// address holds is dialled by its real (symlink-free) path when that is
// short enough, and otherwise refused with an error that says so.
func Dial(ctx context.Context, path string) (io.ReadWriteCloser, error) {
	path, err := dialable(path)
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// dialable is path, or its real path when path is too long for a socket
// address (macOS: 103 bytes) and that one is not.
func dialable(path string) (string, error) {
	if len(path) <= maxPath {
		return path, nil
	}
	if real, err := filepath.EvalSymlinks(path); err == nil && len(real) <= maxPath {
		return real, nil
	}
	return "", fmt.Errorf("socket path too long (%d bytes, at most %d), even with symlinks resolved: %s", len(path), maxPath, path)
}

// live reports whether something accepts connections at path.
func live(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	c, err := Dial(ctx, path)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Discover finds the editor to talk to. getenv is os.Getenv in a program
// (tests pass their own); dir is where instances put their sockets ("" for
// Dir()). KGZ_SOCKET wins when set; else the one live socket in dir. The
// errors say what to do.
func Discover(getenv func(string) string, dir string) (string, error) {
	if p := getenv(EnvSocket); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("%w: %s=%s, but there is no socket there (was the editor window closed?)", ErrNoInstance, EnvSocket, p)
		}
		d, err := dialable(p)
		if err != nil {
			return "", fmt.Errorf("%s=%s cannot be dialled: %w; set it to a shorter path of the same socket", EnvSocket, p, err)
		}
		p = d
		if !live(p) {
			return "", fmt.Errorf("%w: %s=%s, but no editor answers there (it was closed, or it is not ready yet: an embedded editor answers once it has loaded, with or without a file open)", ErrNoInstance, EnvSocket, p)
		}
		return p, nil
	}
	if dir == "" {
		d, err := Dir()
		if err != nil {
			return "", fmt.Errorf("%w: %s is not set and the socket directory is unusable: %v", ErrNoInstance, EnvSocket, err)
		}
		dir = d
	}
	names, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
	sort.Strings(names)
	var found []string
	for _, n := range names {
		if live(n) {
			found = append(found, n)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("%w: %s is not set and no editor socket answers in %s; start one with `kgz` (or run this inside a terminal the harness made)", ErrNoInstance, EnvSocket, dir)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d editors are running; set %s to one of:\n  %s", len(found), EnvSocket, strings.Join(found, "\n  "))
}
