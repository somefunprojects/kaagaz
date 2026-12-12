package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

const (
	// maxReviewCache bounds how many loaded ChangeSets are retained on the
	// server for R61 review.moved freshness checks.
	maxReviewCache = 4
	// reviewFrameHeadroom reserves space for the ReviewLoadResp JSON envelope.
	reviewFrameHeadroom = 512
)

func (s *Server) registerReview() {
	s.Register(remote.OpReviewLoad, s.handleReviewLoad)
	s.Register(remote.OpReviewMoved, s.handleReviewMoved)
	s.Register(remote.OpReviewHead, s.handleReviewHead)
	s.Register(remote.OpGitBlame, s.handleGitBlame)
	s.Register(remote.OpReviewBase, s.handleReviewBase)
}

func (s *Server) handleGitBlame(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.GitBlameReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	if r.Path == "" || strings.HasPrefix(r.Path, "/") || strings.ContainsAny(r.Path, "\r\n\x00") {
		return nil, wire.Errorf(wire.CodeBadRequest, "invalid path for git blame")
	}
	l, err := gitlist.New(ctx, s.canonRoot, gitlist.Options{})
	var b *gitlist.Blame
	if err != nil {
		if gitlist.KindOf(err) == gitlist.NotRepo {
			b = &gitlist.Blame{NotRepo: true}
		} else {
			return nil, err
		}
	} else {
		defer l.Close()
		maxB := r.MaxBytes
		if maxB <= 0 || maxB > gitlist.DefaultBlameMaxBytes {
			maxB = gitlist.DefaultBlameMaxBytes
		}
		b, err = l.BlameIfChanged(ctx, "", r.Path, maxB, r.WantText, r.PrevHead, r.PrevBlob)
		if err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("marshal git blame: %w", err)
	}
	sum := sha256.Sum256(raw)
	hexSum := hex.EncodeToString(sum[:])
	inlineLimit := remote.BulkThreshold
	if maxF := req.MaxFrame(); maxF > 0 {
		if lim := maxF - reviewFrameHeadroom; lim < inlineLimit {
			if lim < 0 {
				lim = 0
			}
			inlineLimit = lim
		}
	}
	if len(raw) <= inlineLimit {
		return remote.GitBlameResp{Inline: json.RawMessage(raw), SHA256: hexSum}, nil
	}
	if err := req.WriteBulk(ctx, raw); err != nil {
		return nil, err
	}
	return remote.GitBlameResp{Bulk: true, SHA256: hexSum}, nil
}

func (s *Server) handleReviewHead(ctx context.Context, _ *wire.Request) (any, error) {
	if _, err := changeset.Top(s.canonRoot); err != nil {
		return remote.ReviewHeadResp{NotRepo: true}, nil
	}
	if s.ws.Base != "" && s.ws.Base != "HEAD" {
		id, err := changeset.ResolveID(ctx, s.canonRoot, s.ws.Base)
		if err != nil {
			return remote.ReviewHeadResp{Err: err.Error()}, nil
		}
		return remote.ReviewHeadResp{Head: id}, nil
	}
	id, err := changeset.HeadID(ctx, s.canonRoot)
	if err != nil {
		return remote.ReviewHeadResp{Err: err.Error()}, nil
	}
	return remote.ReviewHeadResp{Head: id}, nil
}

func (s *Server) handleReviewBase(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.ReviewBaseReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	if _, err := changeset.Top(s.canonRoot); err != nil {
		return remote.ReviewBaseResp{NotRepo: true}, nil
	}
	if s.ws.Base != "" {
		id, err := changeset.ResolveID(ctx, s.canonRoot, s.ws.Base)
		if err != nil {
			return remote.ReviewBaseResp{Err: err.Error()}, nil
		}
		return remote.ReviewBaseResp{Base: id, Spec: s.ws.Base, Kind: gitlist.BaseHost}, nil
	}
	db, err := gitlist.ResolveBase(ctx, s.canonRoot, gitlist.ResolveBaseRequest{SessionHead: r.SessionHead}, gitlist.Options{})
	if err != nil {
		return remote.ReviewBaseResp{Err: err.Error()}, nil
	}
	return remote.ReviewBaseResp{Base: db.ID, Spec: db.Spec(), Kind: db.Kind}, nil
}

func (s *Server) putReview(cs *changeset.ChangeSet) string {
	s.revMu.Lock()
	defer s.revMu.Unlock()
	if s.revCache == nil {
		s.revCache = make(map[string]*changeset.ChangeSet)
	}
	if s.revNonce == "" {
		var b [12]byte
		_, _ = rand.Read(b[:])
		s.revNonce = hex.EncodeToString(b[:])
	}
	s.revSeq++
	id := fmt.Sprintf("rev-%s-%d", s.revNonce, s.revSeq)
	s.revCache[id] = cs
	s.revOrder = append(s.revOrder, id)
	for len(s.revOrder) > maxReviewCache {
		evict := s.revOrder[0]
		s.revOrder = s.revOrder[1:]
		delete(s.revCache, evict)
	}
	return id
}

func (s *Server) getReview(id string) *changeset.ChangeSet {
	s.revMu.Lock()
	defer s.revMu.Unlock()
	return s.revCache[id]
}

func (s *Server) clearReviews() {
	s.revMu.Lock()
	s.revCache = nil
	s.revOrder = nil
	s.revMu.Unlock()
}

func (s *Server) handleReviewLoad(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.ReviewLoadReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	if _, err := changeset.Top(s.canonRoot); err != nil {
		return nil, errors.New("this folder is not in a git work tree")
	}
	base := r.Base
	if base == "" {
		base = s.ws.Base
	}
	autoBase := base == ""
	autoSpec := ""
	baseKind := gitlist.BaseHost
	if autoBase {
		db, err := gitlist.ResolveBase(ctx, s.canonRoot, gitlist.ResolveBaseRequest{SessionHead: r.SessionHead}, gitlist.Options{})
		if err != nil {
			return nil, err
		}
		base, autoSpec, baseKind = db.ID, db.Spec(), db.Kind
	}
	opts := changeset.Options{Confine: true, BaseBlobs: gitguard.Blobs, Git: gitsource.Git}
	if r.DeadlineMs > 0 {
		opts.Deadline = time.Duration(r.DeadlineMs) * time.Millisecond
	}

	sub := ""
	if top, terr := changeset.Top(s.canonRoot); terr == nil {
		realTop := top
		if rt, serr := filepath.EvalSymlinks(top); serr == nil {
			realTop = rt
		}
		if rel, rerr := filepath.Rel(realTop, s.canonRoot); rerr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			sub = filepath.ToSlash(rel) + "/"
		}
	}

	cs, err := changeset.Load(ctx, s.canonRoot, base, "", opts)
	if autoBase && errors.Is(err, changeset.ErrBaseMissing) {
		if db2, err2 := gitlist.ResolveBase(ctx, s.canonRoot, gitlist.ResolveBaseRequest{SessionHead: r.SessionHead}, gitlist.Options{}); err2 != nil {
			return nil, err2
		} else {
			base, autoSpec, baseKind = db2.ID, db2.Spec(), db2.Kind
			cs, err = changeset.Load(ctx, s.canonRoot, base, "", opts)
			if errors.Is(err, changeset.ErrBaseMissing) {
				return nil, fmt.Errorf("default base commit %s is no longer in the repository", claim.ShortID(base))
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if autoSpec != "" {
		cs.Base.Spec, cs.Base.ByName = autoSpec, true
		if baseKind == gitlist.BaseSessionStart {
			cs.Base.Time = 0 // a session-start pin states no age (claim.Label)
		}
	}
	facts := wsfacts.GatherSubdir(ctx, cs, sub)

	var tracked []string
	if facts != nil && facts.IndexKnown {
		seen := make(map[string]struct{}, len(cs.Files))
		check := func(p string) {
			if p == "" {
				return
			}
			if _, ok := seen[p]; ok {
				return
			}
			seen[p] = struct{}{}
			if tr, known := facts.Tracked(p); known && tr {
				tracked = append(tracked, p)
			}
		}
		for _, f := range cs.Files {
			if f == nil {
				continue
			}
			check(f.Path())
			check(f.OldPath)
			check(f.NewPath)
		}
	}

	payload := remote.ReviewPayload{
		ChangeSet: cs,
		Facts:     facts,
		Tracked:   tracked,
		BaseKind:  baseKind,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal review payload: %w", err)
	}
	sum := sha256.Sum256(raw)
	hexSum := hex.EncodeToString(sum[:])

	inlineLimit := remote.BulkThreshold
	if maxF := req.MaxFrame(); maxF > 0 {
		if lim := maxF - reviewFrameHeadroom; lim < inlineLimit {
			if lim < 0 {
				lim = 0
			}
			inlineLimit = lim
		}
	}
	if len(raw) <= inlineLimit {
		id := s.putReview(cs)
		return remote.ReviewLoadResp{
			ReviewID: id,
			Inline:   json.RawMessage(raw),
			SHA256:   hexSum,
		}, nil
	}
	if err := req.WriteBulk(ctx, raw); err != nil {
		return nil, err
	}
	id := s.putReview(cs)
	return remote.ReviewLoadResp{
		ReviewID: id,
		Bulk:     true,
		SHA256:   hexSum,
	}, nil
}

func (s *Server) handleReviewMoved(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.ReviewMovedReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	if r.ReviewID == "" {
		return nil, wire.Errorf(wire.CodeBadRequest, "review_id is required")
	}
	cs := s.getReview(r.ReviewID)
	if cs == nil {
		return nil, wire.Errorf(wire.CodeNotFound, "review %q is not cached on server", r.ReviewID)
	}
	moved, err := cs.Moved(ctx)
	if err != nil {
		return nil, err
	}
	return remote.ReviewMovedResp{Moved: moved}, nil
}
