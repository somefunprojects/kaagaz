package ui

// The review text streamed in pages (reviewpages.go; host round 5): the
// pages are the cuts wire.PageText makes of the whole text, made one at a
// time; memory and allocation stay per page; a binary side is one line.

import (
	"context"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/wire"
)

// pageAt asks for page k (0: the first) of the review text on frames of fm
// bytes, framing g meanwhile.
func (g *gui) pageAt(t *testing.T, ctl *Control, fm, k int, version string) (wire.ViewInfo, error) {
	t.Helper()
	var v wire.ViewInfo
	_, _, err := g.serve(t, func() (err error) {
		v, err = ctl.Show(wire.WithFrameMax(context.Background(), fm), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: k, Version: version})
		return err
	})
	return v, err
}

// TestReviewPagesAreThePagesOfTheWholeText: for a review of text files
// (no binary side), at a frame of 1 MiB, 16 KiB and 2 KiB (which cuts lines
// longer than a page), each page streamed is the page wire.PageText cuts of
// the whole old text, byte for byte, and the version is the whole text's.
func TestReviewPagesAreThePagesOfTheWholeText(t *testing.T) {
	base, wk := rtFiles(60)
	long := strings.Repeat("x <&> ünï /́ \"q\" ", 400) // one line of ~8 KB
	base["long.go"] = "package main\n"
	wk["long.go"] = "package main\n\nvar Long = `" + long + "`\n"
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	whole := oldReviewText(g.w)
	for _, fm := range []int{wire.MaxFrame, 16 << 10, 2048} {
		ctx := wire.WithFrameMax(context.Background(), fm)
		first, err := g.pageAt(t, ctl, fm, 1, "")
		if err != nil {
			t.Fatal(err)
		}
		if first.Version != wire.TextVersion(whole) {
			t.Fatalf("frame %d: version %s, the whole text's %s", fm, first.Version, wire.TextVersion(whole))
		}
		for k := 1; k <= first.Pages; k++ {
			got, err := g.pageAt(t, ctl, fm, k, first.Version)
			if err != nil {
				t.Fatalf("frame %d page %d: %v", fm, k, err)
			}
			want := wire.ViewInfo{Kind: wire.ShowReview}
			if err := wire.PageText(ctx, &want, whole, first.Version, k, ""); err != nil {
				t.Fatal(err)
			}
			if got.Text != want.Text || got.Pages != want.Pages {
				t.Fatalf("frame %d page %d of %d: streamed %d bytes, the whole text's page %d bytes (pages %d vs %d); first difference at %d",
					fm, k, first.Pages, len(got.Text), len(want.Text), got.Pages, want.Pages, rtDiff(got.Text, want.Text))
			}
		}
		t.Logf("frame %d: %d pages, each the whole text's", fm, first.Pages)
	}
}

// TestReviewPagesTheReviewChangesMidStream: page 1 read, then a mark: page
// 2 of page 1's version is refused with "ask again from page 1", never a
// page of the new text; the next page 1 is of the new version. After Close
// a page is refused, never half made.
func TestReviewPagesTheReviewChangesMidStream(t *testing.T) {
	base, wk := rtFiles(40)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	const fm = 4096
	p1, err := g.pageAt(t, ctl, fm, 1, "")
	if err != nil || p1.Pages < 3 {
		t.Fatalf("page 1: %v, %d pages", err, p1.Pages)
	}
	if err := g.w.rv.sess.Mark(g.w.rv.shown.Items[0].Content); err != nil {
		t.Fatal(err)
	}
	g.w.refreshReview()
	g.frame()
	_, err = g.pageAt(t, ctl, fm, 2, p1.Version)
	if err == nil || !strings.Contains(err.Error(), "ask again from page 1") {
		t.Fatalf("page 2 of the old version after a mark: %v", err)
	}
	n1, err := g.pageAt(t, ctl, fm, 1, "")
	if err != nil || n1.Version == p1.Version {
		t.Fatalf("page 1 after the mark: %v, version %s (was %s)", err, n1.Version, p1.Version)
	}
	g.w.Close()
	if _, err := ctl.Show(wire.WithFrameMax(context.Background(), fm), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 2, Version: n1.Version}); err == nil {
		t.Fatal("a page after Close was answered")
	}
}

// allocs is the bytes allocated by fn.
func allocs(fn func()) uint64 {
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// heapAfter is the live heap after fn and a collection, against before it.
// It takes the least of three runs: other goroutines in the test process allocate
// meanwhile, and a single delta caught their garbage under load (manager, 2026-11-27).
func heapAfter(fn func()) int64 {
	best := int64(1<<62 - 1)
	for range 3 {
		runtime.GC()
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		fn()
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&b)
		best = min(best, int64(b.HeapAlloc)-int64(a.HeapAlloc))
	}
	return best
}

// TestReviewPagesMemoryPerPage: at 100 and 800 changed files (8x the
// text), on 16 KiB frames: the build (the cut pass) keeps a place per page
// and no text (what it leaves on the heap is a small part of the text), it
// allocates in proportion to the text (no more per byte at 8x), and serving
// one page allocates about the same at 1x and at 8x: per page, not per
// text. Bytes allocated, not time: no load makes it flake.
func TestReviewPagesMemoryPerPage(t *testing.T) {
	const fm = 16 << 10
	type m struct {
		text, pages       int
		cutAlloc, page2   uint64
		kept              int64
		cutPerByte, ratio float64
	}
	var got []m
	for _, n := range []int{100, 800} {
		base, wk := rtFiles(n)
		g := rtOpen(t, base, wk)
		in := g.w.reviewTextIn() // this test's goroutine is the workspace's UI goroutine
		room, err := wire.PageRoom(fm, wire.ViewInfo{Kind: wire.ShowReview})
		if err != nil {
			t.Fatal(err)
		}
		text := oldReviewText(g.w)
		var b *reviewTextBuild
		var kept int64
		cut := allocs(func() {
			kept = heapAfter(func() {
				b, err = g.w.reviewPages(context.Background(), in, room)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = b.pageText(1)
		var page string
		p2 := allocs(func() { page = b.pageText(2) })
		p2 = p2 * uint64(room) / uint64(max(len(page), 1)) // per full page
		got = append(got, m{text: len(text), pages: b.pages(), cutAlloc: cut, page2: p2, kept: kept, cutPerByte: float64(cut) / float64(len(text))})
		t.Logf("%d files: text %d bytes, %d pages; cut pass allocated %d (%.2f per text byte), kept %d on the heap; page 2 allocated %d",
			n, len(text), b.pages(), cut, float64(cut)/float64(len(text)), kept, p2)
		if kept > int64(len(text))/8 {
			t.Errorf("%d files: the build keeps %d bytes on the heap for a text of %d: it holds the text", n, kept, len(text))
		}
	}
	small, big := got[0], got[1]
	if big.pages < 6*small.pages {
		t.Fatalf("premise: 8x the files is about 8x the pages (%d, %d)", small.pages, big.pages)
	}
	if big.cutPerByte > small.cutPerByte*1.3 {
		t.Errorf("the cut pass allocates more per byte of text at 8x: %.2f vs %.2f", big.cutPerByte, small.cutPerByte)
	}
	if float64(big.page2) > float64(small.page2)*1.5+16<<10 {
		t.Errorf("serving one page allocates %d at 8x the text, %d at 1x: not per page", big.page2, small.page2)
	}
}

// hexDumpLine matches a line of display.HexLine's dump.
var hexDumpLine = regexp.MustCompile(`(?m)^[-+][0-9a-f]{8}  `)

func clipTo(s string, n int) string {
	if len(s) > n {
		return s[:n] + fmt.Sprintf("… (%d more bytes)", len(s)-n)
	}
	return s
}

// TestReviewPagesHundredPagesTimed: --all over a text of more than 100
// pages (2 KiB frames): page 1 (which cuts the whole text) and each page
// after it are answered within a frame's budget (internal/loadbudget),
// whatever the page count: no page waits for the whole text. Wall clock:
// scripts/check.serial.
func TestReviewPagesHundredPagesTimed(t *testing.T) {
	loadbudget.Watch(t)
	base, wk := rtFiles(200)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	const fm = 2048
	var slowest, first time.Duration
	var join strings.Builder
	version, pages := "", 0
	for k := 1; pages == 0 || k <= pages; k++ {
		t0 := time.Now()
		v, err := g.pageAt(t, ctl, fm, k, version)
		d := time.Since(t0)
		if err != nil {
			t.Fatalf("page %d: %v", k, err)
		}
		if k == 1 {
			first = d
		} else {
			slowest = max(slowest, d)
		}
		version, pages = v.Version, v.Pages
		join.WriteString(v.Text)
	}
	t.Logf("%d pages: page 1 (cuts the text) %v, slowest later page %v; budget %v", pages, first.Round(time.Microsecond), slowest.Round(time.Microsecond), loadbudget.Budget(50*time.Millisecond))
	if pages <= 100 {
		t.Fatalf("premise: more than 100 pages (%d)", pages)
	}
	if b := loadbudget.Budget(500 * time.Millisecond); first > b {
		t.Errorf("page 1 took %v (budget %v)", first, b)
	}
	if b := loadbudget.Budget(50 * time.Millisecond); slowest > b {
		t.Errorf("a page after the first took %v (budget %v)", slowest, b)
	}
	if join.String() != oldReviewText(g.w) {
		t.Errorf("the %d pages put together are not the text", pages)
	}
}
