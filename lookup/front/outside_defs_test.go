package front

// R75 #6 amended (2026-12-02): the External roots are what the go that
// gopls runs says, in gopls's folder and environment, once per gopls
// start; an outside position is asked only under them.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// A version manager's shim decides the Go by the folder it runs in: the
// roots follow the folder gopls runs in, through the same PATH.
func TestOutsideDefsRootsFromGoplsFolderAndPath(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "bin")
	for _, d := range []string{"bin", "r1", "r2", "go1/src", "go2/src", "mod"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// a fake go: GOROOT by the folder's pin file, as mise's shim picks one
	shim := "#!/bin/sh\nread v < .pin\nprintf '%s\\n' \"" + base + "/go$v\" \"" + base + "/mod\" \"go1.9$v.0\" plan9 arm \"\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	for r, v := range map[string]string{"r1": "1", "r2": "2"} {
		if err := os.WriteFile(filepath.Join(base, r, ".pin"), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	for r, want := range map[string]string{"r1": "go1", "r2": "go2"} {
		g := goEnvIn(filepath.Join(base, r), nil)
		if g.goroot != filepath.Join(base, want) || g.modcache != filepath.Join(base, "mod") || g.build != "plan9/arm" || g.version != "go1.9"+want[2:]+".0" {
			t.Errorf("%s: %+v", r, g)
		}
	}
	// gopls's environment, not this process's, when the front has one
	if g := goEnvIn(filepath.Join(base, "r1"), []string{"PATH=" + bin}); g.goroot != filepath.Join(base, "go1") {
		t.Errorf("with env: %+v", g)
	}
}

func TestOutsideDefsOnlyUnderTheRoots(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := goEnv{goroot: filepath.Join(base, "goroot"), modcache: filepath.Join(base, "mod")}
	files := map[string]string{
		"goroot/src/net/http/client.go": "package http\n",
		"mod/x.io/y@v1.0.0/y.go":        "package y\n",
		"other/z.go":                    "package z\n",
	}
	for p, body := range files {
		p = filepath.Join(base, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(base, "other/z.go"), filepath.Join(base, "goroot/src/out.go")); err != nil {
		t.Fatal(err)
	}
	for _, ok := range []string{"goroot/src/net/http/client.go", "mod/x.io/y@v1.0.0/y.go"} {
		if got, err := outsideFile(filepath.Join(base, ok), g); err != nil || got != filepath.Join(base, ok) {
			t.Errorf("%s: %q %v", ok, got, err)
		}
	}
	for _, no := range []string{"other/z.go", "goroot/src/out.go", "goroot/src/../../other/z.go", "goroot/src/net", "goroot/src/missing.go"} {
		if _, err := outsideFile(filepath.Join(base, no), g); !errors.Is(err, lookup.ErrOutside) {
			t.Errorf("%s: %v, want ErrOutside", no, err)
		}
	}
	if _, err := outsideFile(filepath.Join(base, "goroot/src/net/http/client.go"), goEnv{}); err == nil {
		t.Error("no roots: opened")
	}
}
