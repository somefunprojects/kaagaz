package ui

// Find references (CmdReferences), attacked: it asks as cmd-B asks, at the
// caret's name, with its kind; several open as a list, one jumps, the
// caret's own place alone moves nothing; a dropped hit is counted, never
// shown at a wrong place; an answer after the person moved on is dropped.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

type refsRig struct {
	*defRig
	mu   sync.Mutex
	reqs []DefRequest
}

func newRefsRig(t *testing.T, files map[string]string) *refsRig {
	r := &refsRig{defRig: newDefRigOf(t, files)}
	end := make(chan struct{})
	t.Cleanup(func() { close(end) })
	r.w.SetDef(func(_ context.Context, q DefRequest) (wire.LookupResult, error) {
		r.mu.Lock()
		r.reqs = append(r.reqs, q)
		r.mu.Unlock()
		a := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1), err: make(chan error, 1)}
		r.asked <- a
		select {
		case v := <-a.answer:
			return v, nil
		case err := <-a.err:
			return wire.LookupResult{}, err
		case <-end:
			return wire.LookupResult{}, context.Canceled
		}
	})
	return r
}

// caret puts the file pane's caret at the second byte of the first name.
func (r *refsRig) caret(name string) {
	r.t.Helper()
	at := strings.Index(r.w.cur.doc.Buf.Snapshot().Text().String(), name)
	if at < 0 {
		r.t.Fatalf("no %q", name)
	}
	r.w.cur.ed.SelectRange(r.h, at+1, at+1)
	r.frame()
}

// run runs id with the caret on name and returns its lookup.
func (r *refsRig) run(id, name string) *defAsked {
	r.t.Helper()
	r.caret(name)
	if !r.w.Run(r.h, id) {
		r.t.Fatalf("%s did not run", id)
	}
	a := r.ask()
	if a.name != name {
		r.t.Fatalf("asked about %q, want %q", a.name, name)
	}
	return a
}

func (r *refsRig) last() DefRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reqs[len(r.reqs)-1]
}

func (r *refsRig) none() {
	r.t.Helper()
	r.frame()
	select {
	case a := <-r.asked:
		r.t.Fatalf("asked about %q", a.name)
	case <-time.After(50 * time.Millisecond):
	}
}

func goplsHits(hits ...wire.LookupHit) wire.LookupResult {
	return wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Count: len(hits), Hits: hits}}}
}

func hit(path string, line, col int) wire.LookupHit {
	return wire.LookupHit{Path: path, Line: line, Col: col}
}

// Helper in defSrc: line 4, column 2; in b.go and c.go: line 3, column 6.
var (
	useA  = hit("a.go", 4, 2)
	declB = hit("b.go", 3, 6)
	declC = hit("c.go", 3, 6)
)

func TestRefsAskAtTheCaretWithTheirKind(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	if q := r.last(); q != (DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookRefs}) {
		t.Fatalf("asked %+v", q)
	}
	if msg := r.w.Message(); msg != "finding references to Helper (waiting for gopls)… (esc cancels)" {
		t.Fatalf("while asking: %q", msg)
	}
	a.answer <- wire.LookupResult{}
	r.settle()
	if msg := r.w.Message(); msg != "no references found to Helper" {
		t.Fatalf("%q", msg)
	}
	r.run(CmdDefinition, "Helper")
	if q := r.last(); q.Kind != LookDef {
		t.Fatalf("cmd-B asked %+v", q)
	}
	if !strings.Contains(fmt.Sprint(Commands()), "references.find Find references") {
		t.Fatal("not in the command list")
	}
}

func TestRefsSeveralOpenAsAListAndBackReturns(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	a.answer <- goplsHits(useA, declB, declC)
	r.settle()
	if r.w.Multibuffer() == nil || r.w.Message() != "3 references to Helper" {
		t.Fatalf("no list: %q", r.w.Message())
	}
	if !r.w.Run(r.h, CmdMbBack) {
		t.Fatal("no back")
	}
	r.frame()
	m := r.w.cur.ed.Selections().Main()
	if r.w.cur.path != "a.go" || m.Head != strings.Index(defSrc, "Helper")+1 || r.w.target() != paneLeft {
		t.Fatalf("back went to %s at %d, pane %v", r.w.cur.path, m.Head, r.w.target())
	}
}

func TestRefsOneElsewhereJumps(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	a.answer <- goplsHits(hit("c.go", 3, 6))
	r.settle()
	if r.w.cur.path != "c.go" || r.selected() != "Helper" || r.w.Message() != "1 reference to Helper: c.go:3" {
		t.Fatalf("in %s, %q selected, %q", r.w.cur.path, r.selected(), r.w.Message())
	}
	if !r.w.navStep(r.h, false) || r.w.cur.path != "a.go" {
		t.Fatal("back did not return")
	}
}

func TestRefsOnlyTheCaretsOwnPlace(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	before := r.r74State()
	a.answer <- goplsHits(useA)
	r.settle()
	if msg := r.w.Message(); msg != "no other references to Helper" || r.r74State() != before || r.w.Multibuffer() != nil {
		t.Fatalf("%q; %s, was %s", msg, r.r74State(), before)
	}
	// the same line, another column: a reference, and it jumps
	a = r.run(CmdReferences, "Helper")
	a.answer <- goplsHits(hit("a.go", 3, 6)) // "A" of func A: not Helper, so not shown
	r.settle()
	if msg := r.w.Message(); !strings.Contains(msg, "1 not shown: changed") || r.r74State() != before {
		t.Fatalf("a range not spelling the name: %q", msg)
	}
}

// Two answers, one dropped: the one left jumps and the line counts the
// other.
func TestRefsOneLeftOfTwoJumpsAndCountsTheOther(t *testing.T) {
	for _, c := range []struct {
		name, edit string
		answer     wire.LookupResult
		why        string
	}{
		{"index hit in an unsaved file", "package a\n\n// typed\nfunc Helper() {}\n",
			r74Answer(wire.LayerIndex, true, hit("b.go", 3, 6), hit("c.go", 3, 6)), "1 not shown: unsaved"},
		{"gopls range no longer spells the name", "package a\n\nfunc Other_() {}\n",
			goplsHits(hit("b.go", 3, 6), hit("c.go", 3, 6)), "1 not shown: changed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := &refsRig{}
			r = newRefsRig(t, r74Files())
			r.r74Tab(c.edit)
			a := r.run(CmdReferences, "Helper")
			a.answer <- c.answer
			r.settle()
			msg := r.w.Message()
			if r.w.cur.path != "c.go" || r.selected() != "Helper" || !strings.HasPrefix(msg, "1 reference to Helper: c.go:3, "+c.why) {
				t.Fatalf("in %s, %q selected, %q", r.w.cur.path, r.selected(), msg)
			}
			if c.answer.Layer == wire.LayerIndex && !strings.Contains(msg, "by name, not by type") {
				t.Fatalf("an index answer not labelled: %q", msg)
			}
		})
	}
}

// gopls warming: the index answers, and its hit in an unsaved file is
// counted, not shown (R67a, R74).
func TestRefsIndexIntoAnUnsavedFile(t *testing.T) {
	r := newRefsRig(t, r74Files())
	r.r74Tab("package a\n\n// typed\nfunc Helper() {}\n")
	r.caret("Helper")
	before := r.r74State()
	a := r.run(CmdReferences, "Helper")
	a.answer <- r74Answer(wire.LayerIndex, true)
	r.settle()
	msg := r.w.Message()
	if !strings.HasPrefix(msg, "no references to Helper shown, 1 not shown: unsaved, by name, not by type") || r.r74State() != before {
		t.Fatalf("%q; %s", msg, r.r74State())
	}
	// several, the unsaved one among them: a list of the rest, counted
	a = r.run(CmdReferences, "Helper")
	v := r74Answer(wire.LayerIndex, true, hit("b.go", 3, 6), hit("c.go", 3, 6), useA)
	a.answer <- v
	r.settle()
	if msg := r.w.Message(); r.w.Multibuffer() == nil || !strings.HasPrefix(msg, "2 references to Helper, 1 not shown: unsaved, by name, not by type") {
		t.Fatalf("%q", msg)
	}
	for _, x := range r.w.listResults().xs {
		if x.path == "b.go" {
			t.Fatal("the unsaved file's index hit is in the list")
		}
	}
}

// A gopls hit in a file unsaved at the question whose text above it
// changed before the answer: not shown, counted.
func TestRefsHitInAFileChangedSinceTheQuestion(t *testing.T) {
	r := newRefsRig(t, r74Files())
	r.r74Tab("package a\n\nfunc Helper() {}\n// typed\n")
	a := r.run(CmdReferences, "Helper")
	b := r.w.tabs["b.go"].ed
	b.ReplaceText(0, 0, "// the agent\n")
	r.frame()
	a.answer <- goplsHits(hit("b.go", 3, 6), hit("c.go", 3, 6), useA)
	r.settle()
	if msg := r.w.Message(); r.w.Multibuffer() == nil || msg != "2 references to Helper, 1 not shown: changed" {
		t.Fatalf("%q", msg)
	}
}

// The answer's own counts: dropped by the lookup, outside, past the cap.
func TestRefsDroppedByTheLookupAreCounted(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	v := goplsHits(useA, declB, declC)
	v.Groups[0].Count = 5 // two past the cap
	v.Dropped, v.Outside = 4, 1
	a.answer <- v
	r.settle()
	if msg := r.w.Message(); msg != "3 references to Helper, 1 not shown: outside the workspace, 5 not shown: dropped by the lookup" {
		t.Fatalf("%q", msg)
	}
}

func agentEdit(t testing.TB, b *buffer.Buffer) {
	s := b.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// agent\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// R72 for references: dropped after a key, an edit of the asked buffer, a
// newer lookup of either kind; landed after the hand.
func TestRefsAfterThePersonMovedOn(t *testing.T) {
	several := func() wire.LookupResult { return goplsHits(useA, declB, declC) }
	for _, c := range []struct {
		name  string
		do    func(r *refsRig) *defAsked // a newer lookup, if any
		lands bool
		say   string
	}{
		{"a key", func(r *refsRig) *defAsked { r.w.Event(r.h, port.Stroke{Key: port.KeyRight}); return nil }, false,
			"the references to Helper discarded: cursor moved"},
		{"undo", func(r *refsRig) *defAsked {
			r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd})
			return nil
		}, false, "the references to Helper discarded: cursor moved"},
		{"an agent's edit of the asked file", func(r *refsRig) *defAsked { agentEdit(r.t, r.w.cur.doc.Buf); return nil }, false,
			"the references to Helper discarded: a.go changed"},
		{"a reload of the asked file", func(r *refsRig) *defAsked {
			d := r.w.cur.doc
			r.g.Store.(*memStore).set(d.Path, "// reloaded\n"+defSrc)
			d.CheckDisk()
			r.until("the reload", func() bool {
				r.frame()
				return strings.HasPrefix(d.Buf.Snapshot().Text().String(), "// reloaded") && !d.Busy()
			})
			return nil
		}, false, "the references to Helper discarded: a.go changed"},
		{"esc", func(r *refsRig) *defAsked { r.w.Event(r.h, port.Stroke{Key: port.KeyEscape}); return nil }, false, ""},
		{"a wheel", func(r *refsRig) *defAsked { r.wheel(); return nil }, true, ""},
		{"focus to the host", func(r *refsRig) *defAsked { r.w.Event(r.h, port.FocusEvent{}); return nil }, true, ""},
		{"a newer cmd-B", func(r *refsRig) *defAsked {
			at := strings.Index(defSrc, "Other") + 1
			r.w.cur.ed.SelectRange(r.h, at, at)
			r.w.Run(r.h, CmdDefinition)
			return r.ask()
		}, false, ""},
		{"a repeat press", func(r *refsRig) *defAsked { r.w.Run(r.h, CmdReferences); return r.ask() }, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRefsRig(t, landFiles())
			a := r.run(CmdReferences, "Helper")
			newer := c.do(r)
			r.frame()
			a.answer <- several()
			if newer != nil { // the older answer is in: it never lands while the newer waits
				for range 20 {
					r.frame()
					time.Sleep(5 * time.Millisecond)
				}
				if r.w.Multibuffer() != nil || r.w.cur.path != "a.go" {
					t.Fatalf("the replaced request landed: %q", r.w.Message())
				}
				if r.last().Kind == LookDef {
					newer.answer <- defAt("c.go")
					r.settle()
					if msg := r.w.Message(); r.w.Multibuffer() != nil || msg != "definition of Other: c.go:3" {
						t.Fatalf("the newer definition: %q", msg)
					}
					return
				}
				newer.answer <- several()
				r.settle()
				if r.w.Multibuffer() == nil || r.w.Message() != "3 references to Helper" {
					t.Fatalf("the repeat: %q", r.w.Message())
				}
				return
			}
			r.settle()
			msg := r.w.Message()
			if got := r.w.Multibuffer() != nil; got != c.lands {
				t.Fatalf("landed %v, want %v: %q", got, c.lands, msg)
			}
			if c.say != "" && msg != c.say {
				t.Fatalf("said %q, want %q", msg, c.say)
			}
		})
	}
}

func TestRefsNewerReplaceAPendingDefinition(t *testing.T) {
	r := newRefsRig(t, landFiles())
	def := r.run(CmdDefinition, "Helper")
	refs := r.run(CmdReferences, "Helper")
	def.answer <- defAt("b.go")
	for range 20 {
		r.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if r.w.cur.path != "a.go" {
		t.Fatalf("the replaced definition landed: %q", r.w.Message())
	}
	refs.answer <- goplsHits(declC)
	r.settle()
	if r.w.Message() != "1 reference to Helper: c.go:3" {
		t.Fatalf("%q", r.w.Message())
	}
}

func TestRefsCloseDuringTheWait(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	r.w.Close()
	a.answer <- goplsHits(useA, declB)
	r.w.loaders.Wait()
	r.frame()
	if r.w.Multibuffer() != nil || r.w.cur.path != "a.go" {
		t.Fatalf("landed after Close: %q", r.w.Message())
	}
}

func TestRefsNonASCIIColumnInBytes(t *testing.T) {
	src := "package a\n\nfunc Éte() {\n\t_ = \"é🙂\"; Éte()\n}\n"
	r := newRefsRig(t, map[string]string{"a.go": src, "b.go": "package a\n\nvar _ = Éte\n"})
	r.caret("; Éte")
	r.w.cur.ed.SelectRange(r.h, strings.Index(src, "; Éte")+3, strings.Index(src, "; Éte")+3)
	if !r.w.Run(r.h, CmdReferences) {
		t.Fatal("no run")
	}
	a := r.ask()
	if q := r.last(); q.Line != 4 || q.Col != 16 || q.Name != "Éte" {
		t.Fatalf("asked %+v (want line 4, byte column 16)", q)
	}
	a.answer <- goplsHits(hit("a.go", 4, 16))
	r.settle()
	if msg := r.w.Message(); msg != "no other references to Éte" {
		t.Fatalf("%q", msg)
	}
	r.w.cur.ed.SelectRange(r.h, strings.Index(src, "; Éte")+3, strings.Index(src, "; Éte")+3)
	r.w.Run(r.h, CmdReferences)
	a = r.ask()
	a.answer <- goplsHits(hit("a.go", 4, 16), hit("a.go", 3, 6), hit("b.go", 3, 9))
	r.settle()
	if msg := r.w.Message(); r.w.Multibuffer() == nil || msg != "3 references to Éte" {
		t.Fatalf("%q", msg)
	}
}

func TestRefsNoNameAtTheCaret(t *testing.T) {
	src := defSrc + "// Helper in a comment\nvar s = \"Helper in a string\"\n"
	for name, at := range map[string]int{
		"whitespace":  len("package a\n"),
		"a comment":   strings.Index(src, "Helper in a comment") + 1,
		"a string":    strings.Index(src, "Helper in a string") + 1,
		"end of file": len(src),
	} {
		t.Run(name, func(t *testing.T) {
			r := newRefsRig(t, map[string]string{"a.go": src})
			r.w.cur.ed.SelectRange(r.h, at, at)
			r.w.Run(r.h, CmdReferences)
			r.none()
			want := "No symbol at cursor to find references to"
			if name == "a comment" || name == "a string" { // a word there: said so (rev-nav-refs SMALL 5)
				want = "No references in comments or strings"
			}
			if msg := r.w.Message(); msg != want {
				t.Fatalf("%q", msg)
			}
		})
	}
}

// R84: words typed after the list or the jump lands on an open box never
// reach code.
func TestRefsLandOnABox(t *testing.T) {
	for name, hits := range map[string][]wire.LookupHit{"one": {declB}, "several": {useA, declB, declC}} {
		t.Run(name, func(t *testing.T) {
			r := newRefsRig(t, landFiles())
			w := r.w
			text := w.cur.doc.Buf.Snapshot().Text()
			z := text.LineEnd(0)
			v, err := w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(w.cur.doc.Buf.Snapshot().Rev()), Start: 0, End: z, Quote: text.Slice(0, z).String()}, "a draft", comments.Human)
			if err != nil {
				t.Fatal(err)
			}
			w.bookChanged()
			r.frame()
			a := r.run(CmdReferences, "Helper")
			w.openDraft(r.h, v.ID, 0, -1) // by a press: no key (R72)
			r.frame()
			a.answer <- goplsHits(hits...)
			r.settle()
			if w.comp != nil {
				t.Fatalf("premise: it did not land: %q", w.Message())
			}
			// before the next frame, then after it
			r.driver().Type("meant for the box")
			r.frame()
			w.Event(r.h, port.PasteEvent{Text: "meant for the box"})
			r.frame()
			if d := w.Dirty(); len(d) > 0 {
				t.Errorf("TYPED INTO CODE: %v (%q)", d, w.Message())
			}
		})
	}
}

// The line is painted, its count first, in a narrow pane.
func TestRefsLineIsPainted(t *testing.T) {
	for _, px := range []float32{800, 120 * 8} {
		t.Run(fmt.Sprint(px), func(t *testing.T) {
			r := newRefsRig(t, r74Files())
			r.size.X = px
			r.r74Tab(r74B + "// typed\n")
			r.frame()
			a := r.run(CmdReferences, "Helper")
			a.answer <- r74Answer(wire.LayerIndex, true, hit("b.go", 3, 6), hit("c.go", 3, 6), useA)
			r.settle()
			r.c.keep = true
			r.frame()
			r.frame()
			const head = "2 references to Helper, 1 not shown: unsaved"
			for _, s := range r.c.texts {
				if strings.HasPrefix(s, head) {
					return
				}
			}
			t.Fatalf("%q not painted (%v wide): %q", r.w.Message(), px, r.c.texts)
		})
	}
}
