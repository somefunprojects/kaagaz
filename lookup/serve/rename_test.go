package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui"
)

func TestRenameServeRefusals(t *testing.T) {
	ctx := context.Background()

	// 1. Plain folder (not a git worktree) refuses cleanly.
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "a.go"), []byte("package a\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _, renFolder, hFolder, err := lookupsAll(folder, "", nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer hFolder.Release()
	if _, err := renFolder(ctx, ui.RenameRequest{Path: "a.go", Line: 2, Col: 6, NewName: "Bar"}); err == nil || !strings.Contains(err.Error(), "gopls") {
		t.Fatalf("folder rename err = %v, want plain refusal", err)
	}

	// 2. Git worktree in ModeOff and ModeIndex refuses cleanly.
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/r\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package r\nfunc Foo() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _, renOff, hOff, err := lookupsAll(repo, "", nil, Options{Mode: front.ModeOff})
	if err != nil {
		t.Fatal(err)
	}
	defer hOff.Release()
	if _, err := renOff(ctx, ui.RenameRequest{Path: "a.go", Line: 2, Col: 6, NewName: "Bar"}); err == nil || !strings.Contains(err.Error(), "lookups are off") {
		t.Fatalf("ModeOff rename err = %v", err)
	}

	_, _, _, renIdx, hIdx, err := lookupsAll(repo, "", nil, Options{Mode: front.ModeIndex})
	if err != nil {
		t.Fatal(err)
	}
	defer hIdx.Release()
	if _, err := renIdx(ctx, ui.RenameRequest{Path: "a.go", Line: 2, Col: 6, NewName: "Bar"}); err == nil || !strings.Contains(err.Error(), "turn gopls on") {
		t.Fatalf("ModeIndex rename err = %v", err)
	}

	// 3. Unsaved Go buffer larger than workspace.MaxFile refuses cleanly (R64/R74).
	big := strings.Repeat("a", workspace.MaxFile+1)
	b := buffer.New(rope.FromString(big), buffer.Options{})
	snap := b.Snapshot()
	_, _, _, renBig, hBig, err := lookupsAll(repo, "", func() []ui.Unsaved {
		return []ui.Unsaved{{Path: "a.go", Text: snap}}
	}, Options{Mode: front.ModeGopls})
	if err != nil {
		t.Fatal(err)
	}
	defer hBig.Release()
	if _, err := renBig(ctx, ui.RenameRequest{Path: "a.go", Line: 2, Col: 6, NewName: "Bar"}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("large unsaved rename err = %v, want too large refusal", err)
	}
}
