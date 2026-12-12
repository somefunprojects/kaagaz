package lookup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

type p1StaleLeg1LS struct {
	root string
}

func (g p1StaleLeg1LS) Definition(_ context.Context, _ Loc, snap *workspace.Snapshot) (Answer, error) {
	b, _ := snap.Content("c.go")
	if strings.Contains(string(b), "fresh") {
		// Fresh snapshot: valid identifier "Helper" at b.go:3:6.
		return Answer{Locs: []Loc{{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 6}}}, nil
	}
	// Stale snapshot: unconverted column (or wrong col on same line -> Stale hit).
	return Answer{Locs: []Loc{{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 1, Unconverted: true}}}, nil
}

func (p1StaleLeg1LS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrOff
}

// TestZZP1ReviewLookupFastRejectsStaleHitOnLeg1 reproduces the missing freshness
// check in service.LookupFast (index/lookup/service.go:154-158): it only checks
// res.Hits[0].Fed == FedMoved, not res.Stale / res.Hits[0].Stale. When leg 1
// produces a non-fresh hit (Unconverted or !wholeIdent on a stale Last),
// LookupFast takes the fast path (confirm != nil) instead of walking first,
// whereas in the UI a non-wholeIdent hit is refused without ever running confirm.
func TestZZP1ReviewLookupFastRejectsStaleHitOnLeg1(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("a.go", "package p\n\nfunc use() { Helper() }\n")
	put("b.go", "package p\n\nfunc Helper() {}\n")
	put("c.go", "package p\n\n// old\n")
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Update c.go on disk so a fresh walk yields the fresh hit.
	put("c.go", "package p\n\n// fresh\n")

	svc := New(ws, p1StaleLeg1LS{root: root}).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 14}, Name: "Helper", Budget: time.Minute}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil || res.Stale {
		t.Fatalf("LookupFast took fast path on a stale/unconverted leg-1 hit: conf=%v stale=%v hit=%+v (want walk-first, fresh hit)",
			conf != nil, res.Stale, res.Hits)
	}
}

type p1DupConfirmLS struct {
	root string
	call int
}

func (g *p1DupConfirmLS) Definition(_ context.Context, _ Loc, _ *workspace.Snapshot) (Answer, error) {
	g.call++
	hit := Loc{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 6}
	if g.call == 1 {
		return Answer{Locs: []Loc{hit}}, nil
	}
	// Confirm re-ask: duplicate locations for b.go:3:6 while b.go moves on disk
	// (FedMoved) AND another hit is dropped in a gitignored file (Dropped > 0, Outside == 0).
	_ = os.WriteFile(filepath.Join(g.root, "b.go"), []byte("package p\n\n\nfunc Helper() {}\n"), 0o644)
	return Answer{Locs: []Loc{hit, hit, {Path: filepath.Join(g.root, "ignored.go"), Line: 3, Col: 6}}}, nil
}

func (*p1DupConfirmLS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrOff
}

// TestZZP1ReviewConfirmDuplicateHitsBypassGuard reproduces the guard bypass in
// service.LookupFast's confirm closure (index/lookup/service.go:168): it checks
// `len(again.Hits) == 1 && (again.Dropped > 0 || again.Changed || again.Hits[0].Fed == FedMoved)`.
// When gopls returns duplicate locations for the same place (len(again.Hits) == 2),
// finish.go does not deduplicate them, so service.go:168 skips the guard even
// though every hit is FedMoved and another definition was dropped (Dropped == 1).
// Downstream, ui.defAsk deduplicates the two hits to 1 (with d.exts == 0) and
// ui/defconfirm.go:105 silently confirms it as "the same place".
func TestZZP1ReviewConfirmDuplicateHitsBypassGuard(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(".gitignore", "ignored.go\n")
	put("ignored.go", "package p\n\nfunc Helper() {}\n")
	put("a.go", "package p\n\nfunc use() { Helper() }\n")
	put("b.go", "package p\n\nfunc Helper() {}\n")
	put("c.go", "package p\n\n// v1\n")
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	ls := &p1DupConfirmLS{root: root}
	svc := New(ws, ls).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 14}, Name: "Helper", Budget: time.Minute}
	_, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf == nil {
		t.Fatalf("leg 1: conf=%v err=%v", conf != nil, err)
	}

	// Change c.go so confirm re-asks gopls.
	put("c.go", "package p\n\n// v2\n")

	again, same, err := conf(context.Background())
	if err == nil {
		t.Fatalf("confirm with duplicate FedMoved hits + Dropped=1 returned nil error (same=%v hits=%+v dropped=%d); want error",
			same, again.Hits, again.Dropped)
	}
}
