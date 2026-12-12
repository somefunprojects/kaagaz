package remote

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type remoteStore struct {
	c *Client
}

var _ filestore.Store = (*remoteStore)(nil)

func (s *remoteStore) Read(ctx context.Context, name string) (r0 []byte, r1 filestore.Identity, err error) {
	defer safego.Catch("remote: the link's Store.Read", s.c.caught(&err))
	rel, err := s.c.toRel(name, false)
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	peer, err := s.c.activePeer(ctx)
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	var resp ReadResp
	bulkData, err := peer.CallBulkIn(ctx, OpFSRead, PathReq{Path: rel}, &resp)
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	s.c.noteHeard(s.c.clock.WallNow())
	if resp.FSErr != nil {
		return nil, filestore.Identity{}, resp.FSErr.ToError()
	}
	id, err := resp.Identity.ToIdentityChecked()
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	if !id.Exists {
		return nil, filestore.Identity{}, nil
	}
	var content []byte
	if resp.Bulk {
		content = bulkData
	} else {
		content = resp.Data
	}
	if content == nil {
		content = []byte{}
	}
	if id.Hashed {
		if sha256.Sum256(content) != id.Hash {
			return nil, filestore.Identity{}, fmt.Errorf("%s: %w", name, filestore.ErrContentMismatch)
		}
	}
	return content, id, nil
}

func (s *remoteStore) Stat(ctx context.Context, name string) (r0 filestore.Identity, err error) {
	defer safego.Catch("remote: the link's Store.Stat", s.c.caught(&err))
	rel, err := s.c.toRel(name, false)
	if err != nil {
		return filestore.Identity{}, err
	}
	peer, err := s.c.activePeer(ctx)
	if err != nil {
		return filestore.Identity{}, err
	}
	var resp StatResp
	if err := peer.Call(ctx, OpFSStat, PathReq{Path: rel}, &resp); err != nil {
		return filestore.Identity{}, err
	}
	s.c.noteHeard(s.c.clock.WallNow())
	if resp.FSErr != nil {
		return filestore.Identity{}, resp.FSErr.ToError()
	}
	return resp.Identity.ToIdentity(), nil
}

func (s *remoteStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (r0 filestore.Result, err error) {
	defer safego.Catch("remote: the link's Store.Replace", s.c.caught(&err))
	if sha256.Sum256(content) != newHash {
		return filestore.Result{}, fmt.Errorf("%s: %w", name, filestore.ErrContentMismatch)
	}
	rel, err := s.c.toRel(name, false)
	if err != nil {
		return filestore.Result{}, err
	}
	peer, err := s.c.activePeer(ctx)
	if err != nil {
		return filestore.Result{}, err
	}
	req := ReplaceReq{
		Path:   rel,
		Expect: FromExpect(expect),
		New:    EncodeHash(newHash),
		Opt:    FromOptions(opt),
	}
	hdrBytes := 512 + len(rel)*2
	if hb, herr := json.Marshal(req); herr == nil {
		hdrBytes = len(hb) + 128
	}
	inlineLimit := InlineByteLimit(peer.MaxFrame(), hdrBytes)
	var resp ReplaceResp
	if len(content) == 0 || len(content) <= inlineLimit {
		req.Data = content
		err = peer.Call(ctx, OpFSReplace, req, &resp)
	} else {
		req.Bulk = true
		err = peer.CallBulkOut(ctx, OpFSReplace, req, content, &resp)
	}
	if err != nil {
		// If the link dropped, stalled, or timed out while Replace was in
		// flight, we cannot know whether the server committed the rename.
		// Surface filestore.ErrUnknownOutcome so view.Document records
		// inDoubt and reconciles on reconnect.
		if isInFlightLinkErr(err, peer) {
			return filestore.Result{}, fmt.Errorf("%s: %w (%v)", name, filestore.ErrUnknownOutcome, err)
		}
		return filestore.Result{}, err
	}
	s.c.noteHeard(s.c.clock.WallNow())
	if resp.FSErr != nil {
		return filestore.Result{}, resp.FSErr.ToError()
	}
	return resp.Result.ToResult(), nil
}

func isInFlightLinkErr(err error, peer *wire.Peer) bool {
	if errors.Is(err, wire.ErrClosed) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var we *wire.Error
	if errors.As(err, &we) {
		return we.Code == wire.CodeClosed
	}
	return peer.Err() != nil
}

func (s *remoteStore) RemoveLeftovers(ctx context.Context, name string) (err error) {
	defer safego.Catch("remote: the link's Store.RemoveLeftovers", s.c.caught(&err))
	rel, err := s.c.toRel(name, false)
	if err != nil {
		return err
	}
	peer, err := s.c.activePeer(ctx)
	if err != nil {
		return err
	}
	var resp RemoveLeftoversResp
	if err := peer.Call(ctx, OpFSRemoveLeftovers, PathReq{Path: rel}, &resp); err != nil {
		return err
	}
	s.c.noteHeard(s.c.clock.WallNow())
	if resp.FSErr != nil {
		return resp.FSErr.ToError()
	}
	return nil
}

func (s *remoteStore) Watch(name string, fn func(filestore.Identity)) (r0 func(), err error) {
	defer safego.Catch("remote: the link's Store.Watch", s.c.caught(&err))
	rel, err := s.c.toRel(name, false)
	if err != nil {
		return nil, err
	}
	c := s.c
	c.watchMu.Lock()
	c.nextWatch++
	id := c.nextWatch
	m := c.watches[rel]
	first := len(m) == 0
	if m == nil {
		m = make(map[uint64]*watchEntry)
		c.watches[rel] = m
	}
	m[id] = &watchEntry{id: id, rel: rel, fn: fn}
	c.watchMu.Unlock()

	if first {
		if peer := c.Peer(); peer != nil {
			var resp SubscribeResp
			if serr := peer.Call(c.ctx, OpFSSubscribe, SubscribeReq{Path: rel}, &resp); errors.Is(serr, wire.ErrOutside) {
				c.watchMu.Lock()
				if m := c.watches[rel]; m != nil {
					delete(m, id)
					if len(m) == 0 {
						delete(c.watches, rel)
					}
				}
				c.watchMu.Unlock()
				return nil, serr
			}
		}
	}

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			c.watchMu.Lock()
			m := c.watches[rel]
			delete(m, id)
			last := len(m) == 0
			if last {
				delete(c.watches, rel)
			}
			c.watchMu.Unlock()
			if last {
				if peer := c.Peer(); peer != nil {
					var resp UnsubscribeResp
					_ = peer.Call(c.ctx, OpFSUnsubscribe, UnsubscribeReq{Path: rel}, &resp)
				}
			}
		})
	}
	return cancel, nil
}
