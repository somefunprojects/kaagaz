package remote

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// LoadReview asks the remote server to load the review ChangeSet and workspace
// Facts over the workspace wire.Peer stream. Large payloads stream over
// wire.Peer bulk DATA frames with SHA-256 verified end-to-end. Marks never
// cross the wire (C13).
func (c *Client) LoadReview(ctx context.Context, base string, opts changeset.Options) (r0 *changeset.ChangeSet, r1 *wsfacts.Facts, err error) {
	defer safego.Catch("remote: Client.LoadReview", c.caught(&err))
	cs, facts, _, err := c.loadReview(ctx, base, "", opts)
	return cs, facts, err
}

// LoadReviewWithSession is LoadReview with an optional in-memory session-start
// HEAD pin used only on the default branch when it has no upstream or when no
// default branch exists (R25a). It also returns the server's resolved BaseKind.
func (c *Client) LoadReviewWithSession(ctx context.Context, base, sessionHead string, opts changeset.Options) (r0 *changeset.ChangeSet, r1 *wsfacts.Facts, r2 gitlist.BaseKind, err error) {
	defer safego.Catch("remote: Client.LoadReviewWithSession", c.caught(&err))
	return c.loadReview(ctx, base, sessionHead, opts)
}

func (c *Client) loadReview(ctx context.Context, base, sessionHead string, opts changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, gitlist.BaseKind, error) {
	peer, err := c.activePeer(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	req := ReviewLoadReq{
		Base:        base,
		SessionHead: sessionHead,
		DeadlineMs:  opts.Deadline.Milliseconds(),
	}
	var resp ReviewLoadResp
	bulkData, err := peer.CallBulkIn(ctx, OpReviewLoad, req, &resp)
	if err != nil {
		return nil, nil, 0, err
	}
	c.noteHeard(c.clock.WallNow())

	var raw []byte
	if resp.Bulk {
		raw = bulkData
	} else {
		raw = resp.Inline
	}
	if len(raw) == 0 {
		return nil, nil, 0, wire.Errorf(wire.CodeProtocol, "empty review payload from remote server")
	}
	wantHash, err := DecodeHash(resp.SHA256)
	if err != nil {
		return nil, nil, 0, wire.Errorf(wire.CodeProtocol, "missing or malformed sha256 in review response")
	}
	if sha256.Sum256(raw) != wantHash {
		return nil, nil, 0, wire.Errorf(wire.CodeProtocol, "review payload sha256 mismatch")
	}

	var payload ReviewPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, 0, wire.Errorf(wire.CodeProtocol, "decode review payload: %v", err)
	}
	if payload.ChangeSet == nil {
		return nil, nil, 0, wire.Errorf(wire.CodeProtocol, "missing change set in review payload")
	}

	cs := payload.ChangeSet
	cs.Dir = c.root
	// A remote server can never claim a client-held session snapshot; clamp
	// to SourceRepository and mark ReadByHost so the claim always says so.
	cs.Base.Source = changeset.SourceRepository
	cs.Base.ReadByHost = true

	facts := payload.Facts
	if facts != nil && facts.IndexKnown {
		facts.SetTracked(payload.Tracked...)
	}

	cs.RemoteReviewID = resp.ReviewID
	return cs, facts, payload.BaseKind, nil
}

// ReviewHead asks the remote server for the commit HEAD currently names (or
// empty tree for an unborn repository with no history) so an embedded editor
// with Options.Base == "" can pin its review base at New (R89).
func (c *Client) ReviewHead(ctx context.Context) (r0 ReviewHeadResp, err error) {
	defer safego.Catch("remote: Client.ReviewHead", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return ReviewHeadResp{}, err
	}
	var resp ReviewHeadResp
	if err := peer.Call(ctx, OpReviewHead, struct{}{}, &resp); err != nil {
		return ReviewHeadResp{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp, nil
}

// Blame asks the remote server to run whole-file git blame at HEAD for rel
// where the files live.
func (c *Client) Blame(ctx context.Context, rel string, maxBytes int64, wantText bool, prevHead, prevBlob string) (r0 *gitlist.Blame, err error) {
	defer safego.Catch("remote: Client.Blame", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return nil, err
	}
	req := GitBlameReq{
		Path:     rel,
		MaxBytes: maxBytes,
		WantText: wantText,
		PrevHead: prevHead,
		PrevBlob: prevBlob,
	}
	var resp GitBlameResp
	bulkData, err := peer.CallBulkIn(ctx, OpGitBlame, req, &resp)
	if err != nil {
		return nil, err
	}
	c.noteHeard(c.clock.WallNow())
	raw := resp.Inline
	if resp.Bulk {
		raw = bulkData
	}
	if len(raw) == 0 {
		return nil, wire.Errorf(wire.CodeProtocol, "empty git blame payload from remote server")
	}
	wantHash, err := DecodeHash(resp.SHA256)
	if err != nil {
		return nil, wire.Errorf(wire.CodeProtocol, "missing or malformed sha256 in git blame response")
	}
	if sha256.Sum256(raw) != wantHash {
		return nil, wire.Errorf(wire.CodeProtocol, "git blame payload sha256 mismatch")
	}
	var b gitlist.Blame
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, wire.Errorf(wire.CodeProtocol, "decode git blame payload: %v", err)
	}
	return &b, nil
}

// ReviewBase asks the remote server to resolve the active review base using the
// same R25a rule as review.load (server Options.Base > merge base with default
// branch when off default or with upstream > sessionHead).
func (c *Client) ReviewBase(ctx context.Context, sessionHead string) (r0 ReviewBaseResp, err error) {
	defer safego.Catch("remote: Client.ReviewBase", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return ReviewBaseResp{}, err
	}
	var resp ReviewBaseResp
	if err := peer.Call(ctx, OpReviewBase, ReviewBaseReq{SessionHead: sessionHead}, &resp); err != nil {
		return ReviewBaseResp{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp, nil
}

// ReviewMoved asks the remote server whether the working tree changed since cs
// was loaded (R61). If disconnected or the server no longer holds the cached
// review (e.g. after a restart), it returns an error so R61 marks the claim
// unconfirmed rather than falsely reporting unchanged.
func (c *Client) ReviewMoved(ctx context.Context, cs *changeset.ChangeSet) (r0 string, err error) {
	defer safego.Catch("remote: Client.ReviewMoved", c.caught(&err))
	if cs == nil {
		return "", errors.New("remote: nil change set")
	}
	id := cs.RemoteReviewID
	if id == "" {
		return "", wire.Errorf(wire.CodeNotFound, "remote: review id not found for change set")
	}
	peer, err := c.activePeer(ctx)
	if err != nil {
		return "", err
	}
	var resp ReviewMovedResp
	if err := peer.Call(ctx, OpReviewMoved, ReviewMovedReq{ReviewID: id}, &resp); err != nil {
		return "", err
	}
	c.noteHeard(c.clock.WallNow())
	return resp.Moved, nil
}
