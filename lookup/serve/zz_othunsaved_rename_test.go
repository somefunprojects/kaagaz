package serve

// Review (other-unsaved): lookup/front/rename.go (RenameResult / renameNow)
// does not collect or report Answer.Others, and makeRenameFunc does not refuse
// renames affected by another editor's unsaved overlay.
//
// 1. Both editors unsaved on x.go, B fed last: A triggers Rename on Do in a.go.
//    A's feed.sent still matches A's text so A does not resend; gopls computes
//    byte offsets in B's unsaved x.go (FromOpen: true); makeRenameFunc stamps
//    FedRev = A's own buffer revision onto B's offsets! ui/rename.go's
//    validateRenameResult sees FromOpen==true and FedRev==curSnap.Rev() and
//    silently applies B's byte offsets to A's unsaved buffer (renaming B.Do
//    instead of A.Do, or corrupting unrelated bytes).
//
// 2. A has x.go unsaved (removing the sole call to Solo), B has x.go clean:
//    B triggers Rename on Solo in a.go. gopls sees A's unsaved x.go (no call
//    to Solo) and returns edits for a.go only (FromOpen: false, valid DiskHash).
//    x.go is silently omitted from the rename, breaking the saved code on disk.

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui"
)

type ouRenameEditor struct {
	h    *front.Handle
	f    *feed
	ren  ui.RenameFunc
	bufs []ui.Unsaved
}

func newOuRenameEditor(t *testing.T, fr *front.Front, root string) *ouRenameEditor {
	t.Helper()
	h := fr.Handle(root, front.ModeGopls, nil)
	t.Cleanup(h.Release)
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	e := &ouRenameEditor{h: h}
	e.f = &feed{bufs: func() []ui.Unsaved { return e.bufs }, ov: h, mode: h.ModeNow, root: root}
	e.ren = makeRenameFunc(ws, h, &lookupwire.FedTracker{}, e.f.update, false, "")
	return e
}

func dirtySnap(text string) *buffer.Snapshot {
	b := buffer.New(rope.FromString(""), buffer.Options{})
	cs, err := change.New(0, change.Replace{Start: 0, End: 0, Text: text})
	if err != nil {
		panic(err)
	}
	if _, err := b.Apply(buffer.Tx{Changes: cs}); err != nil {
		panic(err)
	}
	return b.Snapshot()
}

func TestZZOthUnsavedRenameBothUnsavedStampsWrongFedRev(t *testing.T) {
	r := newFastRepo(t, map[string]string{
		"go.mod": afMod,
		"a.go":   ouUse,
		"y.go":   ouTypes,
		"x.go":   ouDisk,
	})
	r.warm("a.go", 3, 13, "Do", "x.go:3")

	a := newOuRenameEditor(t, r.fr, r.root)
	b := newOuRenameEditor(t, r.fr, r.root)

	snapA := dirtySnap(ouUnsaved) // A.Do on line 4
	snapB := dirtySnap(ouOther)   // A.Do on line 5 (B fed last)
	a.bufs = []ui.Unsaved{{Path: "x.go", Text: snapA}}
	a.f.update()
	b.bufs = []ui.Unsaved{{Path: "x.go", Text: snapB}}
	b.f.update()

	// A renames A.Do -> Run from a.go. gopls holds B's ouOther!
	res, err := a.ren(context.Background(), ui.RenameRequest{Path: "a.go", Line: 3, Col: 13, NewName: "Run"})
	if err != nil {
		return // refused: safe
	}
	for _, fe := range res.Files {
		if fe.Path != "x.go" {
			continue
		}
		// Check whether the byte offsets stamped with A's FedRev actually point at
		// A's "func (A) Do" rather than B's offset!
		wantOff := strings.Index(ouUnsaved, "func (A) Do") + len("func (A) ")
		if len(fe.Edits) != 1 || fe.Edits[0].Start != wantOff {
			t.Errorf("rename in A returned x.go edits %+v (FromOpen=%v, FedRev=%d, snapA.Rev=%d) computed from B's buffer, want refusal or A's offset %d",
				fe.Edits, fe.FromOpen, fe.FedRev, snapA.Rev(), wantOff)
		}
	}
}

func TestZZOthUnsavedRenameCleanMissesDiskRef(t *testing.T) {
	const (
		declA  = "package p\n\nfunc Solo() {}\n"
		refX   = "package p\n\nfunc Call() { Solo() }\n"
		noRefX = "package p\n\nfunc Call() {}\n"
	)
	r := newFastRepo(t, map[string]string{
		"go.mod": afMod,
		"a.go":   declA,
		"x.go":   refX,
	})
	r.warm("x.go", 3, 15, "Solo", "a.go:3")

	a := newOuRenameEditor(t, r.fr, r.root)
	b := newOuRenameEditor(t, r.fr, r.root)

	// A has x.go unsaved with the call to Solo deleted.
	a.bufs = []ui.Unsaved{{Path: "x.go", Text: dirtySnap(noRefX)}}
	a.f.update()

	// B has everything clean and renames Solo -> Renamed in a.go.
	res, err := b.ren(context.Background(), ui.RenameRequest{Path: "a.go", Line: 3, Col: 6, NewName: "Renamed"})
	if err != nil {
		return // refused: safe
	}
	hasX := false
	for _, fe := range res.Files {
		if fe.Path == "x.go" {
			hasX = true
		}
	}
	if !hasX {
		t.Errorf("B (clean) renamed Solo -> Renamed and succeeded with files %+v, silently omitting x.go (whose disk copy calls Solo) because A had x.go unsaved", res.Files)
	}
}
