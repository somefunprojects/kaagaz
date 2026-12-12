package testrig

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// The lookup verb: a stand-in for the lookups behind cmd-click's go to the
// definition (ui.Workspace.SetDef), answering what the scenario says.
//
//	lookup def HIT...    the answer: HIT is PATH:LINE[:COL] in the workspace,
//	                     or ext:PATH:LINE outside it
//	lookup none [NOTE]   no hit; NOTE is the answer's fallback ("gopls is loading")
//	lookup hold          answers wait until released (or the request is dropped)
//	lookup release       they go on
type fakeDef struct {
	mu   sync.Mutex
	ans  wire.LookupResult
	gate chan struct{} // nil: answer at once
	wait int           // answers waiting at gate
}

// held is the number of answers waiting for "lookup release" (nil f: none).
func (f *fakeDef) held() int {
	if f == nil {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wait
}

func (f *fakeDef) def(ctx context.Context, _ ui.DefRequest) (wire.LookupResult, error) {
	f.mu.Lock()
	ans, gate := f.ans, f.gate
	if gate != nil {
		f.wait++
	}
	f.mu.Unlock()
	if gate != nil {
		defer func() {
			f.mu.Lock()
			f.wait--
			f.mu.Unlock()
		}()
		select {
		case <-gate:
		case <-ctx.Done():
			return wire.LookupResult{}, ctx.Err()
		}
	}
	return ans, nil
}

func (r *run) lookupCmd(args []string) error {
	if r.loop == nil {
		return fmt.Errorf("lookup: only in a loop")
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: lookup def HIT... | none [NOTE] | hold | release")
	}
	if r.def == nil {
		r.def = &fakeDef{}
		r.loop.W.SetDef(r.def.def)
	}
	f := r.def
	f.mu.Lock()
	defer f.mu.Unlock()
	switch args[0] {
	case "def":
		var g wire.HitGroup
		for _, a := range args[1:] {
			ext := strings.HasPrefix(a, "ext:")
			p := strings.Split(strings.TrimPrefix(a, "ext:"), ":")
			if len(p) < 2 || len(p) > 3 {
				return fmt.Errorf("lookup def: %q is not PATH:LINE[:COL]", a)
			}
			h := wire.LookupHit{Path: p[0], External: ext}
			var err error
			if h.Line, err = strconv.Atoi(p[1]); err != nil {
				return fmt.Errorf("lookup def: %q: %v", a, err)
			}
			if len(p) == 3 {
				if h.Col, err = strconv.Atoi(p[2]); err != nil {
					return fmt.Errorf("lookup def: %q: %v", a, err)
				}
			}
			g.Hits = append(g.Hits, h)
		}
		f.ans = wire.LookupResult{Layer: "fake", Groups: []wire.HitGroup{g}}
	case "none":
		f.ans = wire.LookupResult{Layer: "fake", Fallback: strings.Join(args[1:], " ")}
	case "hold":
		if f.gate == nil {
			f.gate = make(chan struct{})
		}
	case "release":
		if f.gate != nil {
			close(f.gate)
			f.gate = nil
		}
	default:
		return fmt.Errorf("lookup: unknown %q", args[0])
	}
	return nil
}
