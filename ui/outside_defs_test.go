package ui

// R75 #6 amended (front, 2026-12-02): a definition in the Go standard
// library or the module cache opens, read-only. The roots are fakes in
// temp directories (never this machine's GOROOT); gopls is fakels, so the
// real lookup service decides what is External and what it is from.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

const (
	outA      = "package a\n\nimport \"net/http\"\n\nfunc A() {\n\thttp.Get(\"x\")\n\tHelper()\n\tvendored()\n}\n\nfunc Helper() {}\n"
	outClient = "package http\n\nfunc Get(url string) {\n\tHelper()\n\tDecode()\n}\n"
	outToml   = "package toml\n\nfunc Decode() {}\n"
	outVendor = "package y\n\nfunc vendored() {}\n"
)

type outsideRig struct {
	t                    *testing.T
	w                    *Workspace
	s                    *surface
	ls                   *fakels.LS
	root                 string
	goroot, mod          string
	client, toml, vendor string
}

func newOutsideRig(t *testing.T) *outsideRig {
	root, w, s := gitCalibWorkspace(t, map[string]string{
		"go.mod":             "module example.com/a\n\ngo 1.21\n",
		"a.go":               outA,
		"vendor/x.io/y/y.go": outVendor,
	}, "a.go")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.c.keep = true           // the frame's texts (s.shows)
	w.cfg.Layout = LayoutFile // embed's default: the whole width for the header, so the crumb is not crowded out
	r := &outsideRig{t: t, w: w, s: s, ls: &fakels.LS{}, root: root, goroot: filepath.Join(base, "goroot"), mod: filepath.Join(base, "mod")}
	r.client = filepath.Join(r.goroot, "src/net/http/client.go")
	r.toml = filepath.Join(r.mod, "github.com/!burnt!sushi/toml@v1.2.3/decode.go")
	r.vendor = filepath.Join(root, "vendor/x.io/y/y.go")
	for p, body := range map[string]string{r.client: outClient, r.toml: outToml} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	l := lookupwire.New(lookup.New(ws, r.ls), func() (map[string]int64, []string) { return nil, nil })
	w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		switch q.Kind {
		case LookRefs:
			return l.At(ctx, lookup.KindRefs, q.Path, q.Line, q.Col, q.Name)
		}
		return l.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
	})
	s.settle()
	return r
}

// answer scripts gopls's definition at (path, line, col) to be to.
func (r *outsideRig) answer(method, path string, line, col int, to ...lookup.Loc) {
	r.ls.On(method, lookup.Loc{Path: path, Line: line, Col: col}, fakels.Reply{Answer: lookup.Answer{Locs: to, GoRoot: r.goroot, ModCache: r.mod, GoVersion: "go1.99.0"}})
}

// at puts the caret on the nth needle of the shown file and runs cmd.
func (r *outsideRig) at(needle, cmd string) {
	r.t.Helper()
	text := r.w.FileEditor().Text()
	i := strings.Index(text, needle)
	if i < 0 {
		r.t.Fatalf("no %q in %s", needle, r.w.cur.path)
	}
	r.w.FileEditor().SetSelection(i, i)
	r.s.frame()
	r.w.Run(r.s.h, cmd)
	r.s.settle()
}

func (r *outsideRig) wantAt(path, word string) {
	r.t.Helper()
	if r.w.cur.path != path || r.w.SelectedText() != word {
		r.t.Fatalf("at %s %q, want %s %q (message %q)", r.w.cur.path, r.w.SelectedText(), path, word, r.w.Message())
	}
}

func TestOutsideDefsOpenReadOnlyAndWalkOn(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")
	if msg := w.Message(); msg != "definition of Get: net/http/client.go:3" {
		t.Errorf("message %q", msg)
	}
	// the header says where it is from, not the long path
	if !s.shows("net/http · go1.99.0") || slices.ContainsFunc(s.c.texts, func(x string) bool { return strings.Contains(x, r.goroot) }) {
		t.Errorf("header texts %q crumbs %+v lib %q", s.c.texts, w.lay.fileHead, w.libCrumbs(w.cur.path))
	}
	doc := w.cur.doc
	if doc.ReadOnlyReason() != "read-only" {
		t.Fatalf("read-only reason %q", doc.ReadOnlyReason())
	}

	// no edit: typing, paste, undo
	s.typ("zz")
	w.cur.ed.Exec(paneHost{s.h}, "edit.paste", view.Args{Text: "pasted"})
	w.cur.ed.Exec(paneHost{s.h}, "edit.undo", view.Args{})
	s.settle()
	if got := doc.Buf.Snapshot().Text().String(); got != outClient || doc.Modified() {
		t.Fatalf("edited: %q", got)
	}
	// no save
	w.cur.ed.Exec(paneHost{s.h}, "file.save", view.Args{})
	s.settle()
	if b, _ := os.ReadFile(r.client); string(b) != outClient {
		t.Fatalf("written: %q", b)
	}
	// not in quick open, the session or the agent's open
	if files, _ := w.rankFiles("client"); slices.Contains(files, r.client) {
		t.Errorf("quick open lists it: %q", files)
	}
	for _, side := range w.TabsState() {
		for _, tb := range side.Tabs {
			if tb.Path == r.client {
				t.Error("the session keeps it")
			}
		}
	}
	ctl := NewControl(w, wire.NewHub(nil))
	if res := ctl.resolve(context.Background(), wire.Ref{Path: r.client}); res.State != wire.Outside {
		t.Errorf("kgz open: %v %q", res.State, res.Detail)
	}
	if !w.chgOn() {
		t.Log("no review base here: the marks' gate is not exercised")
	} else if _, due := w.chgDue(w.cur, doc.Buf.Snapshot()); due {
		t.Error("marks are due on an outside file")
	}

	// from inside it: on into the module cache, and back into the workspace
	r.answer("def", r.client, 5, 2, lookup.Loc{Path: r.toml, Line: 3, Col: 6})
	r.at("Decode", CmdDefinition)
	r.wantAt(r.toml, "Decode")
	if c := w.libCrumbs(w.cur.path); len(c) != 1 || c[0] != "github.com/BurntSushi/toml@v1.2.3" || w.cur.doc.ReadOnlyReason() == "" { // its crumb gives way to a long status line, as a directory's does
		t.Errorf("toml: texts %q ro %q", s.c.texts, w.cur.doc.ReadOnlyReason())
	}
	w.Run(s.h, CmdNavBack)
	s.settle()
	if w.cur.path != r.client {
		t.Fatalf("back: at %s", w.cur.path)
	}
	r.answer("def", r.client, 4, 2, lookup.Loc{Path: a, Line: 11, Col: 6})
	r.at("Helper", CmdDefinition)
	r.wantAt("a.go", "Helper")
	w.Run(s.h, CmdNavBack)
	s.settle()
	w.Run(s.h, CmdNavBack)
	s.settle()
	if w.cur.path != "a.go" {
		t.Fatalf("back twice: at %s", w.cur.path)
	}
	w.Run(s.h, CmdNavForward)
	s.settle()
	if w.cur.path != r.client {
		t.Fatalf("forward: at %s", w.cur.path)
	}

	// references from the outside file: the workspace's and its own
	r.answer("refs", r.client, 3, 6, lookup.Loc{Path: a, Line: 6, Col: 7}, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdReferences)
	if msg := w.Message(); strings.Contains(msg, "not shown") || !strings.Contains(msg, "Get") {
		t.Errorf("refs: %q", msg)
	}
}

// A vendored module inside the repo is the workspace's: it opens editable
// by its workspace name.
func TestOutsideDefsVendorIsWorkspace(t *testing.T) {
	r := newOutsideRig(t)
	r.answer("def", filepath.Join(r.root, "a.go"), 8, 2, lookup.Loc{Path: r.vendor, Line: 3, Col: 6})
	r.at("vendored", CmdDefinition)
	r.wantAt("vendor/x.io/y/y.go", "vendored")
	if ro := r.w.cur.doc.ReadOnlyReason(); ro != "" {
		t.Fatalf("vendored file read-only: %q", ro)
	}
}

// Only the plain local store opens one: a host's own store, or a store
// with a root of its own, keeps "not opened".
func TestOutsideDefsOnlyTheLocalStore(t *testing.T) {
	r := newOutsideRig(t)
	r.w.cfg.Store = memOnly{r.w.cfg.Store}
	r.answer("def", filepath.Join(r.root, "a.go"), 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	if r.w.cur.path != "a.go" || !strings.Contains(r.w.Message(), "(not opened)") {
		t.Fatalf("at %s: %q", r.w.cur.path, r.w.Message())
	}
}

// memOnly is a host's own store: any Store that is not filestore.Local.
type memOnly struct{ filestore.Store }

// The comment key in an outside tab refuses with one line.
func TestOutsideDefsNoComment(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	r.answer("def", filepath.Join(r.root, "a.go"), 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")
	w.Run(s.h, CmdComment)
	s.settle()
	if msg := w.Message(); msg != "Comment: file is read-only" {
		t.Errorf("comment: %q", msg)
	}

}
