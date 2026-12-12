package serve

import (
	"context"
	"path/filepath"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// diskGopls stands in for gopls on clean files (gopls-wait, 2026-12-01):
// the definitions of the name at the asked position, each counted on disk
// in the snapshot's bytes, as gopls counts a file it was not fed. The
// index finds them; the answer is gopls's (LayerLanguageServer), so the
// tests that drove cmd-click through the index's disk-counted answers
// keep their cases.
type diskGopls struct{ root string }

func (g diskGopls) Definition(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	rel, err := filepath.Rel(g.root, at.Path)
	if err != nil {
		return lookup.Answer{}, err
	}
	name := index.IdentAt(snap, filepath.ToSlash(rel), at.Line, at.Col)
	if name == "" {
		return lookup.Answer{}, lookup.ErrNoIdent
	}
	defs, err := index.Definitions(ctx, snap, name)
	if err != nil {
		return lookup.Answer{}, err
	}
	var ans lookup.Answer
	for _, h := range defs.Hits {
		ans.Locs = append(ans.Locs, lookup.Loc{Path: filepath.Join(g.root, filepath.FromSlash(h.Path)), Line: h.Line, Col: h.Col})
	}
	return ans, nil
}

func (diskGopls) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}
