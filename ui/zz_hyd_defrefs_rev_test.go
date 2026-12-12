package ui

// Review attacks on def-on-def-refs (5115c9888):
// ask(LookRefs) reuses asked := w.askedNow() and q from before LookDef,
// instead of taking the workspace state when LookRefs is actually asked.
//
// 1. BIG: If the asked file was unsaved when cmd-B started and is saved while
//    LookDef is in flight (no key pressed, Buf.Rev unchanged so lookLands
//    passes), LookRefs asks gopls on the saved disk file (AskedFed=0) while
//    askedIn checks the stale q.unsaved=true and refuses with notShownUnsaved.
// 2. BIG: If another open buffer (holding the only other use of the symbol)
//    changes revision (e.g. an agent edit or save) while LookDef is in flight,
//    LookRefs reads the new revision from gopls, but notShown compares it
//    against the stale pre-LookDef asked snapshot and drops the only use as
//    "not shown: changed".

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZHydDefRefsAskedSavedBetweenLegs(t *testing.T) {
	files := selfFiles()
	r := newRefsRig(t, files)

	// Make a.go unsaved without changing Solo's position (or shift it cleanly).
	aEd := r.w.cur.ed
	aEd.ReplaceText(0, 0, "// unsaved header\n")
	r.frame()
	if !r.w.cur.doc.Modified() {
		t.Fatal("setup: a.go not modified")
	}
	aText := r.w.cur.doc.Buf.Snapshot().Text().String()
	aRev := int64(r.w.cur.doc.Buf.Snapshot().Rev())

	// Start LookDef on Solo (now at line 4, col 6).
	a := r.run(CmdDefinition, "Solo")
	if q := r.last(); q.Kind != LookDef || q.Line != 4 || q.Col != 6 {
		t.Fatalf("asked %+v", q)
	}

	// Save a.go while LookDef is in flight (no key press, Buf.Rev stays aRev).
	aDoc := r.w.cur.doc
	if !aDoc.Save(false) {
		t.Fatal("setup: Save(false) refused")
	}
	aDoc.WaitSave()
	r.until("save settled", func() bool { r.frame(); return !aDoc.Busy() && !aDoc.Modified() })

	// LookDef answers with the fed-buffer declaration from when LookDef asked.
	aFed := aRev
	a.answer <- wire.LookupResult{
		Layer:    wire.LayerGopls,
		AskedFed: &aFed,
		Groups: []wire.HitGroup{{
			Count: 1,
			Hits:  []wire.LookupHit{{Path: "a.go", Line: 4, Col: 6, Fed: aRev}},
		}},
	}
	b := r.askNext()
	if q := r.last(); q.Kind != LookRefs || q.Path != "a.go" || q.Line != 4 || q.Col != 6 {
		t.Fatalf("then asked %+v", q)
	}

	// LookRefs now runs against saved a.go on disk (AskedFed=0, Disk=sha256(aText)).
	var zeroFed int64
	b.answer <- wire.LookupResult{
		Layer:    wire.LayerGopls,
		AskedFed: &zeroFed,
		Groups: []wire.HitGroup{{
			Count: 2,
			Hits: []wire.LookupHit{
				{Path: "a.go", Line: 4, Col: 6, Disk: sha256.Sum256([]byte(aText))},
				{Path: "b.go", Line: 4, Col: 2, Disk: sha256.Sum256([]byte(files["b.go"]))},
			},
		}},
	}
	r.settle()

	if r.w.cur.path != "b.go" || r.selected() != "Solo" || r.w.Message() != "1 reference to Solo: b.go:4" {
		t.Fatalf("saved-between-legs refused or wrong: cur=%q sel=%q msg=%q", r.w.cur.path, r.selected(), r.w.Message())
	}
}

func TestZZHydDefRefsTargetChangedBetweenLegs(t *testing.T) {
	t.Run("agent edits unsaved target", func(t *testing.T) {
		files := selfFiles()
		files["b.go"] = "package a\n\nfunc C() {}\n"
		r := newRefsRig(t, files)

		// Open b.go with an initial unsaved edit, then return to a.go.
		r.r74Open("b.go")
		bDoc := r.w.cur.doc
		bEd := r.w.cur.ed
		bEd.ReplaceText(0, 0, "// draft 1\n")
		r.frame()
		r.r74Open("a.go")

		// Start LookDef on Solo in a.go (snapshots b.go at draft 1 rev).
		a := r.run(CmdDefinition, "Solo")

		// While LookDef is in flight, an agent edits b.go to add the only other use of Solo.
		snap1 := bDoc.Buf.Snapshot()
		newB := "package a\n\nfunc C() {\n\tSolo()\n}\n"
		cs, err := change.New(snap1.Text().Len(), change.Replace{Start: 0, End: snap1.Text().Len(), Text: newB})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := bDoc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap1.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		r.frame()
		rev2 := int64(bDoc.Buf.Snapshot().Rev())

		// LookDef answers self; LookRefs runs AFTER b.go reached rev2.
		a.answer <- goplsHits(soloDecl)
		b := r.askNext()
		b.answer <- wire.LookupResult{
			Layer: wire.LayerGopls,
			Groups: []wire.HitGroup{{
				Count: 2,
				Hits: []wire.LookupHit{
					soloDecl,
					{Path: "b.go", Line: 4, Col: 2, Fed: rev2},
				},
			}},
		}
		r.settle()

		if r.w.cur.path != "b.go" || r.selected() != "Solo" || !strings.HasPrefix(r.w.Message(), "1 reference to Solo: b.go:4") {
			t.Fatalf("only other use in unsaved b.go dropped: cur=%q sel=%q msg=%q", r.w.cur.path, r.selected(), r.w.Message())
		}
	})

	t.Run("unsaved target saved between legs", func(t *testing.T) {
		files := selfFiles()
		r := newRefsRig(t, files)

		// Open b.go with an unsaved edit that shifts Solo() to line 5, then return to a.go.
		r.r74Open("b.go")
		bDoc := r.w.cur.doc
		r.w.cur.ed.ReplaceText(0, 0, "// header\n")
		r.frame()
		bText := bDoc.Buf.Snapshot().Text().String()
		r.r74Open("a.go")

		// Start LookDef on Solo in a.go (snapshots b.go as unsaved).
		a := r.run(CmdDefinition, "Solo")

		// Save b.go while LookDef is in flight.
		if !bDoc.Save(false) {
			t.Fatal("setup: Save(false) refused")
		}
		bDoc.WaitSave()
		r.until("b.go saved", func() bool { r.frame(); return !bDoc.Busy() && !bDoc.Modified() })

		a.answer <- goplsHits(soloDecl)
		b := r.askNext()
		b.answer <- wire.LookupResult{
			Layer: wire.LayerGopls,
			Groups: []wire.HitGroup{{
				Count: 2,
				Hits: []wire.LookupHit{
					soloDecl,
					{Path: "b.go", Line: 5, Col: 2, Disk: sha256.Sum256([]byte(bText))},
				},
			}},
		}
		r.settle()

		if r.w.cur.path != "b.go" || r.selected() != "Solo" || !strings.HasPrefix(r.w.Message(), "1 reference to Solo: b.go:5") {
			t.Fatalf("target saved between legs dropped: cur=%q sel=%q msg=%q", r.w.cur.path, r.selected(), r.w.Message())
		}
	})
}
