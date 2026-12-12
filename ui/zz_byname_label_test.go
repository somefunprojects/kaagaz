package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// A cold cmd-click answered by name (the index while gopls loads or is not
// running) reads as by name, not as references: the results tab is
// "<name> · by name" and the strip "<N> by name: <name>" then the tail,
// with "by name" said once. gopls's answers keep "<name>" and
// "<N> definitions of <name>".

func byNameAnswer(fallback string, paths ...string) wire.LookupResult {
	var hs []wire.LookupHit
	for _, p := range paths {
		hs = append(hs, lineHit(p, 3, r74Files()[p]))
	}
	return wire.LookupResult{Layer: wire.LayerIndex, Fallback: fallback, Groups: []wire.HitGroup{{Hits: hs}}}
}

func goplsAnswer(paths ...string) wire.LookupResult {
	v := byNameAnswer("", paths...)
	v.Layer = wire.LayerGopls
	return v
}

func (r *defRig) resultTitles() []string {
	var out []string
	for _, p := range r.w.results() {
		out = append(out, p.title)
	}
	return out
}

func TestZZByNameSeveralTitleAndStrip(t *testing.T) {
	for _, c := range []struct{ fallback, strip string }{
		{"by name · gopls loading", "2 by name: Helper · gopls loading"},
		{"by name · gopls not running", "2 by name: Helper · gopls not running"},
		{"by name · gopls loading · 1 first: imported here", "2 by name: Helper · gopls loading · 1 first: imported here"},
		{"gopls off for this repo", "2 by name: Helper · gopls off for this repo"}, // an index answer of another word: kept whole
	} {
		t.Run(c.fallback, func(t *testing.T) {
			r := newDefRigOf(t, r74Files())
			a := r.click("Helper")
			a.answer <- byNameAnswer(c.fallback, "b.go", "c.go")
			r.settle()
			if msg := r.w.Message(); msg != c.strip || strings.Count(msg, "by name") != 1 {
				t.Fatalf("strip %q, want %q", msg, c.strip)
			}
			if got := r.resultTitles(); len(got) != 1 || got[0] != "Helper · by name" {
				t.Fatalf("results tabs %q", got)
			}
		})
	}
}

func TestZZByNameOneHitJumpSaysByName(t *testing.T) {
	for _, why := range []string{"gopls loading", "gopls not running"} {
		r := newDefRigOf(t, r74Files())
		a := r.click("Helper")
		a.answer <- byNameAnswer("by name · "+why, "c.go")
		r.settle()
		if msg, want := r.w.Message(), "definition of Helper: c.go:3 · by name · "+why; msg != want || r.w.cur.path != "c.go" {
			t.Fatalf("%q in %s, want %q", msg, r.w.cur.path, want)
		}
		if got := r.resultTitles(); len(got) != 0 {
			t.Fatalf("one hit opened results %q", got)
		}
	}
}

func TestZZByNameGoplsAnswerUnchanged(t *testing.T) {
	r := newDefRigOf(t, r74Files())
	a := r.click("Helper")
	a.answer <- goplsAnswer("b.go", "c.go")
	r.settle()
	if msg := r.w.Message(); msg != "2 definitions of Helper" {
		t.Fatalf("strip %q", msg)
	}
	if got := r.resultTitles(); len(got) != 1 || got[0] != "Helper" {
		t.Fatalf("results tabs %q", got)
	}
}

// A second by-name click for the name replaces its by-name tab; gopls's
// later answer opens its own tab beside it, and neither replaces the other.
func TestZZByNameTabsReplaceOnlyTheirOwn(t *testing.T) {
	r := newDefRigOf(t, r74Files())
	step := func(v wire.LookupResult, want ...string) {
		t.Helper()
		r.r74Open("a.go")
		a := r.click("Helper")
		a.answer <- v
		r.settle()
		if got := r.resultTitles(); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("results tabs %q, want %q (%q)", got, want, r.w.Message())
		}
	}
	step(byNameAnswer("by name · gopls loading", "b.go", "c.go"), "Helper · by name")
	step(byNameAnswer("by name · gopls loading", "b.go", "c.go"), "Helper · by name")
	step(goplsAnswer("b.go", "c.go"), "Helper · by name", "Helper")
	step(byNameAnswer("by name · gopls not running", "b.go", "c.go"), "Helper · by name", "Helper")
	step(goplsAnswer("b.go", "c.go"), "Helper · by name", "Helper")
}

// A non-ASCII name reads the same; a clicked name is one word, so no "·"
// or space can be in it (nameAt takes view.WordAt's word).
func TestZZByNameNameIsOneWord(t *testing.T) {
	for _, s := range []string{"a·b", "a b"} {
		if a, b := view.WordAt(s, 0); s[a:b] != "a" {
			t.Fatalf("%q: word %q", s, s[a:b])
		}
	}
	files := r74Files()
	files["b.go"] = "package a\n\nfunc ÉtéFonction() {}\n"
	files["c.go"] = "package a\n\nfunc ÉtéFonction() {}\n"
	r := newDefRigOf(t, files)
	a := r.click("ÉtéFonction")
	var hs []wire.LookupHit
	for _, p := range []string{"b.go", "c.go"} {
		hs = append(hs, lineHit(p, 3, files[p]))
	}
	a.answer <- wire.LookupResult{Layer: wire.LayerIndex, Fallback: "by name · gopls loading", Groups: []wire.HitGroup{{Hits: hs}}}
	r.settle()
	if msg := r.w.Message(); msg != "2 by name: ÉtéFonction · gopls loading" {
		t.Fatalf("strip %q", msg)
	}
	if got := r.resultTitles(); len(got) != 1 || got[0] != "ÉtéFonction · by name" {
		t.Fatalf("results tabs %q", got)
	}
}
