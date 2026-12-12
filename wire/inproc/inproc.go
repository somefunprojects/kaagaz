// Package inproc is the in-process transport of package wire: a host in the
// same process as the editor gets a stream that carries the same encoded
// frames as a socket (note 09 §6: one path, only the carrier differs). A
// host that wants plain Go calls uses the editor's wire.Editor directly and
// needs no transport at all.
package inproc

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
)

// Pipe returns two connected ends of a stream. Bytes are copied; a write
// waits until the other end reads it.
func Pipe() (io.ReadWriteCloser, io.ReadWriteCloser) {
	a, b := net.Pipe()
	return a, b
}

// ErrClosed is returned by Dial and Accept once the listener is closed.
var ErrClosed = errors.New("inproc: listener closed")

// Listener is a wire.Listener for hosts in the same process.
type Listener struct {
	name string
	ch   chan io.ReadWriteCloser
	done chan struct{}
	once sync.Once
}

// Listen returns a listener; name is only for Addr.
func Listen(name string) *Listener {
	return &Listener{name: name, ch: make(chan io.ReadWriteCloser), done: make(chan struct{})}
}

// Dial connects to l: it returns once Accept has taken the other end.
func (l *Listener) Dial(ctx context.Context) (io.ReadWriteCloser, error) {
	a, b := Pipe()
	select {
	case l.ch <- b:
		return a, nil
	case <-l.done:
	case <-ctx.Done():
		a.Close()
		b.Close()
		return nil, ctx.Err()
	}
	a.Close()
	b.Close()
	return nil, ErrClosed
}

// Accept implements wire.Listener.
func (l *Listener) Accept() (io.ReadWriteCloser, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, ErrClosed
	}
}

// Close implements wire.Listener.
func (l *Listener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

// Addr implements wire.Listener.
func (l *Listener) Addr() string { return "inproc:" + l.name }
