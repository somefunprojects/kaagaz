package front

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

func TestHandleRenameRefusesOffAndIndexMode(t *testing.T) {
	dir := realTemp(t)
	write(t, filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(dir, "go.mod"), "module example.com/r\n\ngo 1.21\n")
	file := filepath.Join(dir, "a.go")
	write(t, file, "package r\nfunc Foo() {}\n")

	fr := New(Options{Off: false})
	defer func() { _ = fr.Shutdown(context.Background()) }()

	at := lookup.Loc{Path: file, Line: 2, Col: 6}
	snap := snapOf(t, file)

	hOff := fr.Handle(dir, ModeOff, nil)
	defer hOff.Release()
	if _, err := hOff.Rename(context.Background(), at, snap, "Bar"); !errors.Is(err, lookup.ErrOff) {
		t.Fatalf("ModeOff Rename err = %v, want ErrOff", err)
	}

	hIdx := fr.Handle(dir, ModeIndex, nil)
	defer hIdx.Release()
	if _, err := hIdx.Rename(context.Background(), at, snap, "Bar"); !errors.Is(err, lookup.ErrIndexOnly) {
		t.Fatalf("ModeIndex Rename err = %v, want ErrIndexOnly", err)
	}

	hRel := fr.Handle(dir, ModeGopls, nil)
	hRel.Release()
	if _, err := hRel.Rename(context.Background(), at, snap, "Bar"); !errors.Is(err, lookup.ErrOff) {
		t.Fatalf("released Handle Rename err = %v, want ErrOff", err)
	}
}

func TestRealGoplsFrontRename(t *testing.T) {
	bin := realGopls(t)
	main := realTemp(t)
	write(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(main, "go.mod"), "module example.com/lib\n\ngo 1.21\n")
	write(t, filepath.Join(main, "lib.go"), srcLib)
	write(t, filepath.Join(main, "use.go"), srcUse)

	h := newHooked(t, Options{Binary: bin})
	ctx := context.Background()
	at := lookup.Loc{Path: filepath.Join(main, "use.go"), Line: 3, Col: 9}
	res, err := h.Rename(ctx, at, snapOf(t, at.Path), "WarmRenamed")
	if err != nil {
		t.Fatalf("Front.Rename: %v", err)
	}
	if len(res.Edits) != 2 {
		t.Fatalf("len(res.Edits) = %d, want 2", len(res.Edits))
	}
}
