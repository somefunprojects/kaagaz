package testrig

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The order files are read in (testrig/DECISIONS.md, "The mb-fold flake").
// A loop's files are read off the UI goroutine and land in any order; a
// scenario that cares says which read waits, instead of hoping the load of
// the machine decides it:
//
//	hold-read FILE      reads of FILE (scenario name) wait until released
//	release-read FILE   they go on
//
// And every step of a loop first lets every read that is not held land
// (settled): what a step sees does not depend on which file came back
// first.

// readGate is the loop's store: the local disk, where a held file's reads
// wait for its release (or the read's context).
type readGate struct {
	filestore.Store
	mu   sync.Mutex
	held map[string]chan struct{} // by scenario name, slashes
}

func newReadGate() *readGate {
	return &readGate{Store: filestore.Local{Poll: 250 * time.Millisecond}, held: map[string]chan struct{}{}}
}

func (g *readGate) Unwrap() filestore.Store { return g.Store }

func (g *readGate) hold(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.held[name]; ok {
		return fmt.Errorf("hold-read %s: held already", name)
	}
	g.held[name] = make(chan struct{})
	return nil
}

func (g *readGate) release(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.held[name]
	if !ok {
		return fmt.Errorf("release-read %s: not held", name)
	}
	delete(g.held, name)
	close(c)
	return nil
}

// isHeld reports whether the workspace name (slashes) is held.
func (g *readGate) isHeld(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.held[name]
	return ok
}

// gateOf is the gate of an absolute path the store is asked for: the held
// name it ends with.
func (g *readGate) gateOf(abs string) chan struct{} {
	p := filepath.ToSlash(abs)
	g.mu.Lock()
	defer g.mu.Unlock()
	for name, c := range g.held {
		if strings.HasSuffix(p, "/"+name) {
			return c
		}
	}
	return nil
}

func (g *readGate) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if c := g.gateOf(name); c != nil {
		select {
		case <-c:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return g.Store.Read(ctx, name)
}

// readCmd runs hold-read and release-read (before the loop opens or in it).
func (r *run) readCmd(cmd string, args []string) error {
	if err := want(1, args, cmd+" FILE"); err != nil {
		return err
	}
	if cmd == "hold-read" {
		return r.gate.hold(args[0])
	}
	if err := r.gate.release(args[0]); err != nil {
		return err
	}
	if r.sf != nil {
		r.frame()
	}
	return nil
}

// ErrReadNeverLanded is a step's error when a file read that the
// scenario does not hold has not landed in the step's time (Options.WaitFor):
// a read that hangs fails the scenario by name, it does not hang it.
var ErrReadNeverLanded = errors.New("a file read never landed")

// settled is run before every step of a loop: while a file is being read
// for the workspace (but the ones the scenario holds) it draws frames until
// none is, so no step (a key, typed text, a frame compared, a probe) sees
// whichever read came back first. With nothing in flight it draws none.
func (r *run) settled() error {
	w := r.loop.W
	var left []string
	var other int
	var looking bool
	pending := func() bool {
		// a look at the tree (R61) reads the disk in the background: it ends
		// before the next step, which may write the disk (mb-disk-dirty's
		// flake: a look begun by mb-goto read b.go after "disk write")
		looking = w.LookingAtTree()
		var files []string
		files, other = w.Reading()
		other -= r.def.held() // a lookup the scenario holds (lookup.go)
		left = left[:0]
		for _, f := range files {
			if !r.gate.isHeld(f) {
				left = append(left, f)
			}
		}
		return len(left) > 0 || other > 0 || looking
	}
	if !pending() {
		return nil
	}
	if err := r.waitUntil(func() bool { return !pending() }); err != nil {
		return fmt.Errorf("%w: %s still being read, %d other reads, tree look %v (%v)", ErrReadNeverLanded, strings.Join(left, " "), other, looking, err)
	}
	return nil
}
