package lookup

// New contract tests for content-hash hover (Seen):
//   - zero hash refused "not the text shown" on both legs with 0 walks;
//   - exactly one of held/same true (both combinations) refused "not the text
//     shown" with 0 walks;
//   - leg 2 walks once and refuses "not the text shown" before any send when
//     the walked hash != Seen.

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev3HoverZeroHashRefusedBothLegsNoWalk guards that a zero Seen hash is
// refused "not the text shown" with 0 walks and 0 Hover/HoverSend calls on
// both leg 1 (last nil, unchanged disk, changed disk) and leg 2 directly.
func TestZZRev3HoverZeroHashRefusedBothLegsNoWalk(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	hovers, sends := 0, 0
	hs := snapHoverSender{
		hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			hovers++
			return "func F()", nil
		},
		hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			sends++
			return "func F()", nil
		},
	}
	svc := New(ws, hs).(Hovers)
	req := Request{Pos: &Pos{Path: "a.go", Line: 3, Col: 6}} // Seen is zero

	check := func(step string, fn func() (string, string, error)) {
		t.Helper()
		walks0, hovers0, sends0 := ws.Stats().Refreshes, hovers, sends
		text, why, err := fn()
		if err != nil || text != "" || why != "not the text shown" {
			t.Fatalf("%s: got text=%q why=%q err=%v; want refused %q", step, text, why, err, "not the text shown")
		}
		if w := ws.Stats().Refreshes - walks0; w != 0 || hovers != hovers0 || sends != sends0 {
			t.Fatalf("%s: walks=%d hovers=%d sends=%d; want 0, 0, 0", step, w, hovers-hovers0, sends-sends0)
		}
	}

	// Before any walk (last == nil): leg 1 and direct leg 2.
	check("last nil leg 1", func() (string, string, error) { return svc.LookupHover(context.Background(), req) })
	check("last nil leg 2", func() (string, string, error) { return svc.(*service).hover(context.Background(), req, hs) })

	// After a walk, disk unchanged: leg 1 and direct leg 2.
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	check("unchanged disk leg 1", func() (string, string, error) { return svc.LookupHover(context.Background(), req) })
	check("unchanged disk leg 2", func() (string, string, error) { return svc.(*service).hover(context.Background(), req, hs) })

	// After disk changed since last walk: leg 1 and direct leg 2.
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package p\n\nfunc F() { _ = 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("changed disk leg 1", func() (string, string, error) { return svc.LookupHover(context.Background(), req) })
	check("changed disk leg 2", func() (string, string, error) { return svc.(*service).hover(context.Background(), req, hs) })
}

// TestZZRev3HoverExactlyOneOfHeldSameRefusedNoWalk guards both combinations
// where exactly one of held (last.Files[path] == Seen) and same
// (last.Unchanged(path)) is true: each refuses "not the text shown" with 0
// walks, 0 Hover calls, and 0 HoverSend calls.
//
// Note on combinations:
//   - held=true, same=false: disk changed since last walk, tab not reloaded.
//   - held=false, same=true: walk already moved to newer disk bytes, disk
//     unchanged since walk, tab still on older bytes (tab behind the walk).
//   - (held=false, same=false is the tab ahead of the walk — saved or reloaded
//     while disk holds the new bytes — which enters leg 2, walks once, sends,
//     and answers.)
func TestZZRev3HoverExactlyOneOfHeldSameRefusedNoWalk(t *testing.T) {
	v1 := "package p\n\nfunc F() int { return 1 }\n"
	v2 := "package p\n\nfunc F() string { return \"x\" }\n"
	h1 := workspace.Blob(sha256.Sum256([]byte(v1)))

	t.Run("held_true_same_false", func(t *testing.T) {
		root, ws := newHoverTestRepo(t)
		aPath := filepath.Join(root, "a.go")
		if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		// Disk changes to v2; tab not reloaded (Seen stays h1 == last.Files["a.go"]).
		if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
			t.Fatal(err)
		}
		hovers, sends := 0, 0
		svc := New(ws, snapHoverSender{
			hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
				hovers++
				return "func F()", nil
			},
			hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) { sends++; return "func F()", nil },
		}).(Hovers)

		walks0 := ws.Stats().Refreshes
		text, why, err := svc.LookupHover(context.Background(), Request{
			Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
			Seen: h1,
		})
		if err != nil || text != "" || why != "not the text shown" {
			t.Fatalf("held=true same=false: got text=%q why=%q err=%v; want refused %q", text, why, err, "not the text shown")
		}
		if w := ws.Stats().Refreshes - walks0; w != 0 || hovers != 0 || sends != 0 {
			t.Fatalf("held=true same=false: walks=%d hovers=%d sends=%d; want 0, 0, 0", w, hovers, sends)
		}
	})

	t.Run("held_false_same_true", func(t *testing.T) {
		root, ws := newHoverTestRepo(t)
		aPath := filepath.Join(root, "a.go")
		// Walk already read v2 and disk is still v2; tab still shows v1 (Seen = h1).
		if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		hovers, sends := 0, 0
		svc := New(ws, snapHoverSender{
			hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
				hovers++
				return "func F()", nil
			},
			hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) { sends++; return "func F()", nil },
		}).(Hovers)

		walks0 := ws.Stats().Refreshes
		text, why, err := svc.LookupHover(context.Background(), Request{
			Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
			Seen: h1,
		})
		if err != nil || text != "" || why != "not the text shown" {
			t.Fatalf("held=false same=true: got text=%q why=%q err=%v; want refused %q", text, why, err, "not the text shown")
		}
		if w := ws.Stats().Refreshes - walks0; w != 0 || hovers != 0 || sends != 0 {
			t.Fatalf("held=false same=true: walks=%d hovers=%d sends=%d; want 0, 0, 0", w, hovers, sends)
		}
	})
}

// TestZZRev3HoverLeg2WalkHashMismatchRefusedBeforeSend guards leg 2: when
// neither held nor same is true (last holds v1, tab reloaded v2, disk moved on
// to v3 before leg 2 walks), leg 2 walks once, finds walked hash v3 != Seen v2,
// and refuses "not the text shown" BEFORE any HoverSend call.
func TestZZRev3HoverLeg2WalkHashMismatchRefusedBeforeSend(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc F() int { return 1 }\n"
	v2 := "package p\n\nfunc F() int { return 2 }\n"
	v3 := "package p\n\nfunc F() string { return \"3\" }\n"
	h2 := workspace.Blob(sha256.Sum256([]byte(v2)))

	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aPath, []byte(v3), 0o644); err != nil {
		t.Fatal(err)
	}
	hovers, sends := 0, 0
	svc := New(ws, snapHoverSender{
		hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			hovers++
			return "func F()", nil
		},
		hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) { sends++; return "func F()", nil },
	}).(Hovers)

	walks0 := ws.Stats().Refreshes
	text, why, err := svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 3, Col: 6},
		Seen: h2,
	})
	if err != nil || text != "" || why != "not the text shown" {
		t.Fatalf("leg 2 walk mismatch: got text=%q why=%q err=%v; want refused %q", text, why, err, "not the text shown")
	}
	if w := ws.Stats().Refreshes - walks0; w != 1 || hovers != 0 || sends != 0 {
		t.Fatalf("leg 2 walk mismatch: walks=%d hovers=%d sends=%d; want 1, 0, 0", w, hovers, sends)
	}
}
