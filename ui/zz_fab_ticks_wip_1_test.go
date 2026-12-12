package ui

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Scratch probes of the review marks hunt (Fable 5.2, 2026-12-10), handed over:
// notes/handoff/2026-12-10-fable-ticks.md says what each showed. Every test
// skips; several end in t.Error("probe output") only to print their logs.

type fabRig struct {
	t     *testing.T
	dir   string
	root  string
	state string
	l     *Loop
	s     *surface
}

func fabNew(t *testing.T, branch string, files map[string]string) *fabRig {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	r := &fabRig{t: t, dir: dir, root: filepath.Join(dir, "ws"), state: filepath.Join(dir, "state")}
	uiMBGit(t, dir, "init", "-q", "-b", "main", r.root)
	for p, text := range files {
		uiMBWrite(t, r.root, p, text)
	}
	uiMBGit(t, r.root, "add", "-A")
	uiMBGit(t, r.root, "commit", "-q", "-m", "start")
	if branch != "" && branch != "main" {
		uiMBGit(t, r.root, "checkout", "-q", "-b", branch)
	}
	return r
}

func (r *fabRig) git(args ...string) string { r.t.Helper(); return uiMBGit(r.t, r.root, args...) }
func (r *fabRig) write(p, text string)      { r.t.Helper(); uiMBWrite(r.t, r.root, p, text) }

func (r *fabRig) open(first string) {
	r.t.Helper()
	l, err := OpenLoop(LoopOptions{Root: r.root, StateDir: r.state, Open: first, Font: testFont(), ManualAgent: true})
	if err != nil {
		r.t.Fatal(err)
	}
	r.l = l
	r.s = newSurface(r.t, l.W)
	r.s.settle()
	if l.W.rv.shown == nil {
		cov, _ := l.W.Coverage()
		r.t.Fatalf("review did not load: msg=%q err=%q cov=%q off=%q", l.W.Message(), l.W.rv.err, cov, l.W.rv.off)
	}
}

func (r *fabRig) close() {
	if r.l != nil {
		r.l.Close()
		r.l = nil
	}
}

func (r *fabRig) reload() {
	r.t.Helper()
	r.l.W.Run(r.s.h, CmdReviewReload)
	r.s.settle()
}

func (r *fabRig) items(path string) []*reviewdoc.Item {
	var out []*reviewdoc.Item
	for _, it := range r.l.W.rv.shown.Items {
		if it.NewPath == path || it.OldPath == path {
			out = append(out, it)
		}
	}
	return out
}

func (r *fabRig) tickAll() (n int) {
	r.t.Helper()
	for i := 0; i < 200; i++ {
		var next *reviewdoc.Item
		for _, it := range r.l.W.rv.shown.Items {
			if it.State != reviewdoc.Reviewed && it.Unmarkable == "" {
				next = it
				break
			}
		}
		if next == nil {
			break
		}
		r.s.frame()
		r.l.W.markItem(next)
		r.s.settle()
		if cur, ok := r.l.W.rv.shown.Item(next.Content); !ok || cur.State != reviewdoc.Reviewed {
			r.t.Logf("could not tick %s: %q", next.Header.Title, r.l.W.Message())
			break
		}
		n++
	}
	return n
}

func (r *fabRig) cov() string {
	s, _ := r.l.W.Coverage()
	return s
}

func (r *fabRig) summary() string {
	var b strings.Builder
	d := r.l.W.rv.shown
	b.WriteString("cov=" + r.cov() + " | plain=" + r.l.W.plainLine() + " | base=" + r.l.W.baseLabel() + " | msg=" + r.l.W.Message() + "\n")
	for _, it := range d.Items {
		b.WriteString("  " + it.State.String() + " " + it.Header.Title + " old=" + it.OldPath + " new=" + it.NewPath + " unmarkable=" + it.Unmarkable + "\n")
	}
	return b.String()
}

func fabGitRaw(root string, args ...string) ([]byte, error) {
	cmd := testgit.Command(root, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.Bytes(), err
}

// oracle: every path whose bytes or presence differ between the base commit
// and the working tree (tracked or untracked-not-ignored) has an item; an
// item's base text is the base commit's; its new text is the disk's.
func (r *fabRig) oracle() (bad []string) {
	r.t.Helper()
	d := r.l.W.rv.shown
	base := d.Ledger.ChangeSet.Base.ID
	set := map[string]bool{}
	out, err := fabGitRaw(r.root, "diff", "--name-only", "--no-renames", "-z", base)
	if err != nil {
		r.t.Fatalf("oracle diff: %v", err)
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			set[p] = true
		}
	}
	out, _ = fabGitRaw(r.root, "ls-files", "-o", "--exclude-standard", "-z")
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			set[p] = true
		}
	}
	// also every path of the base tree and HEAD tree, compared by bytes
	out, _ = fabGitRaw(r.root, "ls-tree", "-r", "--name-only", "-z", base)
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			set[p] = true
		}
	}
	have := map[string]bool{}
	for _, it := range d.Items {
		if it.NewPath != "" {
			have[it.NewPath] = true
		}
		if it.OldPath != "" {
			have[it.OldPath] = true
		}
	}
	var paths []string
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		bb, berr := fabGitRaw(r.root, "cat-file", "blob", base+":"+p)
		inBase := berr == nil
		fi, lerr := os.Lstat(filepath.Join(r.root, filepath.FromSlash(p)))
		onDisk := lerr == nil && !fi.IsDir()
		var db []byte
		if onDisk {
			if fi.Mode()&os.ModeSymlink != 0 {
				tgt, _ := os.Readlink(filepath.Join(r.root, filepath.FromSlash(p)))
				db = []byte(tgt)
			} else {
				db, _ = os.ReadFile(filepath.Join(r.root, filepath.FromSlash(p)))
			}
		}
		differs := inBase != onDisk || !bytes.Equal(bb, db)
		if differs && !have[p] {
			bad = append(bad, "NO ROW for changed path "+p)
		}
	}
	for _, it := range d.Items {
		if p, text, ok := it.BaseFile(); ok {
			bb, berr := fabGitRaw(r.root, "cat-file", "blob", base+":"+p)
			if berr != nil || !bytes.Equal(bb, text) {
				bad = append(bad, "WRONG BASE text for "+p)
			}
		}
		if p, text, ok := it.NewFile(); ok {
			db, derr := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(p)))
			if derr != nil || !bytes.Equal(db, text) {
				bad = append(bad, "WRONG NEW text for "+p)
			}
		}
	}
	return bad
}

func (r *fabRig) check(when string) {
	r.t.Helper()
	if bad := r.oracle(); len(bad) > 0 {
		r.t.Errorf("%s: %v\n%s", when, bad, r.summary())
	} else {
		r.t.Logf("%s: ok\n%s", when, r.summary())
	}
}

const fabA1 = "package a\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 1\n}\n"
const fabA2 = "package a\n\nfunc A() int {\n\treturn 2\n}\n\nfunc B() int {\n\treturn 1\n}\n"
const fabA3 = "package a\n\nfunc A() int {\n\treturn 3\n}\n\nfunc B() int {\n\treturn 1\n}\n"

func TestZZFabProbeCommitAmend(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n"})
	r.write("a.go", fabA2)
	r.open("n.txt")
	defer r.close()
	r.check("open")
	n := r.tickAll()
	t.Logf("ticked %d", n)
	r.git("commit", "-q", "-am", "work")
	r.reload()
	r.check("after commit")
	r.write("a.go", fabA3)
	r.git("commit", "-q", "-a", "--amend", "-m", "work2")
	r.reload()
	r.check("after amend")
	for _, it := range r.items("a.go") {
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept over amend")
		}
	}
}

func TestZZFabProbeStashSwitch(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n"})
	r.write("a.go", fabA2)
	r.open("n.txt")
	defer r.close()
	r.tickAll()
	r.git("stash", "push", "-q", "-m", "fab-probe")
	r.reload()
	r.check("after stash")
	r.git("stash", "pop", "-q")
	r.write("a.go", fabA3)
	r.reload()
	r.check("after pop+edit")
	for _, it := range r.items("a.go") {
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept over change")
		}
	}
	// switch to main with the dirty file carried
	r.git("checkout", "-q", "main")
	r.reload()
	r.check("on main")
	r.git("checkout", "-q", "feat")
	r.git("commit", "-q", "-am", "c1")
	r.git("checkout", "-q", "main")
	r.reload()
	r.check("on main after feat commit")
	r.git("merge", "-q", "--ff-only", "feat")
	r.reload()
	r.check("main merged feat")
}

func TestZZFabProbeRebase(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n", "m.txt": "m\n"})
	r.write("a.go", fabA2)
	r.git("commit", "-q", "-am", "feat work")
	r.open("n.txt")
	defer r.close()
	r.tickAll()
	r.check("open")
	// main moves: changes m.txt and a.go's B
	r.git("checkout", "-q", "main")
	r.write("m.txt", "m2\n")
	r.write("a.go", strings.Replace(fabA1, "func B() int {\n\treturn 1", "func B() int {\n\treturn 9", 1))
	r.git("commit", "-q", "-am", "main work")
	r.git("checkout", "-q", "feat")
	r.reload()
	r.check("main moved")
	r.git("rebase", "-q", "main")
	r.reload()
	r.check("rebased")
}

func TestZZFabProbeRenameCopy(t *testing.T) {
	t.Skip("wip: handoff")
	big := "package a\n\n" + strings.Repeat("func F() {}\n\n", 1)
	_ = big
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\ntwo\nthree\nfour\nfive\nsix\nseven\n", "k.txt": "k1\nk2\nk3\nk4\nk5\nk6\n"})
	r.git("mv", "n.txt", "moved.txt")
	r.write("moved.txt", "one\ntwo\nthree\nfour\nfive\nsix\nSEVEN\n")
	uiMBWrite(t, r.root, "copy.txt", "k1\nk2\nk3\nk4\nk5\nk6\nk7\n")
	r.open("a.go")
	defer r.close()
	r.check("open")
	r.tickAll()
	r.write("moved.txt", "one\ntwo\nthree\nfour\nfive\nsix\nSEVEN!\n")
	r.reload()
	r.check("after edit of renamed")
	for _, it := range r.items("moved.txt") {
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept over change of renamed file")
		}
	}
	// the original comes back with other content: the rename becomes add+modify
	r.write("n.txt", "brand new\n")
	r.reload()
	r.check("old name back")
	r.tickAll()
	r.write("k.txt", "k1\nk2\nk3\nk4\nk5\nKK\n")
	r.reload()
	r.check("copy source changed")
}

func TestZZFabProbeRestart(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n"})
	r.write("a.go", fabA2)
	r.write("n.txt", "two\n")
	r.open("n.txt")
	r.tickAll()
	r.check("open")
	r.close()
	r.write("a.go", fabA3)
	r.git("commit", "-q", "-am", "x")
	r.open("n.txt")
	defer r.close()
	r.check("reopen")
	for _, it := range r.items("a.go") {
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept over change across restart")
		}
	}
}

func TestZZFabProbeMainNoUpstream(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "main", map[string]string{"a.go": fabA1, "n.txt": "one\n"})
	r.open("n.txt")
	defer r.close()
	r.check("open")
	r.write("a.go", fabA2)
	r.git("commit", "-q", "-am", "c1")
	r.reload()
	r.check("c1")
	r.tickAll()
	r.git("checkout", "-q", "-b", "side")
	r.write("a.go", fabA3)
	r.git("commit", "-q", "-am", "c2")
	r.reload()
	r.check("side c2")
	r.git("checkout", "-q", "main")
	r.reload()
	r.check("back on main")
	r.git("merge", "-q", "--ff-only", "side")
	r.reload()
	r.check("main ff to side")
	r.git("reset", "-q", "--hard", "HEAD~2")
	r.reload()
	r.check("reset behind session start")
}

func TestZZFabProbeIndexOddities(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n", "d.txt": "d\n", "x.sh": "#!/bin/sh\n"})
	r.open("n.txt")
	defer r.close()
	// staged then reverted in worktree
	r.write("a.go", fabA2)
	r.git("add", "a.go")
	r.write("a.go", fabA1)
	// rm --cached, file changed and left
	r.git("rm", "-q", "--cached", "d.txt")
	r.write("d.txt", "d2\n")
	// intent to add
	r.write("new.txt", "new\n")
	r.git("add", "-N", "new.txt")
	// mode
	os.Chmod(filepath.Join(r.root, "x.sh"), 0o755)
	r.reload()
	r.check("index oddities")
	r.tickAll()
	// assume-unchanged then edit
	r.git("update-index", "--assume-unchanged", "n.txt")
	r.write("n.txt", "changed under assume-unchanged\n")
	r.reload()
	r.check("assume unchanged")
}

func TestZZFabProbeDeleteReadd(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\ntwo\n", "dir/x.txt": "x\n"})
	os.Remove(filepath.Join(r.root, "n.txt"))
	r.open("a.go")
	defer r.close()
	r.check("deleted")
	r.tickAll()
	r.write("n.txt", "other\n")
	r.reload()
	r.check("re-added other")
	for _, it := range r.items("n.txt") {
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept")
		}
	}
	// file replaced by a folder, folder by file
	os.Remove(filepath.Join(r.root, "n.txt"))
	r.write("n.txt/inner.txt", "inner\n")
	os.RemoveAll(filepath.Join(r.root, "dir"))
	r.write("dir", "now a file\n")
	r.reload()
	r.check("type swaps")
	r.tickAll()
	r.write("n.txt/inner2.txt", "inner2\n")
	r.reload()
	r.check("more in folder")
	t.Logf("%s", r.summary())
}

func TestZZFabProbeConflict(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n", "m.txt": "m\n"})
	r.write("a.go", fabA2)
	r.write("m.txt", "feat m\n")
	r.git("commit", "-q", "-am", "feat work")
	r.git("checkout", "-q", "main")
	r.write("a.go", fabA3)
	r.write("n.txt", "main n\n")
	r.git("commit", "-q", "-am", "main work")
	r.git("checkout", "-q", "feat")
	r.open("n.txt")
	defer r.close()
	r.tickAll()
	r.check("open")
	// a merge that conflicts, by another tool
	cmd := testgit.Command(r.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "merge", "main")
	out, _ := cmd.CombinedOutput()
	t.Logf("merge: %s", out)
	r.reload()
	r.check("mid merge conflict")
	n := r.tickAll()
	t.Logf("ticked %d mid-conflict: %s", n, r.summary())
	// resolve
	r.write("a.go", strings.Replace(fabA1, "return 1\n}\n\nfunc B", "return 23\n}\n\nfunc B", 1))
	r.git("add", "a.go")
	r.git("commit", "-q", "-m", "merged")
	r.reload()
	r.check("merged")
	// rebase conflict state
	r.git("checkout", "-q", "-b", "feat2", "HEAD~1")
	r.reload()
	r.check("feat2 at pre-merge")
	cmd = testgit.Command(r.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "rebase", "main")
	out, _ = cmd.CombinedOutput()
	t.Logf("rebase: %s", out)
	r.reload()
	r.check("mid rebase conflict")
}

func TestZZFabProbeLinkedWorktree(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "main", map[string]string{"a.go": fabA1, "n.txt": "one\n", "m.txt": "m\n"})
	wt := filepath.Join(r.dir, "wt")
	r.git("worktree", "add", "-q", "-b", "feat", wt)
	main := r.root
	r.root = wt
	r.write("a.go", fabA2)
	r.open("n.txt")
	defer r.close()
	r.check("open")
	r.tickAll()
	r.git("commit", "-q", "-am", "c1")
	r.write("m.txt", "m2\n")
	r.reload()
	r.check("c1 + m")
	// main moves in the other worktree, and merges feat
	uiMBWrite(t, main, "n.txt", "main n\n")
	uiMBGit(t, main, "commit", "-q", "-am", "main n")
	r.reload()
	r.check("main moved elsewhere")
	uiMBGit(t, main, "merge", "-q", "feat")
	r.reload()
	r.check("main merged feat elsewhere")
	r.tickAll()
	r.write("m.txt", "m3\n")
	r.reload()
	r.check("m3")
	for _, it := range r.items("m.txt") {
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept")
		}
	}
}

func TestZZFabProbeSymlinkMode(t *testing.T) {
	t.Skip("wip: handoff")
	r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n", "m.txt": "m\n", "x.sh": "#!/bin/sh\necho 1\n"})
	os.Symlink("n.txt", filepath.Join(r.root, "ln"))
	os.Chmod(filepath.Join(r.root, "x.sh"), 0o755)
	r.open("a.go")
	defer r.close()
	r.check("open")
	r.tickAll()
	os.Remove(filepath.Join(r.root, "ln"))
	os.Symlink("m.txt", filepath.Join(r.root, "ln"))
	r.write("x.sh", "#!/bin/sh\necho 2\n")
	os.Chmod(filepath.Join(r.root, "x.sh"), 0o755)
	r.reload()
	r.check("link retargeted, exec content changed")
	for _, p := range []string{"ln"} {
		for _, it := range r.items(p) {
			if it.State == reviewdoc.Reviewed {
				t.Errorf("tick kept on %s", p)
			}
		}
	}
	r.tickAll()
	// the link becomes a file with the target's name as bytes
	os.Remove(filepath.Join(r.root, "ln"))
	r.write("ln", "m.txt")
	r.reload()
	r.check("link became a file with the same bytes")
	for _, it := range r.items("ln") {
		if it.State == reviewdoc.Reviewed {
			t.Errorf("tick kept: link became file")
		}
	}
	r.tickAll()
	// mode flip back with same content
	os.Chmod(filepath.Join(r.root, "x.sh"), 0o644)
	r.reload()
	r.check("mode back")
	t.Logf("%s", r.summary())
}

func (r *fabRig) screen() string {
	r.s.c.keep = true
	r.s.frame()
	out := strings.Join(r.s.c.texts, "␤")
	r.s.c.keep = false
	return out
}

func (r *fabRig) dump(when string) {
	r.t.Helper()
	w := r.l.W
	var b strings.Builder
	b.WriteString(when + ": cov=" + r.cov() + " | msg=" + w.Message() + "\n")
	snap := w.rv.code.src.Current()
	for _, it := range w.rv.shown.Items {
		b.WriteString("  " + it.State.String() + " " + it.Header.Title)
		if w.reviewedNow(it) {
			b.WriteString(" reviewedNow")
		}
		if snap.Drifted(it.Content) {
			b.WriteString(" drifted")
		}
		if snap.IsPastCap(it.Content) {
			b.WriteString(" pastcap")
		}
		if snap.IsCopy(it.Content) {
			b.WriteString(" copy")
		}
		if _, f := snap.FoldedHead(it.Content); f {
			b.WriteString(" filefolded")
		}
		if w.rv.code.fold[it.Content] {
			b.WriteString(" folded")
		}
		b.WriteString("\n")
	}
	r.t.Log(b.String())
}

func (r *fabRig) frames(d int) {
	for i := 0; i < d; i++ {
		r.s.frame()
		time.Sleep(10 * time.Millisecond)
	}
}

func TestZZFabFlowAgentAgain(t *testing.T) {
	t.Skip("wip: handoff")
	for _, tabOpen := range []bool{false, true} {
		t.Run(map[bool]string{false: "notab", true: "tab"}[tabOpen], func(t *testing.T) {
			r := fabNew(t, "feat", map[string]string{"a.go": fabA1, "n.txt": "one\n"})
			r.write("a.go", fabA2)
			first := "n.txt"
			if tabOpen {
				first = "a.go"
			}
			r.open(first)
			defer r.close()
			r.tickAll()
			r.dump("ticked")
			// the agent writes the same function again
			r.write("a.go", fabA3)
			r.frames(150)
			r.dump("agent wrote V3, no reload asked")
			scr := r.screen()
			t.Logf("screen has return 3: %v, return 2: %v", strings.Contains(scr, "return 3"), strings.Contains(scr, "return 2"))
			// then a new function elsewhere and a new file
			r.reload()
			r.tickAll()
			r.dump("ticked again")
			r.write("a.go", fabA3+"\nfunc C() int {\n\treturn 7\n}\n")
			r.write("brandnew.txt", "new\n")
			r.frames(150)
			r.dump("agent added func C and a file, no reload asked")
			scr = r.screen()
			t.Logf("screen has return 7: %v brandnew: %v", strings.Contains(scr, "return 7"), strings.Contains(scr, "brandnew"))
			t.Error("probe output")
		})
	}
}

func TestZZFabFlowCap(t *testing.T) {
	t.Skip("wip: handoff")
	files := map[string]string{"n.txt": "one\n"}
	for i := 0; i < 80; i++ {
		files[fmt.Sprintf("f%02d.txt", i)] = fmt.Sprintf("one %d\ntwo\nthree\n", i)
	}
	r := fabNew(t, "feat", files)
	for i := 0; i < 80; i++ {
		r.write(fmt.Sprintf("f%02d.txt", i), fmt.Sprintf("one %d\nTWO\nthree\n", i))
	}
	for i := 0; i < 80; i++ {
		r.write(fmt.Sprintf("newdir/g%02d.txt", i), fmt.Sprintf("new %d\n", i))
	}
	r.open("n.txt")
	defer r.close()
	r.check("open")
	w := r.l.W
	snap := w.rv.code.src.Current()
	past := 0
	var pastIt *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if snap.IsPastCap(it.Content) {
			past++
			pastIt = it
		}
	}
	t.Logf("items %d past cap %d cov=%s", len(w.rv.shown.Items), past, r.cov())
	sec := pastIt.Section()
	ff3PressSectionBox(t, w, r.s, sec)
	r.s.settle()
	t.Logf("after section box: cov=%s msg=%s box=%v", r.cov(), w.Message(), sectionBoxOf(t, w, sec))
	// the agent writes a past-cap file again
	p := pastIt.NewPath
	r.write(p, "agent wrote again\n")
	r.frames(200)
	cur := r.items(p)
	for _, it := range cur {
		t.Logf("past-cap %s: state=%v reviewedNow=%v", p, it.State, w.reviewedNow(it))
		if w.reviewedNow(it) {
			t.Errorf("tick kept on rewritten past-cap file %s", p)
		}
	}
	t.Logf("after rewrite: cov=%s msg=%s box=%v", r.cov(), w.Message(), sectionBoxOf(t, w, sec))
	r.check("after rewrite")
	t.Error("probe output")
}

func TestZZFabTwins(t *testing.T) {
	t.Skip("wip: handoff")
	src := "package a\n\nimport \"fmt\"\n\nfunc init() {\n\tfmt.Println(\"x\")\n}\n\nfunc init() {\n\tfmt.Println(\"x\")\n}\n\nfunc Other() int {\n\treturn 1\n}\n"
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "b.go": "package a\n\nfunc Keep() {}\n"})
	r.write("a.go", src)
	r.write("b.go", "package a\n\nfunc Keep() {}\n\nvar _ = Keep\n\nvar _ = Keep\n")
	r.open("n.txt")
	defer r.close()
	w := r.l.W
	seen := map[reviewdoc.ContentID]int{}
	for _, it := range w.rv.shown.Items {
		seen[it.Content]++
		var parts []string
		for _, e := range it.Excerpts {
			for _, p := range e.Parts {
				parts = append(parts, fmt.Sprintf("[%d@%d %q]", p.BaseLine, p.BaseOff, p.New))
			}
		}
		t.Logf("item %s %x %v %s", it.Header.Title, it.Content[:4], it.State, strings.Join(parts, " "))
	}
	for c, n := range seen {
		if n > 1 {
			t.Errorf("content id %x is shared by %d items", c[:4], n)
		}
	}
	n := r.tickAll()
	t.Logf("ticked %d; cov=%s", n, r.cov())
	r.dump("after tickAll")
	t.Error("probe output")
}

func TestZZFabTwinVariants(t *testing.T) {
	t.Skip("wip: handoff")
	base := "package a\n\nfunc Keep() int {\n\treturn 1\n}\n"
	helper := "func helper(x int) int {\n\treturn x + 1\n}\n"
	cases := map[string]string{
		"dupfunc_existing":  base + "\n" + helper + "\n" + helper,
		"dupvar_existing":   base + "\nvar _ = Keep\n\nvar _ = Keep\n",
		"dupvar_adjacent":   base + "\nvar _ = Keep\nvar _ = Keep\n",
		"dup_separated":     base + "\n" + helper + "\nfunc mid() {}\n\n" + helper,
		"dup_comment_lines": base + "\n// ----\n\nfunc a1() {}\n\n// ----\n\nfunc a2() {}\n",
		"dupfunc_mid":       "package a\n\n" + helper + "\n" + helper + "\nfunc Keep() int {\n\treturn 1\n}\n",
		"dupfunc_mid_doc":   "package a\n\n// helper adds one.\n" + helper + "\n// helper adds one.\n" + helper + "\nfunc Keep() int {\n\treturn 1\n}\n",
		"dup_test":          base + "\nfunc TestX(t *T) {\n\tcheck(t)\n}\n\nfunc TestX(t *T) {\n\tcheck(t)\n}\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "b.go": base})
			r.write("b.go", text)
			l, err := OpenLoop(LoopOptions{Root: r.root, StateDir: r.state, Open: "n.txt", Font: testFont(), ManualAgent: true})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			s := newSurface(t, l.W)
			s.settle()
			cov, _ := l.W.Coverage()
			t.Logf("%s: shown=%v err=%q cov=%q", name, l.W.rv.shown != nil, l.W.rv.err, cov)
			if l.W.rv.err != "" {
				t.Errorf("load failed")
			}
		})
	}
}

func TestZZFabTwinAfterTick(t *testing.T) {
	t.Skip("wip: handoff")
	helper := "func helper(x int) int {\n\treturn x + 1\n}\n"
	keep := "func Keep() int {\n\treturn 1\n}\n"
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "b.go": "package a\n\n" + keep})
	r.write("n.txt", "two\n")
	r.open("n.txt")
	defer r.close()
	r.tickAll()
	t.Logf("ticked: cov=%s plain=%s", r.cov(), r.l.W.plainLine())
	r.write("b.go", "package a\n\n"+helper+"\n"+helper+"\n"+keep)
	r.frames(150)
	t.Logf("after dup, no reload asked: cov=%q plain=%q err=%q msg=%q", r.cov(), r.l.W.plainLine(), r.l.W.rv.err, r.l.W.Message())
	r.reload()
	t.Logf("after reload: cov=%q plain=%q err=%q msg=%q", r.cov(), r.l.W.plainLine(), r.l.W.rv.err, r.l.W.Message())
	r.dump("state")
	t.Logf("review text:\n%s", r.l.W.ReviewText())
	t.Error("probe output")
}

func TestZZFabNames(t *testing.T) {
	t.Skip("wip: handoff")
	names := []string{"a b.txt", "ü.txt", "x\ty.txt", "-dash.txt", "*.txt", ":(top)z.txt", "q\"uote.txt", "back\\slash.txt", "sub dir/in ner.txt", "new\nline.txt", "[ab].txt", "a.txt ", "~tilde", "#hash#", "dir.git/x.txt", ".hidden/x.txt", "CON.txt", "é.txt"}
	files := map[string]string{"n.txt": "one\n"}
	for _, n := range names {
		files[n] = "base of " + n + "\nline2\nline3\n"
	}
	r := fabNew(t, "feat", files)
	for _, n := range names {
		r.write(n, "base of "+n+"\nCHANGED\nline3\n")
	}
	for _, n := range names {
		r.write("new/"+n, "new\n")
	}
	r.open("n.txt")
	defer r.close()
	r.check("names")
	n := r.tickAll()
	t.Logf("ticked %d cov=%s", n, r.cov())
	for _, n := range names {
		r.write(n, "base of "+n+"\nCHANGED AGAIN\nline3\n")
	}
	r.reload()
	r.check("names again")
	for _, it := range r.l.W.rv.shown.Items {
		if it.State == reviewdoc.Reviewed && it.OldPath != "" {
			t.Errorf("tick kept on %q", it.NewPath)
		}
	}
	t.Logf("cov=%s", r.cov())
}
