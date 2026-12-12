package view

import (
	"testing"
)

// badgeAt is the text painted in the language badge on line 0 (the pill
// filled there), and whether a pill was filled at all.
func (r *prose1bRig) badgeAt() (string, bool) {
	c := r.settle()
	y0 := r.ed.lineTop(0)
	y1 := y0 + r.ed.lineMetrics(0).rowH
	for _, f := range c.fills {
		if f.col != r.ed.Theme.Tints.Pill || f.r.Min.Y < y0-0.5 || f.r.Max.Y > y1+0.5 {
			continue
		}
		s := ""
		for _, g := range c.glyphs {
			if g.origin.X >= f.r.Min.X && g.origin.X < f.r.Max.X && g.origin.Y >= f.r.Min.Y && g.origin.Y <= f.r.Max.Y {
				s += g.text[g.from:g.to]
			}
		}
		return s, true
	}
	return "", false
}

// In prose mode a mermaid fence's badge says its diagram is not drawn; any
// other language's badge is its name, as before.
func TestZZMermaidBadgeSaysNotDrawn(t *testing.T) {
	for _, c := range []struct{ fence, want string }{
		{"```mermaid", "mermaid: not drawn"},
		{"```Mermaid", "mermaid: not drawn"},
		{"```MERMAID", "mermaid: not drawn"},
		{"```mermaid {theme: dark}", "mermaid: not drawn"},
		{"~~~mermaid title", "mermaid: not drawn"},
		{"```go", "go"},
		{"```mermaidx", "mermaidx"},
		{"```text mermaid", "text"},
	} {
		r := newProse1bRig(t, c.fence+"\ngraph TD; A-->B\n"+c.fence[:3]+"\n", 800, 400)
		if got, ok := r.badgeAt(); !ok || got != c.want {
			t.Errorf("%q: badge %q (painted %v), want %q", c.fence, got, ok, c.want)
		}
	}
}

// On a pane too narrow for the longer badge it is skipped, never cut or
// drawn over the fence's text; wide enough, it is whole.
func TestZZMermaidBadgeNarrowPaneSkips(t *testing.T) {
	skipped, whole := false, false
	for w := float32(80); w <= 800; w += 10 {
		r := newProse1bRig(t, "```mermaid\ngraph TD\n```\n", w, 400)
		got, ok := r.badgeAt()
		switch {
		case !ok:
			skipped = true
		case got == "mermaid: not drawn":
			whole = true
		default:
			t.Fatalf("width %v: badge %q", w, got)
		}
	}
	if !skipped || !whole {
		t.Fatalf("skipped on some width %v, whole on some width %v", skipped, whole)
	}
	// a width where "go" still fits but the mermaid badge does not
	for w := float32(80); w <= 800; w += 10 {
		m := newProse1bRig(t, "```mermaid\ngraph TD\n```\n", w, 400)
		g := newProse1bRig(t, "```go\nfunc f() {}\n```\n", w, 400)
		_, mok := m.badgeAt()
		_, gok := g.badgeAt()
		if gok && !mok {
			return
		}
	}
	t.Fatal("no width where the go badge fits and the mermaid badge is skipped")
}
