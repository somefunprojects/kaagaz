package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// A host's notice (CheckDisk, embed's FileChanged) of a write to a path the
// loaded review holds no row for asks for R61's look at the tree; git's
// list decides. These are the cases that must not mark, and what each
// costs in looks.

type unaccRig struct {
	t     *testing.T
	root  string
	l     *Loop
	s     *surface
	looks atomic.Int32
}

// unaccOpen makes a repository of files, commits it, changes k.txt, opens
// the review and ticks its one item.
func unaccOpen(t *testing.T, files map[string]string) *unaccRig {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	r := &unaccRig{t: t, root: filepath.Join(dir, "ws")}
	uiMBGit(t, dir, "init", "-q", "-b", "main", r.root)
	files["k.txt"] = "k1\nk2\n"
	files["n.txt"] = "one\n"
	for p, text := range files {
		uiMBWrite(t, r.root, p, text)
	}
	uiMBGit(t, r.root, "add", "-A")
	uiMBGit(t, r.root, "commit", "-q", "-m", "start")
	uiMBGit(t, r.root, "checkout", "-q", "-b", "feat")
	uiMBWrite(t, r.root, "k.txt", "k1\nK2\n")
	prev := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		r.looks.Add(1)
		return cs.Moved(ctx)
	}
	t.Cleanup(func() { reviewMoved = prev })
	l, err := OpenLoop(LoopOptions{Root: r.root, StateDir: filepath.Join(dir, "state"), Open: "n.txt", Font: testFont(), ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	r.l = l
	t.Cleanup(func() { l.Close() })
	r.s = newSurface(t, l.W)
	r.s.settle()
	w := l.W
	if w.rv.shown == nil || len(w.rv.shown.Items) != 1 {
		t.Fatalf("premise: one item: %v", w.rv.shown)
	}
	r.s.frame()
	w.markItem(w.rv.shown.Items[0])
	r.s.settle()
	if got := r.cov(); got != "1 reviewed · 0 open" {
		t.Fatalf("premise: header %q", got)
	}
	return r
}

func (r *unaccRig) cov() string { s, _ := r.l.W.Coverage(); return s }

// rest runs frames for d, then settles.
func (r *unaccRig) rest(d time.Duration) {
	for start := time.Now(); time.Since(start) < d; {
		r.s.frame()
		time.Sleep(10 * time.Millisecond)
	}
	r.s.settle()
}

// .git's insides and a path outside the tree cost no look. A build writes
// many ignored files and the host reports each: inside an ignored folder
// that was there at the load, new ignored files beside tracked ones and a
// new ignored folder (git's list finds nothing). Nothing marks.
func TestUnaccountedIgnoredStormDoesNotMark(t *testing.T) {
	r := unaccOpen(t, map[string]string{".gitignore": "*.o\nbuild/\nout/\n", "build/old.o": "x\n"})
	w := r.l.W
	r.s.settle()
	before := r.looks.Load()
	for _, p := range []string{".git/index", ".git/HEAD", ".git/objects/ab/cdef", ".git/refs/heads/feat"} {
		w.CheckDisk(filepath.Join(r.root, p))
	}
	outside := filepath.Join(filepath.Dir(r.root), "elsewhere.txt")
	if err := os.WriteFile(outside, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk(outside)
	r.rest(time.Second)
	if n := r.looks.Load() - before; n != 0 || r.cov() != "1 reviewed · 0 open" {
		t.Fatalf(".git and outside: %d looks, header %q (want 0, unchanged)", n, r.cov())
	}
	// ignored names, in a folder ignored at the load and new ones: git
	// decides (round 3: no filter of the load's ignored paths), inside the
	// spacing (hostGap)
	for i := 0; i < 100; i++ {
		for _, p := range []string{fmt.Sprintf("build/sub/f%03d.o", i), fmt.Sprintf("top%03d.o", i), fmt.Sprintf("out/f%03d.bin", i)} {
			uiMBWrite(t, r.root, p, "obj\n")
			w.CheckDisk(filepath.Join(r.root, p))
		}
	}
	r.rest(2 * time.Second)
	n := r.looks.Load() - before
	t.Logf("300 ignored paths reported: %d looks", n)
	if r.cov() != "1 reviewed · 0 open" || n > 2 {
		t.Fatalf("ignored files: header %q, %d looks (want unchanged, at most 2)", r.cov(), n)
	}
}

// The writes that must mark, each reported by a spelling other than the
// review's: a new file named in another case (macOS folds it), a new file
// reached through a symlinked folder, and a first write to a tracked file.
// A new file deleted before the look marks nothing.
func TestUnaccountedSpellingsMark(t *testing.T) {
	cases := []struct {
		name  string
		write func(r *unaccRig) string // returns the path reported
		mark  bool
	}{
		{"new_then_deleted", func(r *unaccRig) string {
			uiMBWrite(t, r.root, "gone.txt", "x\n")
			p := filepath.Join(r.root, "gone.txt")
			os.Remove(p)
			return p
		}, false},
		{"other_case", func(r *unaccRig) string {
			uiMBWrite(t, r.root, "brandnew.txt", "x\n")
			return filepath.Join(r.root, "BRANDNEW.TXT")
		}, true},
		{"through_symlink", func(r *unaccRig) string {
			if err := os.Symlink(filepath.Join(r.root, "sub"), filepath.Join(filepath.Dir(r.root), "lnk")); err != nil {
				t.Fatal(err)
			}
			uiMBWrite(t, r.root, "sub/new.txt", "x\n")
			return filepath.Join(filepath.Dir(r.root), "lnk", "new.txt")
		}, true},
		{"tracked_no_row", func(r *unaccRig) string {
			uiMBWrite(t, r.root, "sub/s.txt", "s, by the agent\n")
			return filepath.Join(r.root, "sub", "s.txt")
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{"sub/s.txt": "s\n"})
			p := c.write(r)
			if c.name == "other_case" {
				if _, err := os.Stat(p); err != nil {
					t.Skip("file system does not fold case")
				}
			}
			r.l.W.CheckDisk(p)
			r.rest(1500 * time.Millisecond)
			got := strings.Contains(r.cov(), "changed since loaded")
			if got != c.mark {
				t.Fatalf("%s: header %q, strip %q (want changed=%v)", c.name, r.cov(), r.l.W.Message(), c.mark)
			}
			if c.mark && !strings.Contains(r.l.W.ReviewText(), "changed since") {
				t.Fatalf("%s: the review text does not say so:\n%s", c.name, r.l.W.ReviewText())
			}
		})
	}
}

// With the pane hidden (the file side alone on the screen), a host's notice
// of a new file still runs the look: the counts and the review text a
// script reads say "changed since loaded".
func TestUnaccountedHiddenPaneMarks(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.settle()
	if w.reviewShown() {
		t.Fatal("premise: the review is shown")
	}
	uiMBWrite(t, r.root, "brandnew.txt", "x\n")
	w.CheckDisk(filepath.Join(r.root, "brandnew.txt"))
	r.rest(1500 * time.Millisecond)
	if !strings.Contains(r.cov(), "changed since loaded") || !strings.Contains(w.ReviewText(), "changed since") {
		t.Fatalf("pane hidden: header %q, review text:\n%s", r.cov(), w.ReviewText())
	}
}

// holdLoads holds every review load just after it read the tree; read is
// signalled each time; release lets them all go.
func holdLoads(t *testing.T) (read chan struct{}, release func()) {
	read, hold := make(chan struct{}, 16), make(chan struct{})
	var once atomic.Bool
	release = func() {
		if once.CompareAndSwap(false, true) {
			close(hold)
		}
	}
	was := testHookTreeRead
	testHookTreeRead = func() {
		select {
		case read <- struct{}{}:
		default:
		}
		<-hold
	}
	t.Cleanup(func() { release(); testHookTreeRead = was })
	return read, release
}

// framesUntil runs frames until ch gives, or fails after 10 s.
func framesUntil(t *testing.T, s *surface, ch chan struct{}) {
	t.Helper()
	for start := time.Now(); time.Since(start) < 10*time.Second; {
		select {
		case <-ch:
			return
		default:
		}
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no load read the tree in 10 s")
}

// A load in flight that read the tree before the agent's write: the notice
// comes while it is held; when it lands, the new file is accounted for (a
// row or "changed since loaded").
func TestUnaccountedDuringLoadInFlight(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	read, release := holdLoads(t)
	w.Run(r.s.h, CmdReviewReload)
	framesUntil(t, r.s, read)
	if !w.rv.loading || w.rv.load == nil {
		t.Fatalf("premise: loading=%v load=%v", w.rv.loading, w.rv.load != nil)
	}
	uiMBWrite(t, r.root, "brandnew.txt", "x\n")
	w.CheckDisk(filepath.Join(r.root, "brandnew.txt"))
	release()
	r.rest(1500 * time.Millisecond)
	rows := 0
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "brandnew.txt" {
			rows++
		}
	}
	if rows == 0 && !strings.Contains(r.cov(), "changed since loaded") {
		t.Fatalf("a notice during a load: no row for brandnew.txt and header %q", r.cov())
	}
}

// Before the first load lands (no review yet): no crash; the load that
// lands, or the one asked after it, accounts for the new file.
func TestUnaccountedBeforeFirstLoad(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "main", root)
	uiMBWrite(t, root, "n.txt", "one\n")
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBWrite(t, root, "n.txt", "ONE\n")
	read, release := holdLoads(t)
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "n.txt", Font: testFont(), ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(); l.Close() })
	s := newSurface(t, l.W)
	w := l.W
	framesUntil(t, s, read)
	if w.rv.load != nil {
		t.Fatal("premise: a review is loaded")
	}
	uiMBWrite(t, root, "brandnew.txt", "x\n")
	w.CheckDisk(filepath.Join(root, "brandnew.txt"))
	release()
	s.settle()
	if w.rv.shown == nil {
		t.Fatalf("no review after the load: %q", w.Message())
	}
	rows := 0
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "brandnew.txt" {
			rows++
		}
	}
	cov, _ := w.Coverage()
	if rows == 0 && !strings.Contains(cov, "changed since loaded") {
		t.Fatalf("a notice before the first load: no row for brandnew.txt and header %q", cov)
	}
}

// No review at all (a folder outside git: the review is off): a notice of a
// new file asks for nothing and marks nothing.
func TestUnaccountedNoReview(t *testing.T) {
	dir := t.TempDir()
	if reviewOff(Config{Root: dir}) == "" {
		t.Skip("the temporary directory is inside a git work tree")
	}
	uiMBWrite(t, dir, "n.txt", "one\n")
	var looks atomic.Int32
	prev := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		looks.Add(1)
		return cs.Moved(ctx)
	}
	t.Cleanup(func() { reviewMoved = prev })
	l, err := OpenLoop(LoopOptions{Root: dir, StateDir: filepath.Join(t.TempDir(), "state"), Open: "n.txt", Font: testFont(), ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	uiMBWrite(t, dir, "brandnew.txt", "x\n")
	l.W.CheckDisk(filepath.Join(dir, "brandnew.txt"))
	s.settle()
	cov, _ := l.W.Coverage()
	if looks.Load() != 0 || strings.Contains(cov, "changed since") || strings.Contains(l.W.ReviewText(), "changed since") {
		t.Fatalf("no review: %d looks, header %q", looks.Load(), cov)
	}
}

// F2's bound, restated (round 1): a host reporting without end a path
// that is not ignored and that a look finds unchanged (n.txt, tracked, no
// row, written again with its own bytes) gets looks spaced by hostGap
// (1, 2, 4, then 8 s), and Busy is false between them, pane hidden.
func TestUnaccountedHostLooksSpacedAndNotBusyBetween(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.settle()
	if w.reviewShown() {
		t.Fatal("premise: the review is shown")
	}
	before := r.looks.Load()
	frames, busy := 0, 0
	for start := time.Now(); time.Since(start) < 8*time.Second; {
		uiMBWrite(t, r.root, "n.txt", "one\n")
		w.CheckDisk(filepath.Join(r.root, "n.txt"))
		for i := 0; i < 5; i++ {
			r.s.frame()
			frames++
			if w.Busy() {
				busy++
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	n := r.looks.Load() - before
	t.Logf("8 s of reports: %d looks, Busy %d of %d frames", n, busy, frames)
	if n < 2 || n > 5 || busy*2 > frames || strings.Contains(r.cov(), "changed since") {
		t.Fatalf("8 s of reports of an unchanged path: %d looks (want 2-5: gaps 1, 2, 4 s), Busy %d of %d frames, header %q", n, busy, frames, r.cov())
	}
}

// Opus round 2's two cases (ui/zz_rev2f2i_quiet_test.go at fa161eebe, not
// brought in: it reads rv.quiet, the ignore memory removed for them),
// restated: a change of git's rules or index that no report tells of, then
// a reported write git now lists, marks.
func unaccMovedNow(t *testing.T, r *unaccRig) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	moved, err := r.l.W.rv.load.ChangeSet.Moved(ctx)
	if err != nil {
		t.Fatalf("Moved: %v", err)
	}
	return moved
}

func TestUnaccountedExcludeEditThenNewFileUnderIgnoredFolder(t *testing.T) {
	r := unaccOpen(t, map[string]string{".git/info/exclude": "gen/\n"})
	w := r.l.W
	uiMBWrite(t, r.root, "gen/a.txt", "a\n")
	w.CheckDisk(filepath.Join(r.root, "gen/a.txt"))
	r.rest(1500 * time.Millisecond)
	if strings.Contains(r.cov(), "changed since") {
		t.Fatalf("premise: an ignored write marked: %q", r.cov())
	}
	if err := os.WriteFile(filepath.Join(r.root, ".git/info/exclude"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk(filepath.Join(r.root, ".git/info/exclude"))
	uiMBWrite(t, r.root, "gen/b.txt", "by the agent\n")
	w.CheckDisk(filepath.Join(r.root, "gen/b.txt"))
	r.rest(2500 * time.Millisecond)
	if unaccMovedNow(t, r) == "" {
		t.Fatalf("premise: git's list finds no change after the exclude edit")
	}
	if !strings.Contains(r.cov(), "changed since loaded") {
		t.Fatalf("a reported new file git lists (gen/b.txt) left the review %q", r.cov())
	}
}

func TestUnaccountedForceAddedFileUnderIgnoredFolder(t *testing.T) {
	r := unaccOpen(t, map[string]string{".gitignore": "vendor/\n"})
	w := r.l.W
	uiMBWrite(t, r.root, "vendor/lib.txt", "v1\n")
	w.CheckDisk(filepath.Join(r.root, "vendor/lib.txt"))
	r.rest(1500 * time.Millisecond)
	uiMBGit(t, r.root, "add", "-f", "vendor/lib.txt")
	w.CheckDisk(filepath.Join(r.root, ".git/index"))
	uiMBWrite(t, r.root, "vendor/lib.txt", "v2, by the agent\n")
	w.CheckDisk(filepath.Join(r.root, "vendor/lib.txt"))
	r.rest(2500 * time.Millisecond)
	if unaccMovedNow(t, r) == "" {
		t.Skip("git's list finds no change for a force-added file: no premise")
	}
	if !strings.Contains(r.cov(), "changed since loaded") {
		t.Fatalf("a reported write to a force-added file git lists left the review %q", r.cov())
	}
}
