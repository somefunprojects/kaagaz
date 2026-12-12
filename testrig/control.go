package testrig

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// The control verb: what `dt open`, `dt review` and `dt comment` send, over
// a real Unix socket served on the open loop as cmd/dt's window serves it
// (ui.NewControl, wire.ServeListener). A request waits for the UI
// goroutine, so the call runs beside the frames this verb keeps building.
//
//	control open PATH[:LINE[-LINE]]
//	control show REF...            (dt show --refs REF...: several are a multibuffer, R62)
//	control review
//	control comment PATH:LINE[-LINE] TEXT
//	control try VERB ...           the same, but an error answer is kept for the
//	                               control-error probe instead of failing the step

type control struct {
	dir    string
	addr   string
	cancel context.CancelFunc
	done   chan struct{}
}

// controls numbers the control sockets of this process: scenarios run in
// parallel, and two loops with a control socket each must not share a path
var controls atomic.Int64

func (r *run) startControl() error {
	if r.ctl != nil {
		return nil
	}
	dir, err := os.MkdirTemp("", "rig")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("c-%d-%d.sock", os.Getpid(), controls.Add(1)))
	ln, err := sock.Listen(path)
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &control{dir: dir, addr: ln.Addr(), cancel: cancel, done: make(chan struct{})}
	ctl := ui.NewControl(r.loop.W, wire.NewHub(nil))
	go func() {
		defer close(c.done)
		_ = wire.ServeListener(ctx, ln, ctl, wire.Options{Peer: "dt rig"})
	}()
	r.ctl = c
	return nil
}

// stopControl closes the socket and waits for its connections to end.
func (r *run) stopControl() {
	if r.ctl == nil {
		return
	}
	r.ctl.cancel()
	<-r.ctl.done
	_ = os.RemoveAll(r.ctl.dir)
	r.ctl = nil
}

func (r *run) control(args []string) error {
	if r.loop == nil {
		return errors.New("control: only in a loop")
	}
	try := len(args) > 0 && args[0] == "try"
	if try {
		args = args[1:]
		r.ctlErr = ""
	}
	if len(args) == 0 {
		return usage("control [try] open REF | show REF... | review | comment REF TEXT")
	}
	abs := func(s string) (wire.Ref, error) {
		ref, err := wire.ParseRef(s)
		if err == nil && ref.Path != "" {
			ref.Path, err = inside(r.root(), ref.Path)
		}
		return ref, err
	}
	from := wire.Origin{Session: "rig", Program: "dt " + args[0]}
	var call func(ctx context.Context, c *wire.Client) error
	switch args[0] {
	case "open":
		if len(args) != 2 {
			return usage("control open PATH[:LINE[-LINE]]")
		}
		ref, err := abs(args[1])
		if err != nil {
			return err
		}
		call = func(ctx context.Context, c *wire.Client) error {
			_, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: ref, From: from})
			return err
		}
	case "show":
		if len(args) < 2 {
			return usage("control show REF...")
		}
		var refs []wire.Ref
		for _, a := range args[1:] {
			ref, err := abs(a)
			if err != nil {
				return err
			}
			refs = append(refs, ref)
		}
		call = func(ctx context.Context, c *wire.Client) error {
			_, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs, From: from})
			return err
		}
	case "review":
		if len(args) != 1 {
			return usage("control review")
		}
		call = func(ctx context.Context, c *wire.Client) error {
			_, err := c.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview, From: from})
			return err
		}
	case "comment":
		if len(args) < 3 {
			return usage("control comment PATH:LINE[-LINE] TEXT")
		}
		ref, err := abs(args[1])
		if err != nil {
			return err
		}
		body, err := r.text(strings.Join(args[2:], " "))
		if err != nil {
			return err
		}
		call = func(ctx context.Context, c *wire.Client) error {
			_, err := c.Comment(ctx, wire.CommentRequest{ID: fmt.Sprintf("rig-%d", time.Now().UnixNano()), Ref: ref, Body: body, From: from})
			return err
		}
	default:
		return usage("control [try] open REF | show REF... | review | comment REF TEXT")
	}
	if err := r.startControl(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.o.WaitFor)
	defer cancel()
	res := make(chan error, 1)
	go func() {
		rw, err := sock.Dial(ctx, r.ctl.addr)
		if err != nil {
			res <- err
			return
		}
		c, err := wire.NewClient(ctx, rw, wire.Options{Peer: "dt rig"})
		if err != nil {
			rw.Close()
			res <- err
			return
		}
		defer c.Close()
		res <- call(ctx, c)
	}()
	for {
		r.frame() // the request runs on the UI goroutine, at a frame
		select {
		case err := <-res:
			r.frame()
			if err != nil && try {
				r.ctlErr = err.Error()
				return nil
			}
			if err != nil {
				return fmt.Errorf("control %s: %w", args[0], err)
			}
			return nil
		default:
			time.Sleep(time.Millisecond)
		}
	}
}
