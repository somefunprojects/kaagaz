package serve

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// revFeedRepo is a git worktree with files, a real front and a feed whose
// unsaved buffers the test sets. Skips without ~/go/bin/gopls.
func revFeedRepo(t *testing.T, files map[string]string) (root string, l wire.Lookups, setBufs func(...ui.Unsaved), put func(name, s string)) {
	t.Helper()
	home, _ := os.UserHomeDir()
	bin := filepath.Join(home, "go", "bin", "gopls")
	if _, err := os.Stat(bin); err != nil {
		t.Skip("gopls not installed at ~/go/bin/gopls")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put = func(name, s string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for n, s := range files {
		put(n, s)
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ctx := context.Background()
	ws, err := workspace.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		fr.Shutdown(c)
	})
	var mu sync.Mutex
	var bufs []ui.Unsaved
	setBufs = func(u ...ui.Unsaved) { mu.Lock(); bufs = u; mu.Unlock() }
	f := &feed{bufs: func() []ui.Unsaved { mu.Lock(); defer mu.Unlock(); return bufs }, ov: fr, root: root}
	return root, lookupwire.New(lookup.New(ws, fr), f.sync), setBufs, put
}

func hitsOf(v wire.LookupResult) string {
	var s []string
	for _, g := range v.Groups {
		for _, h := range g.Hits {
			st := ""
			if h.Stale {
				st = " stale"
			}
			s = append(s, fmt.Sprintf("%s:%d%s", h.Path, h.Line, st))
		}
	}
	return strings.Join(s, " ")
}

const (
	revTypes = "package lib\n\ntype A struct{}\n\nfunc (A) Close() {}\n\ntype B struct{}\n\nfunc (B) Close() {}\n"
	// line 4 holds a.Close, line 5 b.Close on disk
	revUseDisk = "package lib\n\nfunc use(a A, b B) {\n\ta.Close()\n\tb.Close()\n}\n"
	revOther   = "package lib\n\nfunc onlyA(a A) { a.Close() }\n\nfunc onlyB(b B) { b.Close() }\n"
)

// BIG. A Close the front refuses is never tried again: the feed forgets the
// path, the front keeps the overlay (and replays it to every later gopls),
// so gopls answers from text the editor no longer has, with no note. Here
// the package directory is away for a moment (a branch switch and back, or
// an agent's git mv and back) while the person closes the unsaved buffer
// without saving: Close fails to route the path, and after the directory
// is back gopls still sees the unsaved line 5 in pkg/use.go, which the disk
// does not hold.
func TestZZRevFeedCloseFailureLeavesOverlay(t *testing.T) {
	root, l, setBufs, _ := revFeedRepo(t, map[string]string{
		"go.mod": "module example.com/lib\n\ngo 1.21\n", "pkg/lib.go": feedLib, "pkg/use.go": feedUse,
	})
	ctx := context.Background()
	refs := func(want string, d time.Duration) (string, wire.LookupResult) {
		t.Helper()
		var got string
		var v wire.LookupResult
		for end := time.Now().Add(d); ; {
			var err error
			v, err = l.Refs(ctx, wire.SymbolRequest{Name: "WarmA"})
			var lines []string
			for _, g := range v.Groups {
				for _, h := range g.Hits {
					if h.Path == "pkg/use.go" {
						lines = append(lines, fmt.Sprint(h.Line))
					}
				}
			}
			got = strings.Join(lines, ",")
			if err == nil && v.Layer == wire.LayerGopls && got == want {
				return got, v
			}
			if time.Now().After(end) {
				return fmt.Sprintf("%v %s %s", err, v.Layer, got), v
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	if got, v := refs("3", 60*time.Second); got != "3" {
		t.Fatalf("disk refs: %s %q", got, v.Notes)
	}
	setBufs(ui.Unsaved{Path: "pkg/use.go", Text: snap("package lib\n\nvar Y = 1\n")})
	if got, v := refs("", 20*time.Second); got != "" {
		t.Fatalf("unsaved refs: %s %q", got, v.Notes)
	}
	away := filepath.Join(root, "pkg_away")
	if err := os.Rename(filepath.Join(root, "pkg"), away); err != nil {
		t.Fatal(err)
	}
	setBufs() // closed without saving while the directory is away
	_, _ = l.Refs(ctx, wire.SymbolRequest{Name: "WarmA"})
	if err := os.Rename(away, filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	if got, v := refs("3", 15*time.Second); got != "3" {
		t.Fatalf("after the buffer closed unsaved and the directory came back: refs in pkg/use.go %q, want 3 (disk); stale %v notes %q", got, v.Stale, v.Notes)
	}
}
