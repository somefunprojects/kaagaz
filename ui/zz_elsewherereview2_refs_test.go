package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// TestZZElsewhereReview2RefsPanelTitleKeepsCueForNormalName reproduces
// mbPane.name() (ui/mbview.go:110-116) hard-truncating the defs-only results
// panel title ("definitions of " + name + " (refs need gopls)",
// ui/definition.go:724-727) at 40 bytes. Because "definitions of " (15 bytes)
// plus " (refs need gopls)" (18 bytes) already use 33 bytes, any identifier
// longer than 7 bytes has the "(refs need gopls)" cue cut off in both the
// panel header and tab strip at every window width (even 1400 px). Once the
// 6 s transient strip message expires, no mention of gopls or refs remains on
// screen.
func TestZZElsewhereReview2RefsPanelTitleKeepsCueForNormalName(t *testing.T) {
	for _, sym := range []string{"HandleRequest", "NewDefaultWorkspaceConfig"} {
		t.Run(sym, func(t *testing.T) {
			files := map[string]string{
				"a.go": "package p\n\nfunc use() {\n\t" + sym + "()\n}\n",
				"b.go": "package p\n\nfunc " + sym + "() {}\n",
				"c.go": "package p\n\nfunc " + sym + "() {}\n",
			}
			r := newRefsRig(t, files)
			a := r.run(CmdReferences, sym)
			a.answer <- elsewhereRefsResult(hit("b.go", 3, 6), hit("c.go", 3, 6))
			r.settle()

			if r.w.Multibuffer() == nil {
				t.Fatalf("expected results panel for 2 definitions of %s", sym)
			}
			// Paint once to stamp msgAt, then advance past msgFor so the
			// transient strip message expires and only the panel remains.
			r.size = port.Point{X: 1400, Y: 600}
			now := time.Now()
			r.c.keep = true
			r.w.Frame(r.h, port.FrameInfo{Now: now, Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
			r.c.texts = r.c.texts[:0]
			r.w.Frame(r.h, port.FrameInfo{Now: now.Add(msgFor + time.Second), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})

			hasGoplsCue := false
			for _, s := range r.c.texts {
				if strings.Contains(s, "gopls") {
					hasGoplsCue = true
					break
				}
			}
			if !hasGoplsCue {
				t.Fatalf("panel title %q (rendered %q) dropped the (refs need gopls) cue at 1400 px after msgFor; painted=%q",
					r.w.listResults().title, r.w.listResults().name(), relevant(r.c.texts))
			}
		})
	}
}

// TestZZElsewhereReview2RefsZeroDefsNarrowStripKeepsReason reproduces the
// zero-definition defs-only branch (ui/definition.go:566,698-699) using plain
// w.say with no shorter form that drops the symbol name (unlike every other
// defsOnly outcome, which uses w.sayForms(d.lines(...))). At narrow widths
// (320 px, 1-pane) with an ordinary longer local variable name, the wrapped
// 2-row key line clips the "(refs need gopls in the other window)" reason
// completely, leaving only "no definition of <name> found…".
func TestZZElsewhereReview2RefsZeroDefsNarrowStripKeepsReason(t *testing.T) {
	const sym = "defaultWorkspaceConfiguration"
	files := map[string]string{
		"a.go": "package p\n\nfunc use() int {\n\t" + sym + " := 1\n\treturn " + sym + "\n}\n",
	}
	r := newRefsRig(t, files)
	r.w.cfg.Layout = LayoutFile
	a := r.run(CmdReferences, sym)
	a.answer <- elsewhereRefsResult()
	r.settle()

	r.size = port.Point{X: 320, Y: 600}
	texts := r.paintAt(8)
	hasReason := false
	for _, s := range texts {
		if strings.Contains(s, "gopls") || strings.Contains(s, "other window") {
			hasReason = true
			break
		}
	}
	if !hasReason {
		t.Fatalf("320 px narrow strip clipped the gopls-elsewhere reason for 0 definitions (msg=%q); painted=%q",
			r.w.Message(), relevant(texts))
	}
}
