package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/lookup/serve"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// h12: an agent's dt search in a folder outside any git worktree (a notes
// folder) answers from the folder, as the editor's own search does; dt
// refs and def say the editor does not answer them, and why.
func TestH12DtSearchInAFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for p, s := range map[string]string{
		"todo.md":           "- find the needle\n",
		"ideas/ünï.md":      "a needle here\n",
		".obsidian/a.json":  "needle hidden\n",
		"node_modules/m.js": "needle hidden\n",
	} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(s), 0o644)
	}
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: t.TempDir(), Open: filepath.Join(root, "todo.md"),
		Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ed, stop := serve.Editor(ui.NewControl(l.W, wire.NewHub(nil)), "test")
	defer stop()
	env, _ := serveFake(t, ed)

	code, out, errs := runDt(env, root, "search", "--json", "needle")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var v wire.LookupResult
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, g := range v.Groups {
		for _, h := range g.Hits {
			paths = append(paths, h.Path)
		}
	}
	slices.Sort(paths)
	if v.Layer != wire.LayerIndex || !slices.Equal(paths, []string{"ideas/ünï.md", "todo.md"}) {
		t.Fatalf("dt search: layer %q, hits %q", v.Layer, paths)
	}
	// the editor's own search asks the same service: the same answer
	lk, ok := ed.(wire.Lookups)
	if !ok {
		t.Fatal("the folder's editor does not serve lookups")
	}
	in, err := lk.Search(t.Context(), wire.SearchRequest{Pattern: "needle"})
	if err != nil || in.Layer != v.Layer || len(in.Groups) != len(v.Groups) || hitCount(in) != len(paths) {
		t.Fatalf("in-app %+v %v", in, err)
	}
	for _, op := range []string{"refs", "def"} {
		code, _, errs := runDt(env, root, op, "Two")
		if code != exitEditor || !strings.Contains(errs, "does not answer "+op) || !strings.Contains(errs, "not a git worktree") {
			t.Errorf("dt %s: exit %d, %q", op, code, errs)
		}
	}
}

func hitCount(v wire.LookupResult) int {
	n := 0
	for _, g := range v.Groups {
		n += len(g.Hits)
	}
	return n
}
