package wire

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Options tune one end of a stream. The zero value is usable.
type Options struct {
	// MaxFrame bounds a frame in both directions (default MaxFrame).
	MaxFrame int
	// Peer names this end in the handshake ("dt open", "miniharness"):
	// the other end may show it.
	Peer string
	// MaxInFlight bounds the requests a server runs at once for one stream
	// (default 64); more are answered ErrBusy.
	MaxInFlight int
	// MaxQueued bounds the frames waiting to be written on this end
	// (default QueueFrames). A call that finds the queue full fails with
	// ErrBusy at once; nothing waits for a stream that stopped draining.
	MaxQueued int
	// Workspace is what this end is about (the editor), or what it expects
	// to reach (a host; on a reattach, the Workspace() of the client it
	// had). The handshake refuses a stream whose ends disagree. An editor
	// that leaves it zero states its Editor's Workspace() if it has one.
	Workspace Workspace
	// MinVersion and MaxVersion set the supported protocol version range.
	// When both are zero, only Version (1) is spoken.
	MinVersion int
	MaxVersion int
	// OnPanic is the owner's report of a panic on a goroutine this end
	// starts for the stream (R100: an embedded editor serving dt passes
	// its own, so its host is told). nil: safego.Unowned.
	OnPanic func(what string, r any, stack []byte)
	// OnHostPanic is told of a panic in the transport the other side gave
	// (its Listener's Close, its stream's Close or Write during the
	// handshake): the host's code. nil: OnPanic's.
	OnHostPanic func(what string, r any, stack []byte)

	version int // tests: speak another version
}

// hostReport is o's report of a panic in the host's transport.
func (o Options) hostReport() func(what string, r any, stack []byte) {
	if o.OnHostPanic != nil {
		return o.OnHostPanic
	}
	return o.report()
}

// report is o's report of a panic: OnPanic, or the process's.
func (o Options) report() func(what string, r any, stack []byte) {
	if o.OnPanic != nil {
		return o.OnPanic
	}
	return logPanic
}

// QueueFrames is the default bound on the frames one end has waiting to be
// written.
const QueueFrames = 256

// MinMaxFrame is the minimum max_frame accepted in HELLO negotiation:
// large enough for HELLO, PING/PONG, KindEnd, and error responses.
const MinMaxFrame = 1024

func (o Options) max() int {
	if o.MaxFrame <= 0 {
		return MaxFrame
	}
	return o.MaxFrame
}

func (o Options) ver() int {
	if o.version != 0 {
		return o.version
	}
	return Version
}

func (o Options) verRange() (int, int) {
	if o.MinVersion > 0 || o.MaxVersion > 0 {
		lo, hi := o.MinVersion, o.MaxVersion
		if lo <= 0 {
			lo = o.ver()
		}
		if hi <= 0 {
			hi = lo
		}
		return lo, hi
	}
	v := o.ver()
	return v, v
}

func (o Options) queued() int {
	if o.MaxQueued <= 0 {
		return QueueFrames
	}
	return o.MaxQueued
}

type hello struct {
	V        int       `json:"v"`
	Min      int       `json:"min,omitempty"`
	Max      int       `json:"max,omitempty"`
	MaxFrame int       `json:"max_frame,omitempty"`
	Peer     string    `json:"peer,omitempty"`
	WS       Workspace `json:"ws,omitzero"`
}

func (h hello) validate() error {
	if h.MaxFrame < 0 || (h.MaxFrame > 0 && h.MaxFrame < MinMaxFrame) {
		return Errorf(CodeProtocol, "invalid max_frame %d in HELLO (minimum is %d)", h.MaxFrame, MinMaxFrame)
	}
	if h.Min < 0 || h.Max < 0 {
		return Errorf(CodeProtocol, "invalid negative version range in HELLO")
	}
	if (h.Min == 0) != (h.Max == 0) {
		return Errorf(CodeProtocol, "incomplete version range (%d..%d) in HELLO", h.Min, h.Max)
	}
	if h.Min > 0 && h.Min > h.Max {
		return Errorf(CodeProtocol, "inverted version range (%d..%d) in HELLO", h.Min, h.Max)
	}
	if h.Min == 0 && h.Max == 0 && h.V <= 0 {
		return Errorf(CodeProtocol, "invalid version %d in HELLO", h.V)
	}
	return nil
}

func (h hello) verRange() (int, int) {
	if h.Min == 0 && h.Max == 0 {
		return h.V, h.V
	}
	return h.Min, h.Max
}

func fmtVerRange(lo, hi int) string {
	if lo == hi {
		return fmt.Sprintf("%d", lo)
	}
	return fmt.Sprintf("%d..%d", lo, hi)
}

func negotiateVersion(myPeer string, myMin, myMax int, other hello) (int, error) {
	pMin, pMax := other.verRange()
	if myMin <= 0 || myMax < myMin || pMin <= 0 || pMax < pMin {
		return 0, &Error{
			Code: CodeVersion,
			Msg:  fmt.Sprintf("protocol version mismatch: this end (%s) speaks %s, the other (%s) speaks %s; use one build of kgz for both", nameOr(myPeer), fmtVerRange(myMin, myMax), nameOr(other.Peer), fmtVerRange(pMin, pMax)),
		}
	}
	lo := max(myMin, pMin)
	hi := min(myMax, pMax)
	if lo > hi {
		return 0, &Error{
			Code: CodeVersion,
			Msg:  fmt.Sprintf("protocol version mismatch: this end (%s) speaks %s, the other (%s) speaks %s; use one build of kgz for both", nameOr(myPeer), fmtVerRange(myMin, myMax), nameOr(other.Peer), fmtVerRange(pMin, pMax)),
		}
	}
	return hi, nil
}

func negotiateMaxFrame(myMax, peerMax int) int {
	if peerMax > 0 && peerMax < myMax {
		return peerMax
	}
	return myMax
}

type envelope struct {
	Op      string          `json:"op"`
	Args    json.RawMessage `json:"args,omitempty"`
	BulkIn  bool            `json:"bulk_in,omitempty"`
	BulkOut bool            `json:"bulk_out,omitempty"`
}

type answer struct {
	OK   json.RawMessage `json:"ok,omitempty"`
	Err  *Error          `json:"err,omitempty"`
	Bulk bool            `json:"bulk,omitempty"`
}

// link is what both ends share: the stream, its reader, and the one place
// every outgoing frame goes through: a bounded queue drained by one writer
// goroutine. Nobody else writes to the stream after the handshake, so no
// caller ever waits on a write the other end is not reading.
type link struct {
	rw    io.ReadWriteCloser
	br    *bufio.Reader
	max   int
	limit int

	mu    sync.Mutex
	q     []*outFrame
	wake  chan struct{} // the writer: a frame was queued
	space chan struct{} // closed (and replaced) when a frame leaves the queue

	done      chan struct{} // closed when the stream is closed
	closeOnce sync.Once

	report func(what string, r any, stack []byte) // Options.report
}

// outFrame is one encoded frame on its way out.
type outFrame struct {
	buf     []byte
	state   atomic.Int32  // frameQueued, frameTaken, frameWithdrawn
	written chan struct{} // closed once written, or dropped with the stream
}

const (
	frameQueued int32 = iota
	frameTaken
	frameWithdrawn
)

// sendMode is how a frame enters the queue.
type sendMode int

const (
	// noWait: a full queue is an error (ErrBusy). Calls a host makes.
	noWait sendMode = iota
	// wait: wait for room until ctx ends or the stream closes. Goroutines
	// of our own (answers, event writers) whose waiting blocks nobody.
	wait
	// force: past the bound. Small frames whose number is bounded by
	// others already queued (CANCEL, GOAWAY).
	force
)

func newLink(rw io.ReadWriteCloser, o Options) *link {
	return &link{
		rw: rw, br: bufio.NewReaderSize(rw, 64<<10), max: o.max(), limit: o.queued(),
		wake: make(chan struct{}, 1), space: make(chan struct{}), done: make(chan struct{}),
		report: o.report(),
	}
}

// errLinkClosed is what send says once the stream is closed.
var errLinkClosed = &Error{Code: CodeClosed, Msg: "the connection is closed"}

// send queues one frame. It refuses a frame over the bound (ErrTooLarge),
// a ctx that has already ended (nothing is queued), and a closed stream.
func (l *link) send(ctx context.Context, k Kind, id uint64, body []byte, mode sendMode) (*outFrame, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	buf, err := encodeFrame(l.max, k, id, body)
	if err != nil {
		return nil, err
	}
	f := &outFrame{buf: buf, written: make(chan struct{})}
	for {
		l.mu.Lock()
		select {
		case <-l.done:
			l.mu.Unlock()
			return nil, errLinkClosed
		default:
		}
		if mode == force || len(l.q) < l.limit {
			l.q = append(l.q, f)
			l.mu.Unlock()
			select {
			case l.wake <- struct{}{}:
			default:
			}
			return f, nil
		}
		if mode == noWait {
			n := len(l.q)
			l.mu.Unlock()
			return nil, &Error{Code: CodeBusy, Msg: fmt.Sprintf("the connection is not draining: %d frames wait to be written (has the other end stopped reading?)", n)}
		}
		space := l.space
		l.mu.Unlock()
		var cdone <-chan struct{}
		if ctx != nil {
			cdone = ctx.Done()
		}
		select {
		case <-space:
		case <-cdone:
			return nil, ctx.Err()
		case <-l.done:
			return nil, errLinkClosed
		}
	}
}

// sendJSON is send with v encoded as JSON.
func (l *link) sendJSON(ctx context.Context, k Kind, id uint64, v any, mode sendMode) (*outFrame, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return l.send(ctx, k, id, body, mode)
}

// withdraw takes f back if the writer has not taken it: then no byte of it
// is ever written. It reports whether it did.
func (l *link) withdraw(f *outFrame) bool {
	if f == nil || !f.state.CompareAndSwap(frameQueued, frameWithdrawn) {
		return false
	}
	l.mu.Lock()
	for i, g := range l.q {
		if g == f {
			l.q = append(l.q[:i], l.q[i+1:]...)
			l.freed()
			break
		}
	}
	l.mu.Unlock()
	return true
}

// freed wakes those waiting for room. l.mu is held.
func (l *link) freed() {
	close(l.space)
	l.space = make(chan struct{})
}

// start runs the writer: frames leave in the order they were queued.
func (l *link) start() {
	safego.Go("wire writer", l.report, func() {
		defer l.close()
		for {
			l.mu.Lock()
			for len(l.q) == 0 {
				l.mu.Unlock()
				select {
				case <-l.wake:
				case <-l.done:
					return
				}
				l.mu.Lock()
			}
			f := l.q[0]
			l.q[0] = nil
			l.q = l.q[1:]
			l.freed()
			l.mu.Unlock()
			if !f.state.CompareAndSwap(frameQueued, frameTaken) {
				continue
			}
			_, err := l.rw.Write(f.buf)
			close(f.written)
			if err != nil {
				return
			}
		}
	})
}

func (l *link) close() {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		close(l.done)
		l.q = nil
		l.mu.Unlock()
		l.rw.Close()
	})
}

// goawayWait bounds how long a GOAWAY waits to be written before the stream
// is closed without it.
const goawayWait = time.Second

// goaway tells the peer why the stream ends, then closes it.
func (l *link) goaway(e *Error) {
	f, err := l.sendJSON(nil, KindGoaway, 0, e, force)
	if err == nil {
		select {
		case <-f.written:
		case <-l.done:
		case <-time.After(goawayWait):
		}
	}
	l.close()
}

// handshakeResult is the negotiated outcome of a HELLO exchange.
type handshakeResult struct {
	peer     hello
	version  int
	maxFrame int
}

// exchangeHello writes Magic and HELLO, reads the peer's, negotiates version
// and MaxFrame, and optionally checks workspace matching.
// If checkWS is non-nil, it is called with the peer's HELLO to validate workspace.
func exchangeHello(ctx context.Context, rw io.ReadWriteCloser, br *bufio.Reader, closeFn func(), o Options, checkWS func(h hello) error) (res handshakeResult, err error) {
	stop := context.AfterFunc(ctx, func() {
		defer safego.Catch("wire: closing a stream at the handshake's end", o.hostReport()) // the host's stream
		closeFn()
	})
	defer func() {
		if !stop() && err == nil {
			err = ctx.Err()
		}
	}()
	myMin, myMax := o.verRange()
	myMaxFrame := o.max()
	out := hello{
		V:        myMin,
		MaxFrame: myMaxFrame,
		Peer:     o.Peer,
		WS:       o.Workspace,
	}
	if myMin != myMax || o.MinVersion > 0 || o.MaxVersion > 0 {
		out.Min = myMin
		out.Max = myMax
	}
	werr := make(chan error, 1)
	// A pipe's write waits for the peer's read; the writer is not running
	// yet. The stream may be the host's: a panic in its Write is this
	// write's error (R100).
	safego.Go("wire: the handshake's write", func(what string, r any, stack []byte) {
		o.hostReport()(what, r, stack)
		werr <- fmt.Errorf("wire: %s: the stream panicked: %v", what, r)
	}, func() {
		body, _ := json.Marshal(out)
		if _, err := io.WriteString(rw, Magic); err != nil {
			werr <- err
			return
		}
		werr <- WriteFrame(rw, myMaxFrame, KindHello, 0, body)
	})
	if rerr := readMagic(br); rerr != nil {
		closeFn()
		<-werr
		if ctx.Err() != nil {
			return handshakeResult{}, ctx.Err()
		}
		return handshakeResult{}, rerr
	}
	k, _, body, rerr := ReadFrame(br, myMaxFrame)
	err = rerr
	if err == nil && k == KindGoaway {
		var e Error
		if json.Unmarshal(body, &e) == nil && e.Code != "" {
			err = &e
		} else {
			err = Errorf(CodeProtocol, "the other end closed during the handshake")
		}
	} else if err == nil && k != KindHello {
		err = Errorf(CodeProtocol, "expected a HELLO frame, got kind %d", k)
	}
	var h hello
	if err == nil && json.Unmarshal(body, &h) != nil {
		err = Errorf(CodeProtocol, "malformed HELLO")
	}
	if err == nil {
		err = h.validate()
	}
	// Both ends see both HELLOs and refuse on their own side, each with a
	// message naming both; no GOAWAY, since neither would read it. Our
	// HELLO is written first so the other end can say the same.
	var ver int
	if err == nil {
		ver, err = negotiateVersion(o.Peer, myMin, myMax, h)
	}
	if err == nil && checkWS != nil {
		err = checkWS(h)
	}
	if we := <-werr; err == nil && we != nil {
		err = we
	}
	if err != nil {
		closeFn()
		var e *Error
		if ctx.Err() != nil && !errors.As(err, &e) {
			return handshakeResult{}, ctx.Err()
		}
		return handshakeResult{}, err
	}
	return handshakeResult{
		peer:     h,
		version:  ver,
		maxFrame: negotiateMaxFrame(myMaxFrame, h.MaxFrame),
	}, nil
}

// handshake writes Magic and HELLO, reads the peer's, and checks the
// version and the workspace. It gives up when ctx ends (closing the
// stream). On success the writer runs and the peer's HELLO is returned.
func (l *link) handshake(ctx context.Context, o Options, client bool) (peer hello, err error) {
	res, err := exchangeHello(ctx, l.rw, l.br, l.close, o, func(h hello) error {
		host, editor := o.Workspace, h.WS
		hostPeer, edPeer := o.Peer, h.Peer
		if !client {
			host, editor = h.WS, o.Workspace
			hostPeer, edPeer = h.Peer, o.Peer
		}
		if why := host.mismatch(editor); why != "" {
			return &Error{Code: CodeWorkspace, Msg: fmt.Sprintf("wrong workspace: the host (%s) expects %s, the editor (%s) is %s (%s); the attach is refused and nothing was sent", nameOr(hostPeer), host, nameOr(edPeer), editor, why)}
		}
		return nil
	})
	if err != nil {
		return hello{}, err
	}
	l.max = res.maxFrame
	l.start()
	return res.peer, nil
}

func nameOr(s string) string {
	if s == "" {
		return "unnamed"
	}
	return display.Safe(clip(s, 80))
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// Workspace names what one stream is about (note 09, second attack F1): one
// stream is one workspace, so frames carry none. Every field is a claim; an
// empty field is "not stated".
type Workspace struct {
	// ID is the host's name for the session's workspace, stable for the
	// session (KGZ_WORKSPACE in a terminal the host made).
	ID string `json:"id,omitempty"`
	// Worktree is the identity of the worktree root: not its path, which
	// two machines or a recreated worktree share, but what changes when
	// the directory is another one.
	Worktree string `json:"worktree,omitempty"`
	// Base is the id of the base manifest the session's review is against.
	Base string `json:"base,omitempty"`
	// BaseLabel says how Base was chosen (the same label the review shows
	// for its base, e.g. "merge base with main", "session start",
	// "session snapshot"), or "not resolved yet" before any base has been
	// resolved. Informational only: exposed on Client.Workspace() and
	// Peer.RemoteWorkspace(), never part of mismatch.
	BaseLabel string `json:"base_label,omitempty"`
	// Machine identifies the host/container/VM instance. Informational only:
	// exposed on Peer.RemoteWorkspace() and Client.Workspace(), never a
	// mismatch refusal so a recreated worktree can still connect and prompt.
	Machine string `json:"machine,omitempty"`
}

// IsZero reports whether nothing is stated.
func (w Workspace) IsZero() bool { return w == Workspace{} }

func (w Workspace) String() string {
	var parts []string
	for _, f := range [][2]string{{"id", w.ID}, {"worktree", w.Worktree}, {"base", w.Base}, {"base_label", w.BaseLabel}, {"machine", w.Machine}} {
		if f[1] != "" {
			parts = append(parts, f[0]+"="+display.Safe(clip(f[1], 64)))
		}
	}
	if len(parts) == 0 {
		return "{unnamed}"
	}
	return "{" + strings.Join(parts, " ") + "}"
}

// mismatch is why an editor stating ed does not answer a host expecting w
// ("" when it does): every field the host states, the editor must state
// the same. A field the editor does not state cannot be confirmed, and is
// a mismatch too. What the host leaves empty it accepts (a first attach).
func (w Workspace) mismatch(ed Workspace) string {
	var why []string
	for _, f := range [][3]string{{"workspace id", w.ID, ed.ID}, {"worktree", w.Worktree, ed.Worktree}, {"base manifest", w.Base, ed.Base}} {
		switch {
		case f[1] == "" || f[1] == f[2]:
		case f[2] == "":
			why = append(why, f[0]+" not stated by the editor")
		default:
			why = append(why, f[0]+" differs")
		}
	}
	return strings.Join(why, ", ")
}

// Identified is an Editor that knows its workspace; Serve states it when
// Options.Workspace is zero.
type Identified interface {
	Workspace() Workspace
}

// linkError turns a read error into what callers are told.
func linkError(err error) *Error {
	var e *Error
	switch {
	case errors.As(err, &e):
		return e
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrClosedPipe), errors.Is(err, ErrTruncated):
		return &Error{Code: CodeClosed, Msg: "the connection to the editor closed"}
	case errors.Is(err, ErrTooLarge), errors.Is(err, ErrNotDT):
		return &Error{Code: CodeProtocol, Msg: err.Error()}
	}
	return &Error{Code: CodeClosed, Msg: "the connection to the editor failed: " + err.Error()}
}
