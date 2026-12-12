package lookup_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/wire"
)

const aGo = `package m

type ItemID int

type ItemIDs []ItemID

func Use() ItemID { return 0 } // ItemID

var s = "ItemID"
`

const aTest = `package m

func TestUse() { var _ ItemID }
`

var tree = map[string]string{
	"go.mod":    "module example.com/m\n\ngo 1.26\n",
	"a.go":      aGo,
	"a_test.go": aTest,
	"README.md": "ItemID is documented here\n",
}

type fx struct {
	t    *testing.T
	root string // realpath
	ws   *workspace.Workspace
	ls   *fakels.LS
	svc  Service
}

func newFx(t *testing.T, extra map[string]string) *fx {
	t.Helper()
	dir := t.TempDir()
	fixture.MainRepo(t, dir)
	fixture.Write(t, dir, tree)
	fixture.Write(t, dir, extra)
	fixture.Age(t, dir)
	return openFx(t, dir, &fakels.LS{})
}

func openFx(t *testing.T, dir string, ls *fakels.LS) *fx {
	t.Helper()
	ws, err := workspace.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	var a Answerer
	if ls != nil {
		a = ls
	}
	s := New(ws, a)
	return &fx{t: t, root: ws.ID().Root, ws: ws, ls: ls, svc: s}
}

// at finds the nth (0-based) occurrence of needle on line in file content c.
func at(t *testing.T, c string, line int, needle string, nth int) int {
	t.Helper()
	l := strings.Split(c, "\n")[line-1]
	off := 0
	for i := 0; ; i++ {
		j := strings.Index(l[off:], needle)
		if j < 0 {
			t.Fatalf("%q not on line %d", needle, line)
		}
		if i == nth {
			return off + j + 1
		}
		off += j + len(needle)
	}
}

func (f *fx) loc(rel string, line, col int) Loc {
	return Loc{Path: filepath.Join(f.root, filepath.FromSlash(rel)), Line: line, Col: col}
}

func (f *fx) ans(locs ...Loc) fakels.Reply {
	return fakels.Reply{Answer: Answer{Locs: locs, Build: "darwin/arm64"}}
}

func (f *fx) lookup(r Request) *Result {
	f.t.Helper()
	if r.Budget == 0 {
		r.Budget = 5 * time.Second
	}
	res, err := f.svc.Lookup(context.Background(), r)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *fx) defAt(line, col int) *Result {
	return f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: line, Col: col}})
}

func hitsString(res *Result) string {
	var b strings.Builder
	for _, h := range res.Hits {
		fmt.Fprintf(&b, "%s:%d:%d %s", h.Path, h.Line, h.Col, h.Group)
		if h.Stale {
			b.WriteString(" stale")
		}
		if h.External {
			b.WriteString(" external")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func hasNote(res *Result, sub string) bool {
	for _, n := range res.Notes {
		if strings.Contains(n, sub) {
			return true
		}
	}
	return false
}

// §8.1
func TestSearchIsIndexOnly(t *testing.T) {
	f := newFx(t, nil)
	res := f.lookup(Request{Kind: KindSearch, Query: index.Query{Pattern: "ItemID"}, Budget: 0})
	snap, _ := f.ws.Refresh(context.Background())
	want, _ := index.Text(context.Background(), snap, index.Query{Pattern: "ItemID"})
	if res.Layer != index.LayerIndex || res.Counts != want.Counts || len(f.ls.Calls()) != 0 {
		t.Fatalf("layer %s counts %v want %v calls %v", res.Layer, res.Counts, want.Counts, f.ls.Calls())
	}
}

// §8.2
func TestDefByGopls(t *testing.T) {
	f := newFx(t, nil)
	col := at(t, aGo, 7, "ItemID", 0)
	f.ls.On("def", f.loc("a.go", 7, col), f.ans(f.loc("a.go", 3, 6), f.loc("a_test.go", 3, at(t, aTest, 3, "ItemID", 0)), f.loc("a.go", 9, at(t, aGo, 9, "ItemID", 0))))
	res := f.defAt(7, col)
	if res.Layer != index.LayerLanguageServer || res.Fallback != "" {
		t.Fatalf("layer %s fallback %q", res.Layer, res.Fallback)
	}
	got := hitsString(res)
	want := "a.go:3:6 code\na.go:9:10 code stale\na_test.go:3:24 tests\n"
	if got != want {
		t.Fatalf("hits\n%s\nwant\n%s", got, want)
	}
	if !res.Hits[0].Classified || res.Hits[0].Text != "type ItemID int" || !res.Stale {
		t.Fatalf("%+v", res.Hits[0])
	}
}

// §8.3, as of 2026-12-01: each gopls failure is a refusal saying why, no
// hits; the layer is gopls's only where gopls itself answered.
func TestErrorsFallBack(t *testing.T) {
	cases := []struct {
		err   error
		want  string
		layer index.Layer
	}{
		{ErrOff, "gopls off for this repo", ""},
		{&RetryError{Reason: "crashed"}, "gopls crashed", ""},
		{fmt.Errorf("wrapped: %w", ErrRetry), "gopls restarting", ""},
		{ErrNoFolder, "not in a Go module", ""},
		{ErrNoIdent, "not a Go identifier here (comment or string?)", index.LayerLanguageServer},
		{errors.New(strings.Repeat("x", 100)), "gopls error: " + strings.Repeat("x", 80), index.LayerLanguageServer},
	}
	for _, c := range cases {
		f := newFx(t, nil)
		f.ls.Any = &fakels.Reply{Err: c.err}
		res := f.defAt(3, 6)
		if res.Layer != c.layer || res.Fallback != c.want || len(res.Hits) != 0 || res.Counts != [index.NumGroups]int{} {
			t.Errorf("%v: layer %s fallback %q counts %v", c.err, res.Layer, res.Fallback, res.Counts)
		}
	}
	f := openFx(t, newFx(t, nil).root, nil)
	if res := f.defAt(3, 6); res.Fallback != "gopls off for this repo" {
		t.Fatal(res.Fallback)
	}
}

// §8.4, as of 2026-12-01: past the budget the answer is "not ready",
// never the index's; a budget of 0 is wire.DefaultBudget, for positions
// and names alike.
func TestBudget(t *testing.T) {
	f := newFx(t, nil)
	f.ls.Any = &fakels.Reply{Block: true}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Budget: 20 * time.Millisecond})
	c := f.ls.Calls()
	if !res.TimedOut || res.Fallback != "gopls not ready within 20ms: ask again" || res.Layer != "" || len(res.Hits) != 0 || len(c) != 1 || !c[0].Cancelled {
		t.Fatalf("%+v %+v", res, c)
	}
	f.ls.Any = &fakels.Reply{Err: ErrOff}
	for _, k := range []Kind{KindDef, KindRefs} { // fakels has no implementations
		n := len(f.ls.Calls())
		if _, err := f.svc.Lookup(context.Background(), Request{Kind: k, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}}); err != nil {
			t.Fatal(err)
		}
		c := f.ls.Calls()
		if len(c) <= n || !c[n].Deadline {
			t.Fatalf("%v: no deadline", k)
		}
		if b := time.Duration(c[n].Budget * float64(time.Second)); b > wire.DefaultBudget || b < wire.DefaultBudget-time.Minute/6 {
			t.Errorf("%v: budget %v, want %v", k, b, wire.DefaultBudget)
		}
	}
}

// §8.5
func TestGuard(t *testing.T) {
	f := newFx(t, map[string]string{
		".gitignore":                         "gen/\n.claude/\n",
		"gen/z.go":                           "package gen\n\nvar _ ItemID\n",
		".claude/worktrees/x/.git":           "gitdir: /nowhere\n",
		".claude/worktrees/x/a.go":           aGo,
		"deleted.go":                         aGo,
		"nested/.git/HEAD":                   "ref: refs/heads/main\n",
		"nested/a.go":                        aGo,
		"vendor_outside_placeholder/keep.md": "x",
	})
	if err := os.Remove(filepath.Join(f.root, "deleted.go")); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(filepath.Dir(f.root), "sibling", "a.go")
	goroot := t.TempDir()
	goroot, _ = filepath.EvalSymlinks(goroot)
	fixture.Write(t, goroot, map[string]string{"src/fmt/print.go": "package fmt\n\nfunc Println() {}\n"})
	SetGoEnv(f.svc, goroot, "")
	upper := Loc{Path: strings.ToUpper(f.root[:len(f.root)-2]) + f.root[len(f.root)-2:] + "/a.go", Line: 3, Col: 6}
	locs := []Loc{
		f.loc("a.go", 3, 6), upper,
		{Path: sibling, Line: 1, Col: 1},
		f.loc(".claude/worktrees/x/a.go", 3, 6),
		f.loc("gen/z.go", 3, 7),
		f.loc("deleted.go", 3, 6),
		f.loc("nested/a.go", 3, 6),
		{Path: "/etc/hosts", Line: 1, Col: 1},
		{Path: filepath.Join(goroot, "src/fmt/print.go"), Line: 3, Col: 6},
	}
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: locs, Build: "darwin/arm64"}}
	dirty := map[string]int64{".claude/worktrees/x/a.go": 1}
	for _, kind := range []Kind{KindDef, KindRefs} {
		res := f.lookup(Request{Kind: kind, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Dirty: dirty})
		// the root spelled in another case is outside, as ui's names
		// (internal/fileid) have it, even where the volume ignores case
		wantHits := 1
		ext := 0
		for _, h := range res.Hits {
			if h.External {
				ext++
				if h.Text != "func Println() {}" {
					t.Errorf("external text %q", h.Text)
				}
			}
		}
		wantExt := 1 // every kind (R75 #6 amended 2026-12-02: refs and implementations name outside files too)
		if ext != wantExt || len(res.Hits) != wantHits+wantExt || !res.Partial {
			t.Errorf("%v: hits\n%s ext %d notes %q", kind, hitsString(res), ext, res.Notes)
		}
		// a gitignored hit is counted, never listed (R49b)
		wantDropped := 8 - wantExt
		if res.Dropped != wantDropped || !hasNote(res, "not in the worktree's files now") || !hasNote(res, "outside the worktree") || !hasNote(res, "1 dropped: in a gitignored file") {
			t.Errorf("%v: dropped %d want %d notes %q", kind, res.Dropped, wantDropped, res.Notes)
		}
	}
}

// §8.6
func TestExternal(t *testing.T) {
	f := newFx(t, nil)
	if External(f.svc, "/etc/hosts") {
		t.Fatal("no roots: nothing is external")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	gr := filepath.Join(base, "go")
	fixture.Write(t, base, map[string]string{
		"go/src/a.go":    "package a\n",
		"gofoo/src/b.go": "package b\n",
	})
	if err := os.Symlink(filepath.Join(base, "gofoo/src/b.go"), filepath.Join(gr, "out.go")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "golink")
	if err := os.Symlink(gr, link); err != nil {
		t.Fatal(err)
	}
	SetGoEnv(f.svc, RealRoot(link), "")
	for _, p := range []string{filepath.Join(gr, "src/a.go"), filepath.Join(link, "src/a.go")} {
		if !External(f.svc, p) {
			t.Fatalf("%s: not external", p)
		}
	}
	for _, p := range []string{"/etc/hosts", "src/a.go", filepath.Join(base, "gofoo/src/b.go"),
		filepath.Join(gr, "out.go"), filepath.Join(gr, "src"), filepath.Join(f.root, "a.go")} {
		if External(f.svc, p) {
			t.Errorf("%s: external", p)
		}
	}
	// GOROOT inside GOMODCACHE (GOTOOLCHAIN)
	SetGoEnv(f.svc, "", base)
	if !External(f.svc, filepath.Join(gr, "src/a.go")) {
		t.Fatal("under GOMODCACHE")
	}
	SetGoEnv(f.svc, RealRoot(""), "")
	if External(f.svc, filepath.Join(gr, "src/a.go")) {
		t.Fatal("empty GOROOT")
	}
}

// §8.7
func TestTwoWorktreesOneFake(t *testing.T) {
	main := t.TempDir()
	fixture.MainRepo(t, main)
	fixture.Write(t, main, tree)
	wt := filepath.Join(t.TempDir(), "wt")
	fixture.Write(t, wt, map[string]string{"go.mod": tree["go.mod"], "a.go": strings.Replace(aGo, "type ItemID int", "type ItemID string", 1)})
	fixture.LinkedWorktree(t, main, wt, "wt")
	fixture.Age(t, main)
	fixture.Age(t, wt)
	ls := &fakels.LS{}
	a, b := openFx(t, main, ls), openFx(t, wt, ls)
	both := []Loc{a.loc("a.go", 3, 6), b.loc("a.go", 3, 6)}
	ls.Any = &fakels.Reply{Answer: Answer{Locs: both}}
	for _, f := range []*fx{a, b} {
		res := f.defAt(3, 6)
		if len(res.Hits) != 1 || !strings.HasPrefix(res.Hits[0].Text, "type ItemID") || res.Dropped != 1 {
			t.Fatalf("%s: %s %q", f.root, hitsString(res), res.Notes)
		}
	}
	if a.defAt(3, 6).Hits[0].Text == b.defAt(3, 6).Hits[0].Text {
		t.Fatal("each worktree's own text")
	}
}

// §8.8
func TestFreshness(t *testing.T) {
	f := newFx(t, map[string]string{"b.go": "package m\n\nvar _ ItemID\n"})
	ask := f.loc("a.go", 3, 6)
	def := f.loc("a.go", 3, 6)
	b := f.loc("b.go", 3, 7)
	type step struct {
		name  string
		locs  []Loc
		dirty map[string]int64
		stale string // per hit: "f" fresh, "s" stale
	}
	steps := []step{
		{"fresh", []Loc{def, b}, nil, "ff"},
		{"ItemIDs at an ItemID hit", []Loc{f.loc("a.go", 5, 6)}, nil, "s"},
		{"hit in a dirty file", []Loc{def, b}, map[string]int64{"b.go": 3}, "fs"},
		{".md dirty changes nothing", []Loc{def, b}, map[string]int64{"README.md": 1}, "ff"},
		{"unconverted columns", []Loc{{Path: def.Path, Line: 3, Col: 6, Unconverted: true}}, nil, "s"},
	}
	for _, s := range steps {
		f.ls.On("refs", ask, fakels.Reply{Answer: Answer{Locs: s.locs, Build: "darwin/arm64"}})
		res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Dirty: s.dirty})
		got := ""
		for _, h := range res.Hits {
			if h.Stale {
				got += "s"
				if h.Classified {
					t.Errorf("%s: stale hit classified", s.name)
				}
			} else {
				got += "f"
			}
		}
		if got != s.stale || res.Stale != strings.Contains(s.stale, "s") {
			t.Errorf("%s: %q want %q notes %q", s.name, got, s.stale, res.Notes)
		}
	}
}

// §8.9
func TestCoverage(t *testing.T) {
	f := newFx(t, map[string]string{
		"x_windows.go":      "package m\n",
		"y.go":              "//go:build linux\n\npackage m\n",
		"z_darwin_arm64.go": "package m\n",
		"testdata/t.go":     "package t\n",
		"_old/o.go":         "package o\n",
		".cache/c.go":       "package c\n",
		"sub/go.mod":        "module example.com/sub\n",
		"sub/s.go":          "package sub\n",
		"used/go.mod":       "module example.com/used\n",
		"used/u.go":         "package used\n",
	})
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("a.go", 3, 6)}, Build: "darwin/arm64"}}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
	// .cache/c.go _old/o.go testdata/t.go; sub/s.go used/u.go; x_windows.go y.go
	if res.NotCovered != 7 || !res.Partial {
		t.Fatalf("not covered %d, want 7: %q", res.NotCovered, res.Notes)
	}
	for _, n := range []string{"gopls: darwin/arm64 only; 2 files not searched", "3 files in testdata/", "2 files in nested modules outside go.work not searched"} {
		if !hasNote(res, n) {
			t.Errorf("note %q missing: %q", n, res.Notes)
		}
	}
	fixture.Write(t, f.root, map[string]string{"go.work": "go 1.26\n\nuse (\n\t.\n\t./used\n)\n"})
	f.ls.Any.Answer.Build = ""
	res = f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
	// .cache/c.go _old/o.go testdata/t.go; sub/s.go (used/ is in go.work);
	// x_windows.go y.go z_darwin_arm64.go (no build known)
	if want := 7; res.NotCovered != want || !hasNote(res, "3 files in testdata/") ||
		!hasNote(res, "1 files in nested modules outside go.work not searched") {
		t.Fatalf("with go.work, Build \"\": %d not covered, want %d: %q", res.NotCovered, want, res.Notes)
	}
}

// R49b: the narrowed promise is said once when the front counted Go files
// it cannot feed gopls, and only then.
func TestUnfedNote(t *testing.T) {
	f := newFx(t, nil)
	for _, n := range []int{0, 3} {
		f.ls.Any = &fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("a.go", 3, 6)}, Build: "darwin/arm64", Unfed: n}}
		res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
		said := 0
		for _, note := range res.Notes {
			if strings.HasPrefix(note, NoteUnfed) {
				said++
			}
		}
		if res.Layer != index.LayerLanguageServer || said != min(n, 1) || n > 0 && !hasNote(res, "(3 here)") {
			t.Errorf("Unfed %d: layer %s notes %q", n, res.Layer, res.Notes)
		}
	}
}

// §8.10
func TestCut(t *testing.T) {
	f := newFx(t, map[string]string{".gitignore": "gen/\n", "gen/z.go": "package gen\n\nvar _ ItemID\n"})
	var locs []Loc
	for i := 0; i < 3000; i++ {
		locs = append(locs, f.loc("a.go", 3, 6), f.loc("gen/z.go", 3, 7))
	}
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: locs, Build: "darwin/arm64"}}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Limit: 10})
	if res.Counts[index.GroupCode] != 3000 || res.Dropped != 3000 || len(res.Hits) != 10 || !res.Truncated {
		t.Fatalf("counts %v dropped %d hits %d truncated %v", res.Counts, res.Dropped, len(res.Hits), res.Truncated)
	}
}

// §8.11
func TestRequestsAndIndexLayer(t *testing.T) {
	f := newFx(t, map[string]string{"b.go": "package m\n\nfunc (ItemID) Two() {}\n\ntype T struct{}\n\nfunc (T) Two() {}\n"})
	ctx := context.Background()
	bad := []Request{
		{Kind: KindSearch},
		{Kind: KindSearch, Query: index.Query{Pattern: "x"}, Limit: 3},
		{Kind: KindSearch, Query: index.Query{Pattern: "x"}, Name: "x"},
		{Kind: KindRefs},
		{Kind: KindDef, Name: "x", Query: index.Query{Pattern: "x"}},
		{Kind: KindDef, Pos: &Pos{Path: "../x.go", Line: 1, Col: 1}},
		{Kind: KindDef, Pos: &Pos{Path: "/etc/hosts", Line: 1, Col: 1}},
		{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 0, Col: 1}},
	}
	for _, r := range bad {
		if _, err := f.svc.Lookup(ctx, r); err == nil {
			t.Errorf("%+v: no error", r)
		}
	}
	// Name with one def goes to gopls at its position.
	f.ls.On("def", f.loc("a.go", 3, 6), f.ans(f.loc("a.go", 3, 6)))
	if res := f.lookup(Request{Kind: KindDef, Name: "m.ItemID"}); res.Layer != index.LayerLanguageServer || len(res.Hits) != 1 || res.Stale {
		t.Fatalf("by name: %+v", res)
	}
	// Two defs: the index answers, naming them.
	if res := f.lookup(Request{Kind: KindDef, Name: "Two"}); res.Layer != index.LayerIndex || !strings.HasPrefix(res.Fallback, "2 definitions named Two: b.go:3:15 b.go:7:10") {
		t.Fatalf("two defs: %q", res.Fallback)
	}
	// Two defs, refs: the candidates too, said to be the definitions.
	if res := f.lookup(Request{Kind: KindRefs, Name: "Two"}); res.Layer != index.LayerIndex || len(res.Hits) != 2 || !hasNote(res, NoteCandidates) {
		t.Fatalf("two defs, refs: %+v", res)
	}
	// A non-Go file: a refusal.
	if res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "README.md", Line: 1, Col: 1}}); res.Fallback != "no language server for .md" || res.Layer != "" || len(res.Hits) != 0 {
		t.Fatalf("md: %q", res.Fallback)
	}
	// A position is a buffer position (R68): in a dirty file gopls, fed
	// that text, answers.
	if res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Name: "ItemID", Dirty: map[string]int64{"a.go": 1}}); res.Layer != index.LayerLanguageServer {
		t.Fatalf("buffer position in a dirty file: %+v", res)
	}
	// gopls off at a buffer position: a refusal, never the index by the name sent.
	f.ls.Any = &fakels.Reply{Err: ErrOff}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Name: "ItemID", Dirty: map[string]int64{"a.go": 1}})
	if res.Layer != "" || len(res.Hits) != 0 || res.Fallback != ErrOff.Error() {
		t.Fatalf("gopls off: %+v", res)
	}
	res = f.lookup(Request{Kind: KindSearch, Query: index.Query{Pattern: "zzz-no-hit"}, Dirty: map[string]int64{"new.go": 1}})
	if !res.Stale || !hasNote(res, "1 unsaved files not searched") {
		t.Fatalf("dirty without hits: %+v", res)
	}
}

// A directory that became another worktree after the answer: its hit is dropped (the refresh after the answer no longer holds it). Changed itself needs the fence to move between that refresh and the fence (a race); the index tests cover Changed.
func TestNestedAfterAnswer(t *testing.T) {
	f := newFx(t, map[string]string{"sub/a.go": aGo})
	f.ls.On("def", f.loc("a.go", 3, 6), fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("sub/a.go", 3, 6)}}})
	// sub becomes another worktree after the answer: the fake answers,
	// then the fence sees the .git (the snapshot was taken before).
	f.ls.Any = nil
	fixture.Write(t, f.root, map[string]string{"sub/.git": "gitdir: /nowhere\n"})
	res := f.defAt(3, 6)
	// The new refresh no longer holds sub/a.go: the hit is dropped as outside.
	if res.Dropped != 1 || len(res.Hits) != 0 {
		t.Fatalf("%+v", res)
	}
}

// R67a: by name, a definition in an unsaved file is not sent to gopls (it
// would read the saved position in other text); the index answers and the
// fallback names the file. Def and refs alike.
func TestNameDefInUnsavedFileSkipsGopls(t *testing.T) {
	for _, kind := range []Kind{KindDef, KindRefs} {
		f := newFx(t, nil)
		f.ls.Any = &fakels.Reply{Err: errors.New("gopls asked")}
		res := f.lookup(Request{Kind: kind, Name: "ItemID", Dirty: map[string]int64{"a.go": 1}})
		if n := len(f.ls.Calls()); n != 0 {
			t.Errorf("%v: gopls asked %d times: %v", kind, n, f.ls.Calls())
		}
		if res.Layer != index.LayerIndex || len(res.Hits) == 0 {
			t.Errorf("%v: layer %s hits %d", kind, res.Layer, len(res.Hits))
		}
		if res.Fallback != "a.go"+NoteUnsavedDef {
			t.Errorf("%v: fallback %q", kind, res.Fallback)
		}
	}
}
