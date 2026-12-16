package serve

// His morning (host brief, 2026-12-15): his own open of a Go file starts
// gopls (R124), the pointer rests on a call while gopls loads, the rest is
// answered "gopls loading", and with no further input the hover comes once
// the load is swept (ui Control.HoverAgain, bound by Late to the handle's
// SetLoaded). Real gopls, in a window bound as Late binds it. The load is
// held, so the rest lands in it every run: the go that gopls runs is a
// wrapper that waits in `go list` while the test's hold file exists.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

const (
	hlUse  = "package h\n\nfunc A() string {\n\treturn Helper()\n}\n"
	hlDef  = "package h\n\n// Helper says zebrafinch.\nfunc Helper() string { return \"\" }\n"
	hlWord = "func Helper()" // the box's first line: in b.go, not in a.go's text on the screen
)

// heldGo is a go that waits in `go list` while $1's hold exists (writing
// held once it waits), then runs the real go ($2).
const heldGo = `#!/bin/sh
if [ "$1" = list ]; then
	while [ -e '%HOLD%' ]; do : > '%HELD%'; sleep 0.02; done
fi
exec '%GO%' "$@"
`

// hoverLog is what the rest's hover answered, in order.
type hoverLog struct {
	mu   sync.Mutex
	whys []string // the refusal word, or "text" for an answer, "err" for an error
}

func (l *hoverLog) add(text, why string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case err != nil:
		why = "err: " + err.Error()
	case text != "":
		why = "text"
	}
	l.whys = append(l.whys, why)
}

func (l *hoverLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.whys...)
}

func TestRealGoplsRestDuringTheLoadShowsWithoutAMove(t *testing.T) {
	gopls := realOpenGopls(t)
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	dir := t.TempDir()
	hold, held := filepath.Join(dir, "hold"), filepath.Join(dir, "held")
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.NewReplacer("%HOLD%", hold, "%HELD%", held, "%GO%", realGo).Replace(heldGo)
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+filepath.Dir(gopls)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(hold, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(hold) }) // never leave gopls waiting
	loadbudget.Watch(t)

	win := revmapWindow(t, "a.go", map[string]string{"go.mod": "module example.com/h\n\ngo 1.21\n", "a.go": hlUse, "b.go": hlDef, "c.go": "package h\n\nvar C = 1\n"})
	ctl := ui.NewControl(win.l.W, wire.NewHub(nil))
	lk, h, bind, stop, err := Late(win.top, "hover-loading-real", ctl.Unsaved, Options{Mode: front.ModeGopls})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	bind(ctl)
	llk, ok := lk.(lookupwire.Lookups)
	if !ok {
		t.Fatalf("Late's lookups are %T", lk)
	}
	log := &hoverLog{}
	fn := hoverFunc(llk, ctl.Unsaved) // the hover Late binds, its answers logged
	ctl.SetHover(func(ctx context.Context, q ui.DefRequest) (string, string, error) {
		text, why, err := fn(ctx, q)
		log.add(text, why, err)
		return text, why, err
	})

	win.open("c.go") // the host shows another file (a host's show starts nothing)
	// his press on a.go's tab (his own open, R124) starts gopls; its load waits in go list
	win.frame()
	tabs := win.sf.Grid().RowText(0)
	i := strings.Index(tabs, "a.go")
	if i < 0 {
		t.Fatalf("no a.go tab in %q", tabs)
	}
	at := win.sf.CellCenter(0, len([]rune(tabs[:i]))+1)
	win.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1}, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	win.until("a.go shown", func() bool { return win.l.W.Summary().File == "a.go" })
	waitFile(t, held)

	// the rest on Helper in "return Helper()", then no input at all
	win.frame()
	g := win.sf.Grid()
	var p port.Point
	found := false
	for row := range g.Rows {
		if s := g.RowText(row); strings.Contains(s, "return Helper()") {
			i := strings.Index(s, "Helper")
			p, found = win.sf.CellCenter(row, len([]rune(s[:i]))+2), true
			break
		}
	}
	if !found {
		t.Fatal("no \"return Helper()\" on the screen")
	}
	win.sf.Send(port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: p.X - 3, Y: p.Y}},
		port.PointerEvent{Kind: port.PointerMove, Pos: p})
	win.until("the rest's answer", func() bool { return len(log.all()) > 0 })
	if got := log.all(); got[0] != "gopls loading" {
		t.Fatalf("premise: the rest during the held load was answered %q, want \"gopls loading\" (HoverReady %q)", got, h.HoverReady())
	}
	if screen(win) {
		t.Fatal("a box while loading")
	}

	_ = os.Remove(hold) // the load goes on; the open's question is answered and the load swept
	start := time.Now()
	for {
		win.frame()
		if screen(win) {
			break
		}
		if b := loadbudget.Budget(20 * time.Second); time.Since(start) > b {
			t.Fatalf("no hover box %v after the load was let go (budget %v, factor %.1f): answers %q, HoverReady %q, status %q",
				time.Since(start).Round(time.Millisecond), b, loadbudget.Factor(), log.all(), h.HoverReady(), h.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("box %v after the load was let go; answers %q", time.Since(start).Round(time.Millisecond), log.all())
	for range 25 { // half a second more: no third ask
		win.frame()
		time.Sleep(20 * time.Millisecond)
	}
	if got := log.all(); len(got) != 2 || got[1] != "text" {
		t.Fatalf("answers %q, want \"gopls loading\" then the text, once", got)
	}
}

// screen reports whether hlWord is painted while a.go (which lacks it) is shown: the box.
func screen(win *revmapWin) bool {
	if win.l.W.Summary().File != "a.go" {
		return false
	}
	g := win.sf.Grid()
	for row := range g.Rows {
		if strings.Contains(g.RowText(row), hlWord) {
			return true
		}
	}
	return false
}
