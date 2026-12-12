package serve

// Find references through the real service: defFunc routes the kind to
// gopls's References at the buffer position; while gopls cannot answer
// (off, or served by the other window, R49a) the index answers by name.

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

const refsSrc = "package p\n\nfunc Helper() {}\n\nfunc use() {\n\tHelper()\n}\n"

// refsGopls answers References with Helper's two places in a.go, and
// counts what it was asked; err, if set, is its answer instead.
type refsGopls struct {
	root     string
	err      error
	mu       sync.Mutex
	def, ref []lookup.Loc
}

func (g *refsGopls) Definition(_ context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	g.mu.Lock()
	g.def = append(g.def, at)
	g.mu.Unlock()
	return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "a.go"), Line: 3, Col: 6}}}, g.err
}

// asked is what was asked so far, read under the mutex (the lookups run on
// their own goroutines).
func (g *refsGopls) asked() (ref, def []lookup.Loc) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.ref), slices.Clone(g.def)
}

func (g *refsGopls) References(_ context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	g.mu.Lock()
	g.ref = append(g.ref, at)
	g.mu.Unlock()
	a := filepath.Join(g.root, "a.go")
	return lookup.Answer{Locs: []lookup.Loc{{Path: a, Line: 3, Col: 6}, {Path: a, Line: 6, Col: 2}}}, g.err
}

func (c *calibWin) withLookups(ls lookup.Answerer) {
	c.t.Helper()
	ws, err := workspace.Open(context.Background(), c.top)
	if err != nil {
		c.t.Fatal(err)
	}
	ctl := ui.NewControl(c.l.W, wire.NewHub(nil))
	f := &feed{bufs: ctl.Unsaved, ov: &fakeOv{}, root: c.top}
	var l lookupwire.Lookups = lookupwire.New(lookup.New(ws, ls), f.sync)
	c.l.W.SetDef(defFunc(l)) // as Editor gives it
}

// refs runs find references with the caret at off and returns the line.
func (c *calibWin) refs(off int) string {
	c.t.Helper()
	c.caret(off)
	if !c.l.W.Run(c.sf, ui.CmdReferences) {
		c.t.Fatal("did not run")
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		c.sf.Frame(time.Now())
		if m := c.l.W.Message(); !strings.HasPrefix(m, "finding references") && !strings.HasPrefix(m, "opening ") && m != "" {
			return m
		}
	}
	c.t.Fatalf("no answer: %q", c.l.W.Message())
	return ""
}

func TestRefsAskGoplsReferencesAtTheBufferPosition(t *testing.T) {
	c := calibWindow(t, "", "a.go", map[string]string{"go.mod": "module p\n", "a.go": refsSrc})
	g := &refsGopls{root: c.top}
	c.withLookups(g)
	msg := c.refs(strings.Index(refsSrc, "\tHelper") + 2)
	if ref, def := g.asked(); len(ref) != 1 || len(def) != 0 || ref[0].Line != 6 || ref[0].Col != 2 {
		t.Fatalf("asked references %v, definition %v", ref, def)
	}
	if msg != "2 references to Helper" || c.l.W.Multibuffer() == nil {
		t.Fatalf("%q", msg)
	}
	// the definition key (F12 in dt's keys since keys-fix) still asks the definition
	c.l.W.Run(c.sf, ui.CmdMbBack)
	c.sf.Frame(time.Now())
	c.caret(strings.Index(refsSrc, "\tHelper") + 2)
	k, _ := ui.ParseKey("F12")
	c.sf.Send(k)
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && func() bool { _, def := g.asked(); return len(def) == 0 }(); time.Sleep(2 * time.Millisecond) {
		c.sf.Frame(time.Now())
	}
	if ref, def := g.asked(); len(def) != 1 || len(ref) != 1 {
		t.Fatalf("F12 asked references %v, definition %v", ref, def)
	}
}

// gopls off: no references, and why (gopls-wait 2026-12-01: never the
// index by name). Served by the other window (R49a), the definitions are
// listed, saying so: zz_elsewhere_walk_test.go.
func TestRefsIndexWhileGoplsCannotAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		ls  func(root string) lookup.Answerer
		why string
	}{
		"gopls off": {func(string) lookup.Answerer { return nil }, lookup.ErrOff.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"go.mod": "module p\n", "a.go": refsSrc, "b.go": "package p\n\nvar _ = Helper\n"}
			w := calibWindow(t, "", "a.go", files)
			w.withLookups(c.ls(w.top))
			msg := w.refs(strings.Index(refsSrc, "\tHelper") + 2)
			if !strings.HasPrefix(msg, "no references found to Helper · "+c.why) || w.l.W.Multibuffer() != nil {
				t.Fatalf("%q", msg)
			}
		})
	}
}
