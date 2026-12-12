package embed

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// Close audit (R95, 2026-11-26): failing tests only.

const closeAuditA = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
const closeAuditB = "package p\n\nfunc Caller() int {\n\treturn Foo()\n}\n"

// The person renames Foo to Bar (F2, Bar, Enter): gopls is asked, the
// prompt says "renaming…", every file is clean. The host's Close comes
// (the person closes the harness window). Close looks (every file clean)
// and, in the instant before it shuts, gopls answers: the answer is
// applied on the view's next frame (renameLanded, a posted job; frames
// do not pass the input gate), so a.go takes unsaved edits and b.go (not
// open) is written on disk. Close goes ahead on its earlier look, the
// editor closes, and a.go's renamed text is gone: no ErrUnsaved, nothing
// in Unsaved, no one chose Discard (R95: Close refuses while any file is
// not clean; no path drops unsaved text without Discard). The code on
// disk is left half renamed (b.go calls Bar, a.go defines Foo).
func TestZZCloseAuditRenameLandingDuringCloseDropsEdits(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": closeAuditA, "/mem/ws/b.go": closeAuditB})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{From: 3, To: 3})
	r.settle()

	asked := make(chan ui.RenameRequest, 1)
	release := make(chan struct{})
	hashA, hashB := sha256.Sum256([]byte(closeAuditA)), sha256.Sum256([]byte(closeAuditB))
	a1, a2 := strings.Index(closeAuditA, "Foo() int"), strings.Index(closeAuditA, "Foo() + 1")
	b1 := strings.Index(closeAuditB, "Foo()")
	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.SetRename(func(ctx context.Context, q ui.RenameRequest) (ui.RenameResult, error) {
			asked <- q
			select {
			case <-release:
			case <-ctx.Done():
				return ui.RenameResult{}, ctx.Err()
			}
			return ui.RenameResult{Files: []ui.RenameFileEdit{
				{Path: "a.go", DiskHash: hashA, Edits: []ui.RenameTextEdit{{Start: a1, End: a1 + 3, NewText: q.NewName}, {Start: a2, End: a2 + 3, NewText: q.NewName}}},
				{Path: "b.go", DiskHash: hashB, Edits: []ui.RenameTextEdit{{Start: b1, End: b1 + 3, NewText: q.NewName}}},
			}}, nil
		})
	})
	// caret on Foo: line 3 selected; collapse to its start, then past "func "
	r.sf.key(port.KeyLeft, 0)
	for range 5 {
		r.sf.key(port.KeyRight, 0)
	}
	if err := r.ed.Run("symbol.rename"); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.typeOK("Bar") // the seed (Foo) is selected: replaced
	r.sf.key(port.KeyEnter, 0)
	select {
	case q := <-asked:
		if q.NewName != "Bar" {
			t.Fatalf("premise: asked to rename to %q", q.NewName)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the rename never reached gopls")
	}
	if u := r.ed.Unsaved(); len(u) != 0 {
		t.Fatalf("premise: files not clean before Close: %v", u)
	}

	modified := false
	shutHook = func() { // gopls answers in the instant of Close's decision
		close(release)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && !modified {
			revh13OnWS(r, func(ws *ui.Workspace) {
				if d := ws.DocumentOf("a.go"); d != nil {
					modified = d.Modified()
				}
			})
			time.Sleep(2 * time.Millisecond)
		}
	}
	err := r.ed.Close()
	shutHook = nil
	if !modified {
		t.Skip("premise: the rename did not land during the decision")
	}
	if err != nil {
		return // refused: the renamed text is kept
	}
	<-r.ed.Done()
	disk, _, _ := st.Read(context.Background(), "/mem/ws/a.go")
	diskB, _, _ := st.Read(context.Background(), "/mem/ws/b.go")
	t.Fatalf("Close returned nil while a.go held the rename's unsaved edits; after Done Unsaved()=%v, a.go on disk %q, b.go on disk %q: the renamed text is dropped without Discard", r.ed.Unsaved(), disk, diskB)
}
