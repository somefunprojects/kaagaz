package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// A deleted file's item ticks (F5): the review takes in the delete, and the
// file's tab, clean, is asked about the deletion (Document.Gone). Its
// unsure stamp is no longer read as unsaved edits. The rig is Fable's
// (zz_fab_ticks_wip_1_test.go).

func delRig(t *testing.T) *fabRig {
	t.Helper()
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "d.txt": "d1\nd2\nd3\n", "k.txt": "k1\nk2\n"})
	r.write("d.txt", "d1\nD2\nd3\n")
	r.write("k.txt", "k1\nK2\n")
	r.open("n.txt")
	return r
}

func (r *fabRig) rm(p string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.root, p)); err != nil {
		r.t.Fatal(err)
	}
	r.l.W.CheckDisk(p)
	r.rest()
}

// press ticks (or unticks) the one item of path whose new path is newPath
// ("" for a deletion) and says its state after and the strip.
func (r *fabRig) press(path, newPath string) (reviewdoc.State, string) {
	r.t.Helper()
	w := r.l.W
	var it *reviewdoc.Item
	for _, x := range r.items(path) {
		if x.NewPath == newPath {
			it = x
		}
	}
	if it == nil {
		r.t.Fatalf("premise: no item of %s with new path %q: %s", path, newPath, r.summary())
	}
	r.s.frame()
	w.markItem(it)
	r.s.settle()
	cur, _ := w.rv.shown.Item(it.Content)
	return cur.State, w.Message()
}

func (r *fabRig) edit(name, needle, repl string) {
	r.t.Helper()
	tb := r.l.W.tabs[name]
	if tb == nil || tb.doc == nil {
		r.t.Fatalf("premise: no tab of %s", name)
	}
	bs := tb.doc.Buf.Snapshot()
	off := strings.Index(bs.Text().String(), needle)
	if off < 0 {
		r.t.Fatalf("premise: %q not in %s", needle, name)
	}
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: off, End: off + len(needle), Text: repl})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		r.t.Fatal(err)
	}
	r.s.frame()
}

func TestDeletedTickCleanTabTicksAndUndoes(t *testing.T) {
	r := delRig(t)
	defer r.close()
	w := r.l.W
	r.rm("d.txt")
	tb := w.tabs["d.txt"]
	if tb == nil || tb.doc.Modified() {
		t.Fatalf("premise: d.txt has no clean tab")
	}
	if !tb.doc.Gone(tb.doc.Buf.Snapshot().Rev()) {
		t.Fatalf("premise: the tab does not know the file deleted")
	}
	if st, msg := r.press("d.txt", ""); st != reviewdoc.Reviewed {
		t.Fatalf("tick: state %v, strip %q", st, msg)
	}
	if st, msg := r.press("d.txt", ""); st == reviewdoc.Reviewed {
		t.Fatalf("undo: state %v, strip %q", st, msg)
	}
	if st, msg := r.press("d.txt", ""); st != reviewdoc.Reviewed {
		t.Fatalf("tick again: state %v, strip %q", st, msg)
	}
}

func TestDeletedTickUnsavedTabRefuses(t *testing.T) {
	r := delRig(t)
	defer r.close()
	w := r.l.W
	r.edit("d.txt", "d3", "mine")
	r.rm("d.txt")
	tb := w.tabs["d.txt"]
	if tb == nil || !tb.doc.Modified() {
		t.Fatalf("premise: d.txt's tab holds no unsaved edits")
	}
	if tb.doc.Gone(tb.doc.Buf.Snapshot().Rev()) {
		t.Errorf("Gone with unsaved edits in the tab")
	}
	if len(r.items("d.txt")) != 1 || r.items("d.txt")[0].NewPath != "" {
		t.Fatalf("premise: the delete was not brought in: %s", r.summary())
	}
	st, msg := r.press("d.txt", "")
	if st == reviewdoc.Reviewed {
		t.Fatalf("a deleted file's item ticked over its tab's unsaved edits")
	}
	if !strings.Contains(msg, "Unsaved changes") {
		t.Errorf("strip %q, want the unsaved edits named", msg)
	}
}

func TestDeletedTickRecreated(t *testing.T) {
	for _, tc := range []struct{ name, text string }{{"same", "d1\nD2\nd3\n"}, {"other", "d1\nD2\nd3\nd4\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			r := delRig(t)
			defer r.close()
			r.rm("d.txt")
			r.write("d.txt", tc.text)
			r.l.W.CheckDisk("d.txt")
			r.rest()
			if bad := r.oracle(); len(bad) > 0 {
				t.Fatalf("premise: the re-create was not brought in: %v", bad)
			}
			for _, it := range r.items("d.txt") {
				if it.NewPath == "" {
					t.Fatalf("a deletion item stands for a file on disk: %s", r.summary())
				}
			}
			if st, msg := r.press("d.txt", "d.txt"); st != reviewdoc.Reviewed {
				t.Errorf("the re-created file's item: state %v, strip %q", st, msg)
			}
		})
	}
}

func TestDeletedTickGitMv(t *testing.T) {
	r := delRig(t)
	defer r.close()
	w := r.l.W
	r.git("mv", "d.txt", "moved.txt")
	w.CheckDisk("d.txt")
	w.CheckDisk("moved.txt")
	r.rest()
	if bad := r.oracle(); len(bad) > 0 {
		t.Fatalf("premise: the move was not brought in: %v", bad)
	}
	var ids []reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.OldPath == "d.txt" || it.NewPath == "moved.txt" {
			ids = append(ids, it.Content)
		}
	}
	if len(ids) == 0 {
		t.Fatalf("premise: no item of the move: %s", r.summary())
	}
	for _, id := range ids {
		it, _ := w.rv.shown.Item(id)
		r.s.frame()
		w.markItem(it)
		r.s.settle()
		if cur, _ := w.rv.shown.Item(id); cur.State != reviewdoc.Reviewed {
			t.Errorf("%s (old %q new %q): state %v, strip %q", it.Header.Title, it.OldPath, it.NewPath, cur.State, w.Message())
		}
	}
}

func TestDeletedTickFoldedAndHidden(t *testing.T) {
	r := delRig(t)
	defer r.close()
	w := r.l.W
	r.rm("d.txt")
	its := r.items("d.txt")
	if len(its) != 1 {
		t.Fatalf("premise: %d items of d.txt", len(its))
	}
	it := its[0]
	// hidden section: a bulk tick that ticks hidden items too counts it
	// ticked, not unsaved
	w.hideSection(it.Section(), true)
	r.s.settle()
	var c tickCount
	marking, _ := w.tickPlan([]*reviewdoc.Item{it}, true, &c)
	if len(marking) != 1 || c.unsaved != 0 {
		t.Errorf("hidden: a bulk tick plans %d (unsaved %d)", len(marking), c.unsaved)
	}
	w.hideSection(it.Section(), false)
	r.s.settle()
	// folded file: its head does not count it changed
	w.setFileFold(r.s.h, true, it.Header.Title)
	r.s.settle()
	if w.changedFolded()[it.Content] {
		t.Errorf("folded: the deleted file's item counts changed with a clean tab")
	}
}

func TestDeletedTickPastCap(t *testing.T) {
	files := map[string]string{"n.txt": "one\n", "zz.txt": "z1\nz2\n"}
	for i := 0; i < 66; i++ {
		files[fmt.Sprintf("f%02d.txt", i)] = fmt.Sprintf("a%d\n", i)
	}
	r := fabNew(t, "feat", files)
	for i := 0; i < 66; i++ {
		r.write(fmt.Sprintf("f%02d.txt", i), fmt.Sprintf("b%d\n", i))
	}
	r.write("zz.txt", "z1\nZ2\n")
	r.open("n.txt")
	defer r.close()
	r.rm("zz.txt")
	if st, msg := r.press("zz.txt", ""); st != reviewdoc.Reviewed {
		t.Errorf("past the cap: state %v, strip %q", st, msg)
	}
}

// Not deleted, only unreadable: the tab is never Gone, and no deletion item
// of it ticks.
func TestDeletedTickUnreadableIsNotGone(t *testing.T) {
	r := delRig(t)
	defer r.close()
	w := r.l.W
	p := filepath.Join(r.root, "d.txt")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(p, 0o644)
	if f, err := os.Open(p); err == nil {
		f.Close()
		t.Skip("the file is still readable (root?)")
	}
	w.CheckDisk("d.txt")
	for i := 0; i < 50; i++ {
		r.s.frame()
	}
	r.s.settle()
	if tb := w.tabs["d.txt"]; tb != nil && tb.doc.Gone(tb.doc.Buf.Snapshot().Rev()) {
		t.Errorf("an unreadable file's tab says Gone")
	}
	for _, it := range r.items("d.txt") {
		if it.NewPath != "" || it.State == reviewdoc.Reviewed {
			continue
		}
		if st, msg := r.press("d.txt", ""); st == reviewdoc.Reviewed {
			t.Errorf("a deletion item ticked for an unreadable file that is there: strip %q", msg)
		}
	}
}
