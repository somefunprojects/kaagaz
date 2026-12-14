package lookup

// Round-2 review tests restated for the content-hash hover contract (Seen):
//
// With the name check deleted and hover carrying Seen (the sha256 of the clean
// tab's bytes), a stale hash is refused "not the text shown" with 0 walks and
// 0 sends whatever Name held (empty, trailing dot, or qualified).

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev2HoverEmptyNameReturnsWrongSymbolAfterDiskChange (finding 5):
// even with empty Name, a stale Seen hash (tab still showing v1 after disk
// replaced Hello with World) is refused "not the text shown" with 0 walks and
// 0 sends.
func TestZZRev2HoverEmptyNameReturnsWrongSymbolAfterDiskChange(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc Hello() int { return 1 }\nfunc World() string { return \"x\" }\n\nvar X = Hello()\n"
	v2 := "package p\n\nfunc Hello() int { return 1 }\nfunc World() string { return \"x\" }\n\nvar X = World()\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h1 := snap.Files["a.go"]
	sends := 0
	answer := func(_ context.Context, _ Loc, snap *workspace.Snapshot) (string, error) {
		b, _ := snap.Content("a.go")
		if string(b) == v1 {
			return "func Hello() int", nil
		}
		return "func World() string", nil
	}
	svc := New(ws, snapHoverSender{
		hover: answer,
		hoverSend: func(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error) {
			sends++
			return answer(ctx, at, snap)
		},
	}).(Hovers)

	if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	walks0 := ws.Stats().Refreshes
	text, why, err := svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 6, Col: 9},
		Name: "",
		Seen: h1,
	})
	if err != nil || text != "" || why != "not the text shown" {
		t.Fatalf("stale hash with empty Name: got text=%q why=%q err=%v; want refused %q", text, why, err, "not the text shown")
	}
	if w := ws.Stats().Refreshes - walks0; w != 0 || sends != 0 {
		t.Fatalf("stale hash with empty Name did %d walks and %d sends; want 0, 0", w, sends)
	}
}

// TestZZRev2HoverTrailingDotNameBypassesCheck (finding 6):
// regardless of any Name value (e.g. "pkg." at a now-past-EOL column after disk
// shortened line 6), a stale Seen hash is refused "not the text shown" with 0
// walks and 0 sends.
func TestZZRev2HoverTrailingDotNameBypassesCheck(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nfunc Hello() int { return 1 }\nfunc World() string { return \"x\" }\n\nvar X = somethingLong + Hello()\n"
	v2 := "package p\n\nfunc Hello() int { return 1 }\nfunc World() string { return \"x\" }\n\nvar X = World\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h1 := snap.Files["a.go"]
	hovers, sends := 0, 0
	svc := New(ws, snapHoverSender{
		hover: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			hovers++
			return "func World() string", nil
		},
		hoverSend: func(_ context.Context, _ Loc, _ *workspace.Snapshot) (string, error) {
			sends++
			return "func World() string", nil
		},
	}).(Hovers)

	if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	walks0 := ws.Stats().Refreshes
	text, why, err := svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 6, Col: 25},
		Name: "pkg.",
		Seen: h1,
	})
	if err != nil || text != "" || why != "not the text shown" {
		t.Fatalf("stale hash at shortened line: got text=%q why=%q err=%v; want refused %q", text, why, err, "not the text shown")
	}
	if w := ws.Stats().Refreshes - walks0; w != 0 || hovers != 0 || sends != 0 {
		t.Fatalf("stale hash at shortened line did %d walks, %d hovers, %d sends; want 0, 0, 0", w, hovers, sends)
	}
}

// TestZZRev2HoverQualifiedNameWrongPackageOrType (finding 7):
// after disk changes pkgA.Hello to pkgB.Hello, a stale Seen hash (tab still
// showing v1) is refused "not the text shown" with 0 walks and 0 sends; once
// the tab reloads (Seen = v2's hash) it walks once, sends once, and answers
// pkgB.Hello.
func TestZZRev2HoverQualifiedNameWrongPackageOrType(t *testing.T) {
	root, ws := newHoverTestRepo(t)
	aPath := filepath.Join(root, "a.go")
	v1 := "package p\n\nvar X = pkgA.Hello()\n"
	v2 := "package p\n\nvar X = pkgB.Hello()\n"
	if err := os.WriteFile(aPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h1 := snap.Files["a.go"]
	h2 := workspace.Blob(sha256.Sum256([]byte(v2)))
	sends := 0
	answer := func(_ context.Context, _ Loc, snap *workspace.Snapshot) (string, error) {
		b, _ := snap.Content("a.go")
		if string(b) == v1 {
			return "func pkgA.Hello() int", nil
		}
		return "func pkgB.Hello() string", nil
	}
	svc := New(ws, snapHoverSender{
		hover: answer,
		hoverSend: func(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error) {
			sends++
			return answer(ctx, at, snap)
		},
	}).(Hovers)

	if err := os.WriteFile(aPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	walks0 := ws.Stats().Refreshes
	text, why, err := svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 3, Col: 14},
		Name: "pkgA.Hello",
		Seen: h1,
	})
	if err != nil || text != "" || why != "not the text shown" {
		t.Fatalf("stale hash after pkgA->pkgB: got text=%q why=%q err=%v; want refused %q", text, why, err, "not the text shown")
	}
	if w := ws.Stats().Refreshes - walks0; w != 0 || sends != 0 {
		t.Fatalf("stale hash after pkgA->pkgB did %d walks and %d sends; want 0, 0", w, sends)
	}

	text, why, err = svc.LookupHover(context.Background(), Request{
		Pos:  &Pos{Path: "a.go", Line: 3, Col: 14},
		Seen: h2,
	})
	if err != nil || text != "func pkgB.Hello() string" || why != "" {
		t.Fatalf("reloaded pkgB hover: got text=%q why=%q err=%v; want %q", text, why, err, "func pkgB.Hello() string")
	}
	if w := ws.Stats().Refreshes - walks0; w != 1 || sends != 1 {
		t.Fatalf("reloaded pkgB hover did %d walks and %d sends; want 1, 1", w, sends)
	}
}
