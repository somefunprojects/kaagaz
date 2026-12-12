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

// Reviewer (walks obey ignore rules). Promise 2: a collapsed folder is one
// row "dir/" that can be opened. An editor opened on a folder inside a
// worktree (sub != "") whose own folder, or a folder above it, is the one
// collapsed: e.g. ~/code/repo/scratch, 2100 untracked files, opened on
// scratch/ or scratch/out. The untracked files are hidden and there is no
// row to open them; search says "not searched until opened" with nothing
// that opens it.
func TestZZRevRootInsideCollapsed(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, at := range []string{"gen", "gen/d0"} {
		t.Run(strings.ReplaceAll(at, "/", "_"), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			root, _ := filepath.EvalSymlinks(t.TempDir())
			zzGit(t, root, "init", "-q")
			zzPut(t, filepath.Join(root, "a.txt"), "a\n")
			zzPut(t, filepath.Join(root, "gen", "d0", "keep.txt"), "needle tracked\n")
			zzGit(t, root, "add", ".")
			for i := 0; i < 2100; i++ {
				zzPut(t, filepath.Join(root, "gen", fmt.Sprintf("d%d", i/500), fmt.Sprintf("f%d.txt", i)), "x\n")
			}
			zzPut(t, filepath.Join(root, "gen", "d0", "f0.txt"), "needle untracked\n")
			l, paths, h, err := lookups(filepath.Join(root, filepath.FromSlash(at)), "", nil, Options{Mode: front.ModeIndex})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Release()
			for _, fresh := range []bool{false, true, true} {
				ps, err := paths(context.Background(), fresh)
				if ps == nil {
					continue
				}
				var short *ui.ListShort
				errors.As(err, &short)
				listed := slices.Contains(ps, "d0/f0.txt") || slices.Contains(ps, "f0.txt")
				openable := short != nil && short.Open != nil && len(short.Folders) > 0
				if !listed && !openable {
					t.Fatalf("editor at %s: untracked files neither listed nor openable: %d paths %q, short %+v", at, len(ps), ps[:min(len(ps), 5)], short)
				}
			}
			res, err := l.Search(context.Background(), wire.SearchRequest{Pattern: "needle"})
			if err != nil {
				t.Fatal(err)
			}
			if got := searchPaths(t, res); len(got) != 2 {
				t.Errorf("editor at %s: search found %q (notes %q); the untracked needle cannot be reached from here", at, got, res.Notes)
			}
		})
	}
}
