package wire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Listener is what a transport offers the editor's side: streams, one per
// host connection. wire/sock and wire/inproc implement it; a host that
// multiplexes its own connection can too.
type Listener interface {
	Accept() (io.ReadWriteCloser, error)
	Close() error
	// Addr names the listener for a person (a socket path, "inproc:NAME").
	Addr() string
}

// ServeListener serves every stream l accepts until l is closed or ctx ends.
func ServeListener(ctx context.Context, l Listener, ed Editor, o Options) error {
	stop := context.AfterFunc(ctx, func() {
		defer safego.Catch("wire: closing the host's listener", o.hostReport())
		l.Close()
	})
	defer stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		rw, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		wg.Add(1)
		safego.Go("wire serve", o.report(), func() {
			defer wg.Done()
			_ = Serve(ctx, rw, ed, o)
		})
	}
}

// Serve runs the editor's end of one stream: the handshake, then requests
// until the stream ends or ctx does. It closes rw. A stream that breaks the
// protocol (garbage, a frame over the bound, a kind a server does not take)
// is told why with GOAWAY and closed; a malformed request body is answered
// with ErrBadRequest and the stream goes on.
//
// The editor states its workspace in the handshake (o.Workspace, else ed's
// if it is Identified) and refuses a host that expects another
// (ErrWorkspace on both ends; no request is read).
func Serve(ctx context.Context, rw io.ReadWriteCloser, ed Editor, o Options) error {
	if o.Workspace.IsZero() {
		if id, ok := ed.(Identified); ok {
			o.Workspace = id.Workspace()
		}
	}
	l := newLink(rw, o)
	if _, err := l.handshake(ctx, o, false); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(WithFrameMax(ctx, l.max)) // an answer sized to the stream (PageText)
	s := &server{l: l, ed: ed, ctx: ctx, inflight: map[uint64]context.CancelFunc{}, subs: map[uint64]*ssub{}, max: o.MaxInFlight}
	if s.max <= 0 {
		s.max = 64
	}
	stop := context.AfterFunc(ctx, func() {
		defer safego.Catch("wire: closing a served stream", o.hostReport()) // the host's stream
		l.close()
	})
	defer func() {
		stop()
		cancel()
		l.close()
		s.endAll()
		s.wg.Wait()
	}()
	return s.loop()
}

type server struct {
	l   *link
	ed  Editor
	ctx context.Context
	max int
	wg  sync.WaitGroup

	mu       sync.Mutex
	inflight map[uint64]context.CancelFunc
	subs     map[uint64]*ssub
}

// ssub is one subscription on this stream: the queue that writes its
// events, and stop, which ends the editor's side of it (its cancel, and the
// context its event writes wait under).
type ssub struct {
	q    *evq
	stop func()
}

func (s *server) loop() error {
	for {
		k, id, body, err := ReadFrame(s.l.br, s.l.max)
		if err != nil {
			if errors.Is(err, io.EOF) || s.ctx.Err() != nil {
				return nil
			}
			e := linkError(err)
			if e.Code == CodeProtocol {
				s.l.goaway(e)
			}
			return e
		}
		switch k {
		case KindReq:
			s.request(id, body)
		case KindCancel:
			// Under s.mu, so that a Subscribe still being set up sees its
			// context ended before it registers (no ghost subscriber).
			s.mu.Lock()
			if c := s.inflight[id]; c != nil {
				c()
			}
			sub := s.subs[id]
			delete(s.subs, id)
			s.mu.Unlock()
			if sub != nil {
				sub.q.stop()
				sub.stop()
			}
		case KindGoaway:
			return nil
		default:
			e := &Error{Code: CodeProtocol, Msg: "the host sent a frame the editor does not take here"}
			s.l.goaway(e)
			return e
		}
	}
}

func (s *server) answer(id uint64, v any, err error) {
	var a answer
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
	// Exactly one RES per request: it waits for room (on this request's
	// goroutine or, for busy, on the reader: back-pressure on a host that
	// sends without reading), never past the stream.
	if _, werr := s.l.sendJSON(s.ctx, KindRes, id, a, wait); werr != nil && errors.Is(werr, ErrTooLarge) {
		_, _ = s.l.sendJSON(s.ctx, KindRes, id, answer{Err: &Error{Code: CodeInternal, Msg: "the answer is larger than a frame"}}, wait)
	}
}

func (s *server) request(id uint64, body []byte) {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil || env.Op == "" {
		s.answer(id, nil, Errorf(CodeBadRequest, "malformed request"))
		return
	}
	s.mu.Lock()
	if _, dup := s.inflight[id]; dup || len(s.inflight) >= s.max {
		s.mu.Unlock()
		s.answer(id, nil, Errorf(CodeBusy, "too many requests at once on this connection"))
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.inflight[id] = cancel
	s.mu.Unlock()
	s.wg.Add(1)
	safego.Go("wire request "+env.Op, func(what string, r any, stack []byte) {
		s.l.report(what, r, stack)
		s.answer(id, nil, Errorf(CodeInternal, "internal error in the editor (%s)", env.Op))
	}, func() {
		defer func() {
			s.mu.Lock()
			delete(s.inflight, id)
			s.mu.Unlock()
			cancel()
			s.wg.Done()
		}()
		s.dispatch(ctx, id, env)
	})
}

func decode[T any](raw json.RawMessage) (T, error) {
	var v T
	if len(raw) == 0 {
		return v, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, Errorf(CodeBadRequest, "malformed arguments: %v", err)
	}
	return v, nil
}

func (s *server) dispatch(ctx context.Context, id uint64, env envelope) {
	switch env.Op {
	case "show":
		r, err := decode[ShowRequest](env.Args)
		if err != nil {
			s.answer(id, nil, err)
			return
		}
		v, err := s.ed.Show(ctx, r)
		s.answer(id, v, err)
	case "resolve":
		r, err := decode[ResolveRequest](env.Args)
		if err != nil {
			s.answer(id, nil, err)
			return
		}
		v, err := s.ed.Resolve(ctx, r)
		s.answer(id, v, err)
	case "comment":
		r, err := decode[CommentRequest](env.Args)
		if err != nil {
			s.answer(id, nil, err)
			return
		}
		v, err := s.ed.Comment(ctx, r)
		s.answer(id, v, err)
	case "files":
		r, err := decode[FilesRequest](env.Args)
		if err != nil {
			s.answer(id, nil, err)
			return
		}
		v, err := s.ed.Files(ctx, r)
		s.answer(id, v, err)
	case "ack":
		a, err := decode[Ack](env.Args)
		if err == nil {
			err = s.ed.Ack(ctx, a)
		}
		s.answer(id, struct{}{}, err)
	case "taken":
		r, err := decode[TakenRequest](env.Args)
		if err == nil {
			err = s.ed.Taken(ctx, r)
		}
		s.answer(id, struct{}{}, err)
	case "subscribe":
		r, err := decode[SubscribeRequest](env.Args)
		if err != nil {
			s.answer(id, nil, err)
			return
		}
		q := newEvq()
		// The subscription outlives this request: its context is the
		// stream's, ended by stop.
		sctx, scancel := context.WithCancel(s.ctx)
		// A queue that will take no more (it overflowed: its EvEnd waits
		// to be written) stops the editor's side at once, even while the
		// host is not reading.
		var stopEd atomic.Pointer[func()]
		cancel, err := s.ed.Subscribe(sctx, r, func(e Event) {
			if !q.push(e) {
				if f := stopEd.Load(); f != nil {
					(*f)()
				}
			}
		})
		if err != nil {
			scancel()
			s.answer(id, nil, err)
			return
		}
		stopEd.Store(&cancel)
		sub := &ssub{q: q, stop: func() { cancel(); scancel() }}
		s.mu.Lock()
		if ctx.Err() != nil {
			// The host cancelled while the editor set it up, or the
			// stream is ending: nobody would read these events.
			s.mu.Unlock()
			sub.stop()
			s.answer(id, nil, Errorf(CodeClosed, "the subscription was cancelled before it started"))
			return
		}
		s.subs[id] = sub
		s.mu.Unlock()
		// The answer goes first; events queued meanwhile follow it.
		s.answer(id, struct{}{}, nil)
		s.wg.Add(1)
		q.start("wire subscription writer", func(e Event) {
			body, err := json.Marshal(e)
			if err == nil {
				_, err = s.l.send(sctx, KindEvent, id, body, wait)
			}
			if err == nil || e.Kind == EvEnd {
				return
			}
			// An event that cannot be carried ends the subscription,
			// said: the host resubscribes and gets the state.
			if !isLinkGone(err) {
				_, _ = s.l.sendJSON(sctx, KindEvent, id, Event{Kind: EvEnd, Reason: "an event could not be carried (" + err.Error() + "); subscribe again"}, wait)
			}
			q.stop()
		}, func() {
			s.mu.Lock()
			if s.subs[id] == sub {
				delete(s.subs, id)
			}
			s.mu.Unlock()
			sub.stop()
			s.wg.Done()
		})
	case "search", "refs", "def":
		s.lookup(ctx, id, env)
	default:
		s.answer(id, nil, Errorf(CodeUnsupported, "unknown operation %q (the editor may be older than this dt)", env.Op))
	}
}

// endAll ends every subscription and request of the stream.
func (s *server) endAll() {
	s.mu.Lock()
	subs := s.subs
	s.subs = map[uint64]*ssub{}
	var inflight []context.CancelFunc
	for _, c := range s.inflight {
		inflight = append(inflight, c)
	}
	s.mu.Unlock()
	for _, c := range inflight {
		c()
	}
	for _, sub := range subs {
		sub.q.stop()
		sub.stop()
	}
}

// isLinkGone reports whether a send failed because the stream or the
// subscription's context ended (then nobody is left to tell).
func isLinkGone(err error) bool {
	return err == error(errLinkClosed) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
