package sock

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Short directories: socket paths are limited to 103 bytes.
func tempDir(t *testing.T) string {
	d, err := os.MkdirTemp("", "dts")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDiscoverUsesDTSocket(t *testing.T) {
	dir := tempDir(t)
	p := filepath.Join(dir, "a.sock")
	l, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	got, err := Discover(env(map[string]string{EnvSocket: p}), t.TempDir())
	if err != nil || got != p {
		t.Fatal(got, err)
	}
}

func TestDiscoverErrorsSayWhatToDo(t *testing.T) {
	dir := tempDir(t)
	// KGZ_SOCKET names nothing.
	_, err := Discover(env(map[string]string{EnvSocket: filepath.Join(dir, "gone.sock")}), dir)
	if !errors.Is(err, ErrNoInstance) || !strings.Contains(err.Error(), "KGZ_SOCKET") || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("%v", err)
	}
	// KGZ_SOCKET names a stale socket (the window crashed).
	stale := filepath.Join(dir, "stale.sock")
	l, _ := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	l.SetUnlinkOnClose(false)
	l.Close()
	_, err = Discover(env(map[string]string{EnvSocket: stale}), dir)
	if !errors.Is(err, ErrNoInstance) || !strings.Contains(err.Error(), "no editor answers") {
		t.Fatalf("%v", err)
	}
	// No KGZ_SOCKET and nothing live in the directory.
	_, err = Discover(env(nil), dir)
	if !errors.Is(err, ErrNoInstance) || !strings.Contains(err.Error(), "start one with `kgz`") {
		t.Fatalf("%v", err)
	}
}

func TestDiscoverFindsTheOneLiveInstance(t *testing.T) {
	dir := tempDir(t)
	serve := func(name string) *Listener {
		l, err := Listen(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				c.Close()
			}
		}()
		return l
	}
	a := serve("a.sock")
	got, err := Discover(env(nil), dir)
	if err != nil || got != a.Addr() {
		t.Fatal(got, err)
	}
	b := serve("b.sock")
	defer b.Close()
	if _, err := Discover(env(nil), dir); err == nil || !strings.Contains(err.Error(), "2 editors") {
		t.Fatalf("two instances: %v", err)
	}
	a.Close()
	if got, err := Discover(env(nil), dir); err != nil || got != b.Addr() {
		t.Fatal(got, err)
	}
}

func TestListenReplacesStaleRefusesLive(t *testing.T) {
	dir := tempDir(t)
	p := filepath.Join(dir, "x.sock")
	old, _ := net.ListenUnix("unix", &net.UnixAddr{Name: p, Net: "unix"})
	old.SetUnlinkOnClose(false)
	old.Close() // the file stays: a crashed instance
	l, err := Listen(p)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	defer l.Close()
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi.Mode(), err)
	}
	if _, err := Listen(p); err == nil || !strings.Contains(err.Error(), "another editor") {
		t.Fatalf("live socket: %v", err)
	}
	if _, err := Listen(filepath.Join(dir, strings.Repeat("x", 120))); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("long path: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(filepath.Join(dir, "f")); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Fatalf("regular file: %v", err)
	}
}

func TestDirIsPrivate(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", tempDir(t))
	d, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Dir(); err == nil {
		t.Fatal("a directory others can enter was accepted")
	}
	p, err := func() (string, error) { os.Chmod(d, 0o700); return NewPath() }()
	if err != nil || !strings.HasPrefix(p, d) {
		t.Fatal(p, err)
	}
	c, err := Dial(context.Background(), p)
	if err == nil {
		c.Close()
		t.Fatal("dialled a socket nobody listens on")
	}
}

// Two editors in one process (a harness embedding two) get two paths.
func TestNewPathUniqueInProcess(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	a, err := NewPath()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewPath()
	if err != nil || a == b {
		t.Fatalf("%q then %q (%v)", a, b, err)
	}
}
