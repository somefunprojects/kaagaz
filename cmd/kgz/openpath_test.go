//go:build darwin || cgo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// R73 item 3: dt PATH opens what resolves inside the workspace root, and
// nothing that resolves outside it.
func TestDtPathThroughSymlinks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, out := filepath.Join(dir, "repo"), filepath.Join(dir, "out")
	for _, d := range []string{filepath.Join(repo, "sub"), out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	for _, f := range []string{"repo/README.md", "repo/sub/a.txt", "repo/sub/README.md", "out/o.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("hello\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{
		"link": repo, "sublink": filepath.Join(repo, "sub"), "filelink": filepath.Join(repo, "sub", "a.txt"),
		"repo/outfile": filepath.Join(out, "o.txt"), "repo/outdir": out,
	} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Skip(err)
		}
	}
	for _, c := range []struct{ path, file string }{
		{"repo/sub/a.txt", "sub/a.txt"},
		{"link/sub/a.txt", "sub/a.txt"},
		{"link", "README.md"},
		{"sublink/a.txt", "sub/a.txt"},
		{"sublink", "sub/README.md"},
		{"filelink", "sub/a.txt"},
		{"repo/outfile", ""},
		{"repo/outdir/o.txt", ""},
		{"link/outfile", ""},
	} {
		l, err := openReal(filepath.Join(dir, c.path), ui.LoopOptions{Font: port.FontSpec{Family: "Go Mono", Size: 14}}, nil)
		if c.file == "" {
			if err == nil {
				l.Close()
				t.Errorf("%s: opened, and it resolves outside", c.path)
			} else if !strings.Contains(err.Error(), "is not inside the workspace "+repo) {
				t.Errorf("%s: %v, want the outside sentence", c.path, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		if f := l.W.Summary().File; f != c.file {
			t.Errorf("%s shows %q, want %q", c.path, f, c.file)
		}
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	}
	// Every spelling was the one workspace, with the one state directory.
	cfg, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if es, err := os.ReadDir(filepath.Join(cfg, "kaagaz", "loop")); err != nil || len(es) != 1 {
		t.Errorf("state directories: %v %v, want one", es, err)
	}
}

// dt open PATH into a running window follows the same rule.
func TestDtOpenThroughSymlinks(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock}
	links, out := t.TempDir(), t.TempDir()
	link := filepath.Join(links, "link")
	if err := os.Symlink(x.root, link); err != nil {
		t.Skip(err)
	}
	if code, said, errs := x.dt(t, env, links, "open", filepath.Join(link, ui.Sample)); code != exitOK || !strings.Contains(said, "shown: "+ui.Sample) {
		t.Errorf("through a link: exit %d, %q %q", code, said, errs)
	}
	if err := os.WriteFile(filepath.Join(out, "o.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(x.root, "outdir")); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := x.dt(t, env, links, "open", filepath.Join(link, "outdir", "o.txt")); code != exitEditor || !strings.Contains(errs, "not inside the workspace") {
		t.Errorf("link outside: exit %d, %q", code, errs)
	}
}
