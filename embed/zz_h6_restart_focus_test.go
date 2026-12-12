package embed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// h6 attacks: across a restart, whatever order the tabs' reads land in, the
// keys end on the side the session kept, and on the file side the shown
// file's editor has them (its caret drawn). Reads are held by name and let
// go in a fixed order: no sleep decides it. The host focuses the view
// before the reopen has made the workspace, as hosts do at attach: that
// FocusEvent reached no workspace and the file editor never had the keys
// (client.run now tells a new workspace). A Store of the host's has no
// review; the review's load held late is testrig's TestH6*.

type h6Gate struct {
	filestore.Local
	mu   sync.Mutex
	held map[string]chan struct{}
}

func (g *h6Gate) hold(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.held == nil {
		g.held = map[string]chan struct{}{}
	}
	g.held[name] = make(chan struct{})
}

func (g *h6Gate) release(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c, ok := g.held[name]; ok {
		close(c)
		delete(g.held, name)
	}
}

func (g *h6Gate) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	g.mu.Lock()
	var c chan struct{}
	for n, ch := range g.held {
		if strings.HasSuffix(filepath.ToSlash(name), "/"+n) {
			c = ch
		}
	}
	g.mu.Unlock()
	if c != nil {
		select {
		case <-c:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return g.Local.Read(ctx, name)
}

// h6FileKeys reports whether the shown file's editor has the keys.
func (r *rig) h6FileKeys() bool {
	var on bool
	r.sf.on(func(port.Client, port.Host) {
		if ws := r.ed.cl.ws.Load(); ws != nil {
			on = ws.FileEditor().Focused()
		}
	})
	return on
}

func TestH6RestartKeysWhateverTheReadOrder(t *testing.T) {
	for _, c := range []struct {
		name  string
		focus int      // the side the session kept
		holds []string // held at the restart, released in this order
		gone  string   // a tab whose file is removed before the restart
	}{
		{name: "active read last", focus: 0, holds: []string{"c.go", "a.go"}},
		{name: "other read last", focus: 0, holds: []string{"a.go", "c.go"}},
		{name: "active read held, other first", focus: 0, holds: []string{"c.go"}},
		{name: "other read held", focus: 0, holds: []string{"a.go"}},
		{name: "review side, active last", focus: 1, holds: []string{"c.go", "a.go"}},
		{name: "review side, other last", focus: 1, holds: []string{"a.go", "c.go"}},
		{name: "active file gone", focus: 0, gone: "c.go", holds: []string{"a.go"}},
		{name: "other file gone", focus: 0, gone: "a.go", holds: []string{"c.go"}},
		{name: "review side, active gone", focus: 1, gone: "c.go"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, dir := stateRoot(t)
			root, _ = filepath.EvalSymlinks(root)
			writeFile(t, root, "b.go", "package b\n")
			h6Session(t, dir, c.focus)
			if c.gone != "" {
				os.Remove(filepath.Join(root, c.gone))
			}
			g := &h6Gate{}
			for _, h := range c.holds {
				g.hold(h)
			}
			r := newRig(t, Options{Root: root, StateDir: dir, Store: g})
			r.sf.Focus()
			r.settle()
			for _, h := range c.holds {
				g.release(h)
				r.settle()
			}
			r.reopened()
			waitFor(t, "the keys on the kept side", func() bool { return r.keysSide() == c.focus })
			if want := c.focus == 0; r.h6FileKeys() != want {
				t.Fatalf("the file editor has the keys: %v, want %v (keys side %d, tabs %+v)", !want, want, r.keysSide(), r.tabs())
			}
		})
	}
}

// h6Session keeps three tabs, c.go shown, and the keys on side focus.
func h6Session(t *testing.T, dir string, focus int) {
	t.Helper()
	body := `{"version":1,"sides":[{"tabs":[{"path":"a.go","line":3},{"path":"b.go"},{"path":"c.go","line":100,"top":90}],"active":2}],"focus":` + string(rune('0'+focus)) + `,"review":true}`
	putRawSession(t, dir, body)
}
