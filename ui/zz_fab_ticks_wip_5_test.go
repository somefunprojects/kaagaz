package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Scratch probes of the second reviewer of the review marks hunt (Fable 5.2,
// 2026-12-10): the pane oracle, and what an agent's delete, move or new file
// does with no reload asked. Every test skips.

// paneOracle: what the pane's boxes draw against the document's ticks. An
// item's box is done only if the item is reviewed now; a file's box only if
// every item of the file is; a section's only if every item of the section
// is. And the header's counts are the document's.
func (r *fabRig) paneOracle() (bad []string) {
	r.t.Helper()
	w := r.l.W
	r.s.frame()
	snap := w.ReviewComposite()
	d := w.rv.shown
	if snap.Doc != d {
		bad = append(bad, "the composite is of another document than the one shown")
	}
	markOf := func(x view.Item) (view.MarkState, bool) {
		if x.Head == nil {
			return 0, false
		}
		for _, c := range x.Head.Cells {
			if c.Role == view.CellMark {
				return c.Mark, true
			}
		}
		return 0, false
	}
	byFile := map[string][]*reviewdoc.Item{}
	bySec := map[reviewdoc.Section][]*reviewdoc.Item{}
	nrev := 0
	for _, it := range d.Items {
		byFile[it.Header.Title] = append(byFile[it.Header.Title], it)
		bySec[it.Section()] = append(bySec[it.Section()], it)
		if w.reviewedNow(it) {
			nrev++
		}
		id, ok := snap.Head(it.Content)
		if !ok {
			if _, folded := snap.FoldedHead(it.Content); !folded {
				bad = append(bad, "no head row for item of "+it.Header.Title)
			}
			continue
		}
		i, _ := snap.Index(id)
		if m, ok := markOf(snap.Item(i)); ok && (m == view.MarkDone) != w.reviewedNow(it) {
			bad = append(bad, fmt.Sprintf("item of %s: box done=%v, reviewed now=%v (state %v)", it.Header.Title, m == view.MarkDone, w.reviewedNow(it), it.State))
		}
	}
	all := func(items []*reviewdoc.Item) bool {
		for _, it := range items {
			if !w.reviewedNow(it) && it.Unmarkable == "" {
				return false
			}
		}
		return len(items) > 0
	}
	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if x.Kind != view.Header || x.Head == nil {
			continue
		}
		m, ok := markOf(x)
		if !ok {
			continue
		}
		switch x.Head.Kind {
		case view.HeadFile:
			if ri := snap.ItemOf(x.ID); ri != nil && m == view.MarkDone && !all(byFile[ri.Header.Title]) {
				bad = append(bad, "file box done over an open item: "+ri.Header.Title)
			}
		case view.HeadLane:
			for sec, items := range bySec {
				if x.Head.Cells[0].Text == sec.String() && m == view.MarkDone && !all(items) {
					bad = append(bad, "section box done over an open item: "+sec.String())
				}
			}
		}
	}
	if want := fmt.Sprintf("%d reviewed", nrev); !strings.HasPrefix(r.cov(), want) && !strings.Contains(r.cov(), " · "+want) {
		bad = append(bad, fmt.Sprintf("header %q, but %d items are reviewed now", r.cov(), nrev))
	}
	return bad
}

func (r *fabRig) checkPane(when string) {
	r.t.Helper()
	r.check(when)
	if bad := r.paneOracle(); len(bad) > 0 {
		r.t.Errorf("%s: PANE %v", when, bad)
	}
}

// rest waits for the review to take in what an agent wrote, with no reload
// asked: frames until the document's new text is the disk's (the oracle),
// at most 8 s.
func (r *fabRig) rest() {
	r.t.Helper()
	end := time.Now().Add(8 * time.Second)
	for time.Now().Before(end) {
		r.s.frame()
		time.Sleep(10 * time.Millisecond)
		if !r.l.W.Busy() && len(r.oracle()) == 0 {
			break
		}
	}
	r.s.settle()
}

func fab5Go(n int, v string) string {
	var b strings.Builder
	b.WriteString("package p\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "\n// F%d does a thing.\nfunc F%d() string {\n\tx := \"%s\"\n\treturn x\n}\n", i, i, v)
	}
	return b.String()
}

func TestZZFabProbePaneAfterAgentWrites(t *testing.T) {
	t.Skip("wip: probe (second reviewer, 2026-12-10); ends in t.Error only to print its log")
	files := map[string]string{"n.txt": "one\n"}
	for i := 0; i < 12; i++ {
		files[fmt.Sprintf("p%02d/f.go", i)] = fab5Go(4, "base")
		files[fmt.Sprintf("p%02d/f_test.go", i)] = fab5Go(2, "base")
	}
	r := fabNew(t, "feat", files)
	for i := 0; i < 12; i++ {
		r.write(fmt.Sprintf("p%02d/f.go", i), fab5Go(4, "v1"))
		r.write(fmt.Sprintf("p%02d/f_test.go", i), fab5Go(2, "v1"))
	}
	r.open("n.txt")
	defer r.close()
	r.checkPane("open")
	t.Logf("ticked %d", r.tickAll())
	r.checkPane("ticked")

	// the agent goes on: one function again, a new function, a file back to
	// its base, a file deleted, a new file, a rename
	one := strings.Replace(fab5Go(4, "v1"), "func F2() string {\n\tx := \"v1\"", "func F2() string {\n\tx := \"v2\"", 1)
	r.write("p03/f.go", one)
	r.write("p05/f.go", fab5Go(4, "v1")+"\nfunc New() {}\n")
	r.write("p07/f.go", fab5Go(4, "base"))
	r.git("rm", "-q", "-f", "p08/f.go")
	r.write("p09/new.go", fab5Go(1, "new"))
	r.git("mv", "p10/f.go", "p10/g.go")
	r.rest()
	r.checkPane("agent went on, no reload asked")
	t.Logf("%s | %s", r.cov(), r.l.W.Message())

	r.tickAll()
	r.checkPane("ticked again")
	// and takes some of it back
	r.write("p03/f.go", fab5Go(4, "v1"))
	r.write("p05/f.go", fab5Go(4, "v1"))
	r.write("p09/new.go", fab5Go(1, "newer"))
	r.rest()
	r.checkPane("agent took some back")
	t.Logf("%s | %s", r.cov(), r.l.W.Message())
	r.reload()
	r.checkPane("after the reload key")
	t.Logf("%s | %s", r.cov(), r.l.W.Message())
	t.Error("probe output")
}

func TestZZFabProbeMvRefuses(t *testing.T) {
	t.Skip("wip: probe (second reviewer, 2026-12-10); ends in t.Error only to print its log")
	for _, how := range []string{"selfreload", "reloadkey", "openfresh"} {
		t.Run(how, func(t *testing.T) {
			files := map[string]string{"n.txt": "one\n", "p10/f.go": fab5Go(4, "base"), "p11/f.go": fab5Go(4, "base")}
			r := fabNew(t, "feat", files)
			r.write("p10/f.go", fab5Go(4, "v1"))
			r.write("p11/f.go", fab5Go(4, "v1"))
			if how == "openfresh" {
				r.git("mv", "p10/f.go", "p10/g.go")
			}
			r.open("n.txt")
			defer r.close()
			w := r.l.W
			if how != "openfresh" {
				r.tickAll()
				r.git("mv", "p10/f.go", "p10/g.go")
				if how == "reloadkey" {
					r.reload()
				} else {
					r.rest()
				}
			}
			r.checkPane("moved")
			snap := w.rv.code.src.Current()
			for _, it := range w.rv.shown.Items {
				if it.State == reviewdoc.Reviewed {
					continue
				}
				_, ff := snap.FoldedHead(it.Content)
				t.Logf("open item %q old=%s new=%s state=%v drifted=%v changedFolded=%v zeroText=%v pastcap=%v copy=%v filefolded=%v excerpts=%d", it.Header.Title, it.OldPath, it.NewPath, it.State, snap.Drifted(it.Content), w.changedFolded()[it.Content], w.zeroTextTabChanged(it), snap.IsPastCap(it.Content), snap.IsCopy(it.Content), ff, len(it.Excerpts))
				r.s.frame()
				w.markItem(it)
				r.s.settle()
				cur, _ := w.rv.shown.Item(it.Content)
				t.Logf("   tick -> state=%v msg=%q", cur.State, w.Message())
			}
			t.Logf("end: %s; tabs=%d", r.cov(), len(w.tabs))
			r.reload()
			for _, it := range w.rv.shown.Items {
				if it.State != reviewdoc.Reviewed {
					r.s.frame()
					w.markItem(it)
					r.s.settle()
					cur, _ := w.rv.shown.Item(it.Content)
					t.Logf("after reload key: %q tick -> state=%v msg=%q", it.Header.Title, cur.State, w.Message())
				}
			}
			t.Error("probe output")
		})
	}
}

func TestZZFabProbeDeleteThenTick(t *testing.T) {
	t.Skip("wip: probe (second reviewer, 2026-12-10); ends in t.Error only to print its log")
	for _, how := range []string{"rm_selfreload", "rm_reloadkey", "gitrm_reloadkey", "rm_unticked_reloadkey", "rm_only_wait"} {
		t.Run(how, func(t *testing.T) {
			files := map[string]string{"n.txt": "one\n", "d.txt": "d1\nd2\nd3\n", "k.txt": "k1\nk2\n"}
			r := fabNew(t, "feat", files)
			r.write("d.txt", "d1\nD2\nd3\n")
			r.write("k.txt", "k1\nK2\n")
			r.open("n.txt")
			defer r.close()
			w := r.l.W
			if how != "rm_unticked_reloadkey" {
				r.tickAll()
			}
			switch how {
			case "gitrm_reloadkey":
				r.git("rm", "-q", "-f", "d.txt")
			default:
				if err := os.Remove(filepath.Join(r.root, "d.txt")); err != nil {
					t.Fatal(err)
				}
			}
			switch how {
			case "rm_selfreload":
				r.write("k.txt", "k1\nK2\nk3\n")
				r.rest()
			case "rm_only_wait":
				r.rest()
			default:
				r.reload()
			}
			r.checkPane("deleted")
			t.Logf("after delete: %s | %s | tabs=%d", r.cov(), w.Message(), len(w.tabs))
			try := func(when string) {
				snap := w.rv.code.src.Current()
				for _, it := range r.items("d.txt") {
					t.Logf("%s: d.txt item state=%v drifted=%v changedFolded=%v zeroText=%v", when, it.State, snap.Drifted(it.Content), w.changedFolded()[it.Content], w.zeroTextTabChanged(it))
					if it.State == reviewdoc.Reviewed {
						continue
					}
					r.s.frame()
					w.markItem(it)
					r.s.settle()
					cur, _ := w.rv.shown.Item(it.Content)
					t.Logf("   tick -> state=%v msg=%q cov=%q", cur.State, w.Message(), r.cov())
				}
			}
			try("first")
			r.reload()
			try("after reload key")
			t.Error("probe output")
		})
	}
}

func TestZZFabProbeCheckDiskForms(t *testing.T) {
	t.Skip("wip: probe (second reviewer, 2026-12-10); ends in t.Error only to print its log")
	for _, how := range []string{"rm", "git_mv_old", "git_mv_new", "new_file"} {
		t.Run(how, func(t *testing.T) {
			r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "d.txt": "d1\nd2\nd3\n", "k.txt": "k1\nk2\n"})
			r.write("d.txt", "d1\nD2\nd3\n")
			r.write("k.txt", "k1\nK2\n")
			r.open("n.txt")
			defer r.close()
			w := r.l.W
			r.tickAll()
			switch how {
			case "rm":
				os.Remove(filepath.Join(r.root, "d.txt"))
				w.CheckDisk("d.txt")
			case "git_mv_old":
				r.git("mv", "d.txt", "moved.txt")
				w.CheckDisk("d.txt")
			case "git_mv_new":
				r.git("mv", "d.txt", "moved.txt")
				w.CheckDisk("moved.txt")
			case "new_file":
				r.write("brandnew.txt", "new\n")
				w.CheckDisk("brandnew.txt")
			}
			for start := time.Now(); time.Since(start) < 3*time.Second; {
				r.s.frame()
				time.Sleep(10 * time.Millisecond)
			}
			r.s.settle()
			t.Logf("%s after the host's FileChanged: header %q strip %q oracle %v", how, r.cov(), w.Message(), r.oracle())
			t.Error("probe output")
		})
	}
}

func TestZZFabProbeUpstream(t *testing.T) {
	t.Skip("wip: probe, held 2026-12-10 (push, fetch, pull and reopen on main with an upstream); ends in t.Error only to print its log")
	r := fabNew(t, "main", map[string]string{"a.go": fabA1, "n.txt": "one\n", "m.txt": "m1\nm2\nm3\nm4\nm5\nm6\nm7\nm8\n"})
	bare := filepath.Join(r.dir, "origin.git")
	uiMBGit(t, r.dir, "init", "-q", "--bare", "-b", "main", bare)
	r.git("remote", "add", "origin", bare)
	r.git("push", "-q", "-u", "origin", "main")
	// the agent commits one change and leaves another uncommitted
	r.write("a.go", fabA2)
	r.git("commit", "-q", "-am", "agent work")
	r.write("m.txt", "m1\nM2\nm3\nm4\nm5\nm6\nm7\nm8\n")
	r.open("n.txt")
	r.checkPane("open on main with upstream, one commit ahead")
	t.Logf("ticked %d", r.tickAll())
	r.git("push", "-q", "origin", "main")
	r.reload()
	r.checkPane("after push")
	for _, it := range r.items("m.txt") {
		t.Logf("m.txt after push: %v", it.State)
	}
	// someone else pushes to origin; fetch
	other := filepath.Join(r.dir, "other")
	uiMBGit(t, r.dir, "clone", "-q", bare, other)
	uiMBWrite(t, other, "m.txt", "m1\nm2\nm3\nm4\nm5\nm6\nm7\nm8 other\n")
	uiMBGit(t, other, "commit", "-q", "-am", "other")
	uiMBGit(t, other, "push", "-q", "origin", "main")
	r.git("fetch", "-q", "origin")
	r.reload()
	r.checkPane("after fetch (behind upstream)")
	for _, it := range r.items("m.txt") {
		t.Logf("m.txt after fetch: %v", it.State)
	}
	r.git("stash", "push", "-q")
	r.git("merge", "-q", "--ff-only", "origin/main")
	r.git("stash", "pop", "-q")
	r.reload()
	r.checkPane("after pull with the change carried")
	for _, it := range r.items("m.txt") {
		t.Logf("m.txt after pull: %v", it.State)
	}
	// restart: the tick is carried at reopen over the base move
	r.close()
	r.write("a.go", fabA3)
	r.git("commit", "-q", "-m", "agent work 2", "a.go")
	r.git("push", "-q", "origin", "main")
	r.open("n.txt")
	defer r.close()
	r.checkPane("reopened after another push")
	for _, it := range r.items("m.txt") {
		t.Logf("m.txt after reopen: %v", it.State)
	}
	r.write("m.txt", "m1\nM2 again\nm3\nm4\nm5\nm6\nm7\nm8 other\n")
	r.reload()
	for _, it := range r.items("m.txt") {
		t.Logf("m.txt changed after reopen: %v", it.State)
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept over a change")
		}
	}
	t.Error("probe output")
}
