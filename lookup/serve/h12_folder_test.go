package serve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// h12: a root outside any git worktree gets quick open's file list and
// search, and nothing else: no gopls, no `go env`, no lookups by name or
// position.

// notesFolder writes files into a fresh folder with no git above it, and
// puts a gopls and a go on PATH that leave a mark if anything runs them.
func notesFolder(t *testing.T, files map[string]string) (root string, ran func() []string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for p, s := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin, marks := t.TempDir(), t.TempDir()
	for _, name := range []string{"gopls", "go"} {
		script := "#!/bin/sh\ntouch " + filepath.Join(marks, name) + "\nexit 1\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("GOPATH", t.TempDir())
	return root, func() []string {
		ents, _ := os.ReadDir(marks)
		var out []string
		for _, e := range ents {
			out = append(out, e.Name())
		}
		return out
	}
}

var notes = map[string]string{
	"todo.md":            "# todo\n- find the needle\n",
	"ideas/ünï çödé.md":  "a needle here\n",
	"ideas/x.go":         "package x\n\n// needle in go\nfunc Two() int { return 2 }\n",
	".obsidian/a.json":   "needle hidden\n",
	"node_modules/m.js":  "needle hidden\n",
	"archive/.trash/old": "needle hidden\n",
}

func TestH12FolderListsAndSearches(t *testing.T) {
	root, ran := notesFolder(t, notes)
	unsaved := snap("package x\n\n// needle typed\n")
	bufs := func() []ui.Unsaved { return []ui.Unsaved{{Path: "ideas/x.go", Text: unsaved}} }
	for _, mode := range []front.Mode{front.ModeGopls, front.ModeIndex} {
		l, paths, h, err := lookups(root, "", bufs, Options{Mode: mode})
		if err != nil {
			t.Fatalf("mode %d: %v", mode, err)
		}
		ps, err := paths(context.Background(), false)
		if want := []string{"ideas/x.go", "ideas/ünï çödé.md", "todo.md"}; err != nil || !slices.Equal(ps, want) {
			t.Fatalf("mode %d: paths %q %v", mode, ps, err)
		}
		if ps, err := paths(context.Background(), true); ps != nil || err != nil {
			t.Fatalf("mode %d: a fresh ask within 5 s: %q %v", mode, ps, err)
		}
		ctx := context.Background()
		res, err := l.Search(ctx, wire.SearchRequest{Pattern: "needle"})
		if err != nil || res.Layer != wire.LayerIndex || hits(res) != 3 {
			t.Fatalf("mode %d: search %+v %v", mode, res, err)
		}
		var got []string
		for _, g := range res.Groups {
			for _, x := range g.Hits {
				got = append(got, x.Path)
			}
		}
		if !slices.Contains(got, "ideas/ünï çödé.md") || !slices.Contains(got, "todo.md") || !res.Stale ||
			!strings.Contains(strings.Join(res.Notes, "|"), "1 unsaved files not searched") {
			t.Fatalf("mode %d: hits %q, notes %q, stale %v", mode, got, res.Notes, res.Stale)
		}
		for op, f := range map[string]func() (wire.LookupResult, error){
			"refs": func() (wire.LookupResult, error) { return l.Refs(ctx, wire.SymbolRequest{Name: "Two"}) },
			"def":  func() (wire.LookupResult, error) { return l.Def(ctx, wire.SymbolRequest{Name: "Two"}) },
			"at": func() (wire.LookupResult, error) {
				return l.At(ctx, lookup.KindRefs, "ideas/x.go", 4, 6, "Two")
			},
			"defat": func() (wire.LookupResult, error) { return l.DefAt(ctx, "ideas/x.go", 4, 6, "Two") },
		} {
			var we *wire.Error
			if _, err := f(); !errors.As(err, &we) || we.Code != wire.CodeUnsupported || !strings.Contains(we.Msg, lookup.NoteFolder) {
				t.Errorf("mode %d, %s: %v", mode, op, err)
			}
		}
		h.Release()
	}
	if r := ran(); len(r) != 0 {
		t.Fatalf("ran %v in a folder", r)
	}
}

// The service under the wire answers nothing but search in a folder, even
// asked directly.
func TestH12FolderServiceSearchOnly(t *testing.T) {
	root, ran := notesFolder(t, notes)
	ws, err := workspace.OpenFolder(root, workspace.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	svc := lookup.New(ws, nil)
	for _, k := range []lookup.Kind{lookup.KindDef, lookup.KindRefs} {
		res, err := svc.Lookup(context.Background(), lookup.Request{Kind: k, Name: "Two"})
		if err != nil || res.Layer != "" || res.Fallback != lookup.NoteFolder || len(res.Hits) != 0 {
			t.Errorf("kind %v: %+v %v", k, res, err)
		}
	}
	if r := ran(); len(r) != 0 {
		t.Fatalf("ran %v", r)
	}
}

// R89 off: nothing answers in a folder either; back on, search does.
func TestH12FolderModeOff(t *testing.T) {
	root, _ := notesFolder(t, notes)
	l, _, h, err := lookups(root, "", nil, Options{Mode: front.ModeOff})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	ctx := context.Background()
	if res, err := l.Search(ctx, wire.SearchRequest{Pattern: "needle"}); err != nil || res.Fallback != lookup.NoteLookupsOff || hits(res) != 0 {
		t.Fatalf("off: %+v %v", res, err)
	}
	h.SetMode(front.ModeGopls)
	if res, err := l.Search(ctx, wire.SearchRequest{Pattern: "needle"}); err != nil || hits(res) != 3 {
		t.Fatalf("on: %+v %v", res, err)
	}
	h.SetMode(front.ModeOff)
	if res, err := l.Search(ctx, wire.SearchRequest{Pattern: "needle"}); err != nil || res.Fallback != lookup.NoteLookupsOff || hits(res) != 0 {
		t.Fatalf("off again: %+v %v", res, err)
	}
}

// A walk cut by a cap: the list says so (ui.ListShort) and so does search,
// first.
func TestH12FolderCutIsSaid(t *testing.T) {
	root, _ := notesFolder(t, notes)
	was := folderLimits
	folderLimits = workspace.Limits{Files: 2}
	defer func() { folderLimits = was }()
	l, paths, h, err := lookups(root, "", nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	ps, err := paths(context.Background(), false)
	var short *ui.ListShort
	if len(ps) != 2 || !errors.As(err, &short) || !strings.Contains(short.Why, "only the first 2 files") {
		t.Fatalf("paths %q %v", ps, err)
	}
	res, err := l.Search(context.Background(), wire.SearchRequest{Pattern: "needle"})
	if err != nil || len(res.Notes) == 0 || res.Notes[0] != short.Why {
		t.Fatalf("search %+v %v", res, err)
	}
}

// The folder removed while open: the list keeps its last answer and says
// why it cannot refresh; search says the same.
func TestH12FolderRemovedWhileOpen(t *testing.T) {
	root, _ := notesFolder(t, notes)
	l, paths, h, err := lookups(root, "", nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if _, err := paths(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(root)
	if _, err := paths(context.Background(), false); err != nil {
		t.Fatalf("the last list at once: %v", err) // within 5 s: no walk
	}
	_, err = l.Search(context.Background(), wire.SearchRequest{Pattern: "needle"})
	if !errors.Is(err, workspace.ErrWorkspaceChanged) || !strings.Contains(err.Error(), "folder was moved, removed or replaced") {
		t.Fatalf("search: %v", err)
	}
}

// In the window: quick open lists the folder's files and cmd-shift-F lands
// the hits, as in a worktree.
func TestH12FolderInTheWindow(t *testing.T) {
	root, ran := notesFolder(t, notes)
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: t.TempDir(), Open: filepath.Join(root, "todo.md"), Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, stop := Editor(ui.NewControl(l.W, wire.NewHub(nil)), "test")
	defer stop()
	sf := textsurface.New(l.W, textsurface.Options{Cols: 120, Rows: 20, CellW: 8, CellH: 21})
	key := func(k string) {
		x, _ := ui.ParseKey(k)
		sf.Send(x)
		sf.Frame(time.Now())
	}
	key("cmd-P")
	sf.Type("çödé")
	var rows []string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		sf.Frame(time.Now())
		if rows, _ = l.W.QuickRows(); len(rows) > 0 {
			break
		}
	}
	if !slices.Equal(rows, []string{"ideas/ünï çödé.md"}) {
		t.Fatalf("quick open rows %q", rows)
	}
	key("escape")
	key("cmd-shift-F")
	sf.Type("needle")
	key("enter")
	var m string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		sf.Frame(time.Now())
		if m = l.W.Message(); strings.Contains(m, "places with") {
			break
		}
	}
	if !strings.HasPrefix(m, "3 places with “needle” shown in a multibuffer") {
		t.Fatalf("said %q, box %q", m, l.W.FindCount())
	}
	if r := ran(); len(r) != 0 {
		t.Fatalf("ran %v", r)
	}
}
