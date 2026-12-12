package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// Options configures a remote workspace Server.
type Options struct {
	// Root is the workspace root directory on this machine. Required.
	Root string
	// WorkspaceID is announced as Workspace.ID in HELLO.
	WorkspaceID string
	// Base is announced as Workspace.Base in HELLO.
	Base string
	// Machine is announced as Workspace.Machine in HELLO.
	Machine string
	// Peer names this end in HELLO (default "kaagaz-server").
	Peer string
	// PollInterval controls how often file watchers poll (default 300ms).
	PollInterval time.Duration
	// PingInterval and PingTimeout configure wire.Peer liveness.
	// Zero defaults to 10s / 5s; negative disables PING/PONG.
	PingInterval time.Duration
	PingTimeout  time.Duration
	// Clock overrides wire.Peer's clock for deterministic tests.
	Clock wire.PeerClock
	// Store overrides the underlying filestore.Store (default filestore.Local).
	Store filestore.Store

	// R89 lookup / gopls configuration:
	// LockDir is the directory for per-repo gopls locks and process cap slots
	// (empty defaults to sock.Dir()).
	LockDir string
	// LookupMode sets the initial lookup mode (default front.ModeGopls).
	LookupMode front.Mode
	// LookupIdle sets the idle worktree folder drop duration (0 = 15m).
	LookupIdle time.Duration
	// LookupCap sets the machine-wide gopls process cap (0 = 3, <0 = no cap).
	LookupCap int
	// LookupMemLimit sets the macOS memory limit for gopls in bytes (0 = off).
	LookupMemLimit uint64
}

// Server serves one workspace root over incoming io.ReadWriteCloser streams
// using wire.Peer. It imports no UI toolkit, ui, or view (only view/filestore).
type Server struct {
	rawRoot      string
	canonRoot    string
	rootFI       os.FileInfo
	ws           wire.Workspace
	store        filestore.Store
	customStore  bool
	peerName     string
	pollInterval time.Duration
	pingInt      time.Duration
	pingTimeout  time.Duration
	clock        wire.PeerClock

	mu       sync.RWMutex
	handlers map[string]wire.PeerHandlerFunc

	// Active workspace wire.Peer used to relay dt control RPCs to the client.
	peerMu     sync.RWMutex
	activePeer *wire.Peer

	// Lazy index workspace for Paths and Search.
	idxMu  sync.Mutex
	idxWS  *workspace.Workspace
	idxSub string

	// Bounded cache of recent loaded ChangeSets for review.moved (R61).
	revMu    sync.Mutex
	revNonce string
	revSeq   uint64
	revCache map[string]*changeset.ChangeSet
	revOrder []string

	// Lazy lookup service (index/lookup + lookup/front with R89 limits).
	lockDir        string
	lookupMode     front.Mode
	lookupIdle     time.Duration
	lookupCap      int
	lookupMemLimit uint64

	lkMu      sync.Mutex
	lkClosed  bool
	lkInit    bool
	lkHandle  *front.Handle
	lkService lookupsFor // builds one request's lookups around its own feed
	lkFeed    *remoteFeed
	lkTracker *lookupwire.FedTracker
	lkFolder  bool
	lkStatus  front.Status
}

// New creates a Server confined to opts.Root.
func New(opts Options) (*Server, error) {
	if opts.Root == "" {
		return nil, errors.New("remote/server: Options.Root is required")
	}
	abs, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("remote/server: invalid Root %q: %w", opts.Root, err)
	}
	canon, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("remote/server: Root %q: %w", opts.Root, err)
	}
	fi, err := os.Stat(canon)
	if err != nil {
		return nil, fmt.Errorf("remote/server: Root %q: %w", opts.Root, err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("remote/server: Root %q is not a directory", opts.Root)
	}

	poll := opts.PollInterval
	if poll <= 0 {
		poll = 300 * time.Millisecond
	}
	pingInt := opts.PingInterval
	pingTimeout := opts.PingTimeout
	if pingInt == 0 {
		pingInt = 10 * time.Second
	}
	if pingTimeout == 0 {
		pingTimeout = 5 * time.Second
	}
	if pingInt < 0 || pingTimeout < 0 {
		pingInt, pingTimeout = 0, 0
	}
	peerName := opts.Peer
	if peerName == "" {
		peerName = "kaagaz-server"
	}
	canonClean := filepath.Clean(canon)
	st := opts.Store
	customStore := false
	if st == nil {
		st = filestore.Local{Poll: poll, Root: canonClean}
	} else {
		switch ls := st.(type) {
		case filestore.Local:
			if ls.Root == "" {
				ls.Root = canonClean
			}
			st = ls
		case *filestore.Local:
			if ls != nil && ls.Root == "" {
				cp := *ls
				cp.Root = canonClean
				st = &cp
			}
		default:
			confineEmbeddedLocal(st, canonClean)
			customStore = true
		}
	}

	s := &Server{
		rawRoot:   filepath.Clean(abs),
		canonRoot: filepath.Clean(canon),
		rootFI:    fi,
		ws: wire.Workspace{
			ID:       opts.WorkspaceID,
			Worktree: worktreeID(canon, fi),
			Base:     opts.Base,
			Machine:  opts.Machine,
		},
		store:          st,
		customStore:    customStore,
		peerName:       peerName,
		pollInterval:   poll,
		pingInt:        pingInt,
		pingTimeout:    pingTimeout,
		clock:          opts.Clock,
		handlers:       make(map[string]wire.PeerHandlerFunc),
		lockDir:        opts.LockDir,
		lookupMode:     opts.LookupMode,
		lookupIdle:     opts.LookupIdle,
		lookupCap:      opts.LookupCap,
		lookupMemLimit: opts.LookupMemLimit,
	}
	s.registerFS()
	s.registerIndex()
	s.registerReview()
	s.registerLookup()
	return s, nil
}

// Root returns the canonical workspace root path.
func (s *Server) Root() string { return s.canonRoot }

// Workspace returns the Workspace identity announced in HELLO.
func (s *Server) Workspace() wire.Workspace { return s.ws }

// Register adds or replaces an RPC handler for op. Provided for Phases 2-4
// services that share the same wire.Peer stream.
func (s *Server) Register(op string, h wire.PeerHandlerFunc) {
	s.mu.Lock()
	s.handlers[op] = h
	s.mu.Unlock()
}

// ServeStream serves one client byte stream until ctx is cancelled, the peer
// closes, or a fatal protocol error occurs. All per-stream watchers are
// stopped before ServeStream returns.
func (s *Server) ServeStream(ctx context.Context, rw io.ReadWriteCloser) error {
	sctx, cancel := context.WithCancel(ctx)
	sess := &streamSession{
		s:         s,
		ctx:       sctx,
		cancel:    cancel,
		peerReady: make(chan struct{}),
		subs:      make(map[string]*subEntry),
	}
	defer sess.close()

	peer, err := wire.NewPeer(sctx, rw, sess, wire.PeerOptions{
		Peer:         s.peerName,
		Workspace:    s.ws,
		PingInterval: s.pingInt,
		PingTimeout:  s.pingTimeout,
		Clock:        s.clock,
	})
	if err != nil {
		return err
	}
	s.setActivePeer(peer)
	defer s.clearActivePeer(peer)
	sess.setPeer(peer)

	<-peer.Done()
	return peer.Err()
}

func (s *Server) setActivePeer(p *wire.Peer) {
	s.peerMu.Lock()
	s.activePeer = p
	s.peerMu.Unlock()
}

func (s *Server) clearActivePeer(p *wire.Peer) {
	s.peerMu.Lock()
	if s.activePeer == p {
		s.activePeer = nil
	}
	s.peerMu.Unlock()
}

func (s *Server) getActivePeer() *wire.Peer {
	s.peerMu.RLock()
	p := s.activePeer
	s.peerMu.RUnlock()
	return p
}

func confineEmbeddedLocal(st filestore.Store, root string) {
	v := reflect.ValueOf(st)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	elem := v.Elem()
	localType := reflect.TypeOf(filestore.Local{})
	for i := range elem.NumField() {
		f := elem.Field(i)
		if !f.CanSet() {
			continue
		}
		if f.Type() == localType {
			ls := f.Interface().(filestore.Local)
			if ls.Root == "" {
				ls.Root = root
				f.Set(reflect.ValueOf(ls))
			}
		} else if f.Type() == reflect.PointerTo(localType) && !f.IsNil() {
			ls := f.Interface().(*filestore.Local)
			if ls.Root == "" {
				ls.Root = root
			}
		}
	}
}

func worktreeID(canon string, fi os.FileInfo) string {
	host, _ := os.Hostname()
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00", host, canon)
	if v := reflect.ValueOf(fi.Sys()); v.Kind() == reflect.Pointer && !v.IsNil() && v.Elem().Kind() == reflect.Struct {
		for _, f := range []string{"Dev", "Ino"} {
			if x := v.Elem().FieldByName(f); x.IsValid() && x.CanInterface() {
				fmt.Fprintf(h, "%v\x00", x.Interface())
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}
