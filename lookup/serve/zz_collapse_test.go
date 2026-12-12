package serve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

func zzGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command("", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func zzPut(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func searchPaths(t *testing.T, res wire.LookupResult) []string {
	var ps []string
	for _, g := range res.Groups {
		for _, h := range g.Hits {
			ps = append(ps, h.Path)
		}
	}
	slices.Sort(ps)
	return ps
}

// Promise 2 end to end: go-to-file lists a big untracked folder as one row
// "gen/" with its count, and its tracked file; search finds the tracked
// file only and says the folder was not searched, first. Opening the row
// lists and searches the folder's files.
func TestZZCollapsedFolderListAndSearch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, _ := filepath.EvalSymlinks(t.TempDir())
	zzGit(t, root, "init", "-q")
	zzPut(t, filepath.Join(root, "a.txt"), "a\n")
	zzPut(t, filepath.Join(root, "gen", "keep.txt"), "needle tracked\n")
	zzGit(t, root, "add", ".")
	for i := 0; i < 2100; i++ {
		zzPut(t, filepath.Join(root, "gen", fmt.Sprintf("d%d", i/500), fmt.Sprintf("f%d.txt", i)), "x\n")
	}
	zzPut(t, filepath.Join(root, "gen", "d0", "f0.txt"), "needle untracked\n")
	l, paths, h, err := lookups(root, "", nil, Options{Mode: front.ModeIndex})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	ps, err := paths(context.Background(), false)
	var short *ui.ListShort
	if !errors.As(err, &short) || short.Folders["gen"] != 2100 || short.Open == nil {
		t.Fatalf("paths err %v (%+v)", err, short)
	}
	if !slices.Equal(ps, []string{"a.txt", "gen/", "gen/keep.txt"}) {
		t.Fatalf("paths %q", ps)
	}
	res, err := l.Search(context.Background(), wire.SearchRequest{Pattern: "needle"})
	if err != nil || !slices.Equal(searchPaths(t, res), []string{"gen/keep.txt"}) || len(res.Notes) == 0 || !strings.Contains(res.Notes[0], "untracked gen/ (2100 files)") {
		t.Fatalf("search %v notes %q err %v", searchPaths(t, res), res.Notes, err)
	}
	if err := short.Open(context.Background(), "gen"); err != nil {
		t.Fatal(err)
	}
	ps, err = paths(context.Background(), false)
	if err != nil || len(ps) != 2102 || slices.Contains(ps, "gen/") || !slices.Contains(ps, "gen/d0/f0.txt") {
		t.Fatalf("opened: %d paths, err %v", len(ps), err)
	}
	res, err = l.Search(context.Background(), wire.SearchRequest{Pattern: "needle"})
	if err != nil || !slices.Equal(searchPaths(t, res), []string{"gen/d0/f0.txt", "gen/keep.txt"}) {
		t.Fatalf("opened: search %v notes %q err %v", searchPaths(t, res), res.Notes, err)
	}
}
