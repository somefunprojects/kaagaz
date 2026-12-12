package serve

// The other ways in and out of the same disk line.

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

func (r *revmapWin) screen() string {
	r.frame()
	r.frame()
	g := r.sf.Grid()
	var b strings.Builder
	for i := range g.Rows {
		b.WriteString(g.RowText(i) + "\n")
	}
	return b.String()
}

// show is a control request's Show, with frames until it returns.
func (r *revmapWin) show(refs ...wire.Ref) {
	r.t.Helper()
	ctl := ui.NewControl(r.l.W, wire.NewHub(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs})
		done <- err
	}()
	r.until("show", func() bool {
		select {
		case err := <-done:
			if err != nil {
				r.t.Fatal(err)
			}
			return true
		default:
			return false
		}
	})
}

func revmapLine(path string, n int) wire.Ref {
	return wire.Ref{Path: path, Lines: &wire.LineRange{From: n, To: n}}
}

// BIG. cmd-click in a multibuffer excerpt lands on the same wrong line.
func TestZZRevmapFromMultibuffer(t *testing.T) {
	const src = "package p\n\nfunc Helper() {}\n\nfunc use() {\n\tprintln()\n\tHelper()\n}\n"
	r := revmapWindow(t, "a.go", map[string]string{"a.go": src, "x.txt": "x\n"})
	r.edit("func Helper() {}\n", "/*\nfunc Helper() {}\n*/\n")
	r.show(revmapLine("a.go", 7), revmapLine("x.txt", 1))
	r.screen()
	g, use := r.sf.Grid(), []rune("Helper()")
	for row := range g.Rows {
		s := []rune(g.RowText(row))
		for col := g.Cols / 2; col+len(use) <= len(s); col++ { // the excerpts' pane
			if !slices.Equal(s[col:col+len(use)], use) {
				continue
			}
			p := r.sf.CellCenter(row, col+1)
			r.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1},
				port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: port.ModCmd})
			r.landed(r.land(), "a.go", "")
			return
		}
	}
	t.Fatalf("no use in the excerpts:\n%s", r.screen())
}

// BIG, not changed by ffeced7 (its message says so). Several definitions
// go through the multibuffer's line diff, the mapping R67 refused: the
// renamed line is shown as a definition of the old name.
func TestZZRevmapSeveralDefinitions(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{"a.go": revmapUse, "b.go": "package p\n\nfunc Helper() {}\n", "c.go": "package p\n\nfunc Helper() {}\n"})
	r.open("b.go")
	r.edit("func Helper", "func Other")
	r.open("a.go")
	r.ask("= Helper")
	m := r.land()
	if strings.Contains(m, "not shown") {
		return
	}
	if s := r.screen(); strings.Contains(s, "func Other() {}") {
		t.Fatalf("said %q and shows func Other as one of them:\n%s", m, s)
	}
}

// BIG. The refusal is never painted: it is a passing counter, dropped
// whole when it does not fit, so cmd-B does nothing and says nothing.
func TestZZRevmapRefusalOnScreen(t *testing.T) {
	for _, w := range []struct {
		name string
		cols int
	}{{"120 columns", 120}, {"200 columns", 200}} {
		t.Run(w.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{"a.go": "package p\n\nfunc Helper() {}\n\nvar u = Helper\n"})
			r.sf.Resize(w.cols, 30)
			r.edit("func Helper", "func Other")
			r.ask("= Helper")
			m := r.land()
			if !strings.Contains(m, "not shown") {
				t.Fatalf("not refused: %q", m)
			}
			if s := r.screen(); !strings.Contains(s, "not shown") {
				t.Fatalf("%q is nowhere on the screen:\n%s", m, s)
			}
		})
	}
}
