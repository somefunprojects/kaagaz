package lookup_test

// Go to definition while gopls does not hold the worktree (not started,
// dropped idle, or loading it): LookupFast answers by name from the index
// at once, from a walk made now ("walked: gopls loading", Fallback
// NoteByName), with no confirm and gopls not asked (lookup/serve starts it).
// Unsaved buffers, no definition by name, and another process's gopls walk
// first as before. Each by-name test fails on editor (walk-first).

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// loadingLS is gopls loading: DefinitionAsIs refuses (asIs), Definition
// waits until ready is closed (the load), then answers loc or err.
type loadingLS struct {
	root  string
	asIs  error
	ready chan struct{}
	mu    sync.Mutex
	loc   string // "path:line:col", root-relative
	err   error
	defs  int
}

func (g *loadingLS) set(loc string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.loc, g.err = loc, err
}

func (g *loadingLS) asked() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.defs
}

func (g *loadingLS) Definition(ctx context.Context, _ Loc, _ *workspace.Snapshot) (Answer, error) {
	g.mu.Lock()
	g.defs++
	g.mu.Unlock()
	select {
	case <-g.ready:
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		return Answer{}, g.err
	}
	var l Loc
	p := strings.Split(g.loc, ":")
	l.Path = filepath.Join(g.root, filepath.FromSlash(p[0]))
	l.Line, l.Col = atoi(p[1]), atoi(p[2])
	return Answer{Locs: []Loc{l}}, nil
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func (g *loadingLS) DefinitionAsIs(ctx context.Context, at Loc, snap *workspace.Snapshot) (Answer, error) {
	if g.asIs != nil {
		return Answer{}, g.asIs
	}
	return g.Definition(ctx, at, snap)
}

func (g *loadingLS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrOff
}

const bnA = "package p\n\nvar _ = Two\n\nvar _ = Many\n\nfunc f() {\n\tlocal := 1\n\t_ = local\n}\n"

func bnRepo(t *testing.T, asIs error) (*loadingLS, Fast, *workspace.Workspace) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for n, s := range map[string]string{"a.go": bnA, "b.go": "package p\n\nvar Two = 1\n", "c.go": "package p\n\nfunc Many() {}\n",
		"d/d.go": "package d\n\nfunc Many() {}\n", "e.go": "package p\n\nvar Other = 2\n"} {
		p := filepath.Join(top, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	g := &loadingLS{root: top, asIs: asIs, ready: make(chan struct{})}
	return g, New(ws, g).(Fast), ws
}

// put writes name in ws's root.
func put(t *testing.T, ws *workspace.Workspace, name, s string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws.ID().Root, filepath.FromSlash(name)), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func bnAt(line, col int, name string) Request {
	return Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: line, Col: col}, Name: name, Budget: 5 * time.Second}
}

func places(res *Result) string {
	var s []string
	for _, h := range res.Hits {
		s = append(s, h.Path+":"+itoa(h.Line)+":"+itoa(h.Col))
	}
	return strings.Join(s, " ")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// byName: res is the index's answer by name while gopls is away, at once,
// with no confirm, plain NoteByName (" · " the moved first after it): no
// gopls word, no walk word.
func byName(t *testing.T, g *loadingLS, res *Result, conf Confirm, err error, want string) {
	t.Helper()
	switch {
	case err != nil:
		t.Fatal(err)
	case conf != nil || res.Layer != index.LayerIndex || res.Fallback != NoteByName && !strings.HasPrefix(res.Fallback, NoteByName+" · ") || res.Notes[0] != res.Fallback:
		t.Fatalf("not by name with no confirm: confirm %v, %+v", conf != nil, res)
	case slices.ContainsFunc(res.Notes, func(n string) bool { return strings.HasPrefix(n, NoteWalked) || strings.Contains(n, "gopls") }) || NoteByName != "by name":
		t.Fatalf("words: %q", res.Notes)
	case places(res) != want:
		t.Fatalf("hits %q, want %q", places(res), want)
	case g.asked() != 0:
		t.Fatalf("gopls was asked %d times", g.asked())
	}
}

// The three ways gopls is not loaded: never asked here (no walk yet),
// stopped (idle drop), loading the worktree.
func TestZZByNameLoadingAnswers(t *testing.T) {
	for _, c := range []struct {
		name string
		asIs error
		walk bool
	}{
		{"fresh open, no walk yet", &NotAsIs{Why: "gopls not running"}, false},
		{"after the idle drop", &NotAsIs{Why: "gopls not running"}, true},
		{"loading", &NotAsIs{Why: "gopls loading"}, true},
		{"crashed at start", &NotAsIs{Why: "gopls crashed"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, fast, ws := bnRepo(t, c.asIs)
			if c.walk {
				if _, err := ws.Refresh(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			res, conf, err := fast.LookupFast(context.Background(), bnAt(3, 9, "Two"))
			byName(t, g, res, conf, err, "b.go:3:5")
			if res.Fallback != NoteByName { // no gopls word, whatever the as-is reason
				t.Fatalf("word %q, want %q", res.Fallback, NoteByName)
			}
		})
	}
}

// Several by name: the list.
func TestZZByNameLoadingSeveral(t *testing.T) {
	g, fast, _ := bnRepo(t, &NotAsIs{Why: "gopls loading"})
	res, conf, err := fast.LookupFast(context.Background(), bnAt(5, 9, "Many"))
	byName(t, g, res, conf, err, "c.go:3:6 d/d.go:3:6")
}

// R64: the answer reads the disk as it is at the click, not the last walk:
// a definition moved, a file come, the asked file edited and saved since.
func TestZZByNameLoadingFromAWalkNow(t *testing.T) {
	g, fast, ws := bnRepo(t, &NotAsIs{Why: "gopls not running"})
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	put(t, ws, "b.go", "package p\n\n\n\nvar Two = 1\n")
	put(t, ws, "a.go", "package p\n\n// saved\n\nvar _ = Two\n\nvar _ = Many\n")
	put(t, ws, "e.go", "package p\n\nfunc Many() {}\n")
	res, conf, err := fast.LookupFast(context.Background(), bnAt(5, 9, "Two"))
	byName(t, g, res, conf, err, "b.go:5:5")
	res, conf, err = fast.LookupFast(context.Background(), bnAt(7, 9, "Many"))
	byName(t, g, res, conf, err, "c.go:3:6 e.go:3:6 d/d.go:3:6") // a.go's own package first
}

// Walk-first as before: an unsaved buffer (any), no definition by name (a
// local), another process's gopls, gopls answering as is.
func TestZZByNameLoadingWalksFirst(t *testing.T) {
	g, fast, ws := bnRepo(t, &NotAsIs{Why: "gopls not running"})
	close(g.ready)
	g.set("a.go:8:2", nil)
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	unsaved := bnAt(3, 9, "Two")
	unsaved.Dirty = map[string]int64{"e.go": 1}
	for name, c := range map[string]struct {
		r    Request
		asIs error
		word string
	}{
		"unsaved buffer elsewhere": {unsaved, &NotAsIs{Why: "gopls not running"}, "none"}, // none: gopls answered the walk-first
		"unsaved asked file":       {func() Request { r := bnAt(3, 9, "Two"); r.Dirty = map[string]int64{"a.go": 1}; return r }(), &NotAsIs{Why: "gopls loading"}, "walked: unsaved buffer"},
		"a local":                  {bnAt(9, 6, "local"), &NotAsIs{Why: "gopls loading"}, "none"},
		"a local, gopls crashed":   {bnAt(9, 6, "local"), &NotAsIs{Why: "gopls crashed"}, "none"},
		"elsewhere":                {bnAt(3, 9, "Two"), ErrElsewhere, ""},
	} {
		g.asIs = c.asIs
		res, conf, err := fast.LookupFast(context.Background(), c.r)
		if err != nil || conf != nil || res.Fallback == NoteByName {
			t.Fatalf("%s: confirm %v, %v, %+v", name, conf != nil, err, res)
		}
		walked := slices.ContainsFunc(res.Notes, func(n string) bool { return strings.HasPrefix(n, NoteWalked) })
		if c.word == "none" && walked || c.word != "none" && c.word != "" && res.Notes[len(res.Notes)-1] != c.word {
			t.Fatalf("%s: notes %q", name, res.Notes)
		}
	}
}
