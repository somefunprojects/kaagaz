package embed

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire/sock"
)

// Restated from TestZZRevH1SocketPaths (zz_revh1_guide_test.go): keeps every
// assertion and isolates the fallback TMPDIR in a short dir that the test's
// cleanup removes, so sock.Dir() never leaves kaagaz-$UID in caller's $TMPDIR.
func TestRevH1SocketPathsRestated(t *testing.T) {
	tmp, err := os.MkdirTemp("", "rh1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	t.Setenv("TMPDIR", tmp)

	xdg := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	d, err := sock.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if d != filepath.Join(xdg, "kaagaz") {
		t.Fatalf("Dir with XDG_RUNTIME_DIR = %s", d)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	d, err = sock.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(os.TempDir(), fmt.Sprintf("kaagaz-%d", os.Getuid())); d != want {
		t.Fatalf("Dir = %s, want %s", d, want)
	}
	fi, err := os.Stat(d)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("Dir mode %v %v, want 0700", fi.Mode().Perm(), err)
	}
	p1, _ := sock.NewPath()
	p2, _ := sock.NewPath()
	re := regexp.MustCompile(fmt.Sprintf(`^kgz-%d(-[0-9]+)?\.sock$`, os.Getpid()))
	if !re.MatchString(filepath.Base(p1)) || !strings.HasPrefix(filepath.Base(p2), fmt.Sprintf("kgz-%d-", os.Getpid())) {
		t.Fatalf("NewPath names %s, %s", p1, p2)
	}
	// a short directory: the macOS temporary directory can make p1 long
	short, err := os.MkdirTemp("/tmp", "rh1")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(short)
	ln, err := sock.Listen(filepath.Join(short, "x.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if fi, err := os.Stat(ln.Addr()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v, want 0600", fi.Mode().Perm(), err)
	}
	if _, err := sock.Listen(ln.Addr()); err == nil {
		t.Fatal("Listen took a socket another editor answers on")
	}
	if _, err := sock.Listen("/tmp/" + strings.Repeat("x", 100) + ".sock"); err == nil {
		t.Fatal("Listen took a path over 103 bytes")
	}
}
