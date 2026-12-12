package serve

// Find implementations through the real service: gopls's Implementations
// at the buffer position, never the index; every way gopls cannot answer
// is one line and nothing shown.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

const implSrc = "package p\n\ntype Shape interface{ Area() int }\n\ntype Sq struct{}\n\nfunc (Sq) Area() int { return 1 }\n"

// implGopls answers Implementations with locs (root-relative, or absolute
// outside), or err, or waits for its context when block.
type implGopls struct {
	refsGopls
	locs   []lookup.Loc
	block  bool
	cancel chan error
	in     chan struct{} // if not nil: told when a blocked question comes in
}

func (g *implGopls) Implementations(ctx context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	if g.block {
		if g.in != nil {
			g.in <- struct{}{}
		}
		<-ctx.Done()
		g.cancel <- ctx.Err()
		return lookup.Answer{}, ctx.Err()
	}
	var out []lookup.Loc
	for _, l := range g.locs {
		if !filepath.IsAbs(l.Path) {
			l.Path = filepath.Join(g.root, l.Path)
		}
		out = append(out, l)
	}
	return lookup.Answer{Locs: out}, g.err
}

func (c *calibWin) withBudget(ls lookup.Answerer) {
	ws, err := workspace.Open(context.Background(), c.top)
	if err != nil {
		c.t.Fatal(err)
	}
	ctl := ui.NewControl(c.l.W, wire.NewHub(nil))
	f := &feed{bufs: ctl.Unsaved, ov: &fakeOv{}, root: c.top}
	c.l.W.SetDef(defFunc(lookupwire.New(lookup.New(ws, ls), f.sync)))
}

func (c *calibWin) impl(off int) string {
	c.t.Helper()
	c.caret(off)
	if !c.l.W.Run(c.sf, ui.CmdImplementations) {
		c.t.Fatal("did not run")
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		c.sf.Frame(time.Now())
		if m := c.l.W.Message(); !strings.HasPrefix(m, "finding implementations") && !strings.HasPrefix(m, "opening ") && m != "" {
			return m
		}
	}
	c.t.Fatalf("no answer: %q", c.l.W.Message())
	return ""
}

func implWindow(t *testing.T) *calibWin {
	return calibWindow(t, "", "a.go", map[string]string{
		"go.mod": "module p\n", "a.go": implSrc,
		"a_test.go": "package p\n\ntype fake struct{}\n\nfunc (fake) Area() int { return 0 }\n",
	})
}

func TestImplFromGoplsAlone(t *testing.T) {
	c := implWindow(t)
	g := &implGopls{refsGopls: refsGopls{root: c.top}, locs: []lookup.Loc{
		{Path: "a.go", Line: 5, Col: 6},                             // Sq: another name than Shape
		{Path: "a_test.go", Line: 3, Col: 6},                        // in a test file
		{Path: filepath.Join(t.TempDir(), "x.go"), Line: 1, Col: 1}, // outside the worktree
	}}
	c.withBudget(g)
	msg := c.impl(strings.Index(implSrc, "Shape") + 1)
	if !strings.HasPrefix(msg, "2 implementations of Shape, 1 not shown: outside the workspace · ") || c.l.W.Multibuffer() == nil {
		t.Fatalf("%q", msg)
	}
	if len(g.ref) != 0 || len(g.def) != 0 {
		t.Fatal("asked references or the definition")
	}
}

func TestImplNeverByName(t *testing.T) {
	for _, c := range []struct {
		name string
		ls   func(root string) lookup.Answerer
		say  string
	}{
		{"gopls off", func(string) lookup.Answerer { return nil }, "gopls off for this repo"},
		{"no implementations in this gopls", func(root string) lookup.Answerer { return &refsGopls{root: root} }, "gopls off for this repo"},
		{"the other window", func(root string) lookup.Answerer {
			return &implGopls{refsGopls: refsGopls{root: root, err: lookup.ErrElsewhere}}
		}, lookup.ErrElsewhere.Error()},
		{"crashed", func(root string) lookup.Answerer {
			return &implGopls{refsGopls: refsGopls{root: root, err: &lookup.RetryError{Reason: "crashed"}}}
		}, "gopls crashed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := implWindow(t)
			w.withBudget(c.ls(w.top))
			msg := w.impl(strings.Index(implSrc, "Shape") + 1)
			if msg != "Find implementations needs gopls; "+c.say || w.l.W.Multibuffer() != nil || w.l.W.Summary().File != "a.go" {
				t.Fatalf("%q", msg)
			}
		})
	}
}

// A key while gopls works: the wait is dropped (R72), and with it the
// question to gopls, not left for an answer that may never come.
func TestImplAfterAKeyWhileGoplsWorks(t *testing.T) {
	c := implWindow(t)
	g := &implGopls{refsGopls: refsGopls{root: c.top}, block: true, cancel: make(chan error, 1), in: make(chan struct{}, 1)}
	c.withBudget(g) // no budget: the editor waits until the person moves on (R72)
	c.caret(strings.Index(implSrc, "Shape") + 1)
	c.l.W.Run(c.sf, ui.CmdImplementations)
	c.sf.Frame(time.Now())
	<-g.in // gopls is asked, and waits
	c.sf.Send(port.Stroke{Key: port.KeyRight})
	for cancelled := false; !cancelled; { // the key ends the wait for gopls itself (no budget bounds it)
		select {
		case <-g.cancel:
			cancelled = true
		case <-time.After(5 * time.Millisecond):
			c.sf.Frame(time.Now())
		}
	}
	want := "the implementations of Shape discarded: cursor moved"
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && c.l.W.Message() != want; time.Sleep(5 * time.Millisecond) {
		c.sf.Frame(time.Now())
	}
	if c.l.W.Multibuffer() != nil || c.l.W.Message() != want {
		t.Fatalf("%q", c.l.W.Message())
	}
}
