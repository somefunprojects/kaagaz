package ui

// cmd-B and cmd-click on a name that is its own definition show its
// references, as CmdReferences shows them: one other jumps, several are the
// list, none says so. A definition elsewhere (the same name in another file)
// still lands as a definition.

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Solo is declared in a.go at line 3, column 6; used at a.go:6:2 and b.go:4:2.
func selfFiles() map[string]string {
	return map[string]string{
		"a.go": "package a\n\nfunc Solo() {}\n\nfunc B() {\n\tSolo()\n}\n",
		"b.go": "package a\n\nfunc C() {\n\tSolo()\n}\n",
		"c.go": "package a\n\nfunc Solo() {}\n",
	}
}

var soloDecl = hit("a.go", 3, 6)

// onSelf asks the definition of Solo at its declaration (by cmd-B or a
// cmd-click), answers it with the declaration itself and returns the
// references lookup that follows.
func onSelf(t *testing.T, r *refsRig, click bool) *defAsked {
	t.Helper()
	var a *defAsked
	if click {
		a = r.click("Solo") // the first is the declaration
	} else {
		a = r.run(CmdDefinition, "Solo")
	}
	if q := r.last(); q.Kind != LookDef || q.Line != 3 || q.Col != 6 {
		t.Fatalf("asked %+v", q)
	}
	a.answer <- goplsHits(soloDecl)
	b := r.askNext()
	if q := r.last(); q != (DefRequest{Path: "a.go", Line: 3, Col: 6, Name: "Solo", Kind: LookRefs}) {
		t.Fatalf("then asked %+v", q)
	}
	return b
}

func TestDefOnItselfShowsReferences(t *testing.T) {
	for _, click := range []bool{false, true} {
		name := "cmd-B"
		if click {
			name = "cmd-click"
		}
		t.Run(name+" one other jumps", func(t *testing.T) {
			r := newRefsRig(t, selfFiles())
			onSelf(t, r, click).answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
			r.settle()
			if r.w.cur.path != "b.go" || r.selected() != "Solo" || r.w.Message() != "1 reference to Solo: b.go:4" {
				t.Fatalf("in %s, %q selected, %q", r.w.cur.path, r.selected(), r.w.Message())
			}
			if !r.w.navStep(r.h, false) || r.w.cur.path != "a.go" {
				t.Fatal("back did not return")
			}
		})
		t.Run(name+" several are the list", func(t *testing.T) {
			r := newRefsRig(t, selfFiles())
			onSelf(t, r, click).answer <- goplsHits(soloDecl, hit("a.go", 6, 2), hit("b.go", 4, 2))
			r.settle()
			if r.w.Multibuffer() == nil || r.w.Message() != "3 references to Solo" {
				t.Fatalf("no list: %q", r.w.Message())
			}
		})
		t.Run(name+" only itself", func(t *testing.T) {
			r := newRefsRig(t, selfFiles())
			b := onSelf(t, r, click)
			before := r.r74State()
			b.answer <- goplsHits(soloDecl)
			r.settle()
			if msg := r.w.Message(); msg != "no other references to Solo" || r.r74State() != before || r.w.Multibuffer() != nil {
				t.Fatalf("%q; %s, was %s", msg, r.r74State(), before)
			}
			r.none() // and no third lookup
		})
		t.Run(name+" none", func(t *testing.T) {
			r := newRefsRig(t, selfFiles())
			onSelf(t, r, click).answer <- wire.LookupResult{}
			r.settle()
			if msg := r.w.Message(); msg != "no references found to Solo" {
				t.Fatalf("%q", msg)
			}
		})
	}
}

// The same name declared in another file is a definition, not itself.
func TestDefOnItselfOnlyWhenTheSamePlace(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	r.run(CmdDefinition, "Solo").answer <- goplsHits(hit("c.go", 3, 6))
	r.settle()
	r.none()
	if r.w.cur.path != "c.go" || !strings.HasPrefix(r.w.Message(), "definition of Solo: c.go:3") {
		t.Fatalf("in %s: %q", r.w.cur.path, r.w.Message())
	}
	// the same file, another place: a definition too
	r.w.showIn(r.w.tabs["a.go"], paneLeft)
	r.frame()
	r.run(CmdDefinition, "Solo").answer <- goplsHits(hit("a.go", 6, 2))
	r.settle()
	r.none()
	if m := r.w.cur.ed.Selections().Main(); r.w.cur.path != "a.go" || m.From() != strings.Index(selfFiles()["a.go"], "\tSolo")+1 {
		t.Fatalf("in %s at %d: %q", r.w.cur.path, m.From(), r.w.Message())
	}
}

// The person moved on while the references were asked: they are dropped,
// as CmdReferences' are; a second cmd-B replaces them.
func TestDefOnItselfReferencesDropLikeReferences(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	b := onSelf(t, r, false)
	c := r.run(CmdDefinition, "Solo") // cmd-B again, fast
	b.answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
	r.frame()
	if r.w.cur.path != "a.go" {
		t.Fatal("the replaced references landed")
	}
	c.answer <- goplsHits(hit("c.go", 3, 6))
	r.settle()
	if r.w.cur.path != "c.go" {
		t.Fatalf("the newer did not land: %q", r.w.Message())
	}
	r.w.showIn(r.w.tabs["a.go"], paneLeft)
	r.frame()
	b = onSelf(t, r, false)
	r.w.Event(r.h, port.Stroke{Key: port.KeyRune, Rune: 'x'})
	r.frame()
	b.answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
	r.settle()
	if r.w.cur.path != "a.go" {
		t.Fatal("references landed after a key")
	}
}

// In a multibuffer excerpt, cmd-click on the declaration asks its
// references from the same place.
func TestDefOnItselfInAnExcerpt(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	r.openMb("a.go:1-7", "b.go:1-5")
	r.press(r.mbPoint("Solo"), port.ModCmd) // the first is the declaration
	r.frame()
	a := r.ask()
	if q := r.last(); q.Kind != LookDef || q.Path != "a.go" || q.Line != 3 {
		t.Fatalf("asked %+v", q)
	}
	a.answer <- goplsHits(soloDecl)
	b := r.askNext()
	if q := r.last(); q.Kind != LookRefs || q.Path != "a.go" || q.Line != 3 || q.Col != 6 {
		t.Fatalf("then asked %+v", q)
	}
	b.answer <- goplsHits(soloDecl)
	r.settle()
	if msg := r.w.Message(); msg != "no other references to Solo" {
		t.Fatalf("%q", msg)
	}
}

// askNext is the next lookup, the frames run until it is asked.
func (r *refsRig) askNext() *defAsked {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.frame()
		select {
		case a := <-r.asked:
			return a
		case <-time.After(5 * time.Millisecond):
		}
	}
	r.t.Fatalf("no lookup (%q)", r.w.Message())
	return nil
}

// Find references itself is as it was: the declaration and one other are
// two references.
func TestDefOnItselfLeavesFindReferences(t *testing.T) {
	r := newRefsRig(t, selfFiles())
	r.run(CmdReferences, "Solo").answer <- goplsHits(soloDecl, hit("b.go", 4, 2))
	r.settle()
	if r.w.Multibuffer() == nil || r.w.Message() != "2 references to Solo" {
		t.Fatalf("%q", r.w.Message())
	}
}
