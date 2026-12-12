package ui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// R121 (front, 2026-12-11): with no unsaved edits in range, a section,
// file or head tick ticks every item in range, folded files included, and
// the strip says only how many. The one refusal left is unsaved edits. A
// file changed on disk and not yet reloaded is ticked on the loaded bytes,
// and the tick lapses at the reload.

// tfGo is a Go file of n functions named after tag; v changes every body.
func tfGo(tag string, n int, v string) string {
	var b strings.Builder
	b.WriteString("package p\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "\n// F%d is one.\nfunc %sF%d() int {\n\treturn %d%s\n}\n", i, tag, i, i, v)
		for k := 0; k < 12; k++ {
			fmt.Fprintf(&b, "\n// filler %d %d\n", i, k)
		}
	}
	return b.String()
}

// tfRig is a review of a.go, b.go, c.go and d.go, each changed in two
// places; n.txt, unchanged, is the open tab (open: another first tab).
func tfRig(t *testing.T, open string) *fabRig {
	t.Helper()
	files := map[string]string{"n.txt": "one\n"}
	for _, f := range []string{"a.go", "b.go", "c.go", "d.go"} {
		files[f] = tfGo(f[:1], 2, "")
	}
	r := fabNew(t, "feat", files)
	for _, f := range []string{"a.go", "b.go", "c.go", "d.go"} {
		r.write(f, tfGo(f[:1], 2, "0"))
	}
	if open == "" {
		open = "n.txt"
	}
	r.open(open)
	return r
}

// tfFold folds the review's files at paths and waits for the composite.
func (r *fabRig) tfFold(paths ...string) {
	r.t.Helper()
	w := r.l.W
	for _, p := range paths {
		its := r.items(p)
		if len(its) == 0 {
			r.t.Fatalf("premise: no item of %s: %s", p, r.summary())
		}
		w.foldFile(true, its[0].Header.Title)
	}
	r.s.until("the folds shown", func() bool { return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) })
	r.s.settle()
	for _, p := range paths {
		if !w.fileFoldedNow(r.items(p)[0].Header.Title) {
			r.t.Fatalf("premise: %s not folded", p)
		}
	}
}

// tfTickSection presses section sec's box and waits for its tick's end.
func (r *fabRig) tfTickSection(sec reviewdoc.Section) {
	r.t.Helper()
	w := r.l.W
	id, _ := hsSectionRow(r.t, w, sec)
	w.tickSection(id, sec)
	r.s.until("the section's tick", func() bool {
		return len(w.rv.code.ticks) == 0 && !w.codeBuilding() && !w.bulkFolding()
	})
	r.s.settle()
}

// tfTicked counts the items of path ticked, and all of them.
func (r *fabRig) tfTicked(path string) (ticked, all int) {
	for _, it := range r.items(path) {
		all++
		if it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	return ticked, all
}

var tfOnlyCount = regexp.MustCompile(`^[^:]+: \d+ ticked$`)

// (a) Three files folded, their section's box: every item ticked, the
// files stay folded, and the strip says only the count.
func TestTickFoldedSectionTicksEvery(t *testing.T) {
	r := tfRig(t, "")
	defer r.close()
	w := r.l.W
	r.tfFold("a.go", "b.go", "c.go")
	r.tfTickSection(reviewdoc.SectionCode)
	for _, p := range []string{"a.go", "b.go", "c.go", "d.go"} {
		if n, all := r.tfTicked(p); n != all || all == 0 {
			t.Errorf("%s: %d of %d ticked (strip %q)", p, n, all, w.Message())
		}
	}
	if m := w.Message(); !tfOnlyCount.MatchString(m) || strings.Contains(m, "folded") {
		t.Errorf("the strip says %q, want only the count", m)
	}
	for _, p := range []string{"a.go", "b.go", "c.go"} {
		if !w.fileFoldedNow(r.items(p)[0].Header.Title) {
			t.Errorf("the section's tick opened %s", p)
		}
	}
	if !w.rv.shown.Progress().Done() {
		t.Errorf("every item ticked, not done: %s", r.summary())
	}
	if cov := r.cov(); strings.Contains(cov, "folded") {
		t.Errorf("the header still speaks of folds: %q", cov)
	}
}

// (b) The same with one folded file holding unsaved edits: its items are
// refused and counted unsaved; the rest tick.
func TestTickFoldedSectionRefusesUnsaved(t *testing.T) {
	r := tfRig(t, "b.go")
	defer r.close()
	w := r.l.W
	r.edit("b.go", "// F1 is one.", "// F1 is one, unsaved.")
	r.s.settle()
	r.tfFold("a.go", "b.go", "c.go")
	r.tfTickSection(reviewdoc.SectionCode)
	_, nb := r.tfTicked("b.go")
	if n, _ := r.tfTicked("b.go"); n != 0 {
		t.Errorf("FALSE TICK: %d of b.go's items ticked over unsaved edits (strip %q)", n, w.Message())
	}
	for _, p := range []string{"a.go", "c.go", "d.go"} {
		if n, all := r.tfTicked(p); n != all || all == 0 {
			t.Errorf("%s: %d of %d ticked (strip %q)", p, n, all, w.Message())
		}
	}
	m := w.Message()
	if !strings.HasSuffix(m, fmt.Sprintf(", %d unsaved skipped", nb)) || strings.Contains(m, "folded") {
		t.Errorf("the strip says %q, want the count and %d unsaved skipped", m, nb)
	}
	if w.rv.shown.Progress().Done() {
		t.Error("FALSE DONE with b.go's unsaved items open")
	}
}

// (c) A file's box, the mark key on a folded file's head, and the item
// key on an item of a folded file each tick.
func TestTickFoldedFileAndHead(t *testing.T) {
	r := tfRig(t, "")
	defer r.close()
	w, s := r.l.W, r.s
	r.tfFold("a.go", "c.go")
	// a.go's box
	w.codeAction(s.h, fileHeadID(t, w, r.items("a.go")[0].Header.Title), reviewcomp.ActMarkFile)
	s.settle()
	if n, all := r.tfTicked("a.go"); n != all {
		t.Errorf("a.go's box: %d of %d ticked (strip %q)", n, all, w.Message())
	}
	if m := w.Message(); !tfOnlyCount.MatchString(m) {
		t.Errorf("a.go's box: the strip says %q, want only the count", m)
	}
	// the mark key on b.go's head: the caret in it, the file key folds it
	// and the caret is on its head
	s.until("b.go's excerpt", func() bool { return w.CodeGoTo(s.h, "func bF1") == nil })
	s.frame()
	w.Run(s.h, CmdFoldFile)
	s.until("b.go folded", func() bool { return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) })
	s.frame()
	if _, ok := w.aimedFile(); !ok {
		t.Fatal("premise: the caret is not on b.go's folded head")
	}
	w.Run(s.h, CmdMarkReviewed)
	s.settle()
	if n, all := r.tfTicked("b.go"); n != all {
		t.Errorf("the mark key on b.go's head: %d of %d ticked (strip %q)", n, all, w.Message())
	}
	// the item key on an item of folded c.go
	c := r.items("c.go")[0]
	w.markItem(c)
	s.settle()
	if cur, _ := w.rv.shown.Item(c.Content); cur.State != reviewdoc.Reviewed {
		t.Errorf("the item key on folded c.go's item: %v (strip %q)", cur.State, w.Message())
	}
	for _, p := range []string{"a.go", "b.go", "c.go"} {
		if !w.fileFoldedNow(r.items(p)[0].Header.Title) {
			t.Errorf("the tick opened %s", p)
		}
	}
}

// (d) A ticked item of a folded file whose file then changes on disk: the
// tick was of the loaded bytes; after the reload it is gone, and the
// other files' ticks stay.
func TestTickFoldedLapsesAtReload(t *testing.T) {
	r := tfRig(t, "")
	defer r.close()
	w := r.l.W
	r.tfFold("a.go", "b.go")
	r.tfTickSection(reviewdoc.SectionCode)
	if n, all := r.tfTicked("a.go"); n != all || all == 0 {
		t.Fatalf("a.go: %d of %d ticked (strip %q)", n, all, w.Message())
	}
	r.write("a.go", tfGo("a", 2, "1"))
	w.CheckDisk("a.go")
	r.rest()
	r.reload()
	if n, all := r.tfTicked("a.go"); n != 0 || all == 0 {
		t.Errorf("FALSE TICK: %d of a.go's %d items ticked after its text changed and the review reloaded: %s", n, all, r.summary())
	}
	if w.rv.shown.Progress().Done() {
		t.Errorf("FALSE DONE after a.go changed: %s", r.summary())
	}
	for _, p := range []string{"b.go", "c.go", "d.go"} {
		if n, all := r.tfTicked(p); n != all || all == 0 {
			t.Errorf("%s: %d of %d ticked after the reload: %s", p, n, all, r.summary())
		}
	}
}

// (e) A review past MaxFiles (64): every test file folded, the Tests
// section's box ticks them all.
func TestTickFoldedPastCapTests(t *testing.T) {
	const nf = 70
	files := map[string]string{"n.txt": "one\n"}
	for i := 0; i < nf; i++ {
		files[fmt.Sprintf("f%02d_test.go", i)] = tfGo(fmt.Sprint("T", i), 1, "")
	}
	r := fabNew(t, "feat", files)
	for i := 0; i < nf; i++ {
		r.write(fmt.Sprintf("f%02d_test.go", i), tfGo(fmt.Sprint("T", i), 1, "0"))
	}
	r.open("n.txt")
	defer r.close()
	w := r.l.W
	var paths []string
	for i := 0; i < nf; i++ {
		paths = append(paths, fmt.Sprintf("f%02d_test.go", i))
	}
	past := 0
	snap := w.ReviewComposite()
	for _, it := range w.rv.shown.Items {
		if snap.IsPastCap(it.Content) {
			past++
		}
	}
	if past == 0 {
		t.Fatalf("premise: no item past the cap: %s", r.summary())
	}
	r.tfFold(paths...)
	r.tfTickSection(reviewdoc.SectionTests)
	open := 0
	for _, it := range w.rv.shown.Items {
		if it.State != reviewdoc.Reviewed && it.Unmarkable == "" {
			open++
		}
	}
	if open != 0 {
		t.Errorf("%d items left open by the Tests box (%d past the cap; strip %q)", open, past, w.Message())
	}
	if m := w.Message(); !tfOnlyCount.MatchString(m) {
		t.Errorf("the strip says %q, want only the count", m)
	}
}

// The owner's sequence (2026-12-11): test files whose old lines changed
// ("old test lines changed"), folded; the Tests section's box ticked
// "0 ticked, 10 folded, not checked". He opened the folds and ticked
// again: still refused. Under and past the cap (64 files), folded and
// opened again after the fold, the box ticks every item.
func TestTickFoldedOwnerSequence(t *testing.T) {
	for _, nf := range []int{10, 70} {
		for _, reopen := range []bool{false, true} {
			t.Run(fmt.Sprintf("files%d/reopened=%v", nf, reopen), func(t *testing.T) {
				files := map[string]string{"n.txt": "one\n", "m.go": tfGo("m", 1, "")}
				var paths []string
				for i := 0; i < nf; i++ {
					p := fmt.Sprintf("t%02d_test.go", i)
					files[p] = tfGo(fmt.Sprint("T", i), 1, "")
					paths = append(paths, p)
				}
				r := fabNew(t, "feat", files)
				for i, p := range paths {
					r.write(p, tfGo(fmt.Sprint("T", i), 1, "0"))
				}
				r.write("m.go", tfGo("m", 1, "0"))
				r.open("n.txt")
				defer r.close()
				w := r.l.W
				it := r.items(paths[0])[0]
				said := false
				for _, rs := range it.Reasons {
					said = said || rs.Signal == reviewdoc.SignalTestLines
				}
				if !said {
					t.Fatalf("premise: %s does not say old test lines changed: %+v", paths[0], it.Reasons)
				}
				r.tfFold(paths...)
				if reopen {
					for _, p := range paths {
						w.foldFile(false, r.items(p)[0].Header.Title)
					}
					r.s.until("the opens shown", func() bool { return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) })
					r.s.settle()
					if len(w.rv.code.foldFiles) != 0 {
						t.Fatalf("premise: %d files still folded", len(w.rv.code.foldFiles))
					}
				}
				r.tfTickSection(reviewdoc.SectionTests)
				open := 0
				for _, p := range paths {
					n, all := r.tfTicked(p)
					open += all - n
				}
				if open != 0 {
					t.Errorf("the Tests box left %d items open: strip %q, header %q", open, w.Message(), r.cov())
				}
				if m := w.Message(); !tfOnlyCount.MatchString(m) {
					t.Errorf("the strip says %q, want only the count", m)
				}
				if cov := r.cov(); strings.Contains(cov, "folded") {
					t.Errorf("the header speaks of folds: %q", cov)
				}
			})
		}
	}
}

// tfOpenEdit opens path in a tab of the left pane and replaces needle in
// it, unsaved.
func (r *fabRig) tfOpenEdit(path, needle, repl string) {
	r.t.Helper()
	w := r.l.W
	w.setFocus(r.s.h, paneLeft)
	if err := w.Open(r.s.h, path, nil); err != nil {
		r.t.Fatal(err)
	}
	r.s.until(path+" open", func() bool { return w.tabs[path] != nil && w.tabs[path].doc != nil })
	r.edit(path, needle, repl)
	w.setFocus(r.s.h, paneRight)
	r.s.settle()
}

// Attack: a folded file with unsaved edits in a hidden section. Its items
// are refused and counted unsaved; the rest tick.
func TestTickFoldedHiddenSectionUnsaved(t *testing.T) {
	files := map[string]string{"n.txt": "one\n", "a.go": tfGo("a", 1, "")}
	gen := "// Code generated by gen. DO NOT EDIT.\n\n"
	files["gen/g.go"] = gen + tfGo("g", 2, "")
	r := fabNew(t, "feat", files)
	r.write("a.go", tfGo("a", 1, "0"))
	r.write("gen/g.go", gen+tfGo("g", 2, "0"))
	r.open("n.txt")
	defer r.close()
	w := r.l.W
	if w.rv.hide.Has(reviewdoc.SectionGenerated) {
		w.hideSection(reviewdoc.SectionGenerated, false)
		r.s.settle()
	}
	r.tfFold("gen/g.go")
	r.tfOpenEdit("gen/g.go", "// F1 is one.", "// F1 is one, unsaved.")
	w.hideSection(reviewdoc.SectionGenerated, true)
	r.s.until("Generated hidden", func() bool {
		return !w.codeBuilding() && w.rv.hide.Has(reviewdoc.SectionGenerated) && w.ReviewComposite().Doc == w.rv.shown
	})
	r.s.settle()
	r.tfTickSection(reviewdoc.SectionGenerated)
	if n, all := r.tfTicked("gen/g.go"); n != 0 || all == 0 {
		t.Errorf("FALSE TICK: %d of gen/g.go's %d items ticked over unsaved edits, hidden and folded (strip %q)", n, all, w.Message())
	}
	if m := w.Message(); !strings.Contains(m, "unsaved skipped") {
		t.Errorf("the strip does not count the unsaved items: %q", m)
	}
}

// Attack: a file folded, opened, edited and saved, then folded again: a
// section tick ticks the saved bytes, and the ticks outlive a reload.
func TestTickFoldedRefoldAfterSave(t *testing.T) {
	r := tfRig(t, "")
	defer r.close()
	w := r.l.W
	r.tfFold("a.go")
	w.foldFile(false, r.items("a.go")[0].Header.Title)
	r.s.until("a.go open", func() bool { return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) })
	r.tfOpenEdit("a.go", "// F1 is one.", "// F1 is one, saved.")
	tb := w.tabs["a.go"]
	tb.doc.Save(false)
	tb.doc.WaitSave()
	r.s.until("saved and reloaded", func() bool {
		return !tb.doc.Modified() && !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.code.doc == w.rv.shown
	})
	r.rest()
	r.tfFold("a.go")
	r.tfTickSection(reviewdoc.SectionCode)
	if n, all := r.tfTicked("a.go"); n != all || all == 0 {
		t.Fatalf("a.go: %d of %d ticked (strip %q)", n, all, w.Message())
	}
	r.reload()
	if n, all := r.tfTicked("a.go"); n != all || all == 0 {
		t.Errorf("a.go's ticks lapsed at a reload with no change: %d of %d (the tick was of other bytes): %s", n, all, r.summary())
	}
}

// Attack: a moved file (git mv, then changed) folded: a section tick ticks
// its items and they outlive a reload; with unsaved edits in its tab, they
// are refused.
func TestTickFoldedMovedFile(t *testing.T) {
	for _, unsaved := range []bool{false, true} {
		t.Run(fmt.Sprintf("unsaved=%v", unsaved), func(t *testing.T) {
			r := tfRig(t, "")
			defer r.close()
			w := r.l.W
			r.git("mv", "a.go", "e.go")
			r.write("e.go", tfGo("a", 2, "1"))
			w.CheckDisk("a.go")
			w.CheckDisk("e.go")
			r.rest()
			moved := r.items("e.go")
			if len(moved) == 0 {
				t.Fatalf("premise: no item of the move: %s", r.summary())
			}
			if unsaved {
				r.tfOpenEdit("e.go", "// F1 is one.", "// F1 is one, unsaved.")
			}
			r.tfFold("e.go")
			r.tfTickSection(reviewdoc.SectionCode)
			n, all := r.tfTicked("e.go")
			if unsaved {
				if n != 0 {
					t.Errorf("FALSE TICK: %d of the moved file's %d items ticked over unsaved edits (strip %q)", n, all, w.Message())
				}
				return
			}
			if n != all {
				t.Fatalf("e.go: %d of %d ticked (strip %q): %s", n, all, w.Message(), r.summary())
			}
			r.reload()
			if n, all := r.tfTicked("e.go"); n != all {
				t.Errorf("the moved file's ticks lapsed at a reload with no change: %d of %d: %s", n, all, r.summary())
			}
		})
	}
}
