package wire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Client is an Editor across a stream: the host's end.
type Client struct {
	l    *link
	peer string
	ws   Workspace

	mu      sync.Mutex
	next    uint64
	pending map[uint64]chan answer
	subs    map[uint64]*evq
	err     *Error // set once the stream is gone
	done    chan struct{}
}

var _ Editor = (*Client)(nil)

// NewClient runs the handshake on rw and returns the client. It owns rw from
// now on (Close closes it). The handshake gives up when ctx ends. It is
// refused (ErrWorkspace) when the editor is not the workspace o.Workspace
// names; a host that reattaches passes the Workspace() of its earlier
// client there.
func NewClient(ctx context.Context, rw io.ReadWriteCloser, o Options) (*Client, error) {
	l := newLink(rw, o)
	h, err := l.handshake(ctx, o, true)
	if err != nil {
		return nil, err
	}
	c := &Client{l: l, peer: h.Peer, ws: h.WS, pending: map[uint64]chan answer{}, subs: map[uint64]*evq{}, done: make(chan struct{})}
	safego.Go("wire client reader", l.report, c.read)
	return c, nil
}

// logPanic is the report of a panic on a goroutine of wire's with no owner
// given (Options.OnPanic): logged and handed to the process (R100).
func logPanic(what string, r any, stack []byte) { safego.Unowned("wire: "+what, r, stack) }

// Peer is the name the editor gave in the handshake.
func (c *Client) Peer() string { return c.peer }

// Workspace is what the editor said it is in the handshake: what a
// reattach must find again (Options.Workspace of the next NewClient).
func (c *Client) Workspace() Workspace { return c.ws }

// Close ends the stream. Pending calls fail with ErrClosed; subscriptions
// get an EvEnd.
func (c *Client) Close() error {
	c.fail(&Error{Code: CodeClosed, Msg: "the client closed the connection"})
	return nil
}

// Done is closed once the stream is gone; Err then says why.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is why the stream is gone (nil while it is up).
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		return nil
	}
	return c.err
}

func (c *Client) fail(e *Error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = e
	pending, subs := c.pending, c.subs
	c.pending, c.subs = map[uint64]chan answer{}, map[uint64]*evq{}
	close(c.done)
	c.mu.Unlock()
	c.l.close()
	for _, ch := range pending {
		ch <- answer{Err: e}
	}
	for _, q := range subs {
		q.end(e.Msg)
	}
}

func (c *Client) read() {
	for {
		k, id, body, err := ReadFrame(c.l.br, c.l.max)
		if err != nil {
			e := linkError(err)
			if e.Code == CodeProtocol {
				c.l.goaway(e)
			}
			c.fail(e)
			return
		}
		switch k {
		case KindRes:
			var a answer
			if json.Unmarshal(body, &a) != nil || (a.Err == nil && a.OK == nil) {
				a = answer{Err: &Error{Code: CodeProtocol, Msg: "malformed answer from the editor"}}
			}
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch != nil {
				ch <- a
			}
		case KindEvent:
			var e Event
			if json.Unmarshal(body, &e) != nil {
				continue // an event of a kind this build does not know is skipped
			}
			c.mu.Lock()
			q := c.subs[id]
			if e.Kind == EvEnd {
				delete(c.subs, id)
			}
			c.mu.Unlock()
			if q != nil && !q.push(e) && e.Kind != EvEnd {
				// The host fell QueueBound behind: its queue now ends
				// with EvEnd(overflow), which it will be called with.
				// The editor stops sending. Never a write from here:
				// CANCEL is queued.
				c.mu.Lock()
				mine := c.subs[id] == q
				if mine {
					delete(c.subs, id)
				}
				c.mu.Unlock()
				if mine {
					_, _ = c.l.send(nil, KindCancel, id, nil, force)
				}
			}
		case KindGoaway:
			var e Error
			if json.Unmarshal(body, &e) != nil || e.Code == "" {
				e = Error{Code: CodeClosed, Msg: "the editor closed the connection"}
			}
			c.fail(&e)
			return
		default:
			e := &Error{Code: CodeProtocol, Msg: "the editor sent a frame a client does not take"}
			c.l.goaway(e)
			c.fail(e)
			return
		}
	}
}

// call sends one request and waits for its answer, or for ctx. A ctx that
// has ended sends nothing; one that ends while the request still waits to
// be written takes it back; after that it sends CANCEL. Nothing here waits
// on the stream: a stream that stopped draining fails the call (ErrBusy)
// or leaves it to its ctx.
func (c *Client) call(ctx context.Context, op string, args, out any, sub *evq) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	a, err := json.Marshal(args)
	if err != nil {
		return 0, err
	}
	body, err := json.Marshal(envelope{Op: op, Args: a})
	if err != nil {
		return 0, err
	}
	ch := make(chan answer, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return 0, err
	}
	c.next++
	id := c.next
	c.pending[id] = ch
	if sub != nil {
		c.subs[id] = sub
	}
	c.mu.Unlock()
	drop := func() {
		c.mu.Lock()
		delete(c.pending, id)
		delete(c.subs, id)
		c.mu.Unlock()
	}
	f, err := c.l.send(ctx, KindReq, id, body, noWait)
	if err != nil {
		drop()
		switch {
		case errorsIsTooLarge(err):
			return 0, &Error{Code: CodeBadRequest, Msg: err.Error()}
		case ctx.Err() != nil:
			return 0, ctx.Err()
		case err == error(errLinkClosed) && c.Err() != nil:
			return 0, c.Err()
		}
		return 0, err
	}
	select {
	case a := <-ch:
		if a.Err != nil {
			drop()
			return id, a.Err
		}
		if out != nil {
			if err := json.Unmarshal(a.OK, out); err != nil {
				drop()
				return id, &Error{Code: CodeProtocol, Msg: "malformed answer from the editor: " + err.Error()}
			}
		}
		return id, nil
	case <-ctx.Done():
		drop()
		if !c.l.withdraw(f) {
			_, _ = c.l.send(nil, KindCancel, id, nil, force)
		}
		return id, ctx.Err()
	}
}

func errorsIsTooLarge(err error) bool { return errors.Is(err, ErrTooLarge) }

// cancelSub is the host's cancel: no call after it, no EvEnd.
func (c *Client) cancelSub(id uint64) {
	c.mu.Lock()
	q := c.subs[id]
	delete(c.subs, id)
	gone := c.err != nil
	c.mu.Unlock()
	if q != nil {
		q.stop()
	}
	if !gone {
		_, _ = c.l.send(nil, KindCancel, id, nil, force)
	}
}

// Show implements Editor.
func (c *Client) Show(ctx context.Context, r ShowRequest) (ViewInfo, error) {
	var v ViewInfo
	_, err := c.call(ctx, "show", r, &v, nil)
	return v, err
}

// Resolve implements Editor.
func (c *Client) Resolve(ctx context.Context, r ResolveRequest) (Resolution, error) {
	var v Resolution
	_, err := c.call(ctx, "resolve", r, &v, nil)
	return v, err
}

// Comment implements Editor.
func (c *Client) Comment(ctx context.Context, r CommentRequest) (CommentInfo, error) {
	var v CommentInfo
	_, err := c.call(ctx, "comment", r, &v, nil)
	return v, err
}

// Files implements Editor.
func (c *Client) Files(ctx context.Context, r FilesRequest) ([]FileResult, error) {
	var v []FileResult
	_, err := c.call(ctx, "files", r, &v, nil)
	return v, err
}

// Ack implements Editor.
func (c *Client) Ack(ctx context.Context, a Ack) error {
	_, err := c.call(ctx, "ack", a, nil, nil)
	return err
}

// Taken implements Editor.
func (c *Client) Taken(ctx context.Context, r TakenRequest) error {
	_, err := c.call(ctx, "taken", r, nil, nil)
	return err
}

// Subscribe implements Editor. If the stream ends, fn gets an EvEnd saying
// why.
func (c *Client) Subscribe(ctx context.Context, r SubscribeRequest, fn func(Event)) (func(), error) {
	q := newEvq()
	id, err := c.call(ctx, "subscribe", r, nil, q)
	if err != nil {
		return nil, err
	}
	q.start("wire client subscription", fn, nil)
	var once sync.Once
	return func() { once.Do(func() { c.cancelSub(id) }) }, nil
}
