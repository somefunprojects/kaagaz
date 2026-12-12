package acp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strconv"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

const maxLine = 32 << 20 // a longer message ends the connection

var errConnClosed = errors.New("acp: connection closed")

// reply is how a call ends: a result, an error from the peer, or the
// connection closing first.
type reply struct {
	result json.RawMessage
	err    *rpcError
	closed bool
	fault  error // the internal error that ended the connection, if one did
}

// conn is a JSON-RPC 2.0 connection over newline-delimited JSON. Callbacks
// run on the reading goroutine, one at a time, in the order of the stream.
type conn struct {
	w   io.Writer
	wmu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	pending map[int64]func(reply)
	closed  bool
	strays  int // responses nobody was waiting for, and lines that were not messages
	panics  int
	fault   error  // a panic that ended the reading
	stop    func() // ends the stream (closes the connection)

	onRequest func(id json.RawMessage, method string, params json.RawMessage)
	onNotify  func(method string, params json.RawMessage)
	onClose   func()
}

func newConn(w io.Writer) *conn { return &conn{w: w, pending: map[int64]func(reply){}} }

// write sends one message as one Write, so that an error with n == 0 means
// nothing of it left this process.
func (c *conn) write(m rpcMessage) (int, error) {
	m.JSONRPC = "2.0"
	line, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	line = append(line, '\n')
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.w.Write(line)
}

// start sends a request; done is called with its answer, at most once. On a
// write error n tells how much was written; done may already have been
// called with closed set if the connection ended at the same moment.
func (c *conn) start(method string, params any, done func(reply)) (n int, err error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, errConnClosed
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = done
	c.mu.Unlock()
	n, err = c.write(rpcMessage{ID: json.RawMessage(strconv.FormatInt(id, 10)), Method: method, Params: raw})
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return n, err
	}
	return n, nil
}

func (c *conn) respond(id json.RawMessage, result any, rerr *rpcError) error {
	m := rpcMessage{ID: id, Error: rerr}
	if rerr == nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		m.Result = raw
	}
	_, err := c.write(m)
	return err
}

// read runs until the stream ends, then fails every pending call (in the
// order they were made) and calls onClose. A panic while reading or in a
// callback ends the stream as a close would, with the panic as the replies'
// fault, instead of ending the process.
func (c *conn) read(r io.Reader) {
	fault := safego.Call("acp reader", func() error { c.scan(r); return nil })
	if fault != nil {
		if c.stop != nil {
			c.stop()
		}
	}
	c.mu.Lock()
	if fault != nil {
		c.panics++
		c.fault = fault
	}
	c.closed = true
	ids := make([]int64, 0, len(c.pending))
	for id := range c.pending {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	dones := make([]func(reply), len(ids))
	for i, id := range ids {
		dones[i] = c.pending[id]
	}
	c.pending = map[int64]func(reply){}
	c.mu.Unlock()
	for _, done := range dones {
		done(reply{closed: true, fault: fault})
	}
	c.onClose()
}

// scan reads messages until the stream ends, calling the callbacks.
func (c *conn) scan(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var m rpcMessage
		if err := json.Unmarshal(line, &m); err != nil {
			c.stray()
			continue
		}
		hasID := len(m.ID) > 0 && string(m.ID) != "null"
		switch {
		case m.Method != "" && hasID:
			c.onRequest(m.ID, m.Method, m.Params)
		case m.Method != "":
			c.onNotify(m.Method, m.Params)
		case hasID:
			id, ok := jsonInt(m.ID, math.MinInt64, math.MaxInt64)
			c.mu.Lock()
			done := c.pending[id]
			if ok {
				delete(c.pending, id)
			}
			c.mu.Unlock()
			if !ok || done == nil {
				c.stray() // a second answer, or an answer to nothing
				continue
			}
			done(reply{result: m.Result, err: m.Error})
		default:
			c.stray()
		}
	}
}

func (c *conn) stray() {
	c.mu.Lock()
	c.strays++
	c.mu.Unlock()
}
