package serve

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZHydCollapsedGoToFileAndSearch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, _ := filepath.EvalSymlinks(t.TempDir())
	zzGit(t, root, "init", "-q")
	zzPut(t, filepath.Join(root, "gen", "keep.txt"), "needle tracked\n")
	zzGit(t, root, "add", "gen/keep.txt")
	for i := 0; i < 2001; i++ {
		zzPut(t, filepath.Join(root, "gen", fmt.Sprintf("d%d", i/500), fmt.Sprintf("f%d.txt", i)), "needle untracked\n")
	}
	for i := 0; i < 2000; i++ {
		zzPut(t, filepath.Join(root, "small", fmt.Sprintf("d%d", i/500), fmt.Sprintf("s%d.txt", i)), "needle small\n")
	}

	l, paths, h, err := lookups(root, "", nil, Options{Mode: front.ModeIndex})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()

	ps, err := paths(context.Background(), false)
	var short *ui.ListShort
	if !errors.As(err, &short) || short.Folders["gen"] != 2001 || short.Folders["small"] != 0 {
		t.Fatalf("paths err=%v short=%+v", err, short)
	}
	if !slices.Contains(ps, "gen/") || slices.Contains(ps, "small/") || !slices.Contains(ps, "gen/keep.txt") {
		t.Fatalf("unexpected paths: gen/=%v small/=%v keep=%v", slices.Contains(ps, "gen/"), slices.Contains(ps, "small/"), slices.Contains(ps, "gen/keep.txt"))
	}

	res, err := l.Search(context.Background(), wire.SearchRequest{Pattern: "needle", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Notes) == 0 || !strings.Contains(res.Notes[0], "gen/") {
		t.Fatalf("search notes = %q, want note naming gen/", res.Notes)
	}
	for _, p := range searchPaths(t, res) {
		if strings.HasPrefix(p, "gen/d") {
			t.Fatalf("search returned untracked file %q inside collapsed gen/", p)
		}
	}

	if err := short.Open(context.Background(), "gen"); err != nil {
		t.Fatal(err)
	}
	ps, err = paths(context.Background(), false)
	if err != nil || slices.Contains(ps, "gen/") || !slices.Contains(ps, "gen/d0/f0.txt") {
		t.Fatalf("after open: err=%v len=%d", err, len(ps))
	}
}
