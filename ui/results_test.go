package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Job B, promise 4: one pure function names a result's group by its path.
func TestClassifyResultPaths(t *testing.T) {
	for p, want := range map[string]resultClass{
		"foo_test.go":            classTests,
		"pkg/foo_test.go":        classTests,
		"pkg/testdata/x.go":      classTests,
		"web/__tests__/a.js":     classTests,
		"a.spec.ts":              classTests,
		"a.test.js":              classTests,
		"test_x.py":              classTests,
		"lib/x_test.py":          classTests,
		"tests/README.md":        classTests, // a test directory wins
		"Test/x.cs":              classTests,
		"spec/helper.rb":         classTests,
		"README":                 classDocs,
		"LICENSE":                classDocs,
		"CHANGELOG":              classDocs,
		"readme":                 classDocs,
		"docs/x.md":              classDocs,
		"notes.txt":              classDocs,
		"guide.RST":              classDocs,
		"a.adoc":                 classDocs,
		"README.markdown":        classDocs,
		"Makefile":               classCode,
		"main.go":                classCode,
		"contest/x.go":           classCode,
		"latest/x.go":            classCode,
		"latest.go":              classCode,
		"attest.go":              classCode,
		"testing.go":             classCode,
		"test.go":                classCode,
		"tests.go":               classCode,
		"test_x.go":              classCode, // test_*.py only
		"specs/x.go":             classCode,
		"données/résumé.go":      classCode,
		"données/résumé_test.go": classTests,
		"文档/说明.md":               classDocs,
		"测试/a.go":                classCode,
		"x.go.txt":               classDocs,
		".test.js":               classTests,
		"README.go":              classCode,
	} {
		if got := classify(p); got != want {
			t.Errorf("%s: %s, want %s", p, classNames[got], classNames[want])
		}
	}
}

// typeText types s where the text input is (the IME's path), if anywhere.
func (r *defRig) typeText(s string) {
	if ti := r.w.TextInput(); ti != nil {
		a, b := ti.Selection()
		ti.ReplaceText(min(a, b), max(a, b), s)
	}
	r.frame()
}

// showHits is Control.Show of refs as a lookup's hits (dt search --show,
// cmd-shift-F).
func (r *defRig) showHits(refs ...wire.Ref) {
	r.t.Helper()
	ctl := NewControl(r.w, wire.NewHub(nil))
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs, Hits: true})
		done <- err
	}()
	if err := r.pumpUntil(done); err != nil {
		r.t.Fatal(err)
	}
	r.settle()
}

const resGo = "package a\n\nfunc One() {}\n\nfunc Two() {}\n\nfunc Three() {}\n"

func resultFiles() map[string]string {
	return map[string]string{"a.go": resGo, "b.go": resGo, "a_test.go": resGo, "pkg/testdata/x.go": resGo,
		"README": "one\ntwo\nthree\n", "docs/x.md": "# One\n\nTwo\n"}
}

func resultsRig(t *testing.T) *defRig {
	r := newDefRigOf(t, resultFiles())
	r.showHits(refLine("README", 1), refLine("a_test.go", 3), refLine("a.go", 3), refLine("docs/x.md", 1),
		refLine("b.go", 5), refLine("a.go", 7), refLine("pkg/testdata/x.go", 3))
	return r
}

// mbHeads is the multibuffer's lane and file heads, shown or folded away,
// spelled as its dump spells them.
func mbHeads(r *defRig) []string {
	var out []string
	snap := r.w.listResults().m.Snapshot()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Head == nil || it.Head.Kind != view.HeadLane && it.Head.Kind != view.HeadFile {
			continue
		}
		l := map[view.HeadKind]string{view.HeadLane: "lane:", view.HeadFile: "file:"}[it.Head.Kind]
		for _, c := range it.Head.Cells {
			if c.Role != view.CellSpring && c.Role != view.CellFold {
				l += " " + c.Text
			}
		}
		if slices.ContainsFunc(it.Head.Cells, func(c view.HeadCell) bool { return c.Role == view.CellFold }) && !it.Head.Folded {
			l += " fold"
		}
		out = append(out, l)
	}
	return out
}

func TestHitsAreGroupedCodeTestsDocs(t *testing.T) {
	r := resultsRig(t)
	want := []string{
		"lane: Code · 2 files, 3 hits fold",
		"file: a.go lines 3-3, 7-7 fold",
		"file: b.go lines 5-5 ↑ ↓ − zoom fold",
		"lane: Tests · 2 files, 2 hits fold",
		"file: a_test.go lines 3-3 ↑ ↓ − zoom fold",
		"file: pkg/testdata/ x.go lines 3-3 ↑ ↓ − zoom fold",
		"lane: Docs · 2 files, 2 hits fold",
		"file: README lines 1-1 ↑ ↓ − zoom fold",
		"file: docs/ x.md lines 1-1 ↑ ↓ − zoom fold",
	}
	got := mbHeads(r)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("heads:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// an empty group has no heading; refs not given as hits keep their order
	r.showRefs(refLine("README", 1), refLine("a.go", 3))
	if d := r.w.MultibufferDump(); strings.Contains(d, "lane:") || strings.Index(d, "README") > strings.Index(d, "a.go") {
		t.Fatalf("a plain list was grouped:\n%s", d)
	}
	r.showHits(refLine("README", 1), refLine("a.go", 3))
	if hs := strings.Join(mbHeads(r), "\n"); strings.Contains(hs, "Tests") || !strings.Contains(hs, "lane: Code · 1 file, 1 hit") {
		t.Fatalf("heads:\n%s", hs)
	}
}

// mbHeadPoint is a point on the left of head row id of the multibuffer, as
// painted: on its words (past the fold chevron in its margin), not on a
// cell that acts.
func mbHeadPoint(t *testing.T, r *defRig, id view.ItemID) port.Point {
	t.Helper()
	if _, ok := r.w.listResults().list.ItemRect(id); !ok {
		r.w.listResults().list.ScrollToItem(id)
		r.frame()
	}
	rc, ok := r.w.listResults().list.ItemRect(id)
	if !ok {
		t.Fatalf("head %d not painted:\n%s", id, r.w.MultibufferDump())
	}
	return port.Point{X: r.w.reviewRect().Min.X + rc.Min.X + 40, Y: r.w.reviewRect().Min.Y + (rc.Min.Y+rc.Max.Y)/2}
}

// foldPoint is the point of head id's fold cell, as painted.
func foldPoint(t *testing.T, r *defRig, id view.ItemID) port.Point {
	t.Helper()
	key := r.w.listResults().keyOf(id)
	if _, ok := r.w.listResults().list.ItemRect(id); !ok {
		r.w.listResults().list.ScrollToItem(id)
		r.frame()
	}
	p, ok := r.w.listResults().list.ActionPoint(id, mbuf.ActFold+key)
	if !ok {
		t.Fatalf("no fold cell on head %q:\n%s", key, r.w.MultibufferDump())
	}
	return port.Point{X: p.X + r.w.reviewRect().Min.X, Y: p.Y + r.w.reviewRect().Min.Y}
}

func mbID(t *testing.T, r *defRig, key string) view.ItemID {
	t.Helper()
	id, ok := r.w.listResults().m.ID(key)
	if !ok {
		t.Fatalf("no entry %q", key)
	}
	return id
}

func TestResultsHeadClickFoldsTheFile(t *testing.T) {
	r := resultsRig(t)
	a := mbID(t, r, "file|a.go")
	rcA, _ := r.w.listResults().list.ItemRect(a)
	restA := port.Point{X: r.w.reviewRect().Min.X + rcA.Max.X - 30, Y: r.w.reviewRect().Min.Y + (rcA.Min.Y+rcA.Max.Y)/2}
	r.press(restA, 0) // the open head's rest of row: nothing
	r.frame()
	if r.w.listResults().m.Folded("file|a.go") {
		t.Fatal("a press on the head's rest of row folded it")
	}
	r.press(foldPoint(t, r, a), 0)
	r.frame()
	d := r.w.MultibufferDump()
	if !strings.Contains(d, "file: a.go lines 3-3, 7-7 [") && !strings.Contains(d, "file: a.go lines 3-3, 7-7 ⋯ ") || strings.Contains(d, "func Three") && strings.Index(d, "func Three") < strings.Index(d, "b.go") {
		t.Fatalf("a.go not folded:\n%s", d)
	}
	if !strings.Contains(d, "file: a.go lines 3-3, 7-7 ⋯ 2 lines · unfold") {
		t.Fatalf("the folded head does not say N lines:\n%s", d)
	}
	r.press(restA, 0) // rest of a folded file head does nothing (piece 12: only caret folds, path opens)
	r.frame()
	if !r.w.listResults().m.Folded("file|a.go") {
		t.Fatal("a click on the rest of a folded file head unfolded it")
	}
	r.press(foldPoint(t, r, a), 0) // the fold caret opens it
	r.frame()
	if d := r.w.MultibufferDump(); strings.Contains(d, "unfold") {
		t.Fatalf("a click on the fold caret did not open it:\n%s", d)
	}
	r.press(foldPoint(t, r, a), 0)
	r.press(foldPoint(t, r, a), 0) // and its cell, pressed again
	r.frame()
	if r.w.listResults().m.Folded("file|a.go") {
		t.Fatal("the fold cell pressed twice left it folded")
	}
	// a double-click on a head enters its file, folding nothing
	b := mbID(t, r, "file|b.go")
	p := mbHeadPoint(t, r, b)
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 2})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	r.settle()
	r.frame()
	if r.w.Focus() != "file" || r.w.cur.path != "b.go" || r.w.listResults().m.Folded("file|b.go") { // tabs-a: its file tab, in the file side
		t.Fatalf("double-click: focus %q, file %s, folded %v", r.w.Focus(), r.w.cur.path, r.w.listResults().m.Folded("file|b.go"))
	}
}

// The fold key with the caret in an excerpt folds its file; the caret goes
// to the head (never into another excerpt); typing types nothing; the key
// again opens it. Held key (several presses before a frame): each press
// toggles, and nothing ends up typed or lost.
func TestResultsFoldKeyCaretToHead(t *testing.T) {
	r := resultsRig(t)
	r.mbPoint("func Three") // the caret in a.go's second excerpt
	before := r.w.tabs["a.go"].doc.Buf.Snapshot().Text().String()
	if !r.w.Run(r.h, CmdFoldItem) {
		t.Fatal("the fold key was not taken")
	}
	if id, _ := r.w.listResults().list.Focused(); id != 0 || r.w.listResults().aim != mbID(t, r, "file|a.go") {
		t.Fatalf("caret in %d, aim %d", id, r.w.listResults().aim)
	}
	r.typeText("zz")
	r.w.Event(r.h, port.Stroke{Key: port.KeyEnter})
	r.frame()
	for _, p := range []string{"a.go", "b.go"} {
		if tb := r.w.tabs[p]; tb != nil && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "zz") {
			t.Fatalf("typed into %s with the caret on a folded head", p)
		}
	}
	if !r.w.listResults().m.Folded("file|a.go") || r.w.listResults().m.Folded("file|b.go") {
		t.Fatalf("folds: a %v b %v", r.w.listResults().m.Folded("file|a.go"), r.w.listResults().m.Folded("file|b.go"))
	}
	// held: three presses before a frame
	for range 3 {
		r.w.Run(r.h, CmdFoldItem)
	}
	r.frame()
	if r.w.listResults().m.Folded("file|a.go") {
		t.Fatal("an odd number of presses left it folded")
	}
	if got := r.w.tabs["a.go"].doc.Buf.Snapshot().Text().String(); got != before {
		t.Fatalf("a.go changed:\n%s", got)
	}
}

// A group heading folds the group (click, then the key opens it); the all
// key folds every file when any is open, and opens everything when none
// is.
func TestResultsGroupAndAllKeys(t *testing.T) {
	r := resultsRig(t)
	tests := mbID(t, r, "group|Tests")
	// the caret in another group stays where it is
	at, _ := r.w.listResults().list.Focused()
	r.press(foldPoint(t, r, tests), 0)
	if now, _ := r.w.listResults().list.Focused(); now != at || at == 0 || r.w.listResults().aim != 0 {
		t.Fatalf("a fold of another group moved the caret: %d -> %d, aim %d", at, now, r.w.listResults().aim)
	}
	r.press(foldPoint(t, r, tests), 0)
	// with the caret in no excerpt (a press off the text), the heading pressed is where the keys act
	p := foldPoint(t, r, tests)
	r.w.listResults().list.Unfocus(paneHost{r.h})
	r.press(p, 0)
	r.frame()
	r.frame() // and stays so over frames: no caret put in the first excerpt in view
	d := r.w.MultibufferDump()
	if !strings.Contains(d, "lane: Tests · 2 files, 2 hits ⋯ 2 files · unfold") || strings.Contains(d, "a_test.go") {
		t.Fatalf("the group did not fold:\n%s", d)
	}
	if r.w.listResults().aim != tests {
		t.Fatalf("aim %d, want the heading %d", r.w.listResults().aim, tests)
	}
	r.w.Run(r.h, CmdFoldItem) // on the heading: opens it
	r.frame()
	if strings.Contains(r.w.MultibufferDump(), "unfold") {
		t.Fatalf("the key on the heading did not open it:\n%s", r.w.MultibufferDump())
	}
	// a mix: a.go folded, the rest open
	r.w.listResults().m.FoldHead(mbID(t, r, "file|a.go"))
	r.mbPoint("func Two") // the caret in b.go
	r.w.Run(r.h, CmdFoldReviewed)
	r.frame()
	for _, k := range []string{"file|a.go", "file|b.go", "file|a_test.go", "file|README", "file|docs/x.md"} {
		if !r.w.listResults().m.Folded(k) {
			t.Fatalf("%s open after the all key:\n%s", k, r.w.MultibufferDump())
		}
	}
	if id, _ := r.w.listResults().list.Focused(); id != 0 || r.w.listResults().aim != mbID(t, r, "file|b.go") {
		t.Fatalf("R69b: caret %d, aim %d (want b.go's head)", id, r.w.listResults().aim)
	}
	r.w.listResults().m.FoldHead(tests) // a group folded too: the next press opens everything
	r.w.Run(r.h, CmdFoldReviewed)
	r.frame()
	if d := r.w.MultibufferDump(); strings.Contains(d, "unfold") || !strings.Contains(d, "func One") {
		t.Fatalf("all open:\n%s", d)
	}
}

// Promise 6: a folded group hiding an unsaved excerpt, or a draft, says
// so; a comment key with the caret on the heading refuses, and a comment
// box open in an excerpt folded away is kept as a draft the head counts.
func TestResultsFoldSaysWhatItHides(t *testing.T) {
	r := resultsRig(t)
	r.mbPoint("func Two") // b.go
	r.typeText("x")
	r.frame()
	if !r.w.tabs["b.go"].doc.Modified() {
		t.Fatal("premise: b.go not unsaved")
	}
	code := mbID(t, r, "group|Code")
	r.press(foldPoint(t, r, code), 0)
	r.frame()
	r.frame()
	d := r.w.MultibufferDump()
	if !strings.Contains(d, "lane: Code · 2 files, 3 hits [unsaved] ⋯ 2 files · unfold") {
		t.Fatalf("the heading does not say unsaved:\n%s", d)
	}
	msg := r.w.Message()
	if r.w.Run(r.h, CmdComment) && r.w.comp != nil {
		t.Fatal("cmd-K on a folded heading opened a box")
	}
	if r.w.comp != nil || r.w.Message() == msg {
		t.Fatalf("cmd-K on the heading: box %v, said %q", r.w.comp != nil, r.w.Message())
	}
	// a draft in docs/x.md, then its group folds
	r.press(mbHeadPoint(t, r, code), 0) // open again
	r.frame()
	r.mbPoint("# One")
	if !r.w.Run(r.h, CmdComment) || r.w.comp == nil {
		t.Fatalf("no box: %q", r.w.Message())
	}
	r.typeText("a note")
	r.w.Run(r.h, CmdFoldReviewed) // the box's file folds: the box is kept as a draft
	r.frame()
	r.frame()
	if r.w.comp != nil {
		t.Fatal("the box stayed open in a folded excerpt")
	}
	vs := r.w.cfg.Book.List("docs/x.md")
	if len(vs) != 1 || vs[0].Body != "a note" || vs[0].State != comments.Open {
		t.Fatalf("the box's text: %+v", vs)
	}
	if d := r.w.MultibufferDump(); !strings.Contains(d, "file: docs/ x.md lines 1-1 [1 draft] ⋯ 1 line · unfold") {
		t.Fatalf("the head does not count the draft:\n%s", d)
	}
}

// A search run again into the same list keeps the folds of the files still
// in it; a file no longer a hit drops out, and comes back open.
func TestResultsRerunKeepsFoldsByPath(t *testing.T) {
	r := resultsRig(t)
	r.w.listResults().m.FoldHead(mbID(t, r, "file|a.go"))
	r.w.listResults().m.FoldHead(mbID(t, r, "file|README"))
	r.w.listResults().m.FoldHead(mbID(t, r, "group|Tests"))
	r.frame()
	// edited since: a.go's hits move a line down; README is no hit now
	r.showHits(refLine("a.go", 4), refLine("a.go", 8), refLine("a_test.go", 3), refLine("b.go", 5))
	if !r.w.listResults().m.Folded("file|a.go") || !r.w.listResults().m.Folded("group|Tests") || r.w.listResults().m.Folded("file|b.go") {
		t.Fatalf("folds after the run again:\n%s", r.w.MultibufferDump())
	}
	if _, ok := r.w.listResults().m.ID("file|README"); ok {
		t.Fatal("README is still listed")
	}
	r.showHits(refLine("README", 1), refLine("a.go", 4))
	if r.w.listResults().m.Folded("file|README") {
		t.Fatal("README came back folded")
	}
	// the caret on a head (its file folded away), then a run without that file
	r.mbPoint("one") // README's
	r.w.Run(r.h, CmdFoldItem)
	if r.w.listResults().aim == 0 {
		t.Fatal("premise: the caret is not on a head")
	}
	r.showHits(refLine("b.go", 5), refLine("b.go", 3))
	r.frame()
	r.frame()
	if id, _ := r.w.listResults().list.Focused(); r.w.listResults().aim != 0 || id == 0 {
		t.Fatalf("after its head left: aim %d, caret in %d", r.w.listResults().aim, id)
	}
}

// R86: each preset's one-way keys fold and open a results file head and a
// group heading; the standalone toggle's key does nothing in VS Code's.
func TestResultsPresetKeys(t *testing.T) {
	for _, c := range []struct {
		p                               Preset
		fold, open, foldAll, openAll, f string
	}{
		{PresetVSCode, "cmd-alt-[", "cmd-alt-]", "cmd-alt-shift-[", "cmd-alt-shift-]", "cmd-alt-F"},
		{PresetJetBrains, "cmd-minus", "cmd-=", "cmd-shift-minus", "cmd-shift-=", "cmd-alt-F"},
	} {
		t.Run(c.p.String(), func(t *testing.T) {
			r := resultsRig(t)
			km := PresetKeymap(c.p)
			r.w.cfg.Keys = &km
			press := func(spec string) {
				t.Helper()
				s, ok := ParseKey(spec)
				if !ok {
					t.Fatalf("bad key %s", spec)
				}
				r.w.Event(r.h, s)
				r.frame()
			}
			r.mbPoint("func Two") // b.go
			press(c.f)
			if r.w.listResults().m.Folded("file|b.go") {
				t.Fatalf("%s folds in the %v preset", c.f, c.p)
			}
			press(c.fold)
			press(c.fold) // one way: a second press keeps it folded
			if !r.w.listResults().m.Folded("file|b.go") {
				t.Fatalf("%s did not fold", c.fold)
			}
			press(c.open)
			press(c.open)
			if r.w.listResults().m.Folded("file|b.go") {
				t.Fatalf("%s did not open", c.open)
			}
			// the group heading: aimed by a click (which folds it), then open and fold by key
			code := mbID(t, r, "group|Code")
			r.press(foldPoint(t, r, code), 0)
			r.frame()
			press(c.open)
			if r.w.listResults().m.Folded("group|Code") {
				t.Fatalf("%s did not open the heading", c.open)
			}
			press(c.fold)
			if !r.w.listResults().m.Folded("group|Code") {
				t.Fatalf("%s did not fold the heading", c.fold)
			}
			press(c.openAll)
			press(c.foldAll)
			press(c.foldAll)
			for _, k := range []string{"file|a.go", "file|b.go", "file|README"} {
				if !r.w.listResults().m.Folded(k) {
					t.Fatalf("%s: %s open", c.foldAll, k)
				}
			}
			press(c.openAll)
			if strings.Contains(r.w.MultibufferDump(), "unfold") {
				t.Fatalf("%s left folds:\n%s", c.openAll, r.w.MultibufferDump())
			}
		})
	}
}

// Narrow: in a pane a third of the width, with long non-ASCII names, the
// fold cells of a heading and of a file head are still painted and pressed.
func TestResultsFoldCellsAtNarrowWidth(t *testing.T) {
	r := newDefRigOf(t, map[string]string{"a.go": resGo, "données/très-long-nom-de-fichier_résumé.go": resGo, "données/très-long-nom-de-fichier_résumé_test.go": resGo})
	r.showHits(refLine("a.go", 3), refLine("données/très-long-nom-de-fichier_résumé.go", 5), refLine("données/très-long-nom-de-fichier_résumé_test.go", 3))
	r.size.X = 420
	r.frame()
	r.frame()
	for _, k := range []string{"group|Code", "file|données/très-long-nom-de-fichier_résumé.go", "group|Tests"} {
		id := mbID(t, r, k)
		r.press(foldPoint(t, r, id), 0)
		r.frame()
		if !r.w.listResults().m.Folded(k) {
			t.Fatalf("%s: the fold cell at a narrow width did not fold it:\n%s", k, r.w.MultibufferDump())
		}
		if strings.HasPrefix(k, "file|") {
			r.press(foldPoint(t, r, id), 0) // piece 12: on a file head only the fold caret unfolds; path opens
		} else {
			r.press(mbHeadPoint(t, r, id), 0)
		}
		r.frame()
		if r.w.listResults().m.Folded(k) {
			t.Fatalf("%s: a press on the folded head did not open it", k)
		}
	}
}
