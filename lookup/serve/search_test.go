package serve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// cmd-shift-F through the service serve.Editor builds (the real index):
// a hit in an unsaved buffer is not shown and is counted as stale, as dt
// search --show counts it; outside a git worktree search answers from the
// folder (h12; until h12 the box said there was no search).
func TestSearchThroughTheEditor(t *testing.T) {
	c := calibWindow(t, "", "a.go", map[string]string{
		"a.go": "package p\n\n// needle one\n",
		"b.go": "package p\n\n// needle two\n\n// needle three\n",
	})
	_, stop := Editor(ui.NewControl(c.l.W, wire.NewHub(nil)), "test")
	defer stop()
	c.caret(0)
	c.sf.Type("// typed\n") // a.go unsaved
	key := func(k string) {
		x, _ := ui.ParseKey(k)
		c.sf.Send(x)
		c.sf.Frame(time.Now())
	}
	var m string
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		key("cmd-shift-F")
		c.sf.Type("needle")
		key("enter")
		for c.l.W.FindCount() == "searching…" {
			c.sf.Frame(time.Now())
			time.Sleep(2 * time.Millisecond)
		}
		if m = c.l.W.Message(); strings.Contains(m, "places with") {
			break
		}
	}
	want := "2 places with “needle” shown in a multibuffer · 1 hits not shown: 0 outside the workspace, 1 stale · stale: not proved fresh"
	if !strings.HasPrefix(m, want) {
		t.Fatalf("said %q, box %q", m, c.l.W.FindCount())
	}
	// b.go is not open: the multibuffer reads it off the UI goroutine and
	// its excerpts say "loading…" until the read lands (ui/buffers.go,
	// Acquire), which may be after the frame that said "shown" (check fast
	// under load, 2026-11-27). The landing rebuilds and wakes the surface:
	// frame at each wake until the text is shown; the deadline only fails.
	for end := time.Now().Add(20 * time.Second); !strings.Contains(c.l.W.MultibufferDump(), "needle three"); {
		if time.Now().After(end) {
			t.Fatalf("said %q, multibuffer %q", m, c.l.W.MultibufferDump())
		}
		if c.sf.Dirty() {
			c.sf.Frame(time.Now())
		} else {
			time.Sleep(2 * time.Millisecond)
		}
	}
}

func TestSearchOutsideAWorktree(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: t.TempDir(), Open: filepath.Join(root, "a.go"), Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, stop := Editor(ui.NewControl(l.W, wire.NewHub(nil)), "test")
	defer stop()
	sf := textsurface.New(l.W, textsurface.Options{Cols: 120, Rows: 20, CellW: 8, CellH: 21})
	k, _ := ui.ParseKey("cmd-shift-F")
	sf.Send(k)
	sf.Type("needle")
	k, _ = ui.ParseKey("enter")
	sf.Send(k)
	var m string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		sf.Frame(time.Now())
		if m = l.W.Message(); strings.Contains(m, "place with") {
			break
		}
	}
	if !strings.HasPrefix(m, "1 place with “needle”: a.go") {
		t.Fatalf("said %q, box %q", m, l.W.FindCount())
	}
}
