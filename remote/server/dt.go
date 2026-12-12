package server

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

// ServeDTListener serves stock `dt` CLI connections (wire control protocol)
// accepted from l until l is closed or ctx ends. Search runs locally on this
// server's index; Show, Resolve, and Comment relay over the active workspace
// wire.Peer stream to the connected client editor.
func (s *Server) ServeDTListener(ctx context.Context, l wire.Listener) error {
	return wire.ServeListener(ctx, l, &dtBridge{s: s}, wire.Options{
		Peer:      s.peerName,
		Workspace: s.ws,
	})
}

// ServeDTConn serves one stock `dt` CLI connection over rw using the standard
// wire control protocol.
func (s *Server) ServeDTConn(ctx context.Context, rw io.ReadWriteCloser) error {
	return wire.Serve(ctx, rw, &dtBridge{s: s}, wire.Options{
		Peer:      s.peerName,
		Workspace: s.ws,
	})
}

type dtBridge struct {
	s *Server
}

var (
	_ wire.Editor  = (*dtBridge)(nil)
	_ wire.Lookups = (*dtBridge)(nil)
)

func (b *dtBridge) activePeer() (*wire.Peer, error) {
	p := b.s.getActivePeer()
	if p == nil {
		return nil, wire.Errorf(wire.CodeClosed, "remote editor is not connected")
	}
	return p, nil
}

func (b *dtBridge) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	peer, err := b.activePeer()
	if err != nil {
		return wire.ViewInfo{}, err
	}
	switch r.Kind {
	case wire.ShowFile:
		if r.Ref.Path != "" {
			_, rel, err := b.s.confine(r.Ref.Path, false)
			if err != nil {
				return wire.ViewInfo{}, err
			}
			r.Ref.Path = rel
		}
	case wire.ShowRefs:
		refs, _, more := b.gatherAndNormalize(r.Refs, r.Text, true)
		if more {
			return wire.ViewInfo{}, wire.Errorf(wire.CodeBadRequest, "Too many references (limit %d) — ask for fewer", wire.MaxRefs)
		}
		r.Refs = refs
		r.Text = ""
	case wire.ShowTour, wire.ShowReviewOrder:
		// each stop as a reference is (normalizeRef); the parts are
		// copied, the caller's left as they were
		parts := append([]wire.TourPart(nil), r.Tour...)
		for i, p := range parts {
			if p.Stop != nil {
				n := b.normalizeRef(*p.Stop)
				parts[i].Stop = &n
			}
		}
		r.Tour = parts
	}
	if r.AsText || r.Kind == wire.ShowReviewPlaces {
		// the editor pages for its own link to here; the answer goes on to
		// this caller, whose frames may be smaller
		r.FrameMax = wire.FrameMax(wire.ShowFrameMax(ctx, r))
	}
	var info wire.ViewInfo
	if err := peer.Call(ctx, remote.OpCtrlShow, r, &info); err != nil {
		return wire.ViewInfo{}, err
	}
	return info, nil
}

func (b *dtBridge) Resolve(ctx context.Context, r wire.ResolveRequest) (wire.Resolution, error) {
	peer, err := b.activePeer()
	if err != nil {
		return wire.Resolution{}, err
	}
	norm, orig, more := b.gatherAndNormalize(r.Refs, r.Text, false)
	r.Refs = norm
	r.Text = ""
	var res wire.Resolution
	if err := peer.Call(ctx, remote.OpCtrlResolve, r, &res); err != nil {
		return wire.Resolution{}, err
	}
	for i := 0; i < len(orig) && i < len(res.Items); i++ {
		res.Items[i].Ref = orig[i]
	}
	if more {
		res.Items = append(res.Items, wire.Resolved{
			State:  wire.Refused,
			Detail: fmt.Sprintf("only the first %d references were read", wire.MaxRefs),
		})
	}
	return res, nil
}

func (b *dtBridge) Comment(ctx context.Context, r wire.CommentRequest) (wire.CommentInfo, error) {
	peer, err := b.activePeer()
	if err != nil {
		return wire.CommentInfo{}, err
	}
	if r.Ref.Path != "" {
		_, rel, err := b.s.confine(r.Ref.Path, false)
		if err != nil {
			return wire.CommentInfo{}, err
		}
		r.Ref.Path = rel
	}
	var info wire.CommentInfo
	if err := peer.Call(ctx, remote.OpCtrlComment, r, &info); err != nil {
		return wire.CommentInfo{}, err
	}
	return info, nil
}

func (b *dtBridge) Search(ctx context.Context, r wire.SearchRequest) (wire.LookupResult, error) {
	overlays, omitted, has := b.s.fetchClientUnsaved(ctx)
	res, err := b.s.lookupSearchRaw(ctx, r, overlays, has, omitted)
	if err != nil {
		return wire.LookupResult{}, err
	}
	return fitLookupResult(res, frameLimit(wire.MaxFrame)), nil
}

func (b *dtBridge) Refs(ctx context.Context, r wire.SymbolRequest) (wire.LookupResult, error) {
	overlays, omitted, has := b.s.fetchClientUnsaved(ctx)
	return b.s.lookupRefsRaw(ctx, r, overlays, has, omitted)
}

func (b *dtBridge) Def(ctx context.Context, r wire.SymbolRequest) (wire.LookupResult, error) {
	overlays, omitted, has := b.s.fetchClientUnsaved(ctx)
	return b.s.lookupDefRaw(ctx, r, overlays, has, omitted)
}

func (b *dtBridge) Files(_ context.Context, _ wire.FilesRequest) ([]wire.FileResult, error) {
	return nil, wire.Errorf(wire.CodeUnsupported, "remote files control is not supported yet")
}

func (b *dtBridge) Subscribe(_ context.Context, _ wire.SubscribeRequest, _ func(wire.Event)) (func(), error) {
	return nil, wire.Errorf(wire.CodeUnsupported, "remote subscribe is not supported yet")
}

func (b *dtBridge) Ack(_ context.Context, _ wire.Ack) error {
	return wire.Errorf(wire.CodeUnsupported, "remote ack is not supported yet")
}

func (b *dtBridge) Taken(_ context.Context, _ wire.TakenRequest) error {
	return wire.Errorf(wire.CodeUnsupported, "remote taken is not supported yet")
}

// gatherAndNormalize extracts any references in text, merges them with refs
// (bounded by wire.MaxRefs), and confines/normalizes every path on the server.
// Paths that escape s.canonRoot (including symlink+".." escapes) are rewritten
// to "/" so the client's lexical path.Clean can never collapse them back inside
// the workspace root.
func (b *dtBridge) gatherAndNormalize(refs []wire.Ref, text string, dedupText bool) (norm, orig []wire.Ref, more bool) {
	orig = append([]wire.Ref(nil), refs...)
	fromText := len(orig)
	if text != "" {
		found, m := wire.ExtractRefs(text)
		orig = append(orig, found...)
		more = m
	}
	if len(orig) > wire.MaxRefs {
		orig = orig[:wire.MaxRefs]
		more = true
	}
	norm = make([]wire.Ref, 0, len(orig))
	keptOrig := make([]wire.Ref, 0, len(orig))
	seen := map[string]bool{}
	for i, ref := range orig {
		nref := b.normalizeRef(ref)
		if dedupText && nref.Path != "/" {
			k := wire.Ref{Path: nref.Path, Lines: nref.Lines}.String()
			if seen[k] && i >= fromText {
				continue
			}
			seen[k] = true
		}
		norm = append(norm, nref)
		keptOrig = append(keptOrig, ref)
	}
	return norm, keptOrig, more
}

func (b *dtBridge) normalizeRef(ref wire.Ref) wire.Ref {
	if ref.Path == "" {
		return ref
	}
	_, rel, err := b.s.confine(ref.Path, false)
	if err == nil {
		ref.Path = rel
		return ref
	}
	if errors.Is(err, wire.ErrOutside) {
		// "/" is never strictly inside any workspace root under POSIX
		// prefix checks (posixRel), so lexical path.Clean on the client
		// cannot accidentally collapse a symlink+".." escape back inside.
		ref.Path = "/"
	}
	return ref
}
