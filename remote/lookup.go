package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/wire"
)

const overlayBaseHeadroom = 384

func validLookupMode(mode string) bool {
	switch mode {
	case LookupModeGopls, LookupModeIndex, LookupModeOff:
		return true
	default:
		return false
	}
}

// SetUnsaved registers fn to supply the editor's unsaved buffers for remote
// lookup queries and reverse lookup.unsaved RPCs. It returns a compare-and-clear
// function that unregisters fn only if no newer SetUnsaved replaced it.
func (c *Client) SetUnsaved(fn func() []DirtyOverlay) func() {
	defer safego.Catch("remote: Client.SetUnsaved", c.caught(nil))
	c.lkMu.Lock()
	c.unsavedID++
	id := c.unsavedID
	c.unsavedFn = fn
	c.lkMu.Unlock()
	if fn == nil {
		return func() {}
	}
	return func() {
		c.lkMu.Lock()
		if c.unsavedID == id {
			c.unsavedFn = nil
		}
		c.lkMu.Unlock()
	}
}

// AddLookupStatusListener registers fn to be called whenever the remote
// server's lookup (gopls) status changes and returns an unsubscribe function.
func (c *Client) AddLookupStatusListener(fn func(string)) func() {
	defer safego.Catch("remote: Client.AddLookupStatusListener", c.caught(nil))
	if fn == nil {
		return func() {}
	}
	c.lkMu.Lock()
	c.nextLkListen++
	id := c.nextLkListen
	c.lkListeners[id] = fn
	c.lkMu.Unlock()
	return func() {
		c.lkMu.Lock()
		delete(c.lkListeners, id)
		c.lkMu.Unlock()
	}
}

// LookupStatus returns the latest gopls status reported by the remote server
// ("" before any status change).
func (c *Client) LookupStatus() string {
	defer safego.Catch("remote: Client.LookupStatus", c.caught(nil))
	c.lkMu.Lock()
	defer c.lkMu.Unlock()
	return c.lookupStatus
}

func (c *Client) setLookupStatus(st string) {
	c.lkMu.Lock()
	if st == c.lookupStatus {
		c.lkMu.Unlock()
		return
	}
	c.lookupStatus = st
	fns := make([]func(string), 0, len(c.lkListeners))
	for _, fn := range c.lkListeners {
		fns = append(fns, fn)
	}
	c.lkMu.Unlock()

	if c.opts.OnLookupStatus != nil {
		safego.Host("remote: ClientOptions.OnLookupStatus", c.hostPanicked, func() { c.opts.OnLookupStatus(st) })
	}
	for _, fn := range fns {
		safego.Host("remote: a lookup status listener", c.hostPanicked, func() { fn(st) })
	}
}

func (c *Client) syncLookupState(peer *wire.Peer) {
	c.lkMu.Lock()
	on, mode := c.lookupModeOn, c.lookupMode
	c.lkMu.Unlock()
	if on {
		var resp LookupStatusResp
		if err := peer.Call(c.ctx, OpLookupSetMode, LookupModeReq{Mode: mode}, &resp); err == nil {
			c.noteHeard(c.clock.WallNow())
			c.setLookupStatus(resp.Status)
		}
		return
	}
	var resp LookupStatusResp
	if err := peer.Call(c.ctx, OpLookupStatus, struct{}{}, &resp); err == nil {
		c.noteHeard(c.clock.WallNow())
		c.setLookupStatus(resp.Status)
	}
}

// marshalledLen is the size of v as sent (JSON escapes < & > to six bytes
// each), the frame room a request reserves before its overlays are added.
func marshalledLen(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return wire.MaxFrame
	}
	return len(b)
}

// goRelevant is lookup/front.GoRelevant (not imported: it pulls in the
// lookup stack): the files whose unsaved text the server feeds to gopls.
func goRelevant(name string) bool {
	switch path.Base(name) {
	case "go.mod", "go.sum", "go.work", "go.work.sum":
		return true
	}
	return strings.HasSuffix(name, ".go")
}

func (c *Client) gatherOverlays(maxFrame, extraReserve int) ([]DirtyOverlay, int, bool) {
	c.lkMu.Lock()
	fn := c.unsavedFn
	off := c.lookupModeOn && c.lookupMode == LookupModeOff
	c.lkMu.Unlock()
	if fn == nil || off { // lookups off: nothing would use them, so none are read
		return nil, 0, false
	}
	raw := fn()
	if len(raw) == 0 {
		return nil, 0, true
	}
	if maxFrame <= 0 {
		maxFrame = wire.MaxFrame
	}
	headroom := overlayBaseHeadroom + max(extraReserve, 0)
	budget := maxFrame - headroom
	if budget <= 2 {
		return nil, len(raw), true
	}

	// Pass 1: reserve Large:true stub bytes for every unsaved file so an
	// earlier large overlay can never silently drop later dirty files (R67a/R74).
	type item struct {
		ov       DirtyOverlay
		stub     DirtyOverlay
		stubLen  int
		canFull  bool
		extraLen int
	}
	items := make([]item, len(raw))
	totalStubBytes := 2 // JSON array brackets "[]"
	for i, ov := range raw {
		if !goRelevant(ov.Path) { // the server feeds no text of it: a non-Go file never costs a Go file its place
			ov.Text, ov.Large = "", true
		}
		stub := DirtyOverlay{
			Path:  ov.Path,
			Rev:   ov.Rev,
			Large: true,
		}
		sb, err := json.Marshal(stub)
		if err != nil {
			continue
		}
		it := item{ov: ov, stub: stub, stubLen: len(sb)}
		if !ov.Large && len(ov.Text) <= MaxOverlayBytes {
			if fb, err := json.Marshal(ov); err == nil {
				it.canFull = true
				it.extraLen = len(fb) - it.stubLen
			}
		}
		items[i] = it
		totalStubBytes += it.stubLen
		if i > 0 {
			totalStubBytes++ // comma
		}
	}

	// If even all Large:true stubs exceed budget (e.g. many unsaved files over
	// a small negotiated MaxFrame), emit as many stubs as fit and report the
	// omitted count so the server always records NoteUnfed without exceeding
	// MaxFrame.
	if totalStubBytes > budget {
		out := make([]DirtyOverlay, 0, len(items))
		used := 2
		omitted := 0
		for _, it := range items {
			if it.stubLen == 0 {
				omitted++
				continue
			}
			need := it.stubLen
			if len(out) > 0 {
				need++
			}
			if used+need > budget {
				omitted++
				continue
			}
			used += need
			out = append(out, it.stub)
		}
		return out, omitted, true
	}

	// Pass 2: every dirty file is guaranteed at least a stub. Upgrade overlays
	// to full text (smallest extra cost first) while remaining within budget.
	order := make([]int, 0, len(items))
	for i, it := range items {
		if it.canFull {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(items[a].extraLen, items[b].extraLen)
	})
	useFull := make([]bool, len(items))
	used := totalStubBytes
	for _, idx := range order {
		if used+items[idx].extraLen <= budget {
			used += items[idx].extraLen
			useFull[idx] = true
		}
	}
	out := make([]DirtyOverlay, 0, len(items))
	for i, it := range items {
		if it.stubLen == 0 {
			continue
		}
		if useFull[i] {
			out = append(out, it.ov)
		} else {
			out = append(out, it.stub)
		}
	}
	return out, 0, true
}

// Refs asks the remote server for references to a symbol by name. Fails fast
// when disconnected.
func (c *Client) Refs(ctx context.Context, req wire.SymbolRequest) (r0 wire.LookupResult, err error) {
	defer safego.Catch("remote: Client.Refs", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return wire.LookupResult{}, err
	}
	overlays, omitted, has := c.gatherOverlays(peer.MaxFrame(), marshalledLen(LookupSymbolReq{Req: req, HasOverlays: true}))
	var resp LookupWireResult
	if err := peer.Call(ctx, OpLookupRefs, LookupSymbolReq{
		Req:         req,
		Overlays:    overlays,
		HasOverlays: has,
		Omitted:     omitted,
	}, &resp); err != nil {
		return wire.LookupResult{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp.ToLookupResult(), nil
}

// Def asks the remote server for the definition of a symbol by name. Fails fast
// when disconnected.
func (c *Client) Def(ctx context.Context, req wire.SymbolRequest) (r0 wire.LookupResult, err error) {
	defer safego.Catch("remote: Client.Def", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return wire.LookupResult{}, err
	}
	overlays, omitted, has := c.gatherOverlays(peer.MaxFrame(), marshalledLen(LookupSymbolReq{Req: req, HasOverlays: true}))
	var resp LookupWireResult
	if err := peer.Call(ctx, OpLookupDef, LookupSymbolReq{
		Req:         req,
		Overlays:    overlays,
		HasOverlays: has,
		Omitted:     omitted,
	}, &resp); err != nil {
		return wire.LookupResult{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp.ToLookupResult(), nil
}

// At asks the remote server for a definition, references, or implementations at
// a buffer position (kind is LookupKindDef, LookupKindRefs, or LookupKindImpl).
// Preserves AskedFed, Outside, and per-hit Disk/Fed freshness metadata. Fails
// fast when disconnected.
func (c *Client) At(ctx context.Context, kind, filePath string, line, col int, name string) (r0 wire.LookupResult, err error) {
	defer safego.Catch("remote: Client.At", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return wire.LookupResult{}, err
	}
	overlays, omitted, has := c.gatherOverlays(peer.MaxFrame(), marshalledLen(LookupAtReq{Kind: kind, Path: filePath, Line: line, Col: col, Name: name, HasOverlays: true}))
	var resp LookupWireResult
	if err := peer.Call(ctx, OpLookupAt, LookupAtReq{
		Kind:        kind,
		Path:        filePath,
		Line:        line,
		Col:         col,
		Name:        name,
		Overlays:    overlays,
		HasOverlays: has,
		Omitted:     omitted,
	}, &resp); err != nil {
		return wire.LookupResult{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp.ToLookupResult(), nil
}

// Rename asks the remote server's gopls to rename the Go symbol at (filePath,
// line, col) to newName, attaching current unsaved overlays. Fails fast when
// disconnected.
func (c *Client) Rename(ctx context.Context, filePath string, line, col int, newName string) (r0 LookupRenameResp, err error) {
	defer safego.Catch("remote: Client.Rename", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return LookupRenameResp{}, err
	}
	overlays, omitted, has := c.gatherOverlays(peer.MaxFrame(), marshalledLen(LookupRenameReq{Path: filePath, Line: line, Col: col, NewName: newName, HasOverlays: true}))
	var resp LookupRenameResp
	if err := peer.Call(ctx, OpLookupRename, LookupRenameReq{
		Path:        filePath,
		Line:        line,
		Col:         col,
		NewName:     newName,
		Overlays:    overlays,
		HasOverlays: has,
		Omitted:     omitted,
	}, &resp); err != nil {
		return LookupRenameResp{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp, nil
}

// SetLookupMode sets the remote server's lookup mode ("gopls", "index", or
// "off"). The desired mode is remembered and re-applied automatically on
// reconnect. Invalid mode strings return wire.ErrBadRequest without altering
// the remembered mode. Fails fast when disconnected.
func (c *Client) SetLookupMode(ctx context.Context, mode string) (err error) {
	defer safego.Catch("remote: Client.SetLookupMode", c.caught(&err))
	if !validLookupMode(mode) {
		return wire.Errorf(wire.CodeBadRequest, "unknown lookup mode %q", mode)
	}
	c.lkMu.Lock()
	c.lookupModeOn = true
	c.lookupMode = mode
	c.lkMu.Unlock()

	peer, err := c.activePeer(ctx)
	if err != nil {
		return err
	}
	var resp LookupStatusResp
	if err := peer.Call(ctx, OpLookupSetMode, LookupModeReq{Mode: mode}, &resp); err != nil {
		return err
	}
	c.noteHeard(c.clock.WallNow())
	c.setLookupStatus(resp.Status)
	return nil
}

// StopLookups stops the remote server's gopls process for this repository now.
// Fails fast when disconnected.
func (c *Client) StopLookups(ctx context.Context) (err error) {
	defer safego.Catch("remote: Client.StopLookups", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return err
	}
	var resp LookupStatusResp
	if err := peer.Call(ctx, OpLookupStop, struct{}{}, &resp); err != nil {
		return err
	}
	c.noteHeard(c.clock.WallNow())
	c.setLookupStatus(resp.Status)
	return nil
}
