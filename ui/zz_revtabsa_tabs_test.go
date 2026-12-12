package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Reviewer of tabs-a (job A): a results tab's identity is its title alone,
// whatever asked for it (openResults: "the same title shows and refreshes
// its tab"), so a different question with the same words takes another's
// tab: a lookup (fresh) replaces a search's list outright, its hits gone;
// a search for "Excerpts" refreshes the agent's dt show tab.
//
// Held (passed, not kept): holds counted across two results tabs and a
// refresh without the file; a results prompt's cmd-S saves and closes;
// back after another search shows the tab entered from; cmd-alt-R, alt-tab
// and the retired keys in both presets; undo in the file tab of an edit
// made in a closed results tab; a drag in one results tab while dt show
// opens another (no selection in the new one).

func resultsCount(w *Workspace) int { return len(w.results()) }

// BIG. Promise 2: a several-answer lookup opens a NEW results tab. A search for
// the same word made before is another question: its tab and its hits stay.
func TestRevTabsALookupKeepsASearchOfTheSameWord(t *testing.T) {
	r := newDefRig(t)
	f := &fakeSearch{res: map[string]wire.LookupResult{}, gate: map[string]chan struct{}{}}
	NewControl(r.w, wire.NewHub(nil)).SetSearch(f.search)
	f.res["Helper"] = hits(false, false, "a.go:4", "b.go:3")
	r.searchFor("Helper")
	if resultsCount(r.w) != 1 || r.w.listResults() == nil || r.w.listResults().title != "Helper" {
		t.Fatalf("the search: %q", sideTitles(r.w, paneRight))
	}
	search := r.w.listResults()
	r.surface.key("cmd-alt-\\")
	a := r.click("Helper")
	a.answer <- defAt("b.go", "c.go")
	r.settle()
	if !strings.Contains(r.w.Message(), "definitions of Helper") {
		t.Fatalf("the lookup: %q", r.w.Message())
	}
	if n := resultsCount(r.w); n != 2 || r.w.resultsTab(search) == nil {
		t.Fatalf("a lookup of Helper after a search for Helper: %d results tabs (%q), the search's tab kept %v; want the search and the definitions, two tabs",
			n, sideTitles(r.w, paneRight), r.w.resultsTab(search) != nil)
	}
}

// SMALL. The same for dt show's untitled tab ("Excerpts"): a search for the word
// Excerpts is its own question, not a refresh of what the agent showed.
func TestRevTabsASearchNamedLikeTheShowTab(t *testing.T) {
	w, s, f := newSearch(t)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	shown := w.listResults()
	f.res[resultsTitle] = hits(false, false, "a.go:1", "a.go:3")
	s.searchFor(resultsTitle)
	if n := resultsCount(w); n != 2 || w.resultsTab(shown) == nil {
		t.Fatalf("a search for %q took the agent's Excerpts tab: %d results tabs (%q)", resultsTitle, n, sideTitles(w, paneRight))
	}
}
