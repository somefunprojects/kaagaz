package embed

// Failing tests of the freeze review (see zz_freeze_rig_test.go for the
// promise and the rig). One cause under all three, as measured on editor
// e6d39bff (2026-11-26): the frame that takes a review load in resolves
// every review file's name on disk, on the view's goroutine, while the
// host's main thread waits:
//
//	ui.(*Workspace).poll -> refreshReview -> reviewcomp (*builder).row
//	-> mbuf (*Builder).PastCap -> Name -> ui (*Workspace).reviewed/rel
//	-> fileid (*Names).Name -> canon -> spelled -> os.Lstat + os.ReadDir
//
// canon lists every ancestor directory from "/" down (the repository's
// parent, the home directory, ...) once per file, with no cache across
// files. The cost is files x (entries of every ancestor): measured 0.84 s
// for 125 files, 3.3-3.8 s for 500, 13.0 s for 2000. A cmd-R later costs
// little for the same files (mbuf.Builder caches the names it made) but
// the full price again for new ones.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// idle says whether the workspace has nothing under way (a review load
// included), read on the view's goroutine (untimed).
func (fr *freezeRig) idle() bool {
	busy := true
	fr.sf.on(func(port.Client, port.Host) {
		if ws := fr.ed.cl.ws.Load(); ws != nil {
			busy = ws.Busy()
		}
	})
	return !busy
}

func (fr *freezeRig) coverage() string {
	var s string
	fr.sf.on(func(port.Client, port.Host) {
		if ws := fr.ed.cl.ws.Load(); ws != nil {
			s, _ = ws.Coverage()
		}
	})
	return s
}

// reviewIn scrolls (as the person does) until the review is in and at
// rest, or for up to max. It returns how long that took.
func (fr *freezeRig) reviewIn(max time.Duration) time.Duration {
	start := time.Now()
	for time.Since(start) < max {
		fr.scroll(10, 120)
		if fr.idle() && fr.coverage() != "" {
			break
		}
	}
	return time.Since(start)
}

// openFile is the host's cmd-click: Open on its UI thread, timed.
func (fr *freezeRig) openFile(t *testing.T, path string) {
	t.Helper()
	if d := fr.host("Open", func() { _ = fr.ed.Open(path, Lines{}) }); d > freezeBudget() {
		t.Errorf("Open held the host's UI thread %v (budget %v)", d, freezeBudget())
	}
	fr.saw(EvOpened)
}

// TestZZFreezeMassiveDiff is the owner's case, exactly: a repository with
// a large diff; the person cmd-clicks into a file (Open) and scrolls. No
// review command is given: the embedded editor loads the review by itself,
// and the frame that takes it in holds the host's main thread. Every Frame
// and Event stays under the budget, before, while and after the review
// lands. Two sizes, 4x apart, show the worst call growing with the number
// of changed files.
func TestZZFreezeMassiveDiff(t *testing.T) {
	for _, n := range []int{125, 500} {
		t.Run(fmt.Sprintf("files=%d", n), func(t *testing.T) {
			root, head := freezeRepo(t, n, 4)
			fr := newFreezeRig(t, Options{Root: root, Base: head})
			m := fr.rec.mark()
			fr.openFile(t, "a.go")
			loaded := fr.reviewIn(45 * time.Second)
			fr.scroll(30, 300)
			fr.scroll(30, -300)
			t.Logf("n=%d changed files: review at rest after %v; coverage %q", n, loaded.Round(time.Millisecond), fr.coverage())
			fr.requireUnder(t, fmt.Sprintf("massive diff, %d files", n), m)
		})
	}
}

// TestZZFreezeWatcherBurstThenReload: a review is in and the person
// scrolls while an agent writes 400 new files (a generator, a vendored
// tree), focus going to the agent's terminal and back; then cmd-R. Neither
// the burst nor the reload that takes the new files in may hold the host's
// UI thread past the budget. (Measured: the burst holds nothing; the
// reload's frame held 2.6 s.)
func TestZZFreezeWatcherBurstThenReload(t *testing.T) {
	root, head := freezeRepo(t, 40, 2)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	fr.openFile(t, "a.go")
	fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	fr.reviewIn(30 * time.Second)
	fr.scroll(5, 100)

	m := fr.rec.mark()
	done := make(chan struct{})
	go func() { // the burst, while the person scrolls and moves focus
		defer close(done)
		for i := 0; i < 400; i++ {
			p := filepath.Join(root, "gen", fmt.Sprintf("d%02d", i%20), fmt.Sprintf("g%04d.go", i))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			_ = os.WriteFile(p, []byte(freezeGoFile(i, 1, 2)), 0o644)
		}
	}()
	for {
		fr.scroll(5, 80)
		fr.host("Blur", func() { fr.ed.Blur() })
		fr.host("Focus", func() { fr.ed.Focus() })
		select {
		case <-done:
		default:
			continue
		}
		break
	}
	fr.scroll(10, 80)
	fr.requireUnder(t, "a write burst of 400 files while scrolling", m)

	m = fr.rec.mark()
	fr.host("Run(reload)", func() { _ = fr.ed.Run(CmdReviewReload) })
	took := fr.reviewIn(30 * time.Second)
	fr.scroll(20, 200)
	t.Logf("reload with 400 new files at rest after %v; coverage %q", took.Round(time.Millisecond), fr.coverage())
	fr.requireUnder(t, "cmd-R taking in 400 new files", m)
}

// TestZZFreezeIgnoredNodeModules: a repository with a node_modules tree of
// tens of thousands of files, ignored by .gitignore, and a small change
// (21 files). Open, the review and scrolling stay under the budget. The
// ignored tree itself costs the UI thread nothing measurable (the walk is
// off it); what fails is the same name resolution as above, for only 21
// files: measured 240 ms (the load's walk of node_modules competing for
// the disk meanwhile). A small diff is enough.
func TestZZFreezeIgnoredNodeModules(t *testing.T) {
	root, _ := freezeRepo(t, 20, 2)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("node_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	freezeGit(t, root, "add", ".gitignore")
	freezeGit(t, root, "commit", "-q", "-m", "ignore")
	head := freezeGit(t, root, "rev-parse", "HEAD")
	n := 50000
	if testing.Short() {
		n = 20000
	}
	for i := 0; i < n; i++ {
		p := filepath.Join(root, "node_modules", fmt.Sprintf("m%03d", i%500), fmt.Sprintf("lib%02d", (i/500)%10), fmt.Sprintf("i%05d.js", i))
		if i < 5000 {
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
		}
		if err := os.WriteFile(p, []byte("module.exports = 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	m := fr.rec.mark()
	fr.openFile(t, "a.go")
	took := fr.reviewIn(45 * time.Second)
	fr.host("Blur", func() { fr.ed.Blur() })
	fr.host("Focus", func() { fr.ed.Focus() }) // a look at the tree (R61)
	fr.scroll(30, 200)
	t.Logf("%d ignored files: review at rest after %v; coverage %q", n, took.Round(time.Millisecond), fr.coverage())
	fr.requireUnder(t, fmt.Sprintf("%d ignored node_modules files", n), m)
}

// TestZZFreezeOpenInWideDir: the person cmd-clicks files of a directory
// with many entries (generated code, fixtures, a vendored tree). The host
// calls Editor.Open on its UI thread, and Open must not read the disk
// there (embed/doc.go, "Threading": no entry point blocks on I/O). It
// does: ui.(*Opening).For -> (*Workspace).rel -> fileid canon lists every
// ancestor directory, the file's own included, before Open returns.
// Measured: 30k entries 19-28 ms per Open, 100k entries 68-148 ms. (On a
// stalled network mount the same listing never returns: the host hangs.)
func TestZZFreezeOpenInWideDir(t *testing.T) {
	for _, n := range []int{25000, 100000} {
		t.Run(fmt.Sprintf("entries=%d", n), func(t *testing.T) {
			root := localRoot(t)
			wide := filepath.Join(root, "gen")
			if err := os.MkdirAll(wide, 0o755); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < n; i++ {
				if err := os.WriteFile(filepath.Join(wide, fmt.Sprintf("x%06d.go", i)), []byte("package gen\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			fr := newFreezeRig(t, Options{Root: root})
			fr.open("a.go", Lines{}) // the workspace exists: Open goes through ui.Opening.For
			m := fr.rec.mark()
			for i := 0; i < 6; i++ {
				f := filepath.Join(wide, fmt.Sprintf("x%06d.go", 1000+i*(n/7))) // absolute, as a host passes it
				k := len(fr.h.seen(EvOpened))
				d := fr.host("Open", func() { _ = fr.ed.Open(f, Lines{From: 1, To: 1}) })
				t.Logf("Open %s held the host's UI thread %.1f ms", filepath.Base(f), float64(d.Microseconds())/1000)
				waitFor(t, "EvOpened", func() bool { return len(fr.h.seen(EvOpened)) > k })
			}
			fr.requireUnder(t, fmt.Sprintf("Open of files in a %d-entry directory", n), m)
		})
	}
}
