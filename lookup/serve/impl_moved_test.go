package serve

// rev-nav-impl BIG 1, end to end: a file changes on disk after the
// lookup's snapshot and gopls answers in its new bytes. The editor's tab
// of it, clean and not yet reloaded, never gets a jump or an excerpt at
// the snapshot's line (another type there): the hit is refused and counted.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
)

const (
	movedB1 = "package p\n\n\ntype Other struct{}\ntype Sq struct{}\n"
	movedB2 = "package p\n\ntype Other struct{}\ntype Sq struct{}\n" // Sq now at line 4, where Other was
)

type movingGopls struct {
	implGopls
	kind lookup.Kind
}

func (g *movingGopls) move() ([]lookup.Loc, error) {
	if err := os.WriteFile(filepath.Join(g.root, "b.go"), []byte(movedB2), 0o644); err != nil {
		return nil, err
	}
	return []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: 4, Col: 6}}, nil
}

func (g *movingGopls) Implementations(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	locs, err := g.move()
	return lookup.Answer{Locs: locs}, err
}

func (g *movingGopls) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	locs, err := g.move()
	return lookup.Answer{Locs: locs}, err
}

func TestImplMovedOnDiskDuringTheLookup(t *testing.T) {
	for _, cmd := range []string{ui.CmdImplementations, ui.CmdReferences} {
		t.Run(cmd, func(t *testing.T) {
			c := calibWindow(t, "", "a.go", map[string]string{
				"go.mod": "module p\n", "a.go": implSrc + "\nvar _ = Sq{}\n", "b.go": movedB1,
			})
			if err := c.l.W.Open(c.sf, "b.go", nil); err != nil { // a clean tab of the old bytes
				t.Fatal(err)
			}
			if err := c.l.W.Open(c.sf, "a.go", nil); err != nil {
				t.Fatal(err)
			}
			for range 50 {
				c.sf.Frame(time.Now())
			}
			// setup: b.go's tab has read its old bytes (a starved scheduler had not: "b.go
			// ready" came after the lookup, -cpu 1)
			for end := time.Now().Add(10 * time.Second); c.l.Busy() && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
				c.sf.Frame(time.Now())
			}
			g := &movingGopls{implGopls: implGopls{refsGopls: refsGopls{root: c.top}}}
			c.withBudget(g)
			off := strings.Index(implSrc, "Shape") + 1
			run := c.impl
			if cmd == ui.CmdReferences {
				off = len(implSrc) + strings.Index("\nvar _ = Sq{}\n", "Sq") + 1
				run = c.refs
			}
			msg := run(off)
			// run returns the first message that is not progress; the review's watcher sees
			// the write to b.go too and its notice came first on a loaded machine (2 land
			// tries, 2026-12-05). The answer is the lookup's own count of what it did not show;
			// a jump or an excerpt instead still fails below.
			for end := time.Now().Add(10 * time.Second); !strings.Contains(msg, "not shown") && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
				c.sf.Frame(time.Now())
				msg = c.l.W.Message()
			}
			if c.l.W.Summary().File == "b.go" || c.l.W.Multibuffer() != nil || !strings.Contains(msg, "1 not shown: changed") {
				t.Fatalf("in %s: %q", c.l.W.Summary().File, msg)
			}
		})
	}
}
