package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// rev-click BIG: cmd-click sends the tab's path, which is relative to the
// editor's root (ui tab.path: "under Root"). For an editor rooted at sub/
// of the worktree, rooted.Def passes that path on unchanged, and the
// service resolves a relative path against the worktree top (fileid.Names).
// A cmd-click on Sub in sub/a.go line 5 is read as top-level a.go line 5,
// where Top stands: the answer is Top's definition, shown as "Sub is
// defined outside the workspace: …/a.go:3". dt is unaffected (it sends
// absolute paths). A fake gopls answers only at sub/a.go:5:9 (gopls-wait
// 2026-12-01: the index no longer answers a position).
func TestZZRevClickSubRootPathResolvedAgainstTop(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]string{
		"go.mod":   "module example.com/m\n\ngo 1.26\n",
		"a.go":     "package m\n\nfunc Top() {}\n\nvar _ = Top\n",
		"sub/a.go": "package sub\n\nfunc Sub() {}\n\nvar _ = Sub\n",
	} {
		p := filepath.Join(top, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	// what Lookups builds for an editor rooted at top/sub
	ls := &fakels.LS{Any: &fakels.Reply{Err: lookup.ErrNoIdent}}
	ls.On("def", lookup.Loc{Path: filepath.Join(top, "sub", "a.go"), Line: 5, Col: 9},
		fakels.Reply{Answer: lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(top, "sub", "a.go"), Line: 3, Col: 6}}}})
	var l lookupwire.Lookups = rooted{lookupwire.New(lookup.New(ws, ls), nil), top, "sub/"}
	// what ui/definition.go sends: the tab's root-relative path, buffer position of Sub
	v, err := l.DefAt(context.Background(), "a.go", 5, 9, "")
	if err != nil {
		t.Fatal(err)
	}
	got := hitsOf(v)
	if got != "a.go:3" {
		t.Fatalf("cmd-click on Sub in sub/a.go (editor root sub/): hits %q, want Sub's definition a.go:3 (root-relative); notes %q", got, v.Notes)
	}
}
