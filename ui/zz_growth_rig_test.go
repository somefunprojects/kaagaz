package ui

// The growth rig: synthetic git repositories whose review grows along one
// axis at a time, and measurements of the review build (the loader pipeline)
// and of the UI frames that take the review in. Shared by the measuring
// harness (zz_growth_harness_test.go, run on demand) and by the small
// doubling tests of the check (zz_growth_*_test.go).

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// gcost is one measurement: wall time, heap allocations and bytes.
type gcost struct {
	d      time.Duration
	allocs uint64
	bytes  uint64
}

func gmeasure(f func()) gcost {
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	t0 := time.Now()
	f()
	d := time.Since(t0)
	runtime.ReadMemStats(&b)
	return gcost{d: d, allocs: b.Mallocs - a.Mallocs, bytes: b.TotalAlloc - a.TotalAlloc}
}

// gmeasureFrame is gmeasure for work done on the calling goroutine only (a
// frame, an event and its frame): it counts, from the heap profile at a rate
// of one, the allocations whose stack runs through f. The process's count
// also takes in whatever other goroutines allocate meanwhile (the
// workspace's loads and looks, the earlier runs' workspaces), a few hundred
// that scheduling puts inside or outside the frame. A tiny allocation (under
// 16 bytes, no pointers) is counted by its 16-byte block. Each allocation
// costs tens of microseconds here: it is for small frames, where the others'
// few hundred matter, not for a whole build.
func gmeasureFrame(f func()) gcost {
	if gownLast == nil {
		runtime.GC()
		a := gownAllocs()
		gownLast = &a
	}
	a := *gownLast
	var d time.Duration
	func() {
		// back to its own rate even if f panics (the rest of the binary), and
		// before the collection and the read below, which allocate much
		defer func(rate int) { runtime.MemProfileRate = rate }(runtime.MemProfileRate)
		runtime.MemProfileRate = 1
		t0 := time.Now()
		gframeMark(f)
		d = time.Since(t0) // the profiled run's: inflated (the harness's ms, KAAGAZ_GROWTH=1)
	}()
	runtime.GC() // publishes f's allocations in the profile
	b := gownAllocs()
	gownLast = &b
	return gcost{d: d, allocs: b.allocs - a.allocs, bytes: b.bytes - a.bytes}
}

// gownLast is the profile's sum under gframeMark after the last
// measurement: nothing runs under it between two, so it is the next one's
// start (one collection and one read of the profile a measurement).
var gownLast *gcost

//go:noinline
func gframeMark(f func()) { f() }

// gownAllocs sums the heap profile's allocations made under gframeMark.
func gownAllocs() (sum gcost) {
	var buf bytes.Buffer
	if err := pprof.Lookup("allocs").WriteTo(&buf, 1); err != nil {
		panic(err)
	}
	var objs, size uint64
	in := false
	for _, l := range strings.Split(buf.String(), "\n") {
		// a record: "inuse: bytes [allocs: bytes] @ pcs", then "#\tpc\tfunc+off\tfile:line" per frame
		if !strings.HasPrefix(l, "#") {
			objs, size, in = 0, 0, false
			if i := strings.IndexByte(l, '['); i >= 0 {
				fmt.Sscanf(l[i:], "[%d: %d]", &objs, &size)
			}
		} else if !in && strings.Contains(l, ".gframeMark+") {
			in = true
			sum.allocs, sum.bytes = sum.allocs+objs, sum.bytes+size
		}
	}
	return sum
}

// gmedian is the per-field median of cs.
func gmedian(cs []gcost) gcost {
	ds := make([]time.Duration, len(cs))
	as := make([]uint64, len(cs))
	bs := make([]uint64, len(cs))
	for i, c := range cs {
		ds[i], as[i], bs[i] = c.d, c.allocs, c.bytes
	}
	slices.Sort(ds)
	slices.Sort(as)
	slices.Sort(bs)
	m := len(cs) / 2
	return gcost{ds[m], as[m], bs[m]}
}

// gmin is the per-field minimum of cs: the measure least touched by load.
func gmin(cs []gcost) gcost {
	out := cs[0]
	for _, c := range cs[1:] {
		out.d = min(out.d, c.d)
		out.allocs = min(out.allocs, c.allocs)
		out.bytes = min(out.bytes, c.bytes)
	}
	return out
}

// ---- repositories ----

func ggit(tb testing.TB, dir string, args ...string) {
	tb.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=g", "-c", "user.email=g@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		tb.Skipf("git %v: %v %s", args, err, out)
	}
}

func gwrite(tb testing.TB, root string, files map[string]string) {
	tb.Helper()
	for rel, text := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
}

// grepo makes a repository in a new temporary directory whose HEAD holds
// base, then writes work over its working tree (an empty string removes
// the file).
func grepo(tb testing.TB, base, work map[string]string) string {
	tb.Helper()
	root := filepath.Join(tb.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		tb.Fatal(err)
	}
	ggit(tb, root, "init", "-q")
	gwrite(tb, root, base)
	ggit(tb, root, "add", "-A")
	ggit(tb, root, "commit", "-q", "-m", "base")
	gapply(tb, root, work)
	return root
}

func gapply(tb testing.TB, root string, work map[string]string) {
	tb.Helper()
	keep := map[string]string{}
	for rel, text := range work {
		if text == "" {
			if err := os.Remove(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
				tb.Fatal(err)
			}
			continue
		}
		keep[rel] = text
	}
	gwrite(tb, root, keep)
}

// gfunc is a Go function of n body lines; variant changes every line's value
// (variant 0 is the base).
func gfunc(name string, n, variant int, seed string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "func %s() int {\n", name)
	for l := 0; l < n; l++ {
		fmt.Fprintf(&b, "\tv%d := %d // %s %s line %d\n", l, l+variant*1000003, seed, name, l)
	}
	b.WriteString("\treturn 0\n}\n\n")
	return b.String()
}

// gfile is a Go file of funcs functions of n lines each.
func gfile(pkg, seed string, funcs, n, variant int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	for f := 0; f < funcs; f++ {
		b.WriteString(gfunc(fmt.Sprintf("F%05d", f), n, variant, seed))
	}
	return b.String()
}

// gsmall adds k small files (one changed function each) to base and work.
func gsmall(base, work map[string]string, k int) {
	for i := 0; i < k; i++ {
		rel := fmt.Sprintf("small/s%03d.go", i)
		base[rel] = gfile("small", rel, 2, 6, 0)
		work[rel] = gfile("small", rel, 1, 6, 0) + gfunc("F00001", 6, 1, rel)
	}
}

// ---- axes ----

// gscene is one size of one axis: a repository and what to do with it.
type gscene struct {
	root, open string
	// marks fills the mark store before the workspace opens (nil: none).
	marks func(tb testing.TB, store *reviewdoc.MemStore)
	// after runs after the review has landed and come to rest, before the
	// measured reload (nil: no reload is measured).
	after func(tb testing.TB, w *Workspace)
}

type gaxis struct {
	name  string
	sizes []int
	scene func(tb testing.TB, n int) gscene
}

func gaxisFiles(sizes ...int) gaxis { return gaxisFilesIn(40, sizes...) }

// gaxisFilesIn: n changed files of three functions (one changed) spread
// over dirs directories.
func gaxisFilesIn(dirs int, sizes ...int) gaxis {
	return gaxis{"files", sizes, func(tb testing.TB, n int) gscene {
		base, work := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}
		for i := 0; i < n; i++ {
			pkg := fmt.Sprintf("p%02d", i%dirs)
			rel := fmt.Sprintf("%s/f%05d.go", pkg, i)
			base[rel] = gfile(pkg, rel, 3, 8, 0)
			work[rel] = gfile(pkg, rel, 2, 8, 0) + gfunc("F00002", 8, 1, rel)
		}
		return gscene{root: grepo(tb, base, work), open: "main.go"}
	}}
}

// gaxisLines: one file whose diff has n changed lines (functions of 250
// lines, every line changed), beside 8 small files.
func gaxisLines(sizes ...int) gaxis {
	return gaxis{"lines", sizes, func(tb testing.TB, n int) gscene {
		base, work := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}
		gsmall(base, work, 8)
		base["big/big.go"] = gfile("big", "big", n/250, 250, 0)
		work["big/big.go"] = gfile("big", "big", n/250, 250, 1)
		return gscene{root: grepo(tb, base, work), open: "main.go"}
	}}
}

// gaxisDecls: one file with n changed functions of 6 lines (one item
// each), beside 8 small files: the lines axis with items, not lines, growing.
func gaxisDecls(sizes ...int) gaxis {
	return gaxis{"decls", sizes, func(tb testing.TB, n int) gscene {
		base, work := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}
		gsmall(base, work, 8)
		base["d/d.go"] = gfile("d", "d", n, 6, 0)
		work["d/d.go"] = gfile("d", "d", n, 6, 1)
		return gscene{root: grepo(tb, base, work), open: "main.go"}
	}}
}

// gaxisComments: n comments on distinct changed lines of one file whose
// diff is held at 1600 lines (8 functions of 200), beside 8 small files.
// The review is loaded, the comments are added, and the reload is measured.
func gaxisComments(sizes ...int) gaxis {
	return gaxis{"comments", sizes, func(tb testing.TB, n int) gscene {
		base, work := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}
		gsmall(base, work, 8)
		base["c/c.go"] = gfile("c", "c", 8, 200, 0)
		work["c/c.go"] = gfile("c", "c", 8, 200, 1)
		return gscene{root: grepo(tb, base, work), open: "main.go", after: func(tb testing.TB, w *Workspace) {
			gcomment(tb, w, "c/c.go", n)
		}}
	}}
}

// gcomment adds n comments, one per line, on lines of path that hold " := ".
func gcomment(tb testing.TB, w *Workspace, path string, n int) {
	tb.Helper()
	d := w.DocumentOf(path)
	if d == nil {
		tb.Fatalf("%s is not open", path)
	}
	snap := d.Buf.Snapshot()
	text := snap.Text().String()
	at, added := 0, 0
	for added < n {
		i := strings.Index(text[at:], " := ")
		if i < 0 {
			tb.Fatalf("only %d lines to comment on in %s", added, path)
		}
		a := strings.LastIndexByte(text[:at+i], '\n') + 1
		e := at + i + strings.IndexByte(text[at+i:], '\n')
		sel := comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: e, Quote: text[a:e]}
		if _, err := w.cfg.Book.Add(path, sel, fmt.Sprintf("comment %d", added), comments.Human); err != nil {
			tb.Fatal(err)
		}
		added++
		at = e + 1
	}
	w.BookChanged()
}

// gaxisMarks: n of 400 changed functions (one item each) are marked before
// the workspace opens; with lapsed, they are marked at another version of
// the working tree, so every mark is lapsed when the review is built.
func gaxisMarks(lapsed bool, sizes ...int) gaxis {
	name := "marks"
	if lapsed {
		name = "lapsed-marks"
	}
	return gaxis{name, sizes, func(tb testing.TB, n int) gscene {
		const funcs = 400
		base, work := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}
		gsmall(base, work, 8)
		base["m/m.go"] = gfile("m", "m", funcs, 6, 0)
		work["m/m.go"] = gfile("m", "m", funcs, 6, 1)
		root := grepo(tb, base, work)
		return gscene{root: root, open: "main.go", marks: func(tb testing.TB, store *reviewdoc.MemStore) {
			gmarkFirst(tb, root, store, "m/m.go", n)
			if lapsed {
				gapply(tb, root, map[string]string{"m/m.go": gfile("m", "m", funcs, 6, 2)})
			}
		}}
	}}
}

// gmarkFirst marks the first n items of path, unread, in store.
func gmarkFirst(tb testing.TB, root string, store *reviewdoc.MemStore, path string, n int) {
	tb.Helper()
	l, facts := gbuild(tb, root)
	sess, err := reviewdoc.Open(store, l, reviewdoc.Options{Facts: facts})
	if err != nil {
		tb.Fatal(err)
	}
	var bulk []reviewdoc.ContentID
	for _, it := range sess.Doc().Items {
		if len(bulk) < n && strings.HasPrefix(it.Header.Title, path) {
			bulk = append(bulk, it.Content)
		}
	}
	if len(bulk) < n {
		tb.Fatalf("only %d items in %s to mark", len(bulk), path)
	}
	if _, err := sess.MarkAll(bulk); err != nil {
		tb.Fatal(err)
	}
}

// gaxisRenames: n files moved to another directory, with a one-line edit
// each when edited (inexact detection), beside 8 small files.
func gaxisRenames(edited bool, sizes ...int) gaxis {
	name := "renames"
	if edited {
		name = "renames-edited"
	}
	return gaxis{name, sizes, func(tb testing.TB, n int) gscene {
		base, work := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}
		gsmall(base, work, 8)
		for i := 0; i < n; i++ {
			from, to := fmt.Sprintf("old/r%05d.go", i), fmt.Sprintf("new/r%05d.go", i)
			text := gfile("r", from, 2, 12, 0)
			base[from], work[from] = text, ""
			if edited {
				text = strings.Replace(text, " := 0 //", " := 7 //", 1) // one line of 28
			}
			work[to] = text
		}
		return gscene{root: grepo(tb, base, work), open: "main.go"}
	}}
}

// ---- the review build ----

// gbuild runs the loader pipeline as loadReview does, untimed.
func gbuild(tb testing.TB, root string) (*ledger.Ledger, *wsfacts.Facts) {
	tb.Helper()
	ctx := context.Background()
	cs, err := changeset.Load(ctx, root, "HEAD", "", changeset.Options{Git: gitsource.Git, Deadline: time.Second})
	if err != nil {
		tb.Fatal(err)
	}
	facts := wsfacts.Gather(ctx, cs)
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		tb.Fatal(err)
	}
	return l, facts
}

// gstages names the stages of the review build, in order.
var gstages = []string{"load", "facts", "split", "ledger", "open", "reload"}

// gpipeline measures each stage of the review build once.
// items is the number of items of the document, marks the number of marks
// it holds (applying or lapsed).
func gpipeline(tb testing.TB, root string, store reviewdoc.Store) (st map[string]gcost, items, marks int) {
	tb.Helper()
	ctx := context.Background()
	out := map[string]gcost{}
	var cs *changeset.ChangeSet
	var err error
	out["load"] = gmeasure(func() {
		cs, err = changeset.Load(ctx, root, "HEAD", "", changeset.Options{Git: gitsource.Git, Deadline: time.Second})
	})
	if err != nil {
		tb.Fatal(err)
	}
	var facts *wsfacts.Facts
	out["facts"] = gmeasure(func() { facts = wsfacts.Gather(ctx, cs) })
	var split *changeset.ChangeSet
	out["split"] = gmeasure(func() { split = gounits.Split(cs) })
	var l *ledger.Ledger
	out["ledger"] = gmeasure(func() { l, err = ledger.Build(split) })
	if err != nil {
		tb.Fatal(err)
	}
	var sess *reviewdoc.Session
	out["open"] = gmeasure(func() { sess, err = reviewdoc.Open(store, l, reviewdoc.Options{Facts: facts}) })
	if err != nil {
		tb.Fatal(err)
	}
	l2, facts2 := gbuild(tb, root)
	out["reload"] = gmeasure(func() { err = sess.ReloadWith(l2, facts2) })
	if err != nil {
		tb.Fatal(err)
	}
	return out, len(sess.Doc().Items), len(sess.Doc().Marks)
}

// ---- the UI ----

// gui is a workspace driven without a window and without the side checks
// of surface, so that what is measured is the frame.
type gui struct {
	tb   testing.TB
	w    *Workspace
	h    *testHost
	c    *testCanvas
	size port.Point
	now  time.Time
}

func gopen(tb testing.TB, sc gscene, store reviewdoc.Store) *gui {
	tb.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{Root: sc.root, Base: "HEAD", Book: book, Marks: store, Port: fake.New(), Strict: true}, sc.open)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(w.Close)
	w.SetWake(func() {})
	return &gui{tb: tb, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1200, Y: 900}, now: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
}

func (g *gui) frame() {
	g.now = g.now.Add(16 * time.Millisecond)
	g.w.Frame(g.h, port.FrameInfo{Now: g.now, Size: g.size, Scale: 1}, g.c, testShaper{W: 8})
}

// awaitLoad waits, without framing, until a review load has been handed
// over; the next frame is the one that takes it in.
func (g *gui) awaitLoad() {
	g.tb.Helper()
	deadline := time.Now().Add(120 * time.Second)
	for {
		g.w.mu.Lock()
		ready := g.w.rvRes != nil
		g.w.mu.Unlock()
		if ready {
			return
		}
		if time.Now().After(deadline) {
			g.tb.Fatal("the review load did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

// land frames until the review is shown, and measures the frame that took
// in the load that showed it.
func (g *gui) land() gcost {
	g.tb.Helper()
	return g.landWith(gmeasure)
}

// landWith is land with the frames measured by measure.
func (g *gui) landWith(measure func(func()) gcost) gcost {
	g.tb.Helper()
	var c gcost
	for i := 0; ; i++ {
		if i > 20 {
			g.tb.Fatalf("no review landed: %q", g.w.rv.err)
		}
		g.awaitLoad()
		c = measure(g.frame)
		if g.w.rv.err != "" {
			g.tb.Fatalf("review: %s", g.w.rv.err)
		}
		if g.w.rv.shown != nil && !g.w.rv.loading {
			return c
		}
	}
}

// rest frames until nothing is in flight.
func (g *gui) rest() {
	g.tb.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for i := 0; ; i++ {
		g.frame()
		if !g.w.Busy() && i > 1 {
			g.frame()
			return
		}
		if time.Now().After(deadline) {
			g.tb.Fatalf("the workspace did not come to rest: %q", g.w.Message())
		}
		time.Sleep(time.Millisecond)
	}
}

// scroll measures a page of scrolling in the review pane and the frame that
// shows it.
func (g *gui) scroll() gcost {
	r := g.w.reviewRect()
	at := port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	return gmeasureFrame(func() {
		g.w.Event(g.h, port.ScrollEvent{Pos: at, Delta: port.Point{Y: r.Max.Y - r.Min.Y}, Precise: true})
		g.frame()
	})
}

// gframes is the UI part of one run: the landing frame, the median of
// three page scrolls after it, and for scenes with after, the landing of
// the reload that follows it.
type gframes struct{ landing, scroll, after gcost }

func grunUI(tb testing.TB, sc gscene, store reviewdoc.Store) gframes {
	tb.Helper()
	if store == nil {
		ms := reviewdoc.NewMemStore()
		if sc.marks != nil {
			sc.marks(tb, ms)
		}
		store = ms
	}
	g := gopen(tb, sc, store)
	g.frame() // starts the load
	var out gframes
	out.landing = g.land()
	if sc.after != nil {
		g.rest()
		sc.after(tb, g.w)
		out.after = gmeasureFrame(g.frame) // the frame that takes in what after did
		g.w.reviewDirty.Store(true)
		g.frame()                               // starts the reload
		out.landing = g.landWith(gmeasureFrame) // a patch: a few hundred allocations, as many as other goroutines make
	}
	g.rest()
	var ss []gcost
	for i := 0; i < 3; i++ {
		ss = append(ss, g.scroll())
	}
	out.scroll = gmedian(ss)
	return out
}
