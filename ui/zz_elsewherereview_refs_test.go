package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func elsewhereRefsResult(hits ...wire.LookupHit) wire.LookupResult {
	return wire.LookupResult{
		Layer:    wire.LayerIndex,
		Fallback: lookup.NoteRefsElsewhere,
		Notes: []string{
			lookup.NoteRefsElsewhere,
			"definitions from Go files only (go/parser), matched by name",
		},
		Groups: []wire.HitGroup{{Group: "code", Count: len(hits), Hits: hits}},
	}
}

func hasElsewhereCue(texts []string) bool {
	for _, s := range texts {
		if strings.Contains(s, "gopls") || strings.Contains(s, "other window") || strings.Contains(s, "definitions") {
			return true
		}
	}
	return false
}

// TestZZElsewhereReviewRefsZeroDefsPaintedStripShowsReason reproduces Find
// References in a second process on a symbol with no index definitions (such as
// a local variable, parameter, or stdlib call): service.elsewhere returns 0
// hits with Fallback=NoteRefsElsewhere; ui/definition.go:685 formats w.msg via
// w.say (no forms), and ui/frame.go:1113 (w.refusal) cuts w.msg at " · ", so at
// ordinary widths the painted strip shows only "no references found to localVar"
// — reading as a real, empty references result with no mention of gopls.
func TestZZElsewhereReviewRefsZeroDefsPaintedStripShowsReason(t *testing.T) {
	files := map[string]string{
		"a.go": "package p\n\nfunc use() int {\n\tlocalVar := 1\n\treturn localVar\n}\n",
	}
	for _, onePane := range []bool{true, false} {
		r := newRefsRig(t, files)
		if onePane {
			r.w.cfg.Layout = LayoutFile
		}
		a := r.run(CmdReferences, "localVar")
		a.answer <- elsewhereRefsResult()
		r.settle()

		r.size = port.Point{X: 800, Y: 600}
		texts := r.paintAt(8)
		if !hasElsewhereCue(texts) {
			t.Errorf("onePane=%v (800px): painted strip hides gopls-elsewhere reason and reads as empty refs (msg=%q); painted=%q",
				onePane, r.w.Message(), relevant(texts))
		}
	}
}

// TestZZElsewhereReviewRefsPaintedStripKeepsElsewhereDisclaimer reproduces
// defAnswer.lines (ui/definition.go:822-828) dropping tail (NoteRefsElsewhere)
// from forms[1..6]. Because forms[0] is ~120-128 chars (~960-1024 px at 8 px/glyph),
// at standard window widths (800 px 1-pane, 900 px 2-pane) every painted strip
// string drops "references need gopls (in the other window): definitions shown":
//   - on the definition itself: paints only "no other references to Helper, by name, not by type"
//   - at a call site (1 def): paints only "1 reference to Helper: b.go:3, by name, not by type"
//   - with 2 defs (panel): paints only "2 references to Helper, by name, not by type"
func TestZZElsewhereReviewRefsPaintedStripKeepsElsewhereDisclaimer(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		hits    []wire.LookupHit
		onePane bool
		width   float32
	}{
		{
			name:    "on definition itself (1-pane 800px)",
			files:   map[string]string{"a.go": "package p\n\nfunc Helper() {}\n\nfunc use() { Helper() }\n"},
			hits:    []wire.LookupHit{hit("a.go", 3, 6)},
			onePane: true,
			width:   800,
		},
		{
			name:    "at call site (1-pane 800px)",
			files:   landFiles(),
			hits:    []wire.LookupHit{declB},
			onePane: true,
			width:   800,
		},
		{
			name:    "two definitions opening panel (2-pane 900px)",
			files:   landFiles(),
			hits:    []wire.LookupHit{declB, declC},
			onePane: false,
			width:   900,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRefsRig(t, tc.files)
			if tc.onePane {
				r.w.cfg.Layout = LayoutFile
			}
			a := r.run(CmdReferences, "Helper")
			a.answer <- elsewhereRefsResult(tc.hits...)
			r.settle()

			r.size = port.Point{X: tc.width, Y: 600}
			texts := r.paintAt(8)
			if !hasElsewhereCue(texts) {
				t.Fatalf("width=%.0fpx onePane=%v: painted UI dropped NoteRefsElsewhere (msg=%q); painted=%q",
					tc.width, tc.onePane, r.w.Message(), relevant(texts))
			}
		})
	}
}

// TestZZElsewhereReviewRefsPanelDoesNotLabelDefinitionsAsReferences reproduces
// Find References with multiple definitions in a second process opening a
// results/references panel titled bare "references to Helper"
// (ui/definition.go:708-712, ui/mbview.go:926-939) with no cue in the panel
// itself that gopls is in another window and only definitions are shown. Once
// the transient 6s strip note expires, nothing on screen says these are
// definitions rather than references.
func TestZZElsewhereReviewRefsPanelDoesNotLabelDefinitionsAsReferences(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	a.answer <- elsewhereRefsResult(declB, declC)
	r.settle()

	if r.w.Multibuffer() == nil {
		t.Fatalf("expected references panel to open for 2 definitions")
	}
	// Paint once so msgAt is stamped, then advance past msgFor (6s) so the
	// transient strip note expires and only the panel itself remains.
	r.size = port.Point{X: 1400, Y: 600}
	now := time.Now()
	r.c.keep = true
	r.w.Frame(r.h, port.FrameInfo{Now: now, Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
	r.c.texts = r.c.texts[:0]
	r.w.Frame(r.h, port.FrameInfo{Now: now.Add(msgFor + time.Second), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})

	if !hasElsewhereCue(r.c.texts) {
		t.Fatalf("references panel carries no cue that only definitions are shown (gopls elsewhere); painted=%q", relevant(r.c.texts))
	}
}
