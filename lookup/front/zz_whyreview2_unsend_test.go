package front

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// BIG: lookup/front/query.go:181-182 (Front.asIs) returns NotAsIs{Why: "file changed"}
// whenever len(diff(f.root, f.sent, cur)) > 0. Closing an overlay calls f.unsend
// (lookup/front/overlay.go:64-68,99), deleting the file from f.sent even when zero
// bytes changed on disk (e.g. edit then undo/discard, or save with identical bytes).
// The next DefinitionAsIs therefore falsely reports "file changed".
func TestZZWhyReview2ClosedOverlayUnchangedDiskNotFileChanged(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	other := filepath.Join(root, "b.go")
	write(t, other, "package a\n\nvar B = 1\n")

	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	fr := New(fk.options())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})

	h := fr.Handle(root, ModeGopls, nil)
	if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("warm: %v", err)
	}
	if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("premise: DefinitionAsIs should succeed when clean: %v", err)
	}

	// Open an overlay on b.go and then close it (e.g. user undoes or discards the edit).
	// Nothing on disk changes at all.
	if err := h.Open(other, 1, "package a\n\nvar B = 2\n"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := h.Close(other); err != nil {
		t.Fatalf("Close: %v", err)
	}

	_, err = h.DefinitionAsIs(context.Background(), atCall(root), snap)
	var na *lookup.NotAsIs
	if !errors.As(err, &na) {
		t.Fatalf("DefinitionAsIs after overlay close: err = %v, want *lookup.NotAsIs", err)
	}
	if na.Why == "file changed" {
		t.Fatalf("closed overlay with zero disk changes falsely reported Why = %q (want %q)", na.Why, "other")
	}
}

// BIG: lookup/front/handle.go:276-295 (dropOverlays) also calls f.unsend when a
// second editor handle on the same worktree leaves gopls mode or releases while
// holding an overlay. With zero disk changes, the first editor's DefinitionAsIs
// then falsely reports "file changed" (lookup/front/query.go:181-182).
func TestZZWhyReview2DroppedOverlayOtherHandleNotFileChanged(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	other := filepath.Join(root, "b.go")
	write(t, other, "package a\n\nvar B = 1\n")

	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	fr := New(fk.options())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})

	h1 := fr.Handle(root, ModeGopls, nil)
	h2 := fr.Handle(root, ModeGopls, nil)
	if _, err := h1.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("warm: %v", err)
	}
	if err := h2.Open(other, 1, "package a\n\nvar B = 2\n"); err != nil {
		t.Fatalf("h2.Open: %v", err)
	}
	// h2 leaves gopls mode; its overlay is dropped asynchronously via dropOverlays -> f.unsend.
	h2.SetMode(ModeIndex)

	// Wait for dropOverlays to clear f.ov so DefinitionAsIs reaches the diff check.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err = h1.DefinitionAsIs(context.Background(), atCall(root), snap)
		var na *lookup.NotAsIs
		if !errors.As(err, &na) {
			t.Fatalf("h1.DefinitionAsIs after h2 dropped overlay: err = %v, want *lookup.NotAsIs", err)
		}
		if na.Why != "unsaved buffer" {
			if na.Why == "file changed" {
				t.Fatalf("other handle dropped overlay with zero disk changes; falsely reported Why = %q (want %q)", na.Why, "other")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for dropOverlays to clear h2's overlay")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
