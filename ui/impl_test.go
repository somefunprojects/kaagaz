package ui

// Find implementations (CmdImplementations), attacked: references'
// landing, with gopls's answer alone; an implementation's own name is
// shown where one whole identifier stands at its range, never elsewhere.

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func implFiles() map[string]string {
	return map[string]string{
		"a.go":      "package a\n\ntype Shape interface{ Area() int }\n\nvar _ Shape = Sq{}\n" + strings.Repeat("// more\n", 100),
		"b.go":      "package a\n\ntype Sq struct{}\n\nfunc (Sq) Area() int { return 1 }\n",
		"c.go":      "package a\n\ntype Cube struct{}\n",
		"c_test.go": "package a\n\ntype fake struct{}\n",
	}
}

var (
	implSq   = hit("b.go", 3, 6)
	implCube = hit("c.go", 3, 6)
	implFake = hit("c_test.go", 3, 6)
)

func TestImplAskAtTheCaretWithTheirKind(t *testing.T) {
	r := newRefsRig(t, implFiles())
	r.caret("Shape")
	k, _ := ParseKey("cmd-alt-B")
	r.w.Event(r.h, k) // standalone's key
	a := r.ask()
	if q := r.last(); q != (DefRequest{Path: "a.go", Line: 3, Col: 6, Name: "Shape", Kind: LookImpl}) {
		t.Fatalf("asked %+v", q)
	}
	a.answer <- goplsHits()
	r.settle()
	if msg := r.w.Message(); msg != "no implementations of Shape found" {
		t.Fatalf("%q", msg)
	}
}

func TestImplSeveralOneAndCounted(t *testing.T) {
	r := newRefsRig(t, implFiles())
	a := r.run(CmdImplementations, "Shape")
	a.answer <- goplsHits(implSq, implCube, implFake)
	r.settle()
	if r.w.Multibuffer() == nil || r.w.Message() != "3 implementations of Shape" {
		t.Fatalf("%q", r.w.Message())
	}
	r.w.Run(r.h, CmdMbBack)
	r.frame()
	a = r.run(CmdImplementations, "Shape")
	a.answer <- goplsHits(implCube)
	r.settle()
	if r.w.cur.path != "c.go" || r.selected() != "Cube" || r.w.Message() != "1 implementation of Shape: c.go:3" {
		t.Fatalf("in %s, %q selected, %q", r.w.cur.path, r.selected(), r.w.Message())
	}
	r.goBackTo(t, "a.go")
	// one outside the workspace, one the lookup dropped
	a = r.run(CmdImplementations, "Shape")
	v := goplsHits(implSq, implCube)
	v.Outside, v.Dropped = 1, 2
	a.answer <- v
	r.settle()
	if msg := r.w.Message(); msg != "2 implementations of Shape, 1 not shown: outside the workspace, 1 not shown: dropped by the lookup" {
		t.Fatalf("%q", msg)
	}
}

func (r *refsRig) goBackTo(t *testing.T, path string) {
	t.Helper()
	for range 4 {
		if r.w.cur.path == path && r.w.Multibuffer() == nil {
			return
		}
		r.w.navStep(r.h, false)
		r.frame()
	}
	if r.w.cur.path != path {
		t.Fatalf("back did not reach %s", path)
	}
}

// R64a for another name: one whole identifier at the range, else not
// shown and counted; never a place in changed text.
func TestImplRangeIsAWholeName(t *testing.T) {
	for _, c := range []struct {
		name string
		edit string // b.go, unsaved; "" clean
		hit  wire.LookupHit
		ok   bool
	}{
		{"another name, whole", "", hit("b.go", 3, 6), true},
		{"a space before it", "", hit("b.go", 3, 5), false},
		{"inside the name", "", hit("b.go", 3, 7), false},
		{"past the line", "", hit("b.go", 3, 40), false},
		{"unsaved, still a name there", "package a\n\ntype Sq struct{}\n// typed\n", hit("b.go", 3, 6), true},
		{"unsaved, text changed above", "package a\n// typed\ntype Sq struct{}\n", hit("b.go", 3, 6), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRefsRig(t, implFiles())
			if c.edit != "" {
				r.r74Open("b.go")
				ed := r.w.cur.ed
				ed.ReplaceText(0, ed.Len(), c.edit)
				r.frame()
				r.r74Open("a.go")
			}
			// the edit that changes text above it comes after the question
			changeAfter := strings.Contains(c.edit, "// typed\ntype")
			if changeAfter {
				r.w.tabs["b.go"].ed.ReplaceText(0, r.w.tabs["b.go"].ed.Len(), "package a\n\ntype Sq struct{}\n")
				r.frame()
			}
			a := r.run(CmdImplementations, "Shape")
			if changeAfter {
				r.w.tabs["b.go"].ed.ReplaceText(0, r.w.tabs["b.go"].ed.Len(), c.edit)
				r.frame()
			}
			a.answer <- goplsHits(c.hit, implCube)
			r.settle()
			msg := r.w.Message()
			if c.ok && (r.w.Multibuffer() == nil || msg != "2 implementations of Shape") {
				t.Fatalf("not shown: %q", msg)
			}
			// refused before the landing (open b.go): the one left jumps; refused
			// at its excerpt's bind (b.go read then): a list of one, counted
			if !c.ok && !strings.HasPrefix(msg, "1 implementation of Shape: c.go:3, 1 not shown: ") && msg != "1 implementation of Shape, 1 not shown: changed" {
				t.Fatalf("in %s: %q", r.w.cur.path, msg)
			}
			if !c.ok && r.w.Multibuffer() != nil {
				for _, x := range r.w.listResults().xs {
					if x.path == "b.go" && x.check != nil && x.check(r.w.tabs["b.go"].doc, [32]byte{}) == "" {
						t.Fatal("the refused one is in the list as shown")
					}
				}
			}
		})
	}
}

// Never by name: no gopls answer is one line, nothing opens, nothing waits.
func TestImplNeedsGopls(t *testing.T) {
	for _, c := range []struct {
		name string
		v    wire.LookupResult
		say  string
	}{
		{"warming", wire.LookupResult{Fallback: "gopls slow (>10s)", TimedOut: true}, "Find implementations needs gopls; gopls slow (>10s)"},
		{"the other window", wire.LookupResult{Fallback: "lookup is served by the other window on this repo"}, "Find implementations needs gopls; lookup is served by the other window on this repo"},
		{"crashed", wire.LookupResult{Fallback: "gopls crashed"}, "Find implementations needs gopls; gopls crashed"},
		{"an index answer all the same", wire.LookupResult{Layer: wire.LayerIndex, Fallback: "gopls off for this repo", Groups: goplsHits(implSq, implCube).Groups}, "Find implementations needs gopls; gopls off for this repo"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRefsRig(t, implFiles())
			a := r.run(CmdImplementations, "Shape")
			before := r.r74State()
			a.answer <- c.v
			r.settle()
			if msg := r.w.Message(); msg != c.say || r.r74State() != before || r.w.defAt != nil && !r.w.ended(r.w.defAt) {
				t.Fatalf("%q; %s (was %s)", msg, r.r74State(), before)
			}
		})
	}
}

// R72 and one pending lookup of any kind.
func TestImplAfterThePersonMovedOn(t *testing.T) {
	several := func() wire.LookupResult { return goplsHits(implSq, implCube) }
	t.Run("a key", func(t *testing.T) {
		r := newRefsRig(t, implFiles())
		a := r.run(CmdImplementations, "Shape")
		r.w.Event(r.h, port.Stroke{Key: port.KeyRight})
		a.answer <- several()
		r.settle()
		if r.w.Multibuffer() != nil || r.w.Message() != "the implementations of Shape discarded: cursor moved" {
			t.Fatalf("%q", r.w.Message())
		}
	})
	t.Run("an edit", func(t *testing.T) {
		r := newRefsRig(t, implFiles())
		a := r.run(CmdImplementations, "Shape")
		agentEdit(t, r.w.cur.doc.Buf)
		a.answer <- several()
		r.settle()
		if r.w.Multibuffer() != nil || r.w.Message() != "the implementations of Shape discarded: a.go changed" {
			t.Fatalf("%q", r.w.Message())
		}
	})
	t.Run("a wheel", func(t *testing.T) {
		r := newRefsRig(t, implFiles())
		a := r.run(CmdImplementations, "Shape")
		r.wheel()
		a.answer <- several()
		r.settle()
		if r.w.Multibuffer() == nil {
			t.Fatalf("%q", r.w.Message())
		}
	})
	for _, newer := range []string{CmdReferences, CmdDefinition} {
		t.Run("a newer "+newer, func(t *testing.T) {
			r := newRefsRig(t, implFiles())
			a := r.run(CmdImplementations, "Shape")
			b := r.run(newer, "Shape")
			a.answer <- several()
			for range 20 {
				r.frame()
				time.Sleep(5 * time.Millisecond)
			}
			if r.w.Multibuffer() != nil || r.w.cur.path != "a.go" {
				t.Fatalf("the replaced request landed: %q", r.w.Message())
			}
			b.answer <- goplsHits(hit("a.go", 3, 6), hit("a.go", 5, 7))
			r.settle()
			if msg := r.w.Message(); strings.Contains(msg, "implementations") || strings.Contains(msg, "not shown") {
				t.Fatalf("the newer: %q", msg)
			}
		})
	}
	t.Run("a newer implementations replaces references", func(t *testing.T) {
		r := newRefsRig(t, implFiles())
		a := r.run(CmdReferences, "Shape")
		b := r.run(CmdImplementations, "Shape")
		a.answer <- several()
		for range 20 {
			r.frame()
			time.Sleep(5 * time.Millisecond)
		}
		if r.w.Multibuffer() != nil {
			t.Fatalf("the replaced references landed: %q", r.w.Message())
		}
		b.answer <- several()
		r.settle()
		if r.w.Message() != "2 implementations of Shape" {
			t.Fatalf("%q", r.w.Message())
		}
	})
	t.Run("Close", func(t *testing.T) {
		r := newRefsRig(t, implFiles())
		a := r.run(CmdImplementations, "Shape")
		r.w.Close()
		a.answer <- several()
		r.w.loaders.Wait()
		r.frame()
		if r.w.Multibuffer() != nil {
			t.Fatal("landed after Close")
		}
	})
}

func TestImplNoNameAtTheCaret(t *testing.T) {
	src := implFiles()["a.go"]
	for name, at := range map[string]int{"whitespace": len("package a\n"), "a comment": strings.Index(src, "more") + 1, "end of file": len(src)} {
		t.Run(name, func(t *testing.T) {
			r := newRefsRig(t, implFiles())
			r.w.cur.ed.SelectRange(r.h, at, at)
			r.w.Run(r.h, CmdImplementations)
			r.none()
			want := "No symbol at cursor to find implementations of"
			if name == "a comment" {
				want = "No implementations in comments or strings"
			}
			if msg := r.w.Message(); msg != want {
				t.Fatalf("%q", msg)
			}
		})
	}
}
