package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/docview"
	"github.com/somefunprojects/kaagaz/wire"
)

func hyd2BinaryHash12(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func hyd2ItemSection(text, path string) (string, bool) {
	loc := regexp.MustCompile(`(?m)^\[.\] .*` + regexp.QuoteMeta(path)).FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	rest := text[loc[0]:]
	if j := strings.Index(rest[1:], "\n["); j > 0 {
		rest = rest[:j+1]
	}
	return rest, true
}

func hyd2ExpectedFlatText(w *Workspace) string {
	snap, _ := docview.FlatShortBinary(w.rv.shown, nil)
	text := snap.Entry(0).Text
	t, _ := spliceClaim(w.claimLines(), text, snap.Entry(0).Lines)
	return t
}

// TestHyd2ReviewPagesBoundaryAtBinaryLine forces page boundaries right before,
// between, and after -binary/+binary lines, verifying byte-identity with
// wire.PageText on the flat short-binary text and frame compliance.
func TestHyd2ReviewPagesBoundaryAtBinaryLine(t *testing.T) {
	base := map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
		"0pad.go": "package main\n",
		"a.bin":   "\x00\x01\x02\x03",
		"b.bin":   "\x00\x04\x05\x06",
	}
	wk := map[string]string{
		"0pad.go": gfile("main", "pad", 6, 8, 1),
		"a.bin":   "\x00\x01\x02\x03\x04\x05",
		"b.bin":   "\x00\x04\x05\x06\x07\x08",
	}
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	whole := hyd2ExpectedFlatText(g.w)
	wantVer := wire.TextVersion(whole)

	baseInfo := wire.ViewInfo{Kind: wire.ShowReview}
	room0, err := wire.PageRoom(wire.MinMaxFrame, baseInfo)
	if err != nil {
		t.Fatal(err)
	}
	overhead := wire.MinMaxFrame - room0

	// Probe frame sizes >= MinMaxFrame so page 1 ends right before -binary,
	// between -binary and +binary, and right after +binary.
	binIdx := strings.Index(whole, "\n-binary, ")
	if binIdx < 0 {
		t.Fatalf("premise: no -binary line in:\n%s", whole)
	}
	plusIdx := strings.Index(whole[binIdx+1:], "\n+binary, ")
	if plusIdx < 0 {
		t.Fatalf("premise: no +binary line after -binary in:\n%s", whole)
	}
	plusIdx += binIdx + 1
	afterPlusIdx := strings.IndexByte(whole[plusIdx+1:], '\n')
	if afterPlusIdx < 0 {
		t.Fatalf("premise: no newline after +binary")
	}
	afterPlusIdx += plusIdx + 1

	tested := 0
	for _, targetCut := range []int{binIdx + 1, plusIdx + 1, afterPlusIdx + 1} {
		// Size room to fit whole[:targetCut] on page 1 (account for JSON escapes slack).
		var escapedLen int
		for i := 0; i < targetCut; {
			c, w := wire.JSONCost(whole, i)
			escapedLen += c
			i += w
		}
		fm := overhead + escapedLen
		if fm < wire.MinMaxFrame {
			continue
		}
		tested++
		ctx := wire.WithFrameMax(context.Background(), fm)
		var joined strings.Builder
		var page1Text string
		pages := 0
		for page := 1; pages == 0 || page <= pages; page++ {
			got, err := g.pageAt(t, ctl, fm, page, "")
			if err != nil {
				t.Fatalf("fm %d page %d: %v", fm, page, err)
			}
			if got.Version != wantVer {
				t.Fatalf("fm %d page %d version %s != %s", fm, page, got.Version, wantVer)
			}
			if page == 1 {
				page1Text = got.Text
			}
			pages = got.Pages
			want := baseInfo
			if err := wire.PageText(ctx, &want, whole, wantVer, page, ""); err != nil {
				t.Fatal(err)
			}
			if got.Text != want.Text || got.Pages != want.Pages {
				t.Fatalf("fm %d page %d/%d mismatch (diff at %d):\ngot:  %q\nwant: %q",
					fm, page, pages, rtDiff(got.Text, want.Text), got.Text, want.Text)
			}
			raw, _ := json.Marshal(got)
			if len(raw)+32 > fm {
				t.Fatalf("fm %d page %d JSON size %d too close to frame limit", fm, page, len(raw))
			}
			joined.WriteString(got.Text)
		}
		if len(page1Text) != targetCut {
			t.Fatalf("fm %d: page 1 ended at %d, want exact boundary %d", fm, len(page1Text), targetCut)
		}
		if joined.String() != whole {
			t.Fatalf("fm %d joined text mismatch", fm)
		}
	}
	if tested != 3 {
		t.Fatalf("premise: exercised %d boundary frame sizes, want 3", tested)
	}
}

// TestHyd2ReviewPagesTwoAllCallersSameVersion verifies two concurrent --all
// callers on the same review version (with same and different frame sizes)
// share/build cleanly, never mix versions, and do no build work on the UI frame.
func TestHyd2ReviewPagesTwoAllCallersSameVersion(t *testing.T) {
	base, wk := rtFiles(60)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	want := hyd2ExpectedFlatText(g.w)
	wantVer := wire.TextVersion(want)

	for _, frames := range [][2]int{{4096, 4096}, {4096, 16384}} {
		type res struct {
			text string
			ver  string
			err  error
		}
		out := make([]res, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		work.Start()
		done := make(chan struct{})
		for i := 0; i < 2; i++ {
			go func(idx, fm int) {
				defer wg.Done()
				ctx := wire.WithFrameMax(context.Background(), fm)
				var b strings.Builder
				ver := ""
				for p := 1; ; p++ {
					v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: p, Version: ver})
					if err != nil {
						out[idx] = res{err: err}
						return
					}
					if ver != "" && v.Version != ver {
						out[idx] = res{err: fmt.Errorf("mixed versions %s and %s", ver, v.Version)}
						return
					}
					ver = v.Version
					b.WriteString(v.Text)
					if v.Page >= v.Pages {
						out[idx] = res{text: b.String(), ver: ver}
						return
					}
				}
			}(i, frames[i])
		}
		go func() { wg.Wait(); close(done) }()

		var maxRows, maxBuild int64
		deadline := time.Now().Add(60 * time.Second)
		for {
			work.Start()
			g.frame()
			c := work.Stop()
			maxRows = max(maxRows, c[work.Rows])
			maxBuild = max(maxBuild, c[work.Build])
			select {
			case <-done:
				goto check
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("two --all callers did not finish in 60 s")
			}
			time.Sleep(200 * time.Microsecond)
		}
	check:
		for i, r := range out {
			if r.err != nil {
				t.Fatalf("frames %v caller %d err: %v", frames, i, r.err)
			}
			if r.ver != wantVer || r.text != want {
				t.Fatalf("frames %v caller %d mismatch: ver=%s want=%s len=%d want=%d", frames, i, r.ver, wantVer, len(r.text), len(want))
			}
		}
		if maxBuild > 0 || maxRows > 64 {
			t.Errorf("frames %v: UI frame did review work: rows=%d build=%d", frames, maxRows, maxBuild)
		}
	}
}

// TestHyd2ReviewPagesCancelAndCloseGoroutines verifies that cancelling one
// caller out of two keeps the shared build alive for the remaining caller,
// cancelling the last caller stops the build, Close mid-stream stops everything,
// and goroutine counts return to baseline in both cases.
func TestHyd2ReviewPagesCancelAndCloseGoroutines(t *testing.T) {
	waitGoroutines := func(t *testing.T, baseline int, what string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if runtime.NumGoroutine() <= baseline {
				return
			}
			runtime.Gosched()
			time.Sleep(5 * time.Millisecond)
		}
		if after := runtime.NumGoroutine(); after > baseline+1 {
			t.Fatalf("%s: goroutines leaked: baseline=%d after=%d", what, baseline, after)
		}
	}

	// 1. Two callers share a held build; one cancels mid-build, second completes.
	base, wk := rtFiles(15)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	h := holdReviewText(t, g.w)

	runtime.GC()
	baseline := runtime.NumGoroutine()

	ctx1, cancel1 := context.WithCancel(context.Background())
	ch1 := asText(ctx1, ctl)
	g.frameUntil(t, "build starts", func() bool { return h.builds.Load() == 1 })
	ch2 := asText(context.Background(), ctl)
	g.frameUntil(t, "second waiter joins", func() bool {
		g.w.rtext.mu.Lock()
		defer g.w.rtext.mu.Unlock()
		return g.w.rtext.run != nil && g.w.rtext.run.waiters == 2
	})

	cancel1()
	a1 := g.answer(t, ch1)
	if a1.err == nil {
		t.Fatal("cancelled caller unexpectedly succeeded")
	}
	h.free()
	a2 := g.answer(t, ch2)
	if a2.err != nil || a2.v.Text != hyd2ExpectedFlatText(g.w) {
		t.Fatalf("surviving caller failed after peer cancelled: %v", a2.err)
	}
	g.frameUntil(t, "build ends", func() bool { return h.active.Load() == 0 })
	waitGoroutines(t, baseline, "cancel one of two callers")

	// 2. Close mid-stream after page 1 was read (while page 2 is held on a fresh build).
	testReviewTextBuild = nil
	if err := g.w.rv.sess.Mark(g.w.rv.shown.Items[0].Content); err != nil {
		t.Fatal(err)
	}
	g.w.refreshReview()
	g.frame()

	h2 := holdReviewText(t, g.w)
	var active atomic.Int32
	active.Store(1)
	ch3 := asText(context.Background(), ctl)
	g.frameUntil(t, "held build starts before Close", func() bool { return h2.builds.Load() == 1 })

	closed := make(chan struct{})
	go func() {
		g.w.Close()
		active.Store(0)
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close blocked on review text build")
	}
	a3 := <-ch3
	var we *wire.Error
	if !errors.As(a3.err, &we) || we.Code != wire.CodeClosed {
		t.Fatalf("expected CodeClosed after Close, got %v", a3.err)
	}
	waitGoroutines(t, baseline, "Close mid-stream")
}
