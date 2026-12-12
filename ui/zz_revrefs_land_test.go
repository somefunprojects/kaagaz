package ui

// Reviewer attacks on find references (rev-nav-refs): landing, counting.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/wire"
)

// The caret's own place survives, the other hit is dropped: nothing moves,
// and the line still counts the dropped one.
func TestRevRefsSelfSurvivesOneDropped(t *testing.T) {
	r := newRefsRig(t, r74Files())
	r.r74Tab("package a\n\n// typed\nfunc Helper() {}\n")
	a := r.run(CmdReferences, "Helper")
	before := r.r74State()
	a.answer <- r74Answer(wire.LayerIndex, true, useA, hit("b.go", 3, 6))
	r.settle()
	msg := r.w.Message()
	if !strings.HasPrefix(msg, "no other references to Helper, 1 not shown: unsaved") || r.r74State() != before {
		t.Fatalf("%q; %s, was %s", msg, r.r74State(), before)
	}
}

// A hit whose file is gone between the answer and the read (an agent
// deleted it): that one is counted, the others are still listed. Not:
// nothing shown at all because of one file.
func TestRevRefsOneFileGoneTheRestStillShown(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	a.answer <- goplsHits(useA, declC, hit("gone.go", 3, 6))
	r.settle()
	msg := r.w.Message()
	if r.w.Multibuffer() == nil || !strings.HasPrefix(msg, "2 references to Helper, 1 not shown") {
		t.Fatalf("one missing file: mb %v, %q", r.w.Multibuffer() != nil, msg)
	}
}

// The whole answer refused (the asked file's bytes changed on disk during
// the lookup, R75 a): the line says what was not shown and how many.
func TestRevRefsWholeAnswerRefusedSaysWhatAndHowMany(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	r.g.Store.(*memStore).set(r.w.cur.doc.Path, "// on disk\n"+defSrc)
	a.answer <- goplsHits(useA, declB, declC)
	r.settle()
	msg := r.w.Message()
	if !strings.Contains(msg, "not shown") {
		t.Fatalf("premise: not refused: %q", msg)
	}
	if !strings.Contains(msg, "references to Helper") || !strings.Contains(msg, "3") {
		t.Fatalf("a refusal of 3 references names neither what nor how many: %q", msg)
	}
}

// Hundreds of references: all listed and counted, landing promptly.
func TestRevRefsHundreds(t *testing.T) {
	loadbudget.Watch(t)
	const n = 1500
	c := "package a\n\nfunc Helper() {}\n" + strings.Repeat("var _ = Helper\n", n)
	files := landFiles()
	files["c.go"] = c
	r := newRefsRig(t, files)
	a := r.run(CmdReferences, "Helper")
	hits := []wire.LookupHit{useA, declC}
	for i := range n {
		hits = append(hits, hit("c.go", 4+i, 9))
	}
	start := time.Now()
	a.answer <- goplsHits(hits...)
	r.settle()
	took := time.Since(start)
	want := fmt.Sprintf("%d references to Helper", n+2)
	if msg := r.w.Message(); r.w.Multibuffer() == nil || msg != want {
		t.Fatalf("%q, want %q", msg, want)
	}
	if took > loadbudget.Budget(3*time.Second) {
		t.Fatalf("%d references took %v to land", n+2, took)
	}
}

// Asked from inside the references list itself (the caret on a name in an
// excerpt): asked at that file's place, and the caret's own place alone
// moves nothing.
func TestRevRefsFromTheList(t *testing.T) {
	r := newRefsRig(t, landFiles())
	a := r.run(CmdReferences, "Helper")
	a.answer <- goplsHits(useA, declB, declC)
	r.settle()
	if r.w.Multibuffer() == nil {
		t.Fatalf("premise: no list: %q", r.w.Message())
	}
	r.mbPoint("Helper")
	if !r.w.Run(r.h, CmdReferences) {
		t.Fatalf("references did not run in the list: %q", r.w.Message())
	}
	b := r.ask()
	q := r.last()
	if q.Kind != LookRefs || q.Name != "Helper" {
		t.Fatalf("asked %+v", q)
	}
	b.answer <- goplsHits(hit(q.Path, q.Line, q.Col))
	r.settle()
	if msg := r.w.Message(); msg != "no other references to Helper" {
		t.Fatalf("its own place: %q", msg)
	}
}
