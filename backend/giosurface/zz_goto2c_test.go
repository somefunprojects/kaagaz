package giosurface

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Reviewer (be-goto2 round 3, d3a7d3db): the type-ahead holder
// (ui/typeahead.go) driven through Gio's router: the input method composing
// while keys are held for a file quick open is still reading.

// zzGate is the local disk whose Read of one name waits for a gate.
type zzGate struct {
	filestore.Local
	mu   sync.Mutex
	name string
	gate chan struct{}
}

func (z *zzGate) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	z.mu.Lock()
	g := z.gate
	if !strings.HasSuffix(name, z.name) {
		g = nil
	}
	z.mu.Unlock()
	if g != nil {
		select {
		case <-g:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return z.Local.Read(ctx, name)
}

func newGoto2cRig(t *testing.T, files map[string]string, open string) (*gotoRig, *zzGate) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := ui.NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	st := &zzGate{Local: filestore.Local{Poll: 250 * time.Millisecond}}
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: open, Font: testFont, Strict: true, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	g := &imeRig{t: t, now: time.Unix(1_700_000_000, 0)}
	g.w = &macWindow{queue: new(input.Router)}
	g.w.imeState.compose = key.Range{Start: -1, End: -1}
	g.s = &surface{client: l.W, renderer: newRenderer(false)}
	l.W.SetWake(g.s.wakeUp) // as Main wires it: a save, load or agent edit that ends between frames asks for one
	for range 3 {
		g.frame()
	}
	r := &gotoRig{g, l}
	r.until("the file loads", func() bool { return l.W.Text() == files[open] && !l.W.Busy() })
	return r, st
}

// Quick open's enter on bee.txt (a slow read), then the input method
// composes "k", "か" and commits "か", then z: bee.txt gets "かz" once,
// in order; a.txt is untouched.
func TestZZGoto2cComposeWhileHeld(t *testing.T) { zzComposeHeld(t, true) }

// The same with the read already done before enter (control: holds).
func TestZZGoto2cComposeNotHeldControl(t *testing.T) { zzComposeHeld(t, false) }

func zzComposeHeld(t *testing.T, slow bool) {
	const a, b = "alpha\n", "bravo\n"
	g, st := newGoto2cRig(t, map[string]string{"a.txt": a, "bee.txt": b}, "a.txt")
	g.l.W.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.txt", "bee.txt"}, nil })
	g.shortcut("P", key.ModShortcut)
	g.frame()
	g.key("b")
	g.key("e")
	g.until("quick open lists bee.txt", func() bool {
		rows, _ := g.l.W.QuickRows()
		return len(rows) > 0 && strings.Contains(rows[0], "bee.txt")
	})
	gate := make(chan struct{})
	st.mu.Lock()
	st.name, st.gate = "/bee.txt", gate
	st.mu.Unlock()
	if !slow {
		close(gate)
	}
	g.shortcut(key.NameReturn, 0)
	if !slow {
		g.until("bee.txt is shown", func() bool { return g.l.W.Text() != a && !g.l.W.Busy() })
	}
	g.frame()
	g.compose("k")
	g.compose("か")
	g.commit("か")
	g.key("z")
	if slow {
		close(gate)
	}
	g.until("bee.txt is shown", func() bool { return g.l.W.Text() != a && !g.l.W.Busy() })
	g.frame()
	if got := g.disk("a.txt"); got != a {
		t.Fatalf("composed while held for bee.txt: a.txt edited %q", got)
	}
	// Retired by the manager (round 4: dropped, not replayed) for the slow
	// read: what was composed and typed before bee.txt showed is dropped with
	// one line; bee.txt as it is.
	if got := g.l.W.Text(); slow && got != b {
		t.Fatalf("composed while bee.txt was read: bee.txt %q, want %q (said %q)", got, b, g.l.W.Message())
	} else if !slow && got != "かz"+b {
		t.Fatalf("composed k, か, committed か, then z while bee.txt was read: bee.txt %q, want %q (said %q)", got, "かz"+b, g.l.W.Message())
	}
}
