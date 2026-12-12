package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// lookupEditor is an editor that answers lookups only.
type lookupEditor struct {
	*wire.Hub
	mu   sync.Mutex
	syms []wire.SymbolRequest
	srch []wire.SearchRequest
	res  wire.LookupResult
}

func (e *lookupEditor) Show(context.Context, wire.ShowRequest) (wire.ViewInfo, error) {
	return wire.ViewInfo{}, wire.ErrUnsupported
}
func (e *lookupEditor) Resolve(context.Context, wire.ResolveRequest) (wire.Resolution, error) {
	return wire.Resolution{}, wire.ErrUnsupported
}
func (e *lookupEditor) Files(context.Context, wire.FilesRequest) ([]wire.FileResult, error) {
	return nil, wire.ErrUnsupported
}

func (e *lookupEditor) Comment(context.Context, wire.CommentRequest) (wire.CommentInfo, error) {
	return wire.CommentInfo{}, wire.ErrUnsupported
}
func (e *lookupEditor) Search(_ context.Context, r wire.SearchRequest) (wire.LookupResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.srch = append(e.srch, r)
	return e.res, nil
}
func (e *lookupEditor) sym(r wire.SymbolRequest) (wire.LookupResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.syms = append(e.syms, r)
	if r.Name == "Missing" {
		return wire.LookupResult{}, wire.Errorf(wire.CodeBadRequest, "no such thing")
	}
	return e.res, nil
}
func (e *lookupEditor) Refs(_ context.Context, r wire.SymbolRequest) (wire.LookupResult, error) {
	return e.sym(r)
}
func (e *lookupEditor) Def(_ context.Context, r wire.SymbolRequest) (wire.LookupResult, error) {
	return e.sym(r)
}

// serveFake serves ed on a socket in a fresh directory and returns dt's
// environment for it.
func serveFake(t *testing.T, ed wire.Editor) (map[string]string, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "dtl") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "e.sock")
	ln, err := sock.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { wire.ServeListener(ctx, ln, ed, wire.Options{Peer: "fake"}); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return map[string]string{sock.EnvSocket: ln.Addr()}, dir
}

func runDt(env map[string]string, cwd string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	ce := clientEnv{getenv: func(k string) string { return env[k] }, cwd: cwd, stdin: strings.NewReader(""), stdout: &out, stderr: &errb}
	code := runClient(args, ce)
	return code, out.String(), errb.String()
}

func goplsAnswer() wire.LookupResult {
	return wire.LookupResult{
		Layer: wire.LayerGopls, Build: "darwin/arm64",
		Groups: []wire.HitGroup{
			{Group: "code", Count: 3, Hits: []wire.LookupHit{
				{Path: "ui/control.go", Line: 41, Col: 6, Text: "type Control struct {", Group: "code", Classified: true},
				{Path: "ui/loop.go", Line: 12, Col: 9, Text: "\tctl *Control", Group: "code", Classified: true},
				{Path: "ui/x.go", Line: 3, Col: 14, Text: "var _ = Control\u202e{}", Group: "code", Stale: true, ColsUnconverted: true},
			}},
			{Group: "tests", Count: 1, Hits: []wire.LookupHit{{Path: "ui/control_test.go", Line: 7, Col: 2, Text: "c := &Control{}", Group: "tests", Test: true}}},
			{Group: "strings and comments", Hits: []wire.LookupHit{}},
		},
		Dropped:    2,
		Partial:    true,
		Stale:      true,
		NotCovered: 3,
		Notes:      []string{"gopls: darwin/arm64 only; 3 files not searched", "2 dropped: in a gitignored file"},
		Checked:    time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC),
	}
}

func TestDtRefsText(t *testing.T) {
	ed := &lookupEditor{Hub: wire.NewHub(nil), res: goplsAnswer()}
	env, dir := serveFake(t, ed)
	code, out, errs := runDt(env, dir, "refs", "Control", "--limit", "50", "--budget-ms=2000")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	want := `code (3)
ui/control.go:41:6: type Control struct {
ui/loop.go:12:9: 	ctl *Control
ui/x.go:3:14: var _ = Control\u{202e}{}  [stale]  [col in UTF-16, unchecked]
tests (1)
ui/control_test.go:7:2: c := &Control{}
note: gopls: darwin/arm64 only; 3 files not searched
note: 2 dropped: in a gitignored file
answered by gopls (darwin/arm64; 3 files not covered; 2 dropped; stale: not proved fresh)
`
	if out != want {
		t.Fatalf("output:\n%s\nwant:\n%s", out, want)
	}
	r := ed.syms[0]
	if r != (wire.SymbolRequest{Name: "Control", Limit: 50, BudgetMS: 2000}) {
		t.Fatalf("request: %+v", r)
	}
}

func TestDtDefByNameFallbackAndExternal(t *testing.T) {
	ed := &lookupEditor{Hub: wire.NewHub(nil), res: wire.LookupResult{
		Layer: wire.LayerIndex, Fallback: "gopls slow (>10s)",
		Groups: []wire.HitGroup{{Group: "code", Count: 1, Hits: []wire.LookupHit{
			{Path: "/usr/local/go/src/fmt/print.go", Line: 272, Col: 6, Text: "func Println(a ...any) (n int, err error) {", External: true}}}},
		Notes: []string{"gopls slow (>10s)"},
	}}
	env, dir := serveFake(t, ed)
	code, out, errs := runDt(env, dir, "def", "fmt.Println")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	want := "code (1)\n/usr/local/go/src/fmt/print.go:272:6: func Println(a ...any) (n int, err error) {  [external, read-only]\nanswered by index: gopls slow (>10s)\n"
	if out != want {
		t.Fatalf("output:\n%q\nwant:\n%q", out, want)
	}
	if r := ed.syms[0]; r != (wire.SymbolRequest{Name: "fmt.Println"}) {
		t.Fatalf("request: %+v", r)
	}
	// an error from the editor is said, escaped, exit 1
	if code, _, errs := runDt(env, dir, "def", "Missing"); code != exitEditor || !strings.Contains(errs, "no such thing") {
		t.Fatalf("error: %d %q", code, errs)
	}
}

func TestDtSearchJSON(t *testing.T) {
	res := goplsAnswer()
	res.Layer = wire.LayerIndex
	ed := &lookupEditor{Hub: wire.NewHub(nil), res: res}
	env, dir := serveFake(t, ed)
	code, out, errs := runDt(env, dir, "search", "-e", "--json", "-i", "Contr.l", "--limit", "3")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if s := ed.srch[0]; s != (wire.SearchRequest{Pattern: "Contr.l", Regexp: true, IgnoreCase: true, Limit: 3}) {
		t.Fatalf("request: %+v", s)
	}
	if strings.ContainsRune(out, '\u202e') || !strings.Contains(out, "\\u202e") {
		t.Fatalf("a bidi control reached the terminal raw: %q", out)
	}
	var back wire.LookupResult
	if err := json.Unmarshal([]byte(out), &back); err != nil {
		t.Fatal(err)
	}
	if back.Groups[0].Hits[2].Text != "var _ = Control\u202e{}" || back.Layer != "index" || back.Dropped != 2 {
		t.Fatalf("JSON does not round-trip: %+v", back)
	}
	// "--" lets a pattern start with a dash
	if code, _, errs := runDt(env, dir, "search", "--", "-x"); code != exitOK || ed.srch[1].Pattern != "-x" {
		t.Fatalf("dash pattern: %d %s %+v", code, errs, ed.srch)
	}
}

func TestDtLookupUsage(t *testing.T) {
	env := map[string]string{sock.EnvSocket: "/nonexistent/dt.sock"}
	for _, args := range [][]string{
		{"search"},
		{"search", "a", "b"},
		{"search", "a", "--budget-ms", "5"},
		{"search", "a", "--limit"},
		{"search", "a", "--limit", "-1"},
		{"refs"},
		{"refs", "a", "b"},
		{"def", "T", "-e"},
		{"def", "T", "--limit=x"},
	} {
		if code, _, errs := runDt(env, "/tmp", args...); code != exitUsage {
			t.Errorf("%q: exit %d, %s", args, code, firstLine(errs))
		}
	}
	// R68: a position is one line pointing at by-name, for any colon form
	for _, args := range [][]string{{"refs", "a.go:3:6"}, {"def", "a.go:0:1"}, {"def", "a.go:3", "--json"}} {
		code, out, errs := runDt(env, "/tmp", args...)
		want := "kgz " + args[0] + ": kgz " + args[0] + " takes a name (kgz " + args[0] + " Foo or pkg.Foo); positions are looked up in the editor with cmd-click\n"
		if code != exitUsage || out != "" || errs != want {
			t.Errorf("%q: exit %d, %q %q", args, code, out, errs)
		}
	}
	// a usage error is said before the editor is looked for; a good
	// request with no editor is exit 3
	if code, _, _ := runDt(env, "/tmp", "refs", "T"); code != exitNoInstance {
		t.Errorf("no editor: exit %d", code)
	}
}

func firstLine(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }

// An editor without lookups says so.
func TestDtLookupUnsupported(t *testing.T) {
	env, dir := serveFake(t, struct{ wire.Editor }{&lookupEditor{Hub: wire.NewHub(nil)}})
	code, _, errs := runDt(env, dir, "refs", "T")
	if code != exitEditor || !strings.Contains(errs, "does not answer refs") {
		t.Fatalf("exit %d: %q", code, errs)
	}
}
