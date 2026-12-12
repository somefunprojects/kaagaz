package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZP1ReviewRootedAtFastConfirmDoubleFix reproduces the shared-slice
// corruption in rooted.AtFast (lookup/serve/serve.go:695-704): lookupwire's
// AtFast captures v (sharing its Groups[i].Hits slice) and returns (v, true, nil)
// on a quiet confirm. rooted.AtFast calls r.fix(v, err) on leg 1 (mutating
// "sub/b.go" -> "b.go" in place), and then calls r.fix(v, err) a second time
// in confirm. On the second call, "b.go" no longer has prefix "sub/", so r.fix
// corrupts it to External: true, Path: "<top>/b.go" and appends a bogus
// "outside the editor's root" note.
func TestZZP1ReviewRootedAtFastConfirmDoubleFix(t *testing.T) {
	t.Skip("moot under the F2 fallback (round 2): a sub-root editor's AtFast walks first and returns no confirm, so there is no second fix")
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel, body string) {
		t.Helper()
		p := filepath.Join(top, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("sub/a.go", afUse)
	put("sub/b.go", afDef)
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	lk := lookupwire.New(lookup.New(ws, diskGopls{top}), nil)
	r := rooted{Lookups: lk, top: top, sub: "sub/"}

	v1, conf, err := r.AtFast(context.Background(), "a.go", 3, 14, "Helper")
	if err != nil || conf == nil {
		t.Fatalf("leg 1: conf=%v err=%v", conf != nil, err)
	}
	if got := hitsOf(v1); got != "b.go:3" {
		t.Fatalf("leg 1 hits = %q, want b.go:3", got)
	}

	v2, same, err := conf(context.Background())
	if err != nil || !same {
		t.Fatalf("confirm: same=%v err=%v", same, err)
	}
	var hits []wire.LookupHit
	for _, g := range v2.Groups {
		hits = append(hits, g.Hits...)
	}
	if len(hits) != 1 || hits[0].Path != "b.go" || hits[0].External {
		t.Fatalf("confirm corrupted hit after double r.fix: %+v (notes: %v)", hits, v2.Notes)
	}
	for _, note := range v2.Notes {
		if strings.Contains(note, "outside the editor's root") {
			t.Fatalf("confirm appended bogus outside note: %v", v2.Notes)
		}
	}
}

type subMoveGopls struct {
	top string
}

func (g subMoveGopls) Definition(_ context.Context, _ lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	// While snap still has old c.go, return a hit in other/b.go (inside the
	// git worktree, outside the editor's sub/ root). Once snap sees new c.go,
	// return sub/local.go (inside sub/).
	b, _ := snap.Content("sub/c.go")
	target := "other/b.go"
	if strings.Contains(string(b), "local") {
		target = "sub/local.go"
	}
	return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.top, filepath.FromSlash(target)), Line: 3, Col: 6}}}, nil
}

func (subMoveGopls) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

// TestZZP1ReviewRootedHitOutsideSubStaleUnconfirmed reproduces the sub-root
// non-jump fast-path hole (lookup/serve/serve.go:695-699 + ui/definition.go:478,565):
// when LookupFast answers from a stale Last with a hit inside the git worktree
// but outside the editor's sub/ root, rooted.fix turns that hit into
// External: true, Lib: "" (a non-jump refusal). Because rooted.AtFast does not
// fall back to walk-first, the UI displays the stale "defined outside workspace"
// refusal and never runs confirm or walks to discover the hit moved into sub/.
func TestZZP1ReviewRootedHitOutsideSubStaleUnconfirmed(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel, body string) {
		t.Helper()
		p := filepath.Join(top, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("sub/a.go", afUse)
	put("sub/c.go", "package p\n\n// other\n")
	put("other/b.go", afDef)
	put("sub/local.go", afDef)
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Change sub/c.go on disk so a fresh walk resolves Helper to sub/local.go.
	put("sub/c.go", "package p\n\n// local\n")

	lk := lookupwire.New(lookup.New(ws, subMoveGopls{top: top}), nil)
	r := rooted{Lookups: lk, top: top, sub: "sub/"}

	v, conf, err := r.AtFast(context.Background(), "a.go", 3, 14, "Helper")
	if err != nil {
		t.Fatal(err)
	}
	// A non-jump External hit with Lib == "" must fall back to walk-first
	// (conf == nil, returning fresh local.go:3), just like service.go:155 does
	// for worktree-external hits.
	if conf != nil || hitsOf(v) != "local.go:3" {
		t.Fatalf("outside-sub hit took fast path instead of walk-first: conf=%v hits=%q (want conf=nil, local.go:3)", conf != nil, hitsOf(v))
	}
}
