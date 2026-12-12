package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

const (
	pathsFreshWindow = 5 * time.Second
	frameHeadroom    = 256
	minFrameLimit    = 256
	fitHitsPerGroup  = 300
)

func frameLimit(maxFrame int) int {
	if maxFrame <= 0 {
		maxFrame = wire.MaxFrame
	}
	lim := maxFrame - frameHeadroom
	if lim < minFrameLimit {
		lim = minFrameLimit
	}
	return lim
}

func (s *Server) registerIndex() {
	s.Register(remote.OpIndexPaths, s.handlePaths)
	s.Register(remote.OpIndexSearch, s.handleSearch)
	s.Register(remote.OpIndexSymbols, s.handleSymbols)
}

// Close releases server-side resources such as the lazy index workspace,
// lookup handle, and cached review change sets.
func (s *Server) Close() error {
	s.closeLookup()
	s.idxMu.Lock()
	s.idxWS = nil
	s.idxSub = ""
	s.idxMu.Unlock()
	s.clearReviews()
	return nil
}

func (s *Server) ensureIndexWorkspace(ctx context.Context) (*workspace.Workspace, string, error) {
	s.idxMu.Lock()
	defer s.idxMu.Unlock()
	if s.idxWS != nil {
		return s.idxWS, s.idxSub, nil
	}
	ws, err := workspace.Open(ctx, s.canonRoot)
	if errors.Is(err, workspace.ErrNotWorktree) {
		ws, err = workspace.OpenFolder(s.canonRoot, workspace.FolderLimits)
	}
	if err != nil {
		return nil, "", err
	}
	sub := ""
	if !ws.ID().Folder {
		if rel, err := filepath.Rel(ws.ID().Root, s.canonRoot); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			sub = filepath.ToSlash(rel) + "/"
		}
	}
	s.idxWS = ws
	s.idxSub = sub
	return ws, sub, nil
}

func (s *Server) handlePaths(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.PathsReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	ws, sub, err := s.ensureIndexWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	snap := ws.Last()
	switch {
	case r.Fresh && snap != nil && time.Since(snap.Checked) < pathsFreshWindow:
		return remote.PathsResp{Unchanged: true}, nil
	case r.Fresh || snap == nil:
		if snap, err = ws.Refresh(ctx); err != nil {
			return nil, err
		}
	}
	all := snap.Paths()
	out := all[:0]
	for _, p := range all {
		if sub == "" {
			out = append(out, p)
		} else if q, ok := strings.CutPrefix(p, sub); ok {
			out = append(out, q)
		}
	}
	resp := remote.PathsResp{
		Paths: out,
		Short: snap.Skipped.Short(),
	}
	return fitPathsResp(resp, frameLimit(req.MaxFrame())), nil
}

func fitPathsResp(resp remote.PathsResp, limit int) remote.PathsResp {
	if b, err := json.Marshal(resp); err == nil && len(b) <= limit {
		return resp
	}
	total := len(resp.Paths)
	makeShort := func(n int) string {
		msg := fmt.Sprintf("only the first %d of %d files fit the frame", n, total)
		if resp.Short != "" {
			return resp.Short + "; " + msg
		}
		return msg
	}
	lo, hi := 0, total
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := remote.PathsResp{
			Paths: resp.Paths[:mid],
			Short: makeShort(mid),
		}
		if b, err := json.Marshal(cand); err == nil && len(b) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return remote.PathsResp{
		Paths: resp.Paths[:lo],
		Short: makeShort(lo),
	}
}

func (s *Server) handleSearch(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.SearchReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	res, err := s.lookupSearchRaw(ctx, r.SearchRequest, r.Overlays, r.HasOverlays, r.Omitted)
	if err != nil {
		return nil, err
	}
	return fitLookupResult(res, frameLimit(req.MaxFrame())), nil
}

func fitLookupResult(r wire.LookupResult, limit int) wire.LookupResult {
	size := func(v wire.LookupResult) int { b, _ := json.Marshal(v); return len(b) }
	if size(r) <= limit {
		return r
	}
	maxGroup := 0
	all := 0
	for _, g := range r.Groups {
		all += len(g.Hits)
		if len(g.Hits) > maxGroup {
			maxGroup = len(g.Hits)
		}
	}
	build := func(k int) wire.LookupResult {
		out := r
		out.Groups = make([]wire.HitGroup, len(r.Groups))
		sent := 0
		for i, g := range r.Groups {
			g.Hits = g.Hits[:min(k, len(g.Hits))]
			sent += len(g.Hits)
			out.Groups[i] = g
		}
		out.Truncated = true
		out.Notes = append(append([]string(nil), r.Notes...),
			fmt.Sprintf("%d hits not sent: the answer is larger than the control channel carries; ask with a smaller limit", all-sent))
		return out
	}
	lo, hi := 0, min(maxGroup, fitHitsPerGroup)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if size(build(mid)) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return build(lo)
}

func (s *Server) handleSymbols(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.SymbolsReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	ws, sub, err := s.ensureIndexWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	snap := ws.Last()
	if snap == nil || time.Since(snap.Checked) >= pathsFreshWindow {
		if snap, err = ws.Refresh(ctx); err != nil {
			return nil, err
		}
	}
	res, err := index.SymbolsUnder(ctx, snap, sub, r.Query, r.Limit)
	if err != nil {
		return nil, err
	}
	short := res.Skipped.Short()
	var notes []string
	for _, n := range res.Notes {
		if n != "" && n != short {
			notes = append(notes, n)
		}
	}
	syms := make([]remote.WireSymbol, len(res.Symbols))
	for i, sym := range res.Symbols {
		syms[i] = remote.WireSymbol{
			Name:      sym.Name,
			Kind:      sym.Kind,
			Container: sym.Container,
			Pkg:       sym.Pkg,
			Path:      sym.Path,
			Line:      sym.Line,
			Col:       sym.Col,
			Test:      sym.Test,
		}
	}
	resp := remote.SymbolsResp{
		Symbols:   syms,
		Total:     res.Total,
		Truncated: res.Truncated,
		Changed:   res.Changed,
		Short:     short,
		Notes:     notes,
	}
	return fitSymbolsResp(resp, frameLimit(req.MaxFrame())), nil
}

func fitSymbolsResp(resp remote.SymbolsResp, limit int) remote.SymbolsResp {
	if b, err := json.Marshal(resp); err == nil && len(b) <= limit {
		return resp
	}
	total := len(resp.Symbols)
	build := func(n int) remote.SymbolsResp {
		out := resp
		out.Symbols = resp.Symbols[:n]
		out.Truncated = true
		note := fmt.Sprintf("only the first %d of %d symbols fit the frame", n, total)
		out.Notes = append(append([]string(nil), resp.Notes...), note)
		return out
	}
	lo, hi := 0, total
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if b, err := json.Marshal(build(mid)); err == nil && len(b) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	out := build(lo)
	if b, err := json.Marshal(out); err != nil || len(b) > limit {
		// Even with 0 symbols, notes exceeded limit: keep a minimal honest response.
		out.Symbols = nil
		out.Notes = []string{fmt.Sprintf("only the first 0 of %d symbols fit the frame", total)}
	}
	return out
}
