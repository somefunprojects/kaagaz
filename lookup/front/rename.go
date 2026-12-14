package front

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// RenameResult is the workspace edits returned by gopls for textDocument/rename,
// along with workspace metadata from feeding snap.
type RenameResult struct {
	Edits []goplsclient.FileEdit
	Build string
	Unfed int
	// Others are the files (absolute) whose unsaved text another editor had
	// in gopls while it renamed (lookup.Answer.Others): its edits and its
	// reach are of text the asker never saw.
	Others []string
}

// Rename asks gopls to rename the Go symbol at at to newName after feeding
// snap's changed Go files.
func (fr *Front) Rename(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, newName string) (RenameResult, error) {
	return fr.rename(ctx, at, snap, newName, nil)
}

// Rename is the Front's, unless the handle's mode keeps gopls off (ModeOff ->
// lookup.ErrOff; ModeIndex -> lookup.ErrIndexOnly).
func (h *Handle) Rename(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, newName string) (r0 RenameResult, err error) {
	defer safego.Catch("lookup/front: Handle.Rename", h.caught(&err))
	var gen uint64
	var mode Mode
	var released bool
	withLock(&h.mu, func() { gen, mode, released = h.stopGen, h.mode, h.released })
	if released || mode == ModeOff {
		return RenameResult{}, lookup.ErrOff
	}
	if mode != ModeGopls {
		return RenameResult{}, lookup.ErrIndexOnly
	}
	if err := h.gate(gen); err != nil {
		return RenameResult{}, err
	}
	return h.fr.rename(ctx, at, snap, newName, &asker{h: h, gen: gen})
}

func (fr *Front) rename(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, newName string, a *asker) (RenameResult, error) {
	res, err := fr.renameNow(ctx, at, snap, newName, a)
	return handBack(fr, res, err)
}

func (fr *Front) renameNow(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, newName string, a *asker) (RenameResult, error) {
	if at.Line < 1 || at.Col < 1 || snap == nil || newName == "" {
		return RenameResult{}, lookup.ErrBadRequest
	}
	if err := fr.usable(); err != nil {
		return RenameResult{}, err
	}
	f, abs, err := fr.routeUse(ctx, at.Path, true, a)
	if err != nil {
		return RenameResult{}, err
	}
	if snap.ID.Root != f.root {
		return RenameResult{}, fmt.Errorf("%w: a snapshot of %s for a file in %s", lookup.ErrBadRequest, snap.ID.Root, f.root)
	}
	cl, err := fr.acquire(ctx, f, a)
	defer fr.release(f)
	if err != nil {
		return RenameResult{}, err
	}
	ans, b, err := fr.send(ctx, f, cl, snap, false)
	if err != nil {
		return RenameResult{}, fr.classify(f.r, cl, err)
	}
	var h *Handle
	if a != nil {
		h = a.h
	}
	others := map[string]bool{}
	c0 := f.churn.Load()
	f.others(h, cl, others)
	pos := goplsclient.Position{Path: abs, Line: at.Line - 1, Col: at.Col - 1}
	edits, err := cl.Rename(ctx, pos, newName)
	f.others(h, cl, others)
	if f.moved(c0) { // an overlay came or went during the call: refused
		others[abs] = true
	}
	got := err == nil || noIdent(err) || noMeta(err) // as Definition's: a loaded gopls's answer
	fr.recheckCtx(ctx, f, cl, b, got)
	if got {
		fr.answered(f, cl)
	}
	if err != nil {
		return RenameResult{}, fr.classify(f.r, cl, err)
	}
	return RenameResult{Edits: edits, Build: ans.Build, Unfed: ans.Unfed, Others: slices.Sorted(maps.Keys(others))}, nil
}
