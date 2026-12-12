package serve

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG: when an editor is rooted at a subdirectory sub/ of a git worktree
// (serve.rooted), rooted wraps Search/Refs/Def to adjust hit paths in the
// response, but rooted.Def passes q.Pos.Path directly to Lookups.Def without
// prefixing r.sub. Lookups then resolves "a.go" against the worktree root
// instead of "sub/a.go", and marks any hit in sub/ (or hits outside sub/)
// wrongly. Here root a.go has RootOnly() and sub/a.go has SubHelper():
// cmd-B on SubHelper in sub/a.go looks up root's a.go and says SubHelper
// is defined outside the workspace (rootdef.go), instead of opening sub/b.go.
//
// ev-calib: key find A2, not one of the 17. Unchanged.
func TestZZCalibSubdirRootWrongFile(t *testing.T) {
	// gopls-wait 2026-12-01: a position is answered by gopls alone, so this
	// runs the real one (full runs); -short checks the same mapping with a
	// fake gopls in TestZZRevClickSubRootPathResolvedAgainstTop.
	if testing.Short() {
		t.Skip("starts gopls")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		if home, _ := os.UserHomeDir(); home == "" {
			t.Skip("no gopls")
		} else if _, err := os.Stat(filepath.Join(home, "go", "bin", "gopls")); err != nil {
			t.Skip("no gopls")
		}
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	subA := "package sub\n\nfunc SubUse() {\n\tSubHelper()\n}\n"
	files := map[string]string{
		"go.mod":     "module example.com/r\n\ngo 1.21\n",
		"a.go":       "package root\n\nfunc RootUse() {\n\tRootOnly()\n}\n",
		"rootdef.go": "package root\n\nfunc RootOnly() {}\n",
		"sub/a.go":   subA,
		"sub/b.go":   "package sub\n\nfunc SubHelper() {}\n",
	}
	for name, body := range files {
		p := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	subRoot := filepath.Join(repo, "sub")
	w, err := ui.New(ui.Config{
		Root:   subRoot,
		Font:   port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14},
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   agent,
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })

	ctl := ui.NewControl(w, wire.NewHub(nil))
	_, stop := Editor(ctl, "")
	t.Cleanup(stop)

	sf := textsurface.New(w, textsurface.Options{
		Cols: 100, Rows: 20, CellW: 8, CellH: 21,
		Palette: textsurface.PaletteOf(ui.ColorNames(w.Theme())),
	})
	pump := func(deadline time.Time) {
		t.Helper()
		for i := 0; ; i++ {
			sf.Frame(time.Now())
			if !w.Busy() && i > 1 {
				sf.Frame(time.Now())
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("workspace did not settle; file=%q msg=%q", w.Summary().File, w.Message())
			}
			time.Sleep(2 * time.Millisecond)
		}
	}

	pump(time.Now().Add(10 * time.Second))
	at := strings.Index(subA, "SubHelper")
	if at < 0 {
		t.Fatal("setup: missing SubHelper")
	}
	w.FileEditor().SelectRange(sf, at, at)
	cmdB, ok := ui.ParseKey("F12")
	if !ok {
		t.Fatal("setup: ParseKey(cmd-B) failed")
	}
	sf.Send(cmdB)
	pump(time.Now().Add(60 * time.Second)) // gopls starts on this first question

	if got := w.Summary().File; got != "b.go" {
		t.Fatalf("cmd-B in sub/a.go opened %q (msg %q), want \"b.go\"", got, w.Message())
	}
	if got := w.SelectedText(); got != "SubHelper" {
		t.Fatalf("selected %q in b.go, want \"SubHelper\"", got)
	}
}
