package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

const (
	watchSmallFile = 1 << 20
	racyWindow     = 2 * time.Second
	maxSymlinkHops = 40
	fsReadHeadroom = 512
)

type streamSession struct {
	s         *Server
	ctx       context.Context
	cancel    context.CancelFunc
	peerReady chan struct{}

	peerMu sync.Mutex
	peer   *wire.Peer

	subMu  sync.Mutex
	closed bool
	subs   map[string]*subEntry
	wg     sync.WaitGroup
}

type subEntry struct {
	stop func()
}

func (sess *streamSession) setPeer(p *wire.Peer) {
	sess.peerMu.Lock()
	sess.peer = p
	sess.peerMu.Unlock()
	close(sess.peerReady)
}

func (sess *streamSession) getPeer() *wire.Peer {
	select {
	case <-sess.peerReady:
		sess.peerMu.Lock()
		p := sess.peer
		sess.peerMu.Unlock()
		return p
	case <-sess.ctx.Done():
		return nil
	}
}

func (sess *streamSession) close() {
	sess.cancel()
	sess.subMu.Lock()
	sess.closed = true
	for k, sub := range sess.subs {
		sub.stop()
		delete(sess.subs, k)
	}
	sess.subMu.Unlock()
	sess.wg.Wait()
}

func (sess *streamSession) Handle(ctx context.Context, req *wire.Request) (any, error) {
	switch req.Op {
	case remote.OpFSSubscribe:
		return sess.handleSubscribe(ctx, req)
	case remote.OpFSUnsubscribe:
		return sess.handleUnsubscribe(ctx, req)
	}
	sess.s.mu.RLock()
	h := sess.s.handlers[req.Op]
	sess.s.mu.RUnlock()
	if h == nil {
		return nil, wire.Errorf(wire.CodeUnsupported, "unknown operation %q", req.Op)
	}
	return h(ctx, req)
}

func (s *Server) registerFS() {
	s.Register(remote.OpFSRead, s.handleRead)
	s.Register(remote.OpFSStat, s.handleStat)
	s.Register(remote.OpFSReplace, s.handleReplace)
	s.Register(remote.OpFSRemoveLeftovers, s.handleRemoveLeftovers)
	s.Register(remote.OpFSList, s.handleList)
}

func (s *Server) confinedStore() filestore.Local {
	return filestore.Local{Poll: s.pollInterval, Root: s.canonRoot}
}

// verifyCustomStore checks after a custom Options.Store call that abs still
// resolves strictly inside s.canonRoot (catching a parent-directory swap to a
// symlink between Server.confine and the custom store's open) and that an
// existing file's (Dev, Ino) matches the confined target.
func (s *Server) verifyCustomStore(ctx context.Context, abs string, id filestore.Identity) error {
	if !s.customStore {
		return nil
	}
	cid, err := s.confinedStore().Stat(ctx, abs)
	if err != nil {
		if errors.Is(err, filestore.ErrOutside) || id.Exists {
			return wire.Errorf(wire.CodeOutside, "%s: outside workspace", abs)
		}
		return nil
	}
	if id.Exists && (!cid.Exists || id.Dev != cid.Dev || id.Ino != cid.Ino) {
		return wire.Errorf(wire.CodeOutside, "%s: target changed outside confinement", abs)
	}
	return nil
}

func (s *Server) handleRead(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.PathReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	abs, _, err := s.confine(r.Path, false)
	if err != nil {
		return nil, err
	}
	data, id, err := s.store.Read(ctx, abs)
	if err != nil {
		fsErr, werr := remote.FromFSError(err)
		if werr != nil {
			return nil, werr
		}
		return remote.ReadResp{FSErr: fsErr}, nil
	}
	if err := s.verifyCustomStore(ctx, abs, id); err != nil {
		return nil, err
	}
	wid := remote.FromIdentity(id)
	if !id.Exists {
		return remote.ReadResp{Identity: wid}, nil
	}
	inlineLimit := remote.InlineByteLimit(req.MaxFrame(), fsReadHeadroom)
	if len(data) == 0 || len(data) <= inlineLimit {
		return remote.ReadResp{Identity: wid, Data: data}, nil
	}
	if err := req.WriteBulk(ctx, data); err != nil {
		return nil, err
	}
	return remote.ReadResp{Identity: wid, Bulk: true}, nil
}

func (s *Server) handleStat(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.PathReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	abs, _, err := s.confine(r.Path, false)
	if err != nil {
		return nil, err
	}
	id, err := s.store.Stat(ctx, abs)
	if err != nil {
		fsErr, werr := remote.FromFSError(err)
		if werr != nil {
			return nil, werr
		}
		return remote.StatResp{FSErr: fsErr}, nil
	}
	if err := s.verifyCustomStore(ctx, abs, id); err != nil {
		return nil, err
	}
	return remote.StatResp{Identity: remote.FromIdentity(id)}, nil
}

func (s *Server) handleReplace(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.ReplaceReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	abs, _, err := s.confine(r.Path, false)
	if err != nil {
		return nil, err
	}
	expect, err := r.Expect.ToExpect()
	if err != nil {
		return nil, err
	}
	newHash, err := remote.DecodeHash(r.New)
	if err != nil {
		return nil, err
	}
	var content []byte
	if r.Bulk {
		content, err = req.ReadBulk(ctx)
		if err != nil {
			return nil, err
		}
	} else {
		content = r.Data
	}
	res, err := s.store.Replace(ctx, abs, expect, newHash, content, r.Opt.ToOptions())
	if err != nil {
		fsErr, werr := remote.FromFSError(err)
		if werr != nil {
			return nil, werr
		}
		return remote.ReplaceResp{FSErr: fsErr}, nil
	}
	return remote.ReplaceResp{Result: remote.FromResult(res)}, nil
}

func (s *Server) handleRemoveLeftovers(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.PathReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	abs, _, err := s.confine(r.Path, false)
	if err != nil {
		return nil, err
	}
	if err := s.store.RemoveLeftovers(ctx, abs); err != nil {
		fsErr, werr := remote.FromFSError(err)
		if werr != nil {
			return nil, werr
		}
		return remote.RemoveLeftoversResp{FSErr: fsErr}, nil
	}
	return remote.RemoveLeftoversResp{}, nil
}

func (s *Server) handleList(ctx context.Context, req *wire.Request) (any, error) {
	var r remote.PathReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	abs, _, err := s.confine(r.Path, true)
	if err != nil {
		return nil, err
	}
	cs := s.confinedStore()
	es, err := cs.ReadDir(abs)
	if err != nil {
		fsErr, werr := remote.FromFSError(err)
		if werr != nil {
			return nil, werr
		}
		return remote.ListResp{FSErr: fsErr}, nil
	}
	entries := make([]remote.DirEntry, 0, len(es))
	for _, e := range es {
		name := e.Name()
		if name == ".git" {
			continue
		}
		de := remote.DirEntry{
			Name: name,
			Dir:  e.IsDir(),
		}
		if e.Type()&os.ModeSymlink != 0 {
			de.Symlink = true
			if cs.IsDir(filepath.Join(abs, name)) {
				de.Dir = true
			}
		}
		entries = append(entries, de)
	}
	slices.SortStableFunc(entries, func(a, b remote.DirEntry) int {
		switch {
		case a.Dir == b.Dir:
			return strings.Compare(a.Name, b.Name)
		case a.Dir:
			return -1
		default:
			return 1
		}
	})
	resp := remote.ListResp{Entries: entries}
	if raw, merr := json.Marshal(resp); merr == nil && len(raw) > frameLimit(req.MaxFrame()) {
		eb, eerr := json.Marshal(entries)
		if eerr != nil {
			return nil, eerr
		}
		if err := req.WriteBulk(ctx, eb); err != nil {
			return nil, err
		}
		return remote.ListResp{Bulk: true}, nil
	}
	return resp, nil
}

// ---------------------------------------------------------------- watching (B4/C10)

type watchSnap struct {
	outside     bool
	canonTarget string
	linkChain   string
	id          filestore.Identity
}

func (sess *streamSession) handleSubscribe(_ context.Context, req *wire.Request) (any, error) {
	var r remote.SubscribeReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	abs, rel, err := sess.s.confine(r.Path, false)
	if err != nil {
		return nil, err
	}
	sess.subMu.Lock()
	if sess.closed {
		sess.subMu.Unlock()
		return nil, wire.Errorf(wire.CodeClosed, "stream closing")
	}
	if _, exists := sess.subs[rel]; exists {
		sess.subMu.Unlock()
		return remote.SubscribeResp{}, nil
	}
	subCtx, stop := context.WithCancel(sess.ctx)
	sess.subs[rel] = &subEntry{stop: stop}
	sess.wg.Add(1)
	sess.subMu.Unlock()

	last := sess.s.lookWatch(subCtx, abs)
	safego.Go("remote server watch "+rel, nil, func() {
		defer sess.wg.Done()
		t := time.NewTicker(sess.s.pollInterval)
		defer t.Stop()
		for {
			select {
			case <-subCtx.Done():
				return
			case <-t.C:
			}
			cur := sess.s.lookWatch(subCtx, abs)
			if cur != last {
				last = cur
				if peer := sess.getPeer(); peer != nil {
					_ = peer.Notify(subCtx, remote.EvFSNote, remote.FSNoteEvent{
						Path:     rel,
						Identity: remote.FromIdentity(cur.id),
					})
				}
			}
		}
	})
	return remote.SubscribeResp{}, nil
}

func (sess *streamSession) handleUnsubscribe(_ context.Context, req *wire.Request) (any, error) {
	var r remote.UnsubscribeReq
	if err := req.Decode(&r); err != nil {
		return nil, err
	}
	// Never fail unsubscribe on symlink confinement: a watched symlink may have
	// been retargeted outside Root or deleted before the client unsubscribes.
	// Match by lexical relative key (or raw key) so the poller goroutine is
	// always torn down cleanly.
	keys := sess.s.unsubKeys(r.Path)
	sess.subMu.Lock()
	for _, k := range keys {
		if sub, ok := sess.subs[k]; ok {
			sub.stop()
			delete(sess.subs, k)
		}
	}
	sess.subMu.Unlock()
	return remote.UnsubscribeResp{}, nil
}

func (s *Server) unsubKeys(reqPath string) []string {
	var keys []string
	add := func(k string) {
		if k != "" && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	add(reqPath)
	if !strings.HasPrefix(reqPath, "/") {
		add(path.Clean(reqPath))
	} else {
		cleaned := filepath.Clean(filepath.FromSlash(reqPath))
		if r, ok := relUnder(s.canonRoot, cleaned, false); ok {
			add(r)
		}
		if r, ok := relUnder(s.rawRoot, cleaned, false); ok {
			add(r)
		}
		if r, ok := s.withinRoot(cleaned); ok && r != "" {
			add(r)
		}
	}
	return keys
}

func (s *Server) lookWatch(ctx context.Context, abs string) watchSnap {
	resolved, chain, ok := resolvePOSIX(s.canonRoot, abs)
	if !ok {
		return watchSnap{outside: true, linkChain: chain}
	}
	if _, inside := s.withinRoot(resolved); !inside {
		return watchSnap{outside: true, linkChain: chain}
	}
	id, err := s.store.Stat(ctx, abs)
	if err != nil {
		return watchSnap{
			canonTarget: resolved,
			linkChain:   chain,
			id:          filestore.Identity{Exists: true, Kind: filestore.Other},
		}
	}
	if id.Exists {
		now := time.Now()
		racy := now.Sub(id.ModTime) <= racyWindow || id.ModTime.After(now) ||
			(!id.ChangeTime.IsZero() && (now.Sub(id.ChangeTime) <= racyWindow || id.ChangeTime.After(now)))
		if id.Size <= watchSmallFile || racy {
			if _, full, rerr := s.store.Read(ctx, abs); rerr == nil {
				id = full
			}
		}
	}
	return watchSnap{
		canonTarget: resolved,
		linkChain:   chain,
		id:          id,
	}
}

// ---------------------------------------------------------------- path confinement

// confine resolves reqPath against s.canonRoot component-by-component (never
// lexically collapsing ".." before preceding symlinks), rejecting escapes and
// any symlink (existing or dangling) whose target leaves s.canonRoot with
// wire.ErrOutside. Handles macOS /var -> /private/var and APFS case-folding
// via os.SameFile against s.rootFI.
func (s *Server) confine(reqPath string, allowRoot bool) (absPath string, rel string, err error) {
	if strings.ContainsRune(reqPath, 0) {
		return "", "", wire.Errorf(wire.CodeOutside, "path contains NUL byte")
	}
	if reqPath == "" {
		if allowRoot {
			return s.canonRoot, "", nil
		}
		return "", "", wire.Errorf(wire.CodeOutside, "empty path")
	}

	if strings.HasPrefix(reqPath, "/") {
		resolved, _, ok := resolvePOSIX("/", reqPath)
		if !ok {
			return "", "", wire.Errorf(wire.CodeOutside, "%s: outside workspace", reqPath)
		}
		r, inside := s.withinRoot(resolved)
		if !inside {
			return "", "", wire.Errorf(wire.CodeOutside, "%s: outside workspace", reqPath)
		}
		if r == "" {
			if !allowRoot {
				return "", "", wire.Errorf(wire.CodeOutside, "%s: is the workspace root", reqPath)
			}
			return s.canonRoot, "", nil
		}
		return filepath.Join(s.canonRoot, filepath.FromSlash(r)), r, nil
	}

	// Relative path: reject "." (unless allowRoot) and leading "..", then
	// resolve component-by-component from s.canonRoot WITHOUT calling
	// path.Clean first so "symlink/../secret" resolves "symlink" before "..".
	if reqPath == "." {
		if !allowRoot {
			return "", "", wire.Errorf(wire.CodeOutside, "%s: is the workspace root", reqPath)
		}
		return s.canonRoot, "", nil
	}
	resolved, _, ok := resolvePOSIX(s.canonRoot, reqPath)
	if !ok {
		return "", "", wire.Errorf(wire.CodeOutside, "%s: resolves outside workspace", reqPath)
	}
	resolvedRel, inside := s.withinRoot(resolved)
	if !inside {
		return "", "", wire.Errorf(wire.CodeOutside, "%s: resolves outside workspace", reqPath)
	}
	if resolvedRel == "" && !allowRoot {
		return "", "", wire.Errorf(wire.CodeOutside, "%s: is the workspace root", reqPath)
	}

	// Preserve the workspace-relative symlink name (e.g. "link.go") when the
	// input has no ".." traversal, so subscriptions key by the link name and
	// notice symlink retargeting. When the input contains "..", preserve the
	// raw relative path without lexically collapsing missing/../x so the
	// confined store enforces POSIX existence of intermediate directories.
	if !hasDotDot(reqPath) {
		rel = path.Clean(reqPath)
		if rel == "." {
			rel = ""
		}
		if rel == "" {
			return s.canonRoot, "", nil
		}
		return filepath.Join(s.canonRoot, filepath.FromSlash(rel)), rel, nil
	}
	rawRel := strings.TrimPrefix(filepath.ToSlash(reqPath), "/")
	return s.canonRoot + string(filepath.Separator) + filepath.FromSlash(rawRel), resolvedRel, nil
}

func hasDotDot(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// withinRoot reports whether resolved (which has already had all symlinks
// resolved component-by-component) lies inside s.canonRoot. It checks both
// exact lexical prefix and os.SameFile against s.rootFI on existing ancestors
// so case-folded APFS paths (e.g. mymixedcaserepo vs MyMixedCaseRepo) succeed.
func (s *Server) withinRoot(resolved string) (string, bool) {
	cur := filepath.Clean(resolved)
	if r, ok := relUnder(s.canonRoot, cur, true); ok {
		return r, true
	}
	var tail []string
	for {
		if fi, err := os.Stat(cur); err == nil && os.SameFile(s.rootFI, fi) {
			slices.Reverse(tail)
			return strings.Join(tail, "/"), true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func relUnder(root, p string, allowRoot bool) (string, bool) {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return "", false
	}
	if r == "." {
		if allowRoot {
			return "", true
		}
		return "", false
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", false
	}
	return filepath.ToSlash(r), true
}

// resolvePOSIX resolves targetPath from startDir strictly component-by-component
// following POSIX symlink semantics (resolving every intermediate symlink before
// any subsequent ".." component, including dangling symlinks) up to maxSymlinkHops.
func resolvePOSIX(startDir, targetPath string) (resolved string, chain string, ok bool) {
	cur := filepath.Clean(startDir)
	slash := filepath.ToSlash(targetPath)
	if strings.HasPrefix(slash, "/") {
		cur = "/"
	}
	comps := strings.Split(slash, "/")
	var linkHops []string
	hops := 0

	for len(comps) > 0 {
		comp := comps[0]
		comps = comps[1:]
		if comp == "" || comp == "." {
			continue
		}
		if comp == ".." {
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, comp)
		fi, err := os.Lstat(next)
		if err == nil && fi.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return "", strings.Join(linkHops, "->"), false
			}
			linkTarget, rerr := os.Readlink(next)
			if rerr != nil {
				return "", strings.Join(linkHops, "->"), false
			}
			linkHops = append(linkHops, linkTarget)
			linkSlash := filepath.ToSlash(linkTarget)
			if strings.HasPrefix(linkSlash, "/") {
				cur = "/"
			}
			linkComps := strings.Split(linkSlash, "/")
			comps = append(linkComps, comps...)
			continue
		}
		cur = next
	}
	return filepath.Clean(cur), strings.Join(linkHops, "->"), true
}
