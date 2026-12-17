package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// ErrGone is returned by a Dialer when the remote workspace no longer exists
// permanently (e.g. deleted VM/container or worktree). The Client stops
// reconnecting and transitions to StateGone.
var ErrGone = errors.New("remote: workspace is gone")

// ErrDisconnected is returned when an operation is attempted while the client
// has no active link to the remote server.
var ErrDisconnected = errors.New("remote: not connected")

// Dialer opens one raw bidirectional byte stream to the remote server for a
// workspace. Returning ErrGone (wrapped or directly) stops reconnect permanently.
type Dialer func(ctx context.Context) (io.ReadWriteCloser, error)

// Clock abstracts wall-clock time, monotonic time, and timers so two-clock
// sleep detection and backoff can be tested deterministically.
type Clock interface {
	WallNow() time.Time
	MonoNow() time.Duration
	NewTimer(d time.Duration) wire.PeerTimer
}

type realClock struct {
	epoch time.Time
}

func newRealClock() Clock {
	return &realClock{epoch: time.Now()}
}

func (r *realClock) WallNow() time.Time { return time.Now().Round(0) }
func (r *realClock) MonoNow() time.Duration {
	return time.Since(r.epoch)
}
func (r *realClock) NewTimer(d time.Duration) wire.PeerTimer {
	return realPeerTimer{time.NewTimer(d)}
}

type realPeerTimer struct{ t *time.Timer }

func (r realPeerTimer) C() <-chan time.Time { return r.t.C }
func (r realPeerTimer) Stop() bool          { return r.t.Stop() }

// LinkState describes the lifecycle state of a Client's link to the remote.
type LinkState uint8

const (
	StateConnecting LinkState = iota
	StateConnected
	StateReconnecting
	StateGone
	StateClosed
)

func (s LinkState) String() string {
	switch s {
	case StateConnecting:
		return "connecting"
	case StateConnected:
		return "connected"
	case StateReconnecting:
		return "reconnecting"
	case StateGone:
		return "gone"
	case StateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// LinkStatus is a snapshot of the Client's connection state.
type LinkStatus struct {
	State          LinkState
	LastHeard      time.Time
	Err            error
	Workspace      wire.Workspace
	MachineChanged bool
}

// StatusLine formats a concise one-line status banner for the UI, or "" when
// connected with no warning to show.
func (s LinkStatus) StatusLine() string {
	switch s.State {
	case StateConnecting:
		return "Connecting to remote…"
	case StateConnected:
		if s.MachineChanged {
			return "Remote workspace recreated"
		}
		return ""
	case StateReconnecting:
		if !s.LastHeard.IsZero() {
			return fmt.Sprintf("Reconnecting (last seen %s)…", s.LastHeard.Format("15:04"))
		}
		return "Reconnecting…"
	case StateGone:
		return "Remote workspace unavailable"
	default:
		return ""
	}
}

// ClientOptions configures a remote Client.
type ClientOptions struct {
	// Root is the remote workspace root (POSIX absolute path, e.g. "/work/repo").
	Root string
	// Dial opens a byte stream to the remote server. Required.
	Dial Dialer
	// Peer names this end in the HELLO handshake (default "kaagaz-client").
	Peer string
	// Workspace, when non-zero, is verified against the remote server's HELLO.
	Workspace wire.Workspace
	// PingInterval and PingTimeout configure wire.Peer liveness.
	// Zero defaults to 10s / 5s; negative disables PING/PONG.
	PingInterval time.Duration
	PingTimeout  time.Duration
	// BackoffMin and BackoffMax bound reconnect backoff (default 200ms..10s).
	BackoffMin time.Duration
	BackoffMax time.Duration
	// SleepCheckInterval is how often two-clock sleep detection polls while
	// connected (default 1s).
	SleepCheckInterval time.Duration
	// SleepThreshold is how far wall time must jump ahead of monotonic time
	// to declare a machine sleep (default 5s).
	SleepThreshold time.Duration
	// Clock overrides wall/monotonic clocks and timers for tests.
	Clock Clock
	// PeerClock overrides wire.Peer's clock for tests.
	PeerClock wire.PeerClock
	// OnState is called when LinkStatus changes (off internal locks). Close
	// may wait for it: it must not call Close, or wait for a goroutine that
	// does. To close on a state, close from your own goroutine (go c.Close()).
	OnState func(LinkStatus)
	// OnMachineChanged is called if Workspace.Machine changes on reconnect.
	OnMachineChanged func(oldMachine, newMachine string)
	// OnReconnect is called after a reconnect succeeds and watches are resubscribed.
	OnReconnect func()
	// OnLookupStatus is called when the remote server's gopls status changes.
	OnLookupStatus func(string)
	// OnPanic is told of a panic on one of the link's goroutines, after
	// the link has ended as a lost connection that does not come back
	// (StateGone, with the reason; R100). Optional. Close may wait for it:
	// it must not call Close.
	OnPanic func(what string, r any, stack []byte)
}

type watchEntry struct {
	id  uint64
	rel string
	fn  func(filestore.Identity)
}

// Client manages a reconnecting wire.Peer to a remote workspace server and
// provides a filestore.Store and ReadDir over that single stream.
type Client struct {
	root           string
	opts           ClientOptions
	clock          Clock
	pingInt        time.Duration
	pingTimeout    time.Duration
	backoffMin     time.Duration
	backoffMax     time.Duration
	sleepCheck     time.Duration
	sleepThreshold time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	initOnce sync.Once
	initDone chan struct{}

	mu             sync.Mutex
	peer           *wire.Peer
	state          LinkState
	lastHeard      time.Time
	lastErr        error
	ws             wire.Workspace
	firstMachine   string
	machineChanged bool
	closed         bool

	// State listeners (in addition to opts.OnState).
	listenMu   sync.Mutex
	nextListen uint64
	listeners  map[uint64]func(LinkStatus)

	// Watch subscriptions multiplexed by workspace-relative POSIX path.
	watchMu   sync.Mutex
	nextWatch uint64
	watches   map[string]map[uint64]*watchEntry

	// Reverse control RPC handler (ctrl.show, ctrl.resolve, ctrl.comment).
	edMu sync.RWMutex
	ed   wire.Editor

	// Remote lookup status, desired mode (re-applied on reconnect), and unsaved
	// buffer provider.
	lkMu         sync.Mutex
	lookupStatus string
	lookupModeOn bool
	lookupMode   string
	nextLkListen uint64
	lkListeners  map[uint64]func(string)
	unsavedID    uint64
	unsavedFn    func() []DirtyOverlay

	store *remoteStore
	wg    sync.WaitGroup

	hostPanics atomic.Int64 // panics in the host's callbacks (hostPanicked)
}

// NewClient starts a remote Client and begins connecting in the background.
func NewClient(ctx context.Context, opts ClientOptions) (*Client, error) {
	if opts.Dial == nil {
		return nil, errors.New("remote: ClientOptions.Dial is required")
	}
	if opts.Root == "" || !strings.HasPrefix(opts.Root, "/") {
		return nil, fmt.Errorf("remote: ClientOptions.Root must be a POSIX absolute path, not %q", opts.Root)
	}
	clk := opts.Clock
	if clk == nil {
		clk = newRealClock()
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
	bMin := opts.BackoffMin
	if bMin <= 0 {
		bMin = 200 * time.Millisecond
	}
	bMax := opts.BackoffMax
	if bMax <= 0 {
		bMax = 10 * time.Second
	}
	if bMax < bMin {
		bMax = bMin
	}
	sleepCheck := opts.SleepCheckInterval
	if sleepCheck <= 0 {
		sleepCheck = time.Second
	}
	sleepThresh := opts.SleepThreshold
	if sleepThresh <= 0 {
		sleepThresh = 5 * time.Second
	}
	if opts.Peer == "" {
		opts.Peer = "kaagaz-client"
	}

	cctx, cancel := context.WithCancel(ctx)
	c := &Client{
		root:           path.Clean(opts.Root),
		opts:           opts,
		clock:          clk,
		pingInt:        pingInt,
		pingTimeout:    pingTimeout,
		backoffMin:     bMin,
		backoffMax:     bMax,
		sleepCheck:     sleepCheck,
		sleepThreshold: sleepThresh,
		ctx:            cctx,
		cancel:         cancel,
		done:           make(chan struct{}),
		initDone:       make(chan struct{}),
		state:          StateConnecting,
		listeners:      make(map[uint64]func(LinkStatus)),
		watches:        make(map[string]map[uint64]*watchEntry),
		lkListeners:    make(map[uint64]func(string)),
	}
	c.store = &remoteStore{c: c}

	c.wg.Add(1)
	safego.GoDone(&c.wg, "remote client connect loop", func(what string, r any, stack []byte) {
		c.finishInit()
		c.linkPanicked(what, r, stack)
	}, c.connectLoop)
	return c, nil
}

// Root returns the cleaned POSIX workspace root.
func (c *Client) Root() string {
	defer safego.Catch("remote: Client.Root", c.caught(nil))
	return c.root
}

// Store returns the filestore.Store backed by this remote Client.
func (c *Client) Store() filestore.Store {
	defer safego.Catch("remote: Client.Store", c.caught(nil))
	return c.store
}

// SetEditor registers (or clears, when nil) the wire.Editor that handles
// reverse control RPCs (ctrl.show, ctrl.resolve, ctrl.comment) relayed from
// the remote server over the workspace stream.
func (c *Client) SetEditor(ed wire.Editor) {
	defer safego.Catch("remote: Client.SetEditor", c.caught(nil))
	c.edMu.Lock()
	c.ed = ed
	c.edMu.Unlock()
}

// ClearEditor clears the registered wire.Editor only if it matches ed, so an
// older Editor closing cannot clobber a newer Editor registered on the same
// Client.
func (c *Client) ClearEditor(ed wire.Editor) {
	defer safego.Catch("remote: Client.ClearEditor", c.caught(nil))
	c.edMu.Lock()
	if c.ed == ed {
		c.ed = nil
	}
	c.edMu.Unlock()
}

func (c *Client) editor() wire.Editor {
	c.edMu.RLock()
	ed := c.ed
	c.edMu.RUnlock()
	return ed
}

// Peer returns the current active wire.Peer, or nil when disconnected.
// Provided for Phases 2-4 RPC services sharing the same workspace stream.
func (c *Client) Peer() *wire.Peer {
	defer safego.Catch("remote: Client.Peer", c.caught(nil))
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peer
}

// Status returns the current LinkStatus snapshot.
func (c *Client) Status() LinkStatus {
	defer safego.Catch("remote: Client.Status", c.caught(nil))
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statusLocked()
}

func (c *Client) statusLocked() LinkStatus {
	return LinkStatus{
		State:          c.state,
		LastHeard:      c.lastHeard,
		Err:            c.lastErr,
		Workspace:      c.ws,
		MachineChanged: c.machineChanged,
	}
}

// AddStateListener registers fn to be called whenever LinkStatus changes and
// returns an unsubscribe function. Close may wait for fn: as with OnState, it
// must not call Close or wait for a goroutine that does (use go c.Close()).
func (c *Client) AddStateListener(fn func(LinkStatus)) func() {
	defer safego.Catch("remote: Client.AddStateListener", c.caught(nil))
	if fn == nil {
		return func() {}
	}
	c.listenMu.Lock()
	c.nextListen++
	id := c.nextListen
	c.listeners[id] = fn
	c.listenMu.Unlock()
	return func() {
		c.listenMu.Lock()
		delete(c.listeners, id)
		c.listenMu.Unlock()
	}
}

func (c *Client) emitState(st LinkStatus) {
	if c.opts.OnState != nil {
		safego.Host("remote: ClientOptions.OnState", c.hostPanicked, func() { c.opts.OnState(st) })
	}
	c.listenMu.Lock()
	fns := make([]func(LinkStatus), 0, len(c.listeners))
	for _, fn := range c.listeners {
		fns = append(fns, fn)
	}
	c.listenMu.Unlock()
	for _, fn := range fns {
		safego.Host("remote: a state listener", c.hostPanicked, func() { fn(st) })
	}
}

// WaitConnected blocks until the Client reaches StateConnected, StateGone,
// StateClosed, or ctx expires.
func (c *Client) WaitConnected(ctx context.Context) (err error) {
	defer safego.Catch("remote: Client.WaitConnected", c.caught(&err))
	for {
		st := c.Status()
		switch st.State {
		case StateConnected:
			return nil
		case StateGone:
			return ErrGone
		case StateClosed:
			return ErrDisconnected
		}
		ch := make(chan struct{}, 1)
		unsub := c.AddStateListener(func(LinkStatus) {
			select {
			case ch <- struct{}{}:
			default:
			}
		})
		// Re-check after subscribing to avoid missed wakeup.
		st = c.Status()
		if st.State == StateConnected {
			unsub()
			return nil
		}
		if st.State == StateGone {
			unsub()
			return ErrGone
		}
		if st.State == StateClosed {
			unsub()
			return ErrDisconnected
		}
		select {
		case <-ch:
			unsub()
		case <-ctx.Done():
			unsub()
			return ctx.Err()
		case <-c.done:
			unsub()
			return ErrDisconnected
		}
	}
}

// Close shuts down the Client, closes any active wire.Peer, fails all
// in-flight calls, and stops all watchers.
func (c *Client) Close() (err error) {
	defer safego.Catch("remote: Client.Close", c.caught(&err))
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	p := c.peer
	c.peer = nil
	c.state = StateClosed
	st := c.statusLocked()
	c.mu.Unlock()

	c.cancel()
	if p != nil {
		_ = p.Close()
	}
	c.finishInit()

	c.watchMu.Lock()
	c.watches = make(map[string]map[uint64]*watchEntry)
	c.watchMu.Unlock()

	c.emitState(st)
	c.wg.Wait()
	return nil
}

// caught is the handler of an exported method's guard (defer
// safego.Catch(name, c.caught(&err)) first in each; guard_test.go): a
// panic in the link's own code ends the link as a lost connection does
// (linkPanicked) and the method returns that reason (errp) or its zero
// values.
func (c *Client) caught(errp *error) func(what string, r any, stack []byte) {
	return func(what string, r any, stack []byte) {
		c.linkPanicked(what, r, stack)
		if errp != nil {
			*errp = c.goneErr()
		}
	}
}

// goneErr is the error a call on a link a panic ended returns.
func (c *Client) goneErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastErr != nil {
		return fmt.Errorf("%w: %v", ErrGone, c.lastErr)
	}
	return ErrGone
}

// hostPanicked is the host-call wrapper's handler (safego.Host): a panic
// in one of the host's callbacks is the host's bug; the link goes on. The
// first is logged with its stack, later ones are counted (a callback that
// panics on every state change would log once per change).
func (c *Client) hostPanicked(what string, r any, stack []byte) {
	if c.hostPanics.Add(1) == 1 {
		logPanic(what, r, stack)
	}
}

// logPanic logs a panic in the link's own report (a second one): there is
// nothing left to fail.
func logPanic(what string, r any, stack []byte) {
	display.Logf("remote: internal error in %s: %v\n%s", what, r, display.Lines(stack))
}

// linkPanicked is the handler of every goroutine of the link's (its
// connect loop, its peer's, its notifications): a panic there ends this
// link as a lost connection that will not come back would (R100, front's
// ruling): StateGone with the reason, the peer closed, no reconnect. The
// editor's buffers are kept and its saves are refused with the reason; no
// other editor is touched (a link has one owner). ClientOptions.OnPanic,
// if set, is told too.
func (c *Client) linkPanicked(what string, r any, stack []byte) {
	logPanic(what, r, stack)
	if fn := c.opts.OnPanic; fn != nil {
		safego.Host("remote: ClientOptions.OnPanic", c.hostPanicked, func() { fn(what, r, stack) })
	}
	c.mu.Lock()
	if c.closed || c.state == StateGone {
		c.mu.Unlock()
		return
	}
	c.state = StateGone
	c.lastErr = fmt.Errorf("the link stopped on an internal error (%v)", r)
	p := c.peer
	c.peer = nil
	st := c.statusLocked()
	c.mu.Unlock()
	c.cancel() // no reconnect: a dead link does not restart on its own
	if p != nil {
		safego.Run("remote: closing the link's peer", logPanic, func() { _ = p.Close() })
	}
	c.finishInit()
	c.emitState(st)
}

func (c *Client) finishInit() {
	c.initOnce.Do(func() { close(c.initDone) })
}

func (c *Client) noteHeard(t time.Time) {
	c.mu.Lock()
	if c.state == StateConnected {
		c.lastHeard = t
	}
	c.mu.Unlock()
}

// activePeer returns the current connected wire.Peer. During the initial
// connection attempt (StateConnecting), it waits for the first dial to settle;
// once disconnected (StateReconnecting, StateGone, StateClosed), it fails fast.
func (c *Client) activePeer(ctx context.Context) (*wire.Peer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.peer != nil {
		p := c.peer
		c.mu.Unlock()
		return p, nil
	}
	st := c.state
	c.mu.Unlock()

	if st == StateConnecting {
		select {
		case <-c.initDone:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.done:
			return nil, ErrDisconnected
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.peer != nil {
		return c.peer, nil
	}
	switch c.state {
	case StateGone:
		if c.lastErr != nil && !errors.Is(c.lastErr, ErrGone) {
			return nil, fmt.Errorf("%w: %v", ErrGone, c.lastErr)
		}
		return nil, ErrGone
	case StateClosed:
		return nil, ErrDisconnected
	default:
		if c.lastErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrDisconnected, c.lastErr)
		}
		return nil, ErrDisconnected
	}
}

func (c *Client) connectLoop() {
	defer close(c.done)
	defer c.finishInit()
	defer func() {
		c.mu.Lock()
		p := c.peer
		c.peer = nil
		emit := false
		if c.state != StateGone && c.state != StateClosed {
			c.state = StateClosed
			if c.lastErr == nil {
				c.lastErr = c.ctx.Err()
			}
			emit = true
		}
		st := c.statusLocked()
		c.mu.Unlock()
		if p != nil {
			_ = p.Close()
		}
		if emit {
			c.emitState(st)
		}
	}()

	backoff := c.backoffMin
	hadConnected := false

	for {
		if c.ctx.Err() != nil {
			return
		}
		var rw io.ReadWriteCloser
		var err error
		safego.Host("remote: ClientOptions.Dial", func(what string, r any, stack []byte) {
			c.hostPanicked(what, r, stack)
			err = fmt.Errorf("the host's Dialer panicked: %v", r) // a failed dial: retried with backoff
		}, func() { rw, err = c.opts.Dial(c.ctx) })
		if err != nil {
			if c.ctx.Err() != nil {
				return
			}
			if errors.Is(err, ErrGone) {
				c.mu.Lock()
				c.state = StateGone
				c.lastErr = err
				st := c.statusLocked()
				c.mu.Unlock()
				c.finishInit()
				c.emitState(st)
				return
			}
			c.mu.Lock()
			c.state = StateReconnecting
			c.lastErr = err
			st := c.statusLocked()
			c.mu.Unlock()
			c.finishInit()
			c.emitState(st)

			if !c.sleepBackoff(backoff) {
				return
			}
			backoff = min(backoff*2, c.backoffMax)
			continue
		}

		peer, err := wire.NewPeer(c.ctx, rw, clientHandler{c: c}, wire.PeerOptions{
			Peer:            c.opts.Peer,
			ExpectWorkspace: c.opts.Workspace,
			PingInterval:    c.pingInt,
			PingTimeout:     c.pingTimeout,
			Clock:           c.opts.PeerClock,
			OnPanic:         c.linkPanicked,
		})
		if err != nil {
			_ = rw.Close()
			if c.ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			c.state = StateReconnecting
			c.lastErr = err
			st := c.statusLocked()
			c.mu.Unlock()
			c.finishInit()
			c.emitState(st)

			if !c.sleepBackoff(backoff) {
				return
			}
			backoff = min(backoff*2, c.backoffMax)
			continue
		}

		// Subscribe any already-registered watches and sync lookup mode/status
		// on the new peer BEFORE announcing StateConnected.
		c.subscribeWatches(peer)
		c.syncLookupState(peer)

		// Connected!
		backoff = c.backoffMin
		now := c.clock.WallNow()
		rws := peer.RemoteWorkspace()
		var oldMachine, newMachine string
		machineChanged := false

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			_ = peer.Close()
			return
		}
		if c.firstMachine == "" && rws.Machine != "" {
			c.firstMachine = rws.Machine
		} else if c.firstMachine != "" && rws.Machine != "" && rws.Machine != c.firstMachine {
			oldMachine = c.firstMachine
			newMachine = rws.Machine
			c.firstMachine = rws.Machine
			c.machineChanged = true
			machineChanged = true
		}
		c.peer = peer
		c.mu.Unlock()

		// Re-sync any watch or lookup mode registered in the window between
		// the pre-connect sync and c.peer = peer BEFORE announcing StateConnected.
		c.subscribeWatches(peer)
		c.syncLookupState(peer)

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			_ = peer.Close()
			return
		}
		c.state = StateConnected
		c.lastHeard = now
		c.lastErr = nil
		c.ws = rws
		st := c.statusLocked()
		c.mu.Unlock()

		c.finishInit()
		if machineChanged && c.opts.OnMachineChanged != nil {
			safego.Host("remote: ClientOptions.OnMachineChanged", c.hostPanicked, func() { c.opts.OnMachineChanged(oldMachine, newMachine) })
		}
		c.emitState(st)

		// On reconnect notify watchers so view.Document runs CheckDisk and
		// reconciles inDoubt.
		if hadConnected {
			c.notifyWatches()
			if c.opts.OnReconnect != nil {
				safego.Host("remote: ClientOptions.OnReconnect", c.hostPanicked, c.opts.OnReconnect)
			}
		}
		hadConnected = true

		// Watch peer health + two-clock sleep detection until peer dies.
		slept := c.watchPeer(peer)

		c.mu.Lock()
		if c.peer == peer {
			c.peer = nil
		}
		closed := c.closed || c.ctx.Err() != nil
		if !closed {
			c.state = StateReconnecting
			if slept {
				c.lastErr = errors.New("machine sleep detected")
			} else {
				c.lastErr = peer.Err()
			}
		}
		st = c.statusLocked()
		c.mu.Unlock()

		if closed {
			return
		}
		c.emitState(st)

		if !slept {
			if !c.sleepBackoff(backoff) {
				return
			}
			backoff = min(backoff*2, c.backoffMax)
		}
	}
}

func (c *Client) watchPeer(peer *wire.Peer) (slept bool) {
	lastWall := c.clock.WallNow()
	lastMono := c.clock.MonoNow()
	for {
		t := c.clock.NewTimer(c.sleepCheck)
		select {
		case <-peer.Done():
			t.Stop()
			return false
		case <-c.ctx.Done():
			t.Stop()
			_ = peer.Close()
			return false
		case <-t.C():
			curWall := c.clock.WallNow()
			curMono := c.clock.MonoNow()
			wallDelta := curWall.Sub(lastWall)
			monoDelta := curMono - lastMono
			if wallDelta-monoDelta > c.sleepThreshold {
				// Wall time jumped ahead of monotonic time: machine slept.
				// Do not advance LastHeard; immediately tear down peer.
				_ = peer.Close()
				return true
			}
			lastWall = curWall
			lastMono = curMono
		}
	}
}

func (c *Client) sleepBackoff(d time.Duration) bool {
	t := c.clock.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C():
		return true
	case <-c.ctx.Done():
		return false
	}
}

func (c *Client) subscribeWatches(peer *wire.Peer) {
	c.watchMu.Lock()
	paths := make([]string, 0, len(c.watches))
	for rel, m := range c.watches {
		if len(m) > 0 {
			paths = append(paths, rel)
		}
	}
	c.watchMu.Unlock()

	for _, rel := range paths {
		var resp SubscribeResp
		if err := peer.Call(c.ctx, OpFSSubscribe, SubscribeReq{Path: rel}, &resp); err == nil {
			c.noteHeard(c.clock.WallNow())
		}
	}
}

func (c *Client) notifyWatches() {
	c.watchMu.Lock()
	var fns []func(filestore.Identity)
	for _, m := range c.watches {
		for _, w := range m {
			fns = append(fns, w.fn)
		}
	}
	c.watchMu.Unlock()

	for _, fn := range fns {
		fn := fn
		safego.Go("remote reconnect notify", c.linkPanicked, func() {
			fn(filestore.Identity{})
		})
	}
}

// clientHandler handles incoming requests (ctrl.*) and events (fs.note) from
// the remote server.
type clientHandler struct {
	c *Client
}

func (h clientHandler) Handle(ctx context.Context, req *wire.Request) (any, error) {
	return h.c.handlePeerReq(ctx, req)
}

func (c *Client) handlePeerReq(ctx context.Context, req *wire.Request) (any, error) {
	c.noteHeard(c.clock.WallNow())
	switch req.Op {
	case OpCtrlShow:
		ed := c.editor()
		if ed == nil {
			return nil, wire.Errorf(wire.CodeUnsupported, "no editor registered for %s", req.Op)
		}
		var r wire.ShowRequest
		if err := req.Decode(&r); err != nil {
			return nil, err
		}
		return ed.Show(wire.ShowFrameMax(wire.WithFrameMax(ctx, req.MaxFrame()), r), r) // an answer sized to the link, and to the caller a relay answers (PageText)
	case OpCtrlResolve:
		ed := c.editor()
		if ed == nil {
			return nil, wire.Errorf(wire.CodeUnsupported, "no editor registered for %s", req.Op)
		}
		var r wire.ResolveRequest
		if err := req.Decode(&r); err != nil {
			return nil, err
		}
		return ed.Resolve(ctx, r)
	case OpCtrlComment:
		ed := c.editor()
		if ed == nil {
			return nil, wire.Errorf(wire.CodeUnsupported, "no editor registered for %s", req.Op)
		}
		var r wire.CommentRequest
		if err := req.Decode(&r); err != nil {
			return nil, err
		}
		return ed.Comment(ctx, r)
	case OpLookupUnsaved:
		overlays, omitted, has := c.gatherOverlays(req.MaxFrame(), 0)
		return LookupUnsavedResp{Overlays: overlays, Omitted: omitted, Has: has}, nil
	default:
		return nil, wire.Errorf(wire.CodeUnsupported, "unknown operation %q", req.Op)
	}
}

func (h clientHandler) HandleEvent(_ context.Context, op string, args json.RawMessage) {
	h.c.noteHeard(h.c.clock.WallNow())
	switch op {
	case EvFSNote:
		var ev FSNoteEvent
		if json.Unmarshal(args, &ev) != nil || ev.Path == "" {
			return
		}
		id := ev.Identity.ToIdentity()
		h.c.watchMu.Lock()
		m := h.c.watches[ev.Path]
		fns := make([]func(filestore.Identity), 0, len(m))
		for _, w := range m {
			fns = append(fns, w.fn)
		}
		h.c.watchMu.Unlock()

		for _, fn := range fns {
			fn := fn
			safego.Go("remote fs.note", h.c.linkPanicked, func() {
				fn(id)
			})
		}
	case EvLookupStatus:
		var ev LookupStatusResp
		if json.Unmarshal(args, &ev) != nil {
			return
		}
		h.c.setLookupStatus(ev.Status)
	}
}

// ReadDir lists directory entries under dir (POSIX absolute under Root, or
// workspace-relative; "" or Root lists the workspace root).
func (c *Client) ReadDir(ctx context.Context, dir string) (r0 []DirEntry, err error) {
	defer safego.Catch("remote: Client.ReadDir", c.caught(&err))
	rel, err := c.toRel(dir, true)
	if err != nil {
		return nil, err
	}
	peer, err := c.activePeer(ctx)
	if err != nil {
		return nil, err
	}
	var resp ListResp
	bulkData, err := peer.CallBulkIn(ctx, OpFSList, PathReq{Path: rel}, &resp)
	if err != nil {
		return nil, err
	}
	c.noteHeard(c.clock.WallNow())
	if resp.FSErr != nil {
		return nil, resp.FSErr.ToError()
	}
	if resp.Bulk {
		var entries []DirEntry
		if err := json.Unmarshal(bulkData, &entries); err != nil {
			return nil, wire.Errorf(wire.CodeProtocol, "decode directory listing: %v", err)
		}
		return entries, nil
	}
	return resp.Entries, nil
}

// Paths lists the remote workspace's indexed files (workspace-relative POSIX
// paths, sorted) for quick-open. Fails fast when disconnected.
func (c *Client) Paths(ctx context.Context, fresh bool) (r0 []string, err error) {
	defer safego.Catch("remote: Client.Paths", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return nil, err
	}
	var resp PathsResp
	if err := peer.Call(ctx, OpIndexPaths, PathsReq{Fresh: fresh}, &resp); err != nil {
		return nil, err
	}
	c.noteHeard(c.clock.WallNow())
	if resp.Unchanged {
		return nil, nil
	}
	paths := resp.Paths
	if paths == nil {
		paths = []string{}
	}
	if resp.Short != "" {
		return paths, &ListShortError{Why: resp.Short}
	}
	return paths, nil
}

// Search runs a text search over the remote workspace's index, attaching
// current unsaved overlays. Fails fast when disconnected.
func (c *Client) Search(ctx context.Context, req wire.SearchRequest) (r0 wire.LookupResult, err error) {
	defer safego.Catch("remote: Client.Search", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return wire.LookupResult{}, err
	}
	overlays, omitted, has := c.gatherOverlays(peer.MaxFrame(), marshalledLen(SearchReq{SearchRequest: req, HasOverlays: true}))
	var resp wire.LookupResult
	if err := peer.Call(ctx, OpIndexSearch, SearchReq{
		SearchRequest: req,
		Overlays:      overlays,
		HasOverlays:   has,
		Omitted:       omitted,
	}, &resp); err != nil {
		return wire.LookupResult{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp, nil
}

// Symbols queries Go declarations across the remote workspace's index. Fails
// fast when disconnected.
func (c *Client) Symbols(ctx context.Context, query string, limit int) (r0 SymbolsResp, err error) {
	defer safego.Catch("remote: Client.Symbols", c.caught(&err))
	peer, err := c.activePeer(ctx)
	if err != nil {
		return SymbolsResp{}, err
	}
	var resp SymbolsResp
	if err := peer.Call(ctx, OpIndexSymbols, SymbolsReq{Query: query, Limit: limit}, &resp); err != nil {
		return SymbolsResp{}, err
	}
	c.noteHeard(c.clock.WallNow())
	return resp, nil
}

// toRel converts name into a workspace-relative POSIX path without lexically
// collapsing ".." segments so the remote server's confine can evaluate
// symlinks before ".." according to POSIX semantics.
// If allowRoot is true, the root itself maps to "".
func (c *Client) toRel(name string, allowRoot bool) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", wire.Errorf(wire.CodeOutside, "path contains NUL byte")
	}
	if name == "" {
		if allowRoot {
			return "", nil
		}
		return "", wire.Errorf(wire.CodeOutside, "empty path")
	}
	rel, ok := posixpath.Rel(c.root, name, allowRoot)
	if !ok {
		return "", wire.Errorf(wire.CodeOutside, "%s is outside workspace %s", name, c.root)
	}
	return rel, nil
}
