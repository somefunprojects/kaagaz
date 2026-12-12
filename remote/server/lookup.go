package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

func (s *Server) registerLookup() {
	s.Register(remote.OpLookupRefs, s.handleLookupRefs)
	s.Register(remote.OpLookupDef, s.handleLookupDef)
	s.Register(remote.OpLookupAt, s.handleLookupAt)
	s.Register(remote.OpLookupRename, s.handleLookupRename)
	s.Register(remote.OpLookupSetMode, s.handleLookupSetMode)
	s.Register(remote.OpLookupStop, s.handleLookupStop)
	s.Register(remote.OpLookupStatus, s.handleLookupStatus)
}

func (s *Server) closeLookup() {
	s.lkMu.Lock()
	s.lkClosed = true
	h := s.lkHandle
	s.lkHandle = nil
	s.lkService = nil
	s.lkFeed = nil
	s.lkTracker = nil
	s.lkInit = false
	s.lkFolder = false
	s.lkMu.Unlock()
	if h != nil {
		h.Release()
	}
}

// feedFunc feeds one request's overlays to gopls (lookupwire's feed).
type feedFunc = func() (map[string]int64, uint64, []string)

// lookupsFor builds one request's lookups around that request's own feed.
type lookupsFor func(feedFunc) lookupwire.Lookups

func (s *Server) ensureLookup(ctx context.Context) (lookupsFor, *front.Handle, *remoteFeed, *lookupwire.FedTracker, error) {
	s.lkMu.Lock()
	defer s.lkMu.Unlock()
	if s.lkClosed {
		return nil, nil, nil, nil, wire.Errorf(wire.CodeClosed, "server is closed")
	}
	if s.lkInit {
		return s.lkService, s.lkHandle, s.lkFeed, s.lkTracker, nil
	}
	ws, sub, err := s.ensureIndexWorkspace(ctx)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	folder := ws.ID().Folder
	lockDir := s.lockDir
	if lockDir == "" {
		lockDir, _ = sock.Dir()
	}
	fr := front.Shared(front.Options{
		LockDir:  lockDir,
		Owner:    s.peerName + ":" + s.canonRoot,
		Idle:     s.lookupIdle,
		Cap:      s.lookupCap,
		MemLimit: s.lookupMemLimit,
	})
	h := fr.Handle(ws.ID().Root, s.lookupMode, s.onLookupStatus)
	rf := &remoteFeed{
		ov:      h,
		mode:    h.ModeNow,
		confine: s.confine,
		root:    ws.ID().Root,
		sub:     sub,
	}
	if folder {
		rf.ov = noOverlay{}
		rf.mode = func() (front.Mode, uint64) {
			m, gen := h.ModeNow()
			if m == front.ModeGopls {
				m = front.ModeIndex
			}
			return m, gen
		}
	}
	tracker := &lookupwire.FedTracker{}
	svc, top := offGate{lookup.New(ws, h), h}, ws.ID().Root
	l := func(feed feedFunc) lookupwire.Lookups {
		var l lookupwire.Lookups = lookupwire.NewFedTracked(svc, tracker, feed)
		if sub != "" {
			l = rooted{l, top, sub}
		}
		if folder {
			l = searchOnly{l}
		}
		return l
	}
	s.lkInit = true
	s.lkHandle = h
	s.lkService = l
	s.lkFeed = rf
	s.lkTracker = tracker
	s.lkFolder = folder
	s.lkStatus = h.Status()
	return l, h, rf, tracker, nil
}

func (s *Server) onLookupStatus(st front.Status) {
	s.lkMu.Lock()
	s.lkStatus = st
	s.lkMu.Unlock()
	if peer := s.getActivePeer(); peer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = peer.Notify(ctx, remote.EvLookupStatus, remote.LookupStatusResp{Status: string(st)})
	}
}

func parseLookupMode(mode string) (front.Mode, error) {
	switch mode {
	case remote.LookupModeGopls:
		return front.ModeGopls, nil
	case remote.LookupModeIndex:
		return front.ModeIndex, nil
	case remote.LookupModeOff:
		return front.ModeOff, nil
	default:
		return 0, wire.Errorf(wire.CodeBadRequest, "unknown lookup mode %q", mode)
	}
}

func parseLookupKind(kind string) (lookup.Kind, error) {
	switch kind {
	case remote.LookupKindDef:
		return lookup.KindDef, nil
	case remote.LookupKindRefs:
		return lookup.KindRefs, nil
	case remote.LookupKindImpl:
		return lookup.KindImpl, nil
	default:
		return 0, wire.Errorf(wire.CodeBadRequest, "unknown lookup kind %q", kind)
	}
}

func (s *Server) handleLookupRefs(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.LookupSymbolReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	res, err := s.lookupRefsRaw(ctx, r.Req, r.Overlays, r.HasOverlays, r.Omitted)
	if err != nil {
		return nil, err
	}
	return fitLookupWireResult(res, frameLimit(req.MaxFrame())), nil
}

func (s *Server) handleLookupDef(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.LookupSymbolReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	res, err := s.lookupDefRaw(ctx, r.Req, r.Overlays, r.HasOverlays, r.Omitted)
	if err != nil {
		return nil, err
	}
	return fitLookupWireResult(res, frameLimit(req.MaxFrame())), nil
}

func (s *Server) handleLookupAt(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.LookupAtReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	k, err := parseLookupKind(r.Kind)
	if err != nil {
		return nil, err
	}
	_, rel, err := s.confine(r.Path, false)
	if err != nil {
		return nil, err
	}
	l, _, rf, _, err := s.ensureLookup(ctx)
	if err != nil {
		return nil, err
	}
	feed, end := rf.feedOf(r.Overlays, r.HasOverlays, r.Omitted)
	defer end()
	res, err := l(feed).At(ctx, k, rel, r.Line, r.Col, r.Name)
	if err != nil {
		return nil, err
	}
	res = omittedStale(res, r.Omitted)
	return fitLookupWireResult(res, frameLimit(req.MaxFrame())), nil
}

func (s *Server) handleLookupRename(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.LookupRenameReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	if r.Line < 1 || r.Col < 1 || r.NewName == "" {
		return nil, wire.Errorf(wire.CodeBadRequest, "invalid rename request")
	}
	_, rel, err := s.confine(r.Path, false)
	if err != nil {
		return nil, err
	}
	_, h, rf, tracker, err := s.ensureLookup(ctx)
	if err != nil {
		return nil, err
	}
	s.lkMu.Lock()
	folder := s.lkFolder
	s.lkMu.Unlock()
	if folder {
		return nil, wire.Errorf(wire.CodeUnsupported, "rename needs gopls: %s", lookup.NoteFolder)
	}
	switch h.Mode() {
	case front.ModeOff:
		return nil, wire.Errorf(wire.CodeUnsupported, "rename needs gopls: %s", lookup.NoteLookupsOff)
	case front.ModeIndex:
		return nil, wire.Errorf(wire.CodeUnsupported, "rename needs gopls: turn gopls on")
	}
	// No unsaved source: the no-overlay path closes what was fed (a refused
	// close is said), and gopls's edits are refused below: they would land on old text.
	feed, _ := rf.feedOf(r.Overlays, r.HasOverlays, r.Omitted) // fed here and now
	dirty, gen, notes := tracker.Feed(feed)
	if slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "still open in gopls") }) {
		return nil, wire.Errorf(wire.CodeBadRequest, "rename refused: a closed buffer could not be cleared from gopls")
	}
	if r.Omitted > 0 {
		return nil, wire.Errorf(wire.CodeBadRequest, "rename refused: %s; save or retry", noteUnsavedUnknown)
	}
	if slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, lookup.NoteUnfed) }) {
		return nil, wire.Errorf(wire.CodeBadRequest, "rename refused: an unsaved file is too large to feed to gopls")
	}
	for name, rev := range dirty {
		if rev < 0 && front.GoRelevant(name) {
			return nil, wire.Errorf(wire.CodeBadRequest, "rename refused: could not send unsaved edits to gopls")
		}
	}
	ws, sub, err := s.ensureIndexWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	snap, err := ws.Refresh(ctx)
	if err != nil {
		return nil, err
	}
	at := lookup.Loc{
		Path: filepath.Join(ws.ID().Root, filepath.FromSlash(sub+rel)),
		Line: r.Line,
		Col:  r.Col,
	}
	res, err := h.Rename(ctx, at, snap, r.NewName)
	if err != nil {
		return nil, mapRenameError(err)
	}
	if h.Mode() != front.ModeGopls {
		return nil, wire.Errorf(wire.CodeUnsupported, "rename needs gopls: turn gopls on")
	}
	if tracker.Moved(gen) {
		return nil, wire.Errorf(wire.CodeBusy, "rename aborted: the unsaved text fed to gopls changed while it answered; try again")
	}
	if len(res.Others) > 0 { // another editor's unsaved text: gopls renamed in it (ui/rename.go's words)
		rel, _ := filepath.Rel(filepath.Join(ws.ID().Root, sub), res.Others[0])
		return nil, wire.Errorf(wire.CodeBusy, "Rename refused: %s saved state differs from gopls", filepath.ToSlash(rel))
	}
	resp := remote.LookupRenameResp{
		Files: make([]remote.WireFileEdit, 0, len(res.Edits)),
	}
	for _, fe := range res.Edits {
		relTop, rerr := filepath.Rel(ws.ID().Root, fe.Path)
		if rerr != nil || relTop == "." || relTop == ".." || strings.HasPrefix(relTop, ".."+string(filepath.Separator)) {
			return nil, wire.Errorf(wire.CodeOutside, "rename refused: gopls returned an edit outside the workspace")
		}
		slashTop := filepath.ToSlash(relTop)
		relOut := slashTop
		if sub != "" {
			var ok bool
			relOut, ok = strings.CutPrefix(slashTop, sub)
			if !ok {
				return nil, wire.Errorf(wire.CodeOutside, "rename refused: gopls returned an edit outside the workspace")
			}
		}
		_, confinedRel, cerr := s.confine(relOut, false)
		if cerr != nil {
			return nil, cerr
		}
		wfe := remote.WireFileEdit{
			Path:     confinedRel,
			FromOpen: fe.FromOpen,
			Edits:    make([]remote.WireTextEdit, len(fe.Edits)),
		}
		if fe.FromOpen {
			wfe.FedRev = dirty[slashTop]
		} else {
			wfe.DiskHash = remote.EncodeHash(fe.DiskHash)
		}
		for i, e := range fe.Edits {
			wfe.Edits[i] = remote.WireTextEdit{Start: e.Start, End: e.End, NewText: e.NewText}
		}
		resp.Files = append(resp.Files, wfe)
	}
	if !r.HasOverlays {
		return nil, wire.Errorf(wire.CodeBadRequest, "rename refused: %s; save or retry", noteUnsavedUnknown)
	}
	b, merr := json.Marshal(resp)
	if merr != nil {
		return nil, merr
	}
	if len(b) > frameLimit(req.MaxFrame()) {
		return nil, wire.Errorf(wire.CodeBadRequest, "rename edits exceed remote frame size limit")
	}
	return resp, nil
}

func mapRenameError(err error) error {
	var rpc *goplsclient.RPCError
	switch {
	case errors.Is(err, lookup.ErrOff):
		return wire.Errorf(wire.CodeUnsupported, "rename needs gopls: gopls is not available")
	case errors.Is(err, lookup.ErrIndexOnly):
		return wire.Errorf(wire.CodeUnsupported, "rename needs gopls: turn gopls on")
	case errors.Is(err, lookup.ErrElsewhere):
		return wire.Errorf(wire.CodeBusy, "rename unavailable: another kaagaz window owns gopls for this repository")
	case errors.Is(err, lookup.ErrNoIdent):
		return wire.Errorf(wire.CodeBadRequest, "no Go identifier at the caret to rename")
	case errors.Is(err, lookup.ErrNoFolder):
		return wire.Errorf(wire.CodeUnsupported, "rename needs a Go module (go.mod or go.work)")
	case errors.As(err, &rpc):
		return wire.Errorf(wire.CodeBadRequest, "rename refused by gopls: %s", rpc.Message)
	default:
		return err
	}
}

func (s *Server) lookupRefsRaw(ctx context.Context, r wire.SymbolRequest, overlays []remote.DirtyOverlay, hasOverlays bool, omitted int) (wire.LookupResult, error) {
	l, _, rf, _, err := s.ensureLookup(ctx)
	if err != nil {
		return wire.LookupResult{}, err
	}
	feed, end := rf.feedOf(overlays, hasOverlays, omitted)
	defer end()
	res, err := l(feed).Refs(ctx, r)
	return omittedStale(res, omitted), err
}

func (s *Server) lookupSearchRaw(ctx context.Context, r wire.SearchRequest, overlays []remote.DirtyOverlay, hasOverlays bool, omitted int) (wire.LookupResult, error) {
	l, _, rf, _, err := s.ensureLookup(ctx)
	if err != nil {
		return wire.LookupResult{}, err
	}
	feed, end := rf.feedOf(overlays, hasOverlays, omitted)
	defer end()
	res, err := l(feed).Search(ctx, r)
	return omittedStale(res, omitted), err
}

func (s *Server) lookupDefRaw(ctx context.Context, r wire.SymbolRequest, overlays []remote.DirtyOverlay, hasOverlays bool, omitted int) (wire.LookupResult, error) {
	l, _, rf, _, err := s.ensureLookup(ctx)
	if err != nil {
		return wire.LookupResult{}, err
	}
	feed, end := rf.feedOf(overlays, hasOverlays, omitted)
	defer end()
	res, err := l(feed).Def(ctx, r)
	return omittedStale(res, omitted), err
}

func (s *Server) handleLookupSetMode(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.LookupModeReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	mode, err := parseLookupMode(r.Mode)
	if err != nil {
		return nil, err
	}
	s.lkMu.Lock()
	s.lookupMode = mode
	s.lkMu.Unlock()

	_, h, _, _, err := s.ensureLookup(ctx)
	if err != nil {
		return nil, err
	}
	h.SetMode(mode)
	st := h.Status()
	s.lkMu.Lock()
	s.lkStatus = st
	s.lkMu.Unlock()
	return remote.LookupStatusResp{Status: string(st)}, nil
}

func (s *Server) handleLookupStop(_ context.Context, _ *wire.Request) (any, error) {
	s.lkMu.Lock()
	h := s.lkHandle
	st := s.lkStatus
	s.lkMu.Unlock()
	if h != nil {
		h.StopNow()
		st = h.Status()
		s.lkMu.Lock()
		s.lkStatus = st
		s.lkMu.Unlock()
	}
	return remote.LookupStatusResp{Status: string(st)}, nil
}

func (s *Server) handleLookupStatus(_ context.Context, _ *wire.Request) (any, error) {
	s.lkMu.Lock()
	h := s.lkHandle
	st := s.lkStatus
	s.lkMu.Unlock()
	if h != nil {
		st = h.Status()
	}
	return remote.LookupStatusResp{Status: string(st)}, nil
}

// fetchClientUnsaved asks the editor for its unsaved buffers; has is false
// when what is unsaved is not known (no editor, no answer, an editor with no
// unsaved source or one too old to say). With lookups off nothing is asked:
// nothing would use them.
func (s *Server) fetchClientUnsaved(ctx context.Context) ([]remote.DirtyOverlay, int, bool) {
	s.lkMu.Lock()
	off := s.lookupMode == front.ModeOff
	s.lkMu.Unlock()
	peer := s.getActivePeer()
	if off || peer == nil {
		return nil, 0, false
	}
	uCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var resp remote.LookupUnsavedResp
	if err := peer.Call(uCtx, remote.OpLookupUnsaved, struct{}{}, &resp); err != nil {
		return nil, 0, false
	}
	// An older client never sets Has; one that sent overlays did know them.
	return resp.Overlays, resp.Omitted, resp.Has || len(resp.Overlays) > 0 || resp.Omitted > 0
}

func fitLookupWireResult(r wire.LookupResult, limit int) remote.LookupWireResult {
	wrapped := remote.FromLookupResult(r)
	if b, err := json.Marshal(wrapped); err == nil && len(b) <= limit {
		return wrapped
	}
	maxGroup := 0
	all := 0
	for _, g := range r.Groups {
		all += len(g.Hits)
		if len(g.Hits) > maxGroup {
			maxGroup = len(g.Hits)
		}
	}
	build := func(k int) remote.LookupWireResult {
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
		return remote.FromLookupResult(out)
	}
	lo, hi := 0, min(maxGroup, fitHitsPerGroup)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if b, err := json.Marshal(build(mid)); err == nil && len(b) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return build(lo)
}

const noteUnsavedUnknown = "the editor's unsaved edits are not known"

// noteNotSearched ends index/lookup's count of unsaved files (dirtyIndex).
const noteNotSearched = " unsaved files not searched (the index reads disk)"

// omittedStale: the client left omitted unsaved files out of the frame, names
// and all, so any hit of an answer may lie in one: every hit is Stale. An
// index answer counts them with the files the feed knew (its Dirty), as local
// counts every unsaved file. A refusal or lookups off is left as it is.
func omittedStale(res wire.LookupResult, omitted int) wire.LookupResult {
	if omitted <= 0 || res.Layer == "" {
		return res
	}
	if res.Fallback != "" && res.Layer != wire.LayerIndex { // a refusal: never Stale (the index's answers are, as dirtyIndex)
		return res
	}
	res.Stale = true
	for gi := range res.Groups {
		for hi := range res.Groups[gi].Hits {
			res.Groups[gi].Hits[hi].Stale = true
		}
	}
	if res.Layer == wire.LayerIndex {
		known := 0
		res.Notes = slices.DeleteFunc(res.Notes, func(n string) bool {
			c, ok := strings.CutSuffix(n, noteNotSearched)
			if ok {
				known, _ = strconv.Atoi(c)
			}
			return ok
		})
		res.Notes = append(res.Notes, fmt.Sprintf("%d%s", known+omitted, noteNotSearched))
	}
	return res
}

// noOverlay is a folder's feed target: it never sends to gopls.
type noOverlay struct{}

func (noOverlay) Open(string, int64, string) error { return lookup.ErrOff }
func (noOverlay) Close(string) error               { return nil }

// searchOnly is a non-git folder's lookups: refs, def, and at-position are
// refused with wire.ErrUnsupported, matching lookup/serve.
type searchOnly struct{ lookupwire.Lookups }

func (searchOnly) refused(op string) error {
	return wire.Errorf(wire.CodeUnsupported, "this editor does not answer %s: %s", op, lookup.NoteFolder)
}

func (s searchOnly) Refs(context.Context, wire.SymbolRequest) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("refs")
}

func (s searchOnly) Def(context.Context, wire.SymbolRequest) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("def")
}

func (s searchOnly) DefAt(context.Context, string, int, int, string) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("def")
}

func (s searchOnly) At(context.Context, lookup.Kind, string, int, int, string) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("lookups at a position")
}

// offGate refuses every lookup while the handle's mode is ModeOff.
type offGate struct {
	lookup.Service
	h *front.Handle
}

func (g offGate) Lookup(ctx context.Context, r lookup.Request) (*lookup.Result, error) {
	if g.h.Mode() == front.ModeOff {
		return &lookup.Result{Kind: r.Kind, Fallback: lookup.NoteLookupsOff}, nil
	}
	res, err := g.Service.Lookup(ctx, r)
	if err == nil && g.h.Mode() == front.ModeOff {
		return &lookup.Result{Kind: r.Kind, Fallback: lookup.NoteLookupsOff}, nil
	}
	return res, err
}

// rooted adapts lookup paths when s.canonRoot is a subdirectory of the git
// worktree top, matching lookup/serve.rooted.
type rooted struct {
	lookupwire.Lookups
	top, sub string
}

func (r rooted) fix(v wire.LookupResult, err error) (wire.LookupResult, error) {
	out := 0
	for gi := range v.Groups {
		hs := v.Groups[gi].Hits
		for i := range hs {
			h := &hs[i]
			if h.External {
				continue
			}
			if p, ok := strings.CutPrefix(h.Path, r.sub); ok {
				h.Path = p
			} else {
				h.Path, h.External = filepath.Join(r.top, filepath.FromSlash(h.Path)), true
				out++
			}
		}
	}
	if out > 0 {
		v.Notes = append(v.Notes, fmt.Sprintf("%d hits outside the editor's root %s (full paths)", out, r.sub))
	}
	return v, err
}

func (r rooted) Search(ctx context.Context, q wire.SearchRequest) (wire.LookupResult, error) {
	return r.fix(r.Lookups.Search(ctx, q))
}

func (r rooted) Refs(ctx context.Context, q wire.SymbolRequest) (wire.LookupResult, error) {
	return r.fix(r.Lookups.Refs(ctx, q))
}

func (r rooted) Def(ctx context.Context, q wire.SymbolRequest) (wire.LookupResult, error) {
	return r.fix(r.Lookups.Def(ctx, q))
}

func (r rooted) At(ctx context.Context, k lookup.Kind, p string, line, col int, name string) (wire.LookupResult, error) {
	return r.fix(r.Lookups.At(ctx, k, r.sub+p, line, col, name))
}

func (r rooted) DefAt(ctx context.Context, p string, line, col int, name string) (wire.LookupResult, error) {
	return r.fix(r.Lookups.DefAt(ctx, r.sub+p, line, col, name))
}

// remoteFeed mirrors lookup/serve.feed without importing ui or text/buffer:
// each incoming lookup carries its own client DirtyOverlays in its own feed
// (feedOf), so a lookup that gives up while its feed still waits can only
// ever feed its own overlays later; updateWith() feeds Go-relevant overlays to
// front.Handle and closes any previously fed buffer that is no longer dirty.
// Locks: the FedTracker's, then mu, on the feeding goroutine.
type remoteFeed struct {
	ov interface {
		Open(path string, version int64, text string) error
		Close(path string) error
	}
	mode      func() (front.Mode, uint64)
	confine   func(raw string, allowRoot bool) (abs, rel string, err error)
	root, sub string

	mu      sync.Mutex
	modeGen uint64
	names   *fileid.Names
	sent    map[string]string // abs path -> text last fed
	version int64
	gen     uint64
}

// feedOf is one request's feed: it feeds that request's overlays only. A
// request that carries none (has false: an older client, or kgz with the
// client out of reach) closes everything fed and says the edits are not known.
// end, once the request has answered or given up, drops its overlays: a feed
// still waiting then feeds nothing (its answer is dropped anyway), so an
// abandoned lookup neither holds the text nor sends older text to gopls.
func (f *remoteFeed) feedOf(overlays []remote.DirtyOverlay, has bool, omitted int) (feed feedFunc, end func()) {
	var own atomic.Pointer[[]remote.DirtyOverlay]
	own.Store(&overlays)
	feed = func() (map[string]int64, uint64, []string) {
		ovs := own.Load()
		if ovs == nil {
			f.mu.Lock()
			defer f.mu.Unlock()
			return nil, f.gen, nil
		}
		return f.updateWith(*ovs, has, omitted)
	}
	return feed, func() { own.Store(nil) }
}

func (f *remoteFeed) updateWith(overlays []remote.DirtyOverlay, has bool, omitted int) (map[string]int64, uint64, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mode := front.ModeGopls
	if f.mode != nil {
		var gen uint64
		if mode, gen = f.mode(); gen != f.modeGen {
			f.modeGen, f.sent = gen, nil
			f.gen++
		}
	}
	if mode == front.ModeOff {
		return nil, f.gen, nil
	}
	if l, ok := f.ov.(interface{ Lost() []string }); ok { // another editor's close took them out of gopls
		for _, abs := range l.Lost() {
			delete(f.sent, abs)
		}
	}
	if f.names == nil {
		f.names = fileid.New(f.root)
	}
	dirty := map[string]int64{}
	now := map[string]string{}
	var notes []string
	large := max(omitted, 0) // names unknown: maybe Go
	for _, u := range overlays {
		var clean string
		if f.confine != nil {
			_, rel, err := f.confine(u.Path, false)
			if err != nil {
				continue
			}
			clean = rel
		} else {
			if u.Path == "" || strings.ContainsRune(u.Path, 0) {
				continue
			}
			clean = path.Clean(u.Path)
			if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
				continue
			}
		}
		name := f.sub + clean
		if n, err := f.names.Name(name); err == nil {
			if f.sub == "" || strings.HasPrefix(n, f.sub) {
				name = n
			} else {
				continue
			}
		}
		// Omitted files make the unsaved state unknown: nothing is fed, as with
		// no overlays at all, and every file named is Dirty, not fed.
		if u.Large || len(u.Text) > workspace.MaxFile || omitted > 0 {
			if _, seen := dirty[name]; !seen && front.GoRelevant(name) { // Go files only, each once
				large++
			}
			dirty[name] = -1
			continue
		}
		dirty[name] = u.Rev
		if !front.GoRelevant(name) || mode != front.ModeGopls {
			continue
		}
		abs := filepath.Join(f.root, filepath.FromSlash(name))
		now[abs] = u.Text
		if was, ok := f.sent[abs]; ok && was == u.Text {
			continue
		}
		f.version++
		if err := f.ov.Open(abs, f.version, u.Text); errors.Is(err, front.ErrNotFed) {
			delete(now, abs)
			dirty[name] = -1
		} else if err != nil {
			display.Logf("lookups: feed %s: %v", name, err)
			delete(now, abs)
			dirty[name] = -1
		} else {
			f.gen++
		}
	}
	unclosed := 0
	for abs := range f.sent {
		if _, ok := now[abs]; !ok {
			if err := f.ov.Close(abs); err != nil {
				display.Logf("lookups: close %s: %v", abs, err)
				now[abs], unclosed = f.sent[abs], unclosed+1
			} else {
				f.gen++
			}
		}
	}
	f.sent = now
	if !has || omitted > 0 {
		notes = append(notes, noteUnsavedUnknown)
	}
	if large > 0 {
		notes = append(notes, fmt.Sprintf("%s (%d unsaved here)", lookup.NoteUnfed, large))
	}
	if unclosed > 0 {
		notes = append(notes, fmt.Sprintf("%d saved or closed buffers are still open in gopls (it refused to close them): it may answer from their old unsaved text", unclosed))
	}
	return dirty, f.gen, notes
}
