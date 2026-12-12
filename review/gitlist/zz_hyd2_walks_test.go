package gitlist

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func initHyd2Repo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitHyd2(t, dir, "init", "-q")
	return dir
}

func gitHyd2(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestZZHyd2NameKeyIgnoreCaseFalse(t *testing.T) {
	dir := initHyd2Repo(t)
	gitHyd2(t, dir, "config", "core.ignorecase", "false")
	gitHyd2(t, dir, "config", "core.precomposeunicode", "true")

	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	key, err := l.NameKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if key == nil {
		t.Fatal("NameKey = nil with core.precomposeunicode=true; want NFC key")
	}
	// Must NOT fold ASCII or Unicode case when core.ignorecase=false.
	if key("Foo.txt") == key("foo.txt") {
		t.Fatalf("NameKey folded ASCII case with core.ignorecase=false: %q == %q", key("Foo.txt"), key("foo.txt"))
	}
	if key("\u0130.txt") == key("i\u0307.txt") {
		t.Fatalf("NameKey folded Unicode case with core.ignorecase=false")
	}
	// Must still normalize NFD to NFC.
	if key("cafe\u0301.txt") != key("caf\u00e9.txt") {
		t.Fatalf("NameKey did not normalize NFD to NFC: %q != %q", key("cafe\u0301.txt"), key("caf\u00e9.txt"))
	}
	if runtime.GOOS == "darwin" {
		gitHyd2(t, dir, "config", "core.precomposeunicode", "false")
		key2, err := l.NameKey(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if key2 == nil || key2("cafe\u0301.txt") != key2("caf\u00e9.txt") {
			t.Fatalf("on darwin, NameKey must normalize NFD to NFC even with core.precomposeunicode=false")
		}
		if key2("Foo.txt") == key2("foo.txt") {
			t.Fatalf("on darwin, NameKey folded case with core.ignorecase=false")
		}
	}
}

func TestZZHyd2NameKeyIgnoreCaseTrueUnicode(t *testing.T) {
	dir := initHyd2Repo(t)
	gitHyd2(t, dir, "config", "core.ignorecase", "true")
	gitHyd2(t, dir, "config", "core.precomposeunicode", "true")

	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	key, err := l.NameKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if key == nil {
		t.Fatal("NameKey = nil with core.ignorecase=true")
	}
	if key("Foo.txt") != key("foo.txt") {
		t.Fatalf("NameKey did not fold ASCII case: %q != %q", key("Foo.txt"), key("foo.txt"))
	}
	// Full Unicode case fold: İ (U+0130) -> i + U+0307, matching I + U+0307 and i + U+0307.
	if key("\u0130.txt") != key("i\u0307.txt") || key("I\u0307.txt") != key("i\u0307.txt") {
		t.Fatalf("NameKey did not full-fold U+0130: %q vs %q vs %q", key("\u0130.txt"), key("I\u0307.txt"), key("i\u0307.txt"))
	}
	// NFD vs NFC + case fold.
	if key("CAFE\u0301.txt") != key("caf\u00e9.txt") {
		t.Fatalf("NameKey did not fold + NFC: %q != %q", key("CAFE\u0301.txt"), key("caf\u00e9.txt"))
	}
}
