package wire

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// PeerTimer is a stoppable timer returned by PeerClock.
type PeerTimer interface {
	C() <-chan time.Time
	Stop() bool
}

// PeerClock abstracts time and timers for deterministic tests.
// A nil PeerClock uses the standard time package.
type PeerClock interface {
	Now() time.Time
	NewTimer(d time.Duration) PeerTimer
}

type realClock struct{}

func (realClock) Now() time.Time                     { return time.Now() }
func (realClock) NewTimer(d time.Duration) PeerTimer { return realTimer{time.NewTimer(d)} }

type realTimer struct{ t *time.Timer }

func (r realTimer) C() <-chan time.Time { return r.t.C }
func (r realTimer) Stop() bool          { return r.t.Stop() }

// PeerHandler handles incoming RPCs on a Peer. A nil handler answers every
// incoming request with ErrUnsupported.
type PeerHandler interface {
	Handle(ctx context.Context, req *Request) (any, error)
}

// PeerHandlerFunc adapts a function to PeerHandler.
type PeerHandlerFunc func(ctx context.Context, req *Request) (any, error)

func (f PeerHandlerFunc) Handle(ctx context.Context, req *Request) (any, error) {
	return f(ctx, req)
}

// EventHandler may be implemented by a PeerHandler to receive KindEvent
// notifications sent via Peer.Notify.
type EventHandler interface {
	HandleEvent(ctx context.Context, op string, args json.RawMessage)
}

// PeerOptions configures a Peer. The zero value is usable.
type PeerOptions struct {
	// Peer names this end in the HELLO handshake.
	Peer string
	// MaxFrame bounds a frame in both directions (default MaxFrame).
	// The negotiated frame bound is min(MaxFrame, peer.MaxFrame).
	MaxFrame int
	// MaxInFlight bounds concurrent incoming RPC handlers (default 64).
	MaxInFlight int
	// MaxQueued bounds queued outgoing RPC/EVENT frames (default QueueFrames).
	MaxQueued int
	// BulkChunkSize bounds each outgoing DATA frame payload (default 32 KiB,
	// clamped to the negotiated MaxFrame minus framing overhead).
	BulkChunkSize int
	// MinVersion and MaxVersion set the supported protocol version range.
	// When both are zero, only Version (1) is spoken.
	MinVersion int
	MaxVersion int
	// Workspace is announced in HELLO.
	Workspace Workspace
	// ExpectWorkspace, when non-zero, is verified against the remote peer's
	// HELLO Workspace (checking ID, Worktree, and Base; Machine is
	// informational and never causes a mismatch refusal).
	ExpectWorkspace Workspace
	// PingInterval and PingTimeout enable PING/PONG liveness when both > 0.
	// If an outgoing PING is not answered by a matching PONG within
	// PingTimeout, the Peer closes and fails all in-flight calls/transfers.
	PingInterval time.Duration
	PingTimeout  time.Duration
	// Clock overrides time.Now and time.NewTimer for tests.
	Clock PeerClock
	// OnPanic is the owner's report of a panic on one of the peer's
	// goroutines (a remote link's: that link fails as a lost connection
	// would, R100). nil: safego.Unowned.
	OnPanic func(what string, r any, stack []byte)
}

func (o PeerOptions) maxFrame() int {
	if o.MaxFrame <= 0 {
		return MaxFrame
	}
	return o.MaxFrame
}

func (o PeerOptions) maxInFlight() int {
	if o.MaxInFlight <= 0 {
		return 64
	}
	return o.MaxInFlight
}

func (o PeerOptions) maxQueued() int {
	if o.MaxQueued <= 0 {
		return QueueFrames
	}
	return o.MaxQueued
}

func (o PeerOptions) bulkChunk(negMaxFrame int) int {
	const frameOverhead = 16 // 4-byte len + 1-byte kind + up to 10-byte uvarint id
	capChunk := negMaxFrame - frameOverhead
	if capChunk < 1 {
		capChunk = 1
	}
	sz := o.BulkChunkSize
	if sz <= 0 {
		sz = defaultBulkChunkSize
	}
	if sz > capChunk {
		sz = capChunk
	}
	return sz
}

func (o PeerOptions) clock() PeerClock {
	if o.Clock != nil {
		return o.Clock
	}
	return realClock{}
}

// pingFrame is the JSON body of KindPing.
type pingFrame struct {
	Seq  uint64 `json:"seq"`
	Pong bool   `json:"pong,omitempty"`
}

// Request is an incoming RPC delivered to PeerHandler.Handle.
type Request struct {
	ID   uint64
	Op   string
	Args json.RawMessage

	peer     *Peer
	bulkIn   *bulkRecv
	bulkSent atomic.Bool
}

// MaxFrame returns the negotiated maximum frame size on the Peer that
// delivered this request (or wire.MaxFrame if unavailable).
func (r *Request) MaxFrame() int {
	if r == nil || r.peer == nil {
		return MaxFrame
	}
	return r.peer.MaxFrame()
}

// Decode unmarshals req.Args into v, returning CodeBadRequest on failure.
func (r *Request) Decode(v any) error {
	if len(r.Args) == 0 {
		return nil
	}
	if err := json.Unmarshal(r.Args, v); err != nil {
		return Errorf(CodeBadRequest, "malformed arguments: %v", err)
	}
	return nil
}

// ReadBulk reads and SHA-256 verifies the incoming bulk DATA stream for this
// request (sent by the caller via CallBulkOut).
func (r *Request) ReadBulk(ctx context.Context) ([]byte, error) {
	if r.bulkIn == nil {
		return nil, Errorf(CodeBadRequest, "request %q has no bulk stream", r.Op)
	}
	return r.bulkIn.wait(ctx, r.peer.done)
}

// WriteBulk streams data as bulk DATA frames + SHA-256 KindEnd for this
// request (read by the caller via CallBulkIn). It waits for KindEnd to be
// written so that KindRes is never transmitted ahead of KindEnd.
func (r *Request) WriteBulk(ctx context.Context, data []byte) error {
	return r.peer.sendBulk(ctx, r.ID|bulkRespBit, data, nil, &r.bulkSent)
}

// Peer is a bidirectional RPC + bulk DATA + PING/PONG endpoint over a single
// io.ReadWriteCloser.
type Peer struct {
	report      func(what string, r any, stack []byte) // PeerOptions.OnPanic, or logPanic: a handler's panic (the call's own)
	loopPanic   func(what string, r any, stack []byte) // a panic in one of the peer's own loops: the peer fails with it, then report
	rw          io.ReadWriteCloser
	br          *bufio.Reader
	handler     PeerHandler
	evHandler   EventHandler
	clock       PeerClock
	version     int
	maxFrame    int
	bulkChunk   int
	maxInFlight int
	rpcLimit    int
	remotePeer  string
	remoteWS    Workspace
	pingInt     time.Duration
	pingTimeout time.Duration

	ctx       context.Context
	cancel    context.CancelFunc
	stopAfter func() bool
	done      chan struct{}
	closeOnce sync.Once

	// Writer goroutine state (strict priority: coalescing control > ctrlQ > rpcQ > bulkQ).
	wmu           sync.Mutex
	wclosed       bool
	hasPong       bool
	pongSeq       uint64
	pendingCredit int64
	ctrlQ         []*peerOutFrame
	rpcQ          []*peerOutFrame
	bulkQ         []*peerOutFrame
	wwake         chan struct{}
	rpcSpace      chan struct{}
	bulkSpace     chan struct{}

	// RPC and bulk state.
	mu         sync.Mutex
	err        *Error
	nextID     uint64
	pending    map[uint64]chan answer
	inflight   map[uint64]context.CancelFunc
	reqBulkIn  map[uint64]*bulkRecv // incoming bulk for remote-initiated CallBulkOut
	respBulkIn map[uint64]*bulkRecv // incoming bulk for our CallBulkIn
	activeInID uint64               // currently active incoming bulk frame id (0 if none)

	// Outgoing bulk slot (at most one active outgoing bulk stream at a time)
	// and link-wide credit window.
	outBulkSem chan struct{}
	credMu     sync.Mutex
	outCredit  int64
	credWake   chan struct{}

	// Receiver-side credit tracking (reader goroutine only).
	inCreditAllowed int64
	inWindowTarget  int64
	inRateStart     time.Time
	inRateBytes     int64

	// Ping/pong liveness state.
	pingMu     sync.Mutex
	awaitSeq   uint64
	awaitSent  time.Time
	awaiting   bool
	pongSignal chan uint64
	rttNs      atomic.Int64

	// Serialized event queue (started only when evHandler != nil).
	evCh chan envelope

	// Bounded queue for immediate reader-side rejection answers (ErrBusy,
	// CodeBadRequest) when rpcQ is full, drained by rejectLoop so reader
	// never blocks and answers are never silently dropped.
	rejCh chan rejAnswer

	wg sync.WaitGroup
}

type rejAnswer struct {
	id  uint64
	err error
}

type peerOutFrame struct {
	buf       []byte
	bulkID    uint64
	dataBytes int64
	state     atomic.Int32 // frameQueued, frameTaken, frameWithdrawn
	written   chan struct{}
}

// NewPeer runs the HELLO handshake on rw and starts a bidirectional Peer.
// The Peer owns rw from now on; cancelling ctx or calling Close closes rw,
// fails all pending calls and bulk transfers, and closes Done().
func NewPeer(ctx context.Context, rw io.ReadWriteCloser, h PeerHandler, o PeerOptions) (*Peer, error) {
	br := bufio.NewReaderSize(rw, 64<<10)
	var closeRWOnce sync.Once
	closeRW := func() { closeRWOnce.Do(func() { rw.Close() }) }

	wsToSend := o.Workspace
	if wsToSend.IsZero() && !o.ExpectWorkspace.IsZero() {
		wsToSend = o.ExpectWorkspace
	}
	ho := Options{
		MaxFrame:   o.maxFrame(),
		Peer:       o.Peer,
		Workspace:  wsToSend,
		MinVersion: o.MinVersion,
		MaxVersion: o.MaxVersion,
		OnPanic:    o.OnPanic,
	}
	var checkWS func(h hello) error
	if !o.ExpectWorkspace.IsZero() {
		checkWS = func(remote hello) error {
			if why := o.ExpectWorkspace.mismatch(remote.WS); why != "" {
				return &Error{
					Code: CodeWorkspace,
					Msg:  fmt.Sprintf("wrong workspace: the host (%s) expects %s, the editor (%s) is %s (%s); the attach is refused and nothing was sent", nameOr(o.Peer), o.ExpectWorkspace, nameOr(remote.Peer), remote.WS, why),
				}
			}
			return nil
		}
	}
	hres, err := exchangeHello(ctx, rw, br, closeRW, ho, checkWS)
	if err != nil {
		return nil, err
	}

	pctx, cancel := context.WithCancel(context.Background())
	p := &Peer{
		report:          o.OnPanic,
		rw:              rw,
		br:              br,
		handler:         h,
		clock:           o.clock(),
		version:         hres.version,
		maxFrame:        hres.maxFrame,
		bulkChunk:       o.bulkChunk(hres.maxFrame),
		maxInFlight:     o.maxInFlight(),
		rpcLimit:        o.maxQueued(),
		remotePeer:      hres.peer.Peer,
		remoteWS:        hres.peer.WS,
		pingInt:         o.PingInterval,
		pingTimeout:     o.PingTimeout,
		ctx:             pctx,
		cancel:          cancel,
		done:            make(chan struct{}),
		wwake:           make(chan struct{}, 1),
		rpcSpace:        make(chan struct{}),
		bulkSpace:       make(chan struct{}),
		pending:         make(map[uint64]chan answer),
		inflight:        make(map[uint64]context.CancelFunc),
		reqBulkIn:       make(map[uint64]*bulkRecv),
		respBulkIn:      make(map[uint64]*bulkRecv),
		outBulkSem:      make(chan struct{}, 1),
		outCredit:       InitialCredit,
		credWake:        make(chan struct{}),
		inCreditAllowed: InitialCredit,
		inWindowTarget:  InitialCredit,
		pongSignal:      make(chan uint64, 1),
		rejCh:           make(chan rejAnswer, 64),
	}
	if p.report == nil {
		p.report = logPanic
	}
	// A panic in one of the peer's own loops (reader, writer, rejects,
	// events, ping) ends the peer with that reason first, so every call in
	// flight fails naming it (R100), then the owner is told. A request or
	// event handler's panic stays that call's (answered as an internal
	// error), the peer goes on.
	p.loopPanic = func(what string, r any, stack []byte) {
		p.fail(&Error{Code: CodeInternal, Msg: fmt.Sprintf("the link stopped on an internal error (%v)", r)})
		p.report(what, r, stack)
	}
	if eh, ok := h.(EventHandler); ok {
		p.evHandler = eh
		p.evCh = make(chan envelope, QueueBound)
	}
	p.mu.Lock()
	p.stopAfter = context.AfterFunc(ctx, func() {
		defer safego.Catch("wire: failing a peer at its context's end", p.loopPanic)
		p.fail(asError(ctx.Err()))
	})
	p.mu.Unlock()

	safego.Go("wire peer writer", p.loopPanic, p.writer)
	safego.Go("wire peer reader", p.loopPanic, p.reader)
	safego.Go("wire peer rejects", p.loopPanic, p.rejectLoop)
	if p.evHandler != nil {
		safego.Go("wire peer events", p.loopPanic, p.eventLoop)
	}
	if p.pingInt > 0 && p.pingTimeout > 0 {
		safego.Go("wire peer ping", p.loopPanic, p.pingLoop)
	}
	return p, nil
}

// Version returns the negotiated protocol version.
func (p *Peer) Version() int { return p.version }

// MaxFrame returns the negotiated maximum frame size in bytes.
func (p *Peer) MaxFrame() int { return p.maxFrame }

// RemotePeer returns the remote peer's name from HELLO.
func (p *Peer) RemotePeer() string { return p.remotePeer }

// RemoteWorkspace returns the remote peer's Workspace from HELLO (including Machine).
func (p *Peer) RemoteWorkspace() Workspace { return p.remoteWS }

// RTT returns the last measured PING/PONG round-trip time (0 if not yet measured).
func (p *Peer) RTT() time.Duration { return time.Duration(p.rttNs.Load()) }

// Done is closed once the Peer has closed; Err then reports why.
func (p *Peer) Done() <-chan struct{} { return p.done }

// Err returns the terminal error once the Peer is closed, or nil while open.
func (p *Peer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		return nil
	}
	return p.err
}

// Close closes the Peer, failing all pending calls and bulk transfers.
func (p *Peer) Close() error {
	p.fail(&Error{Code: CodeClosed, Msg: "the peer closed the connection"})
	return nil
}

func (p *Peer) fail(e *Error) {
	if e == nil {
		e = &Error{Code: CodeClosed, Msg: "the peer closed the connection"}
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		stopAfter := p.stopAfter
		p.stopAfter = nil
		p.err = e
		pending := p.pending
		p.pending = make(map[uint64]chan answer)
		inflight := p.inflight
		p.inflight = make(map[uint64]context.CancelFunc)
		reqBulk := p.reqBulkIn
		p.reqBulkIn = make(map[uint64]*bulkRecv)
		respBulk := p.respBulkIn
		p.respBulkIn = make(map[uint64]*bulkRecv)
		close(p.done)
		p.mu.Unlock()
		if stopAfter != nil {
			stopAfter()
		}

		p.wmu.Lock()
		p.wclosed = true
		for _, f := range p.ctrlQ {
			close(f.written)
		}
		for _, f := range p.rpcQ {
			close(f.written)
		}
		for _, f := range p.bulkQ {
			close(f.written)
		}
		p.ctrlQ, p.rpcQ, p.bulkQ = nil, nil, nil
		close(p.rpcSpace)
		close(p.bulkSpace)
		p.wmu.Unlock()

		p.cancel()
		_ = p.rw.Close()

		for _, c := range inflight {
			c()
		}
		for _, ch := range pending {
			ch <- answer{Err: e}
		}
		for _, b := range reqBulk {
			b.abort(e)
		}
		for _, b := range respBulk {
			b.abort(e)
		}
	})
}

// ---------------------------------------------------------------- priority writer

const peerBulkQueueLimit = 4

func (p *Peer) wakeWriter() {
	select {
	case p.wwake <- struct{}{}:
	default:
	}
}

// queuePong coalesces a PONG response without blocking the reader.
func (p *Peer) queuePong(seq uint64) {
	p.wmu.Lock()
	if p.wclosed {
		p.wmu.Unlock()
		return
	}
	p.hasPong = true
	p.pongSeq = seq
	p.wmu.Unlock()
	p.wakeWriter()
}

// queueCredit sums a CREDIT grant without blocking the reader.
func (p *Peer) queueCredit(n int64) {
	if n <= 0 {
		return
	}
	p.wmu.Lock()
	if p.wclosed {
		p.wmu.Unlock()
		return
	}
	p.pendingCredit += n
	p.wmu.Unlock()
	p.wakeWriter()
}

// sendCtrl queues a control frame (PING, CANCEL, GOAWAY) without blocking.
func (p *Peer) sendCtrl(k Kind, id uint64, body []byte) (*peerOutFrame, error) {
	buf, err := encodeFrame(p.maxFrame, k, id, body)
	if err != nil {
		return nil, err
	}
	f := &peerOutFrame{buf: buf, written: make(chan struct{})}
	p.wmu.Lock()
	if p.wclosed {
		p.wmu.Unlock()
		return nil, errLinkClosed
	}
	p.ctrlQ = append(p.ctrlQ, f)
	p.wmu.Unlock()
	p.wakeWriter()
	return f, nil
}

func (p *Peer) sendCtrlJSON(k Kind, id uint64, v any) (*peerOutFrame, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return p.sendCtrl(k, id, body)
}

// sendRPC queues an RPC/EVENT frame (REQ, RES, EVENT), waiting for room under ctx.
func (p *Peer) sendRPC(ctx context.Context, k Kind, id uint64, body []byte) (*peerOutFrame, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	buf, err := encodeFrame(p.maxFrame, k, id, body)
	if err != nil {
		return nil, err
	}
	f := &peerOutFrame{buf: buf, written: make(chan struct{})}
	for {
		p.wmu.Lock()
		if p.wclosed {
			p.wmu.Unlock()
			return nil, errLinkClosed
		}
		if len(p.rpcQ) < p.rpcLimit {
			p.rpcQ = append(p.rpcQ, f)
			p.wmu.Unlock()
			p.wakeWriter()
			return f, nil
		}
		space := p.rpcSpace
		p.wmu.Unlock()
		var cdone <-chan struct{}
		if ctx != nil {
			cdone = ctx.Done()
		}
		select {
		case <-space:
		case <-cdone:
			return nil, ctx.Err()
		case <-p.done:
			return nil, errLinkClosed
		}
	}
}

func (p *Peer) sendRPCJSON(ctx context.Context, k Kind, id uint64, v any) (*peerOutFrame, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return p.sendRPC(ctx, k, id, body)
}

// trySendRPC queues an RPC/EVENT frame without waiting if rpcQ has room.
// Used on the reader goroutine so ReadFrame never blocks on a write.
func (p *Peer) trySendRPC(k Kind, id uint64, body []byte) (*peerOutFrame, bool, error) {
	buf, err := encodeFrame(p.maxFrame, k, id, body)
	if err != nil {
		return nil, false, err
	}
	f := &peerOutFrame{buf: buf, written: make(chan struct{})}
	p.wmu.Lock()
	if p.wclosed {
		p.wmu.Unlock()
		return nil, false, errLinkClosed
	}
	if len(p.rpcQ) >= p.rpcLimit {
		p.wmu.Unlock()
		return nil, false, nil
	}
	p.rpcQ = append(p.rpcQ, f)
	p.wmu.Unlock()
	p.wakeWriter()
	return f, true, nil
}

// sendBulkFrame queues a bulk DATA or END frame in the lowest-priority queue.
// If abortCh receives an early KindRes while waiting for room, it returns that
// answer without losing it.
func (p *Peer) sendBulkFrame(ctx context.Context, k Kind, id uint64, body []byte, abortCh <-chan answer) (*peerOutFrame, *answer, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	buf, err := encodeFrame(p.maxFrame, k, id, body)
	if err != nil {
		return nil, nil, err
	}
	f := &peerOutFrame{buf: buf, bulkID: id, written: make(chan struct{})}
	if k == KindData {
		f.dataBytes = int64(len(body))
	}
	for {
		p.wmu.Lock()
		if p.wclosed {
			p.wmu.Unlock()
			return nil, nil, errLinkClosed
		}
		if len(p.bulkQ) < peerBulkQueueLimit {
			p.bulkQ = append(p.bulkQ, f)
			p.wmu.Unlock()
			p.wakeWriter()
			return f, nil, nil
		}
		space := p.bulkSpace
		p.wmu.Unlock()
		var cdone <-chan struct{}
		if ctx != nil {
			cdone = ctx.Done()
		}
		select {
		case <-space:
		case a := <-abortCh:
			return nil, &a, nil
		case <-cdone:
			return nil, nil, ctx.Err()
		case <-p.done:
			return nil, nil, errLinkClosed
		}
	}
}

func (p *Peer) withdrawRPC(f *peerOutFrame) bool {
	if f == nil || !f.state.CompareAndSwap(frameQueued, frameWithdrawn) {
		return false
	}
	p.wmu.Lock()
	for i, g := range p.rpcQ {
		if g == f {
			p.rpcQ = append(p.rpcQ[:i], p.rpcQ[i+1:]...)
			if !p.wclosed {
				close(p.rpcSpace)
				p.rpcSpace = make(chan struct{})
			}
			break
		}
	}
	p.wmu.Unlock()
	return true
}

// withdrawBulk removes all queued bulk frames for bulkID so a subsequent
// CANCEL never overtakes them on the wire, and refunds outCredit for any
// KindData frames that were withdrawn before being written.
func (p *Peer) withdrawBulk(bulkID uint64) {
	p.wmu.Lock()
	dst := p.bulkQ[:0]
	removed := false
	var refund int64
	for _, f := range p.bulkQ {
		if f.bulkID == bulkID && f.state.CompareAndSwap(frameQueued, frameWithdrawn) {
			refund += f.dataBytes
			close(f.written)
			removed = true
			continue
		}
		dst = append(dst, f)
	}
	clear(p.bulkQ[len(dst):])
	p.bulkQ = dst
	if removed && !p.wclosed {
		close(p.bulkSpace)
		p.bulkSpace = make(chan struct{})
	}
	p.wmu.Unlock()
	if refund > 0 {
		p.refundCredit(refund)
	}
}

func (p *Peer) writer() {
	defer p.fail(&Error{Code: CodeClosed, Msg: "peer write failed"})
	for {
		buf, f := p.nextWrite()
		if buf == nil {
			return
		}
		_, err := p.rw.Write(buf)
		if f != nil {
			close(f.written)
		}
		if err != nil {
			p.fail(linkError(err))
			return
		}
	}
}

// nextWrite dequeues the highest-priority outgoing frame.
// Priority: coalescing PONG / CREDIT > ctrlQ > rpcQ > bulkQ.
func (p *Peer) nextWrite() ([]byte, *peerOutFrame) {
	for {
		p.wmu.Lock()
		for !p.wclosed && !p.hasPong && p.pendingCredit == 0 && len(p.ctrlQ) == 0 && len(p.rpcQ) == 0 && len(p.bulkQ) == 0 {
			p.wmu.Unlock()
			select {
			case <-p.wwake:
			case <-p.done:
				return nil, nil
			}
			p.wmu.Lock()
		}
		if p.wclosed {
			p.wmu.Unlock()
			return nil, nil
		}
		if p.hasPong {
			seq := p.pongSeq
			p.hasPong = false
			p.wmu.Unlock()
			body, _ := json.Marshal(pingFrame{Seq: seq, Pong: true})
			buf, err := encodeFrame(p.maxFrame, KindPing, 0, body)
			if err != nil {
				continue
			}
			return buf, nil
		}
		if p.pendingCredit > 0 {
			n := p.pendingCredit
			p.pendingCredit = 0
			p.wmu.Unlock()
			body, _ := json.Marshal(creditFrame{Bytes: n})
			buf, err := encodeFrame(p.maxFrame, KindCredit, 0, body)
			if err != nil {
				continue
			}
			return buf, nil
		}
		if len(p.ctrlQ) > 0 {
			f := p.ctrlQ[0]
			p.ctrlQ[0] = nil
			p.ctrlQ = p.ctrlQ[1:]
			p.wmu.Unlock()
			if !f.state.CompareAndSwap(frameQueued, frameTaken) {
				continue
			}
			return f.buf, f
		}
		if len(p.rpcQ) > 0 {
			f := p.rpcQ[0]
			p.rpcQ[0] = nil
			p.rpcQ = p.rpcQ[1:]
			close(p.rpcSpace)
			p.rpcSpace = make(chan struct{})
			p.wmu.Unlock()
			if !f.state.CompareAndSwap(frameQueued, frameTaken) {
				continue
			}
			return f.buf, f
		}
		if len(p.bulkQ) > 0 {
			f := p.bulkQ[0]
			p.bulkQ[0] = nil
			p.bulkQ = p.bulkQ[1:]
			close(p.bulkSpace)
			p.bulkSpace = make(chan struct{})
			p.wmu.Unlock()
			if !f.state.CompareAndSwap(frameQueued, frameTaken) {
				continue
			}
			return f.buf, f
		}
		p.wmu.Unlock()
	}
}

func (p *Peer) goaway(e *Error) {
	f, err := p.sendCtrlJSON(KindGoaway, 0, e)
	if err == nil {
		t := p.clock.NewTimer(goawayWait)
		select {
		case <-f.written:
		case <-p.done:
		case <-t.C():
		}
		t.Stop()
	}
	p.fail(e)
}

// ---------------------------------------------------------------- ping / pong

func (p *Peer) pingLoop() {
	var seq uint64
	for {
		it := p.clock.NewTimer(p.pingInt)
		select {
		case <-it.C():
		case <-p.done:
			it.Stop()
			return
		}
		seq++
		sent := p.clock.Now()
		p.pingMu.Lock()
		p.awaitSeq = seq
		p.awaitSent = sent
		p.awaiting = true
		p.pingMu.Unlock()

		// Drain any stale pong notification before sending.
		select {
		case <-p.pongSignal:
		default:
		}
		if _, err := p.sendCtrlJSON(KindPing, 0, pingFrame{Seq: seq}); err != nil {
			p.fail(asError(err))
			return
		}

		tt := p.clock.NewTimer(p.pingTimeout)
	waitPong:
		for {
			select {
			case got := <-p.pongSignal:
				if got == seq {
					tt.Stop()
					break waitPong
				}
			case <-tt.C():
				p.fail(&Error{Code: CodeClosed, Msg: "peer timed out waiting for PONG"})
				return
			case <-p.done:
				tt.Stop()
				return
			}
		}
	}
}

func (p *Peer) handlePing(body []byte) {
	var pf pingFrame
	if json.Unmarshal(body, &pf) != nil {
		return
	}
	if !pf.Pong {
		p.queuePong(pf.Seq)
		return
	}
	p.pingMu.Lock()
	matched := p.awaiting && pf.Seq == p.awaitSeq
	sent := p.awaitSent
	if matched {
		p.awaiting = false
	}
	p.pingMu.Unlock()
	if !matched {
		return
	}
	sample := p.clock.Now().Sub(sent)
	if sample < 0 {
		sample = 0
	}
	prev := p.rttNs.Load()
	if prev == 0 {
		p.rttNs.Store(int64(sample))
	} else {
		p.rttNs.Store((prev*7 + int64(sample)) / 8)
	}
	select {
	case p.pongSignal <- pf.Seq:
	default:
	}
}

// ---------------------------------------------------------------- reader

func (p *Peer) reader() {
	for {
		k, id, body, err := ReadFrame(p.br, p.maxFrame)
		if err != nil {
			e := linkError(err)
			if e.Code == CodeProtocol {
				p.goaway(e)
				return
			}
			p.fail(e)
			return
		}
		switch k {
		case KindPing:
			p.handlePing(body)
		case KindCredit:
			if err := p.handleCredit(body); err != nil {
				p.goaway(asError(err))
				return
			}
		case KindData:
			if err := p.handleData(id, body); err != nil {
				p.goaway(asError(err))
				return
			}
		case KindEnd:
			if err := p.handleEnd(id, body); err != nil {
				p.goaway(asError(err))
				return
			}
		case KindReq:
			p.handleReq(id, body)
		case KindRes:
			p.handleRes(id, body)
		case KindCancel:
			p.handleCancel(id)
		case KindEvent:
			p.handleEvent(body)
		case KindGoaway:
			var e Error
			if json.Unmarshal(body, &e) != nil || e.Code == "" {
				e = Error{Code: CodeClosed, Msg: "the remote peer closed the connection"}
			}
			p.fail(&e)
			return
		default:
			e := &Error{Code: CodeProtocol, Msg: fmt.Sprintf("unexpected frame kind %d", k)}
			p.goaway(e)
			return
		}
	}
}

func (p *Peer) handleRes(id uint64, body []byte) {
	var a answer
	if json.Unmarshal(body, &a) != nil || (a.Err == nil && a.OK == nil) {
		a = answer{Err: &Error{Code: CodeProtocol, Msg: "malformed answer from peer"}}
	}
	p.mu.Lock()
	ch := p.pending[id]
	delete(p.pending, id)
	if !a.Bulk {
		if b := p.respBulkIn[id]; b != nil && !b.hasStarted() {
			delete(p.respBulkIn, id)
		}
	}
	p.mu.Unlock()
	if ch != nil {
		ch <- a
	}
}

func (p *Peer) handleCancel(id uint64) {
	if id&bulkRespBit != 0 {
		reqID := id &^ bulkRespBit
		p.mu.Lock()
		b := p.respBulkIn[reqID]
		delete(p.respBulkIn, reqID)
		if p.activeInID == id {
			p.activeInID = 0
		}
		p.mu.Unlock()
		if b != nil {
			b.abort(&Error{Code: CodeClosed, Msg: "bulk transfer cancelled by peer"})
		}
		p.replenishCreditToTarget()
		return
	}
	p.mu.Lock()
	if c := p.inflight[id]; c != nil {
		c()
	}
	b := p.reqBulkIn[id]
	delete(p.reqBulkIn, id)
	if p.activeInID == id {
		p.activeInID = 0
	}
	p.mu.Unlock()
	if b != nil {
		b.abort(&Error{Code: CodeClosed, Msg: "request cancelled by peer"})
	}
	p.replenishCreditToTarget()
}

func (p *Peer) handleEvent(body []byte) {
	if p.evHandler == nil {
		return
	}
	var env envelope
	if json.Unmarshal(body, &env) != nil || env.Op == "" {
		return
	}
	// Non-blocking enqueue onto the per-peer serialized event queue so the
	// reader goroutine never blocks and goroutines stay bounded.
	select {
	case p.evCh <- env:
	default:
	}
}

func (p *Peer) eventLoop() {
	for {
		select {
		case <-p.done:
			return
		default:
		}
		select {
		case <-p.done:
			return
		case env := <-p.evCh:
			select {
			case <-p.done:
				return
			default:
			}
			safego.Run("wire peer event "+env.Op, p.report, func() {
				p.evHandler.HandleEvent(p.ctx, env.Op, env.Args)
			})
		}
	}
}

func (p *Peer) rejectLoop() {
	for {
		select {
		case <-p.done:
			return
		default:
		}
		select {
		case <-p.done:
			return
		case r := <-p.rejCh:
			p.answer(r.id, nil, false, r.err)
		}
	}
}

// answerReject sends an immediate error response from the reader goroutine
// without ever blocking ReadFrame. If rpcQ is full, it offloads to rejectLoop;
// if rejectLoop's bounded queue is also full, it fails the peer rather than
// silently dropping KindRes and hanging the caller.
func (p *Peer) answerReject(id uint64, err error) {
	body, merr := json.Marshal(answer{Err: asError(err)})
	if merr != nil {
		return
	}
	if _, ok, serr := p.trySendRPC(KindRes, id, body); ok || serr != nil {
		return
	}
	select {
	case p.rejCh <- rejAnswer{id: id, err: err}:
	default:
		p.fail(&Error{Code: CodeBusy, Msg: "peer is not draining rejection responses"})
	}
}

func (p *Peer) answer(id uint64, v any, bulkSent bool, err error) {
	var a answer
	a.Bulk = bulkSent
	if err != nil {
		a.Err = asError(err)
	} else {
		ok, merr := json.Marshal(v)
		if merr != nil {
			a.Err = &Error{Code: CodeInternal, Msg: merr.Error()}
		} else {
			a.OK = ok
		}
	}
	if _, werr := p.sendRPCJSON(p.ctx, KindRes, id, a); werr != nil && errors.Is(werr, ErrTooLarge) {
		_, _ = p.sendRPCJSON(p.ctx, KindRes, id, answer{Err: &Error{Code: CodeInternal, Msg: "the answer is larger than a frame"}})
	}
}

// installDiscardReqBulk installs a discard bulkRecv for a rejected BulkIn
// request so pipelined KindData/KindEnd/KindCancel frames drain cleanly.
func (p *Peer) installDiscardReqBulk(id uint64) {
	p.mu.Lock()
	if _, exists := p.reqBulkIn[id]; !exists {
		b := newBulkRecv()
		b.setDiscard()
		p.reqBulkIn[id] = b
	}
	p.mu.Unlock()
}

func (p *Peer) handleReq(id uint64, body []byte) {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil || env.Op == "" {
		if env.BulkIn {
			p.installDiscardReqBulk(id)
		}
		p.answerReject(id, Errorf(CodeBadRequest, "malformed request"))
		return
	}
	p.mu.Lock()
	if _, dup := p.inflight[id]; dup || len(p.inflight) >= p.maxInFlight {
		if env.BulkIn {
			if _, exists := p.reqBulkIn[id]; !exists {
				b := newBulkRecv()
				b.setDiscard()
				p.reqBulkIn[id] = b
			}
		}
		p.mu.Unlock()
		p.answerReject(id, Errorf(CodeBusy, "too many requests at once on this connection"))
		return
	}
	rctx, cancel := context.WithCancel(p.ctx)
	p.inflight[id] = cancel
	var b *bulkRecv
	if env.BulkIn {
		b = newBulkRecv()
		p.reqBulkIn[id] = b
	}
	p.mu.Unlock()

	req := &Request{
		ID:     id,
		Op:     env.Op,
		Args:   env.Args,
		peer:   p,
		bulkIn: b,
	}
	p.wg.Add(1)
	safego.Go("wire peer request "+env.Op, func(what string, r any, stack []byte) {
		p.report(what, r, stack)
		p.finishReqBulk(id, b)
		p.answer(id, nil, req.bulkSent.Load(), Errorf(CodeInternal, "internal error in handler (%s)", env.Op))
	}, func() {
		defer func() {
			p.mu.Lock()
			delete(p.inflight, id)
			p.mu.Unlock()
			cancel()
			p.wg.Done()
		}()
		if p.handler == nil {
			p.finishReqBulk(id, b)
			p.answer(id, nil, false, Errorf(CodeUnsupported, "unknown operation %q", env.Op))
			return
		}
		res, err := p.handler.Handle(rctx, req)
		p.finishReqBulk(id, b)
		p.answer(id, res, req.bulkSent.Load(), err)
	})
}

func (p *Peer) finishReqBulk(id uint64, b *bulkRecv) {
	if b == nil {
		return
	}
	p.mu.Lock()
	if p.reqBulkIn[id] == b {
		if b.isDone() {
			delete(p.reqBulkIn, id)
		} else {
			// Handler returned before bulk finished; discard any remaining
			// DATA frames cleanly until KindEnd or KindCancel arrives.
			b.setDiscard()
		}
	}
	p.mu.Unlock()
}

// ---------------------------------------------------------------- outgoing calls

// Notify sends a one-way KindEvent notification (op + JSON args) to the peer.
func (p *Peer) Notify(ctx context.Context, op string, args any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var raw json.RawMessage
	if args != nil {
		var err error
		raw, err = json.Marshal(args)
		if err != nil {
			return err
		}
	}
	body, err := json.Marshal(envelope{Op: op, Args: raw})
	if err != nil {
		return err
	}
	_, err = p.sendRPC(ctx, KindEvent, 0, body)
	return p.mapSendErr(ctx, err)
}

// Call invokes op on the remote peer and unmarshals the OK result into result
// (if result != nil).
func (p *Peer) Call(ctx context.Context, op string, args, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := marshalEnvelope(op, args, false, false)
	if err != nil {
		return err
	}
	id, ch, err := p.registerCall(nil)
	if err != nil {
		return err
	}
	f, err := p.sendRPC(ctx, KindReq, id, body)
	if err != nil {
		p.unregisterCall(id)
		return p.mapSendErr(ctx, err)
	}
	return p.waitAnswer(ctx, id, f, ch, result)
}

// CallBulkOut invokes op on the remote peer, streaming data via bulk DATA +
// SHA-256 KindEnd, and unmarshals the OK result into result.
// At most one outgoing bulk transfer runs at a time; additional calls wait
// respecting ctx.
func (p *Peer) CallBulkOut(ctx context.Context, op string, args any, data []byte, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := marshalEnvelope(op, args, true, false)
	if err != nil {
		return err
	}
	// Acquire the outgoing bulk slot before sending REQ so no two outgoing
	// bulk streams interleave on the wire.
	if err := p.acquireOutBulk(ctx); err != nil {
		return err
	}
	defer p.releaseOutBulk()

	id, ch, err := p.registerCall(nil)
	if err != nil {
		return err
	}
	f, err := p.sendRPC(ctx, KindReq, id, body)
	if err != nil {
		p.unregisterCall(id)
		return p.mapSendErr(ctx, err)
	}
	early, err := p.streamBulkLocked(ctx, id, data, ch)
	if early != nil {
		p.unregisterCall(id)
		return decodeAnswer(*early, result)
	}
	if err != nil {
		p.unregisterCall(id)
		if !p.withdrawRPC(f) {
			p.withdrawBulk(id)
			_, _ = p.sendCtrl(KindCancel, id, nil)
		}
		return p.mapSendErr(ctx, err)
	}
	return p.waitAnswer(ctx, id, f, ch, result)
}

// CallBulkIn invokes op on the remote peer, receives and SHA-256 verifies the
// bulk DATA stream returned by the peer's Request.WriteBulk, and unmarshals
// the OK result into result.
func (p *Peer) CallBulkIn(ctx context.Context, op string, args, result any) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, err := marshalEnvelope(op, args, false, true)
	if err != nil {
		return nil, err
	}
	br := newBulkRecv()
	id, ch, err := p.registerCall(br)
	if err != nil {
		return nil, err
	}
	f, err := p.sendRPC(ctx, KindReq, id, body)
	if err != nil {
		p.unregisterCall(id)
		p.removeRespBulk(id, br)
		return nil, p.mapSendErr(ctx, err)
	}
	select {
	case a := <-ch:
		if a.Err != nil {
			if a.Bulk || br.hasStarted() {
				p.discardOrRemoveRespBulk(id, br)
			} else {
				p.removeRespBulk(id, br)
			}
			return nil, a.Err
		}
		var data []byte
		if a.Bulk || br.hasStarted() {
			data, err = br.wait(ctx, p.done)
			if err != nil {
				p.discardOrRemoveRespBulk(id, br)
				if ctx.Err() != nil {
					_, _ = p.sendCtrl(KindCancel, id, nil)
				}
				return nil, p.mapSendErr(ctx, err)
			}
			p.removeRespBulk(id, br)
		} else {
			p.removeRespBulk(id, br)
		}
		if result != nil && len(a.OK) > 0 {
			if err := json.Unmarshal(a.OK, result); err != nil {
				return nil, &Error{Code: CodeProtocol, Msg: "malformed answer from peer: " + err.Error()}
			}
		}
		return data, nil
	case <-ctx.Done():
		p.unregisterCall(id)
		if p.withdrawRPC(f) {
			p.removeRespBulk(id, br)
		} else {
			p.discardOrRemoveRespBulk(id, br)
			_, _ = p.sendCtrl(KindCancel, id, nil)
		}
		return nil, ctx.Err()
	}
}

func marshalEnvelope(op string, args any, bulkIn, bulkOut bool) ([]byte, error) {
	var raw json.RawMessage
	if args != nil {
		var err error
		raw, err = json.Marshal(args)
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(envelope{Op: op, Args: raw, BulkIn: bulkIn, BulkOut: bulkOut})
}

func (p *Peer) registerCall(respBulk *bulkRecv) (uint64, chan answer, error) {
	ch := make(chan answer, 1)
	p.mu.Lock()
	if p.err != nil {
		err := p.err
		p.mu.Unlock()
		return 0, nil, err
	}
	p.nextID++
	id := p.nextID
	p.pending[id] = ch
	if respBulk != nil {
		p.respBulkIn[id] = respBulk
	}
	p.mu.Unlock()
	return id, ch, nil
}

func (p *Peer) unregisterCall(id uint64) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

func (p *Peer) removeRespBulk(id uint64, b *bulkRecv) {
	p.mu.Lock()
	if p.respBulkIn[id] == b {
		delete(p.respBulkIn, id)
	}
	p.mu.Unlock()
}

func (p *Peer) discardOrRemoveRespBulk(id uint64, b *bulkRecv) {
	p.mu.Lock()
	if p.respBulkIn[id] == b {
		if b.isDone() {
			delete(p.respBulkIn, id)
		} else {
			b.setDiscard()
		}
	}
	p.mu.Unlock()
}

func decodeAnswer(a answer, result any) error {
	if a.Err != nil {
		return a.Err
	}
	if result != nil && len(a.OK) > 0 {
		if err := json.Unmarshal(a.OK, result); err != nil {
			return &Error{Code: CodeProtocol, Msg: "malformed answer from peer: " + err.Error()}
		}
	}
	return nil
}

func (p *Peer) waitAnswer(ctx context.Context, id uint64, f *peerOutFrame, ch chan answer, result any) error {
	select {
	case a := <-ch:
		return decodeAnswer(a, result)
	case <-ctx.Done():
		p.unregisterCall(id)
		if !p.withdrawRPC(f) {
			_, _ = p.sendCtrl(KindCancel, id, nil)
		}
		return ctx.Err()
	}
}

func (p *Peer) mapSendErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, ErrTooLarge):
		return &Error{Code: CodeBadRequest, Msg: err.Error()}
	case ctx != nil && ctx.Err() != nil:
		return ctx.Err()
	case err == error(errLinkClosed) && p.Err() != nil:
		return p.Err()
	}
	return err
}
