package front

import (
	"os"
	"path/filepath"
	"testing"
)

// SMALL: goEnvIn (lookup/front/query.go:254) uses gocmd.Command(env, ...) which
// resolves "go" on the parent process's PATH, ignoring PATH in Options.Env.
// Two workspaces or a Front with custom Options.Env get the parent's go env
// instead of gopls's.
func TestZZODGoEnvInUsesEnvPathNotProcessPath(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"bin1", "bin2", "ws", "go1/src", "go2/src", "mod"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mkGo := func(bin, gr, ver string) {
		shim := "#!/bin/sh\nprintf '%s\\n' \"" + gr + "\" \"" + filepath.Join(base, "mod") + "\" \"" + ver + "\" darwin arm64 \"\"\n"
		if err := os.WriteFile(filepath.Join(base, bin, "go"), []byte(shim), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mkGo("bin1", filepath.Join(base, "go1"), "go1.24.0")
	mkGo("bin2", filepath.Join(base, "go2"), "go1.25.1")

	t.Setenv("PATH", filepath.Join(base, "bin1"))
	g := goEnvIn(filepath.Join(base, "ws"), []string{"PATH=" + filepath.Join(base, "bin2")})
	want := filepath.Join(base, "go2")
	if g.goroot != want || g.version != "go1.25.1" {
		t.Fatalf("goEnvIn ignored Options.Env PATH: got goroot=%q version=%q, want goroot=%q version=%q", g.goroot, g.version, want, "go1.25.1")
	}
}
