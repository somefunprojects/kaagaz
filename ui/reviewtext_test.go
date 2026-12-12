package ui

// The review as text off the frame (reviewtext.go; DECISIONS.md, "the
// review text off the frame"): `kgz review text` holds the frame for O(1)
// work however big the review is, answers in pages that each fit a frame,
// and gives the text the old on-frame build gave, byte for byte.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/docview"
	"github.com/somefunprojects/kaagaz/wire"
)

// ---- the old on-frame build, kept verbatim as the reference ----

// oldReviewText is ensureReviewText as it was before the text moved off the
// frame (editor 0f9ab732), with docview's flatten of then: the golden
// reference of the new build.
func oldReviewText(w *Workspace) string {
	rv := &w.rv
	text := reviewEmpty
	var lines []docview.LineRef
	switch {
	case rv.off != "":
		text = "Review unavailable: " + rv.off + ".\n"
	case rv.sess == nil && rv.err != "":
		text = "Could not load review:\n" + rv.err + "\n\nPress " + w.keyName(CmdReviewReload) + " to retry.\n"
	case rv.shown != nil:
		text, lines = oldFlat(rv.shown)
		if len(rv.shown.Items) == 0 && strings.TrimSpace(text) == "" {
			text, lines = claim.NoChangesFull+"\n", nil
		}
		text, _ = oldSpliceClaim(w, text, lines)
	}
	return text
}

// oldFlat is docview.Source.Current's flatten as it was.
func oldFlat(d *reviewdoc.Doc) (string, []docview.LineRef) {
	var rows []reviewdoc.Row
	if d != nil {
		rows = d.Rows
	}
	var b strings.Builder
	var refs []docview.LineRef
	for i, row := range rows {
		if i > 0 {
			refs = append(refs, docview.LineRef{Start: b.Len()})
			b.WriteByte('\n')
		}
		for _, l := range reviewdoc.RowLines(row) {
			refs = append(refs, docview.LineRef{Start: b.Len(), Row: row, Line: l})
			b.WriteString(l.Text)
			b.WriteByte('\n')
		}
	}
	return b.String(), refs
}

// oldSpliceClaim is spliceClaim as it was.
func oldSpliceClaim(w *Workspace, text string, lines []docview.LineRef) (string, []docview.LineRef) {
	var b strings.Builder
	var out []docview.LineRef
	put := func(row reviewdoc.Row) {
		for _, l := range w.claimLines() {
			out = append(out, docview.LineRef{Start: b.Len(), Row: row, Line: reviewdoc.Line{Kind: reviewdoc.LineBase, Text: l, Excerpt: -1, Part: -1, BaseOff: -1}})
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	at := -1
	for i, l := range lines {
		if _, ok := l.Row.(*reviewdoc.BaseRow); ok {
			at = i
			break
		}
	}
	if at < 0 {
		put(nil)
		out = append(out, docview.LineRef{Start: b.Len()})
		b.WriteByte('\n')
		shift := b.Len()
		b.WriteString(text)
		if lines == nil {
			return b.String(), nil
		}
		for _, l := range lines {
			l.Start += shift
			out = append(out, l)
		}
		return b.String(), out
	}
	for i, l := range lines {
		end := len(text)
		if i+1 < len(lines) {
			end = lines[i+1].Start
		}
		if _, ok := l.Row.(*reviewdoc.BaseRow); ok {
			if i == at {
				put(l.Row)
			}
			continue
		}
		l.Start = b.Len()
		out = append(out, l)
		b.WriteString(text[lines[i].Start:end])
	}
	return b.String(), out
}

// ---- the rig ----

// rtOpen opens a workspace on a repository of base and work and frames
// until its review is shown and at rest.
func rtOpen(t *testing.T, base, work map[string]string) *gui {
	t.Helper()
	root, err := filepath.EvalSymlinks(grepo(t, base, work)) // the temporary directory is under a link on macOS
	if err != nil {
		t.Fatal(err)
	}
	g := gopen(t, gscene{root: root, open: "main.go"}, reviewdoc.NewMemStore())
	g.frame()
	g.land()
	g.rest()
	g.settle(t)
	return g
}

// settle frames until a stretch of frames does no build work: after rest,
// the review's composite may still take a slice in a later frame (not a
// request's work; a measured request must not catch it).
func (g *gui) settle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		work.Start()
		for i := 0; i < 20; i++ {
			g.frame()
			time.Sleep(5 * time.Millisecond)
		}
		if c := work.Stop(); c[work.Build] == 0 && c[work.Rows] < 64 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the workspace's frames did not settle in 30 s")
		}
	}
}

// rtFiles is a review of n changed Go files (gaxisFiles' shape).
func rtFiles(n int) (base, work map[string]string) {
	base, work = map[string]string{"main.go": "package main\n\nfunc main() {}\n"}, map[string]string{}
	for i := 0; i < n; i++ {
		pkg := fmt.Sprintf("p%02d", i%40)
		rel := fmt.Sprintf("%s/f%05d.go", pkg, i)
		base[rel] = gfile(pkg, rel, 3, 8, 0)
		work[rel] = gfile(pkg, rel, 2, 8, 0) + gfunc("F00002", 8, 1, rel)
	}
	return base, work
}

// serve runs fn (a control request) on its own goroutine, as the socket's
// request goroutine does, and frames the workspace on this one (its UI
// goroutine) until fn returns: the most work one frame did meanwhile
// (internal/work) and the longest frame.
func (g *gui) serve(t *testing.T, fn func() error) (work.Counts, time.Duration, error) {
	t.Helper()
	done := make(chan error, 1)
	work.Start()
	go func() { done <- fn() }()
	var longest time.Duration
	deadline := time.Now().Add(120 * time.Second)
	for {
		t0 := time.Now()
		g.frame()
		longest = max(longest, time.Since(t0))
		select {
		case err := <-done:
			return work.Stop(), longest, err
		default:
		}
		if time.Now().After(deadline) {
			work.Stop()
			t.Fatal("the control request did not end in 120 s")
		}
		time.Sleep(200 * time.Microsecond)
	}
}

// allPages is the review text whole, page by page of one version, as kgz
// review text --all asks for it, on a stream of frames of frameMax bytes.
func allPages(ctx context.Context, ctl *Control, frameMax int) (string, int, error) {
	ctx = wire.WithFrameMax(ctx, frameMax)
	var b strings.Builder
	version := ""
	for page := 1; ; page++ {
		v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: page, Version: version})
		if err != nil {
			return "", 0, err
		}
		if v.Page != page || v.Pages < 1 || (version != "" && v.Version != version) {
			return "", 0, fmt.Errorf("page %d: got page %d of %d, version %q after %q", page, v.Page, v.Pages, v.Version, version)
		}
		version = v.Version
		b.WriteString(v.Text)
		if v.Page == v.Pages {
			return b.String(), v.Pages, nil
		}
	}
}

// ---- golden: the text is the old one, byte for byte ----

// TestReviewTextGoldenOffFrame: for reviews small, medium and big, with
// non-ASCII paths, CRLF files, text JSON escapes and none of it, and zero
// changed files, the text the control channel gives (every page put
// together, at the default frame and at a 4 KiB one, which cuts lines) is
// the old on-frame build's byte for byte, and so is ReviewText.
func TestReviewTextGoldenOffFrame(t *testing.T) {
	type tcase struct {
		name       string
		base, work map[string]string
	}
	odd := func() (map[string]string, map[string]string) {
		base := map[string]string{
			"main.go":          "package main\n\nfunc main() {}\n",
			"dír/ünïcødé.go":   "package d\n\nfunc A() int { return 1 }\n",
			"日本/語.txt":         "one\ntwo\n",
			"crlf/win.txt":     "a\r\nb\r\nc\r\n",
			"esc/<&>.txt":      "x\n",
			"gone/removed.txt": "bye\n",
		}
		work := map[string]string{
			"dír/ünïcødé.go":   "package d\n\nfunc A() int { return 2 } // ✓ “quoted” \u2028 sep\n",
			"日本/語.txt":         "one\nzwei — 二\n",
			"crlf/win.txt":     "a\r\nB\r\nc\r\nd\r\n",
			"esc/<&>.txt":      "x <tag> & \"q\" \\ \t tab \x01 ctl\n",
			"gone/removed.txt": "",
			"new/añadido.go":   "package n\n",
		}
		return base, work
	}
	b0 := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}
	bm, wm := rtFiles(120)
	bb, wb := rtFiles(900)
	bo, wo := odd()
	cases := []tcase{
		{"zero files", b0, map[string]string{}},
		{"odd paths and bytes", bo, wo},
		{"small", map[string]string{"main.go": "package main\n\nfunc main() {}\n", "a.go": "package main\n"}, map[string]string{"a.go": "package main\n\nvar A = 1\n"}},
		{"medium", bm, wm},
		{"big", bb, wb},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := rtOpen(t, c.base, c.work)
			want := oldReviewText(g.w)
			if c.name == "zero files" && len(g.w.rv.shown.Items) != 0 {
				t.Fatalf("premise: a review with no items, got %d", len(g.w.rv.shown.Items))
			}
			if got := g.w.ReviewText(); got != want {
				t.Fatalf("ReviewText is not the old text (%d vs %d bytes): first difference at %d", len(got), len(want), rtDiff(got, want))
			}
			ctl := NewControl(g.w, wire.NewHub(nil))
			for _, fm := range []int{wire.MaxFrame, 4096} {
				var got string
				var pages int
				_, _, err := g.serve(t, func() (err error) { got, pages, err = allPages(context.Background(), ctl, fm); return err })
				if err != nil {
					t.Fatalf("frame %d: %v", fm, err)
				}
				if got != want {
					t.Fatalf("frame %d: the pages put together are not the old text (%d vs %d bytes, %d pages): first difference at %d", fm, len(got), len(want), pages, rtDiff(got, want))
				}
				t.Logf("frame %d bytes: %d bytes of text in %d page(s)", fm, len(want), pages)
			}
		})
	}
}

func rtDiff(a, b string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// ---- the frame: counted work, 1x and 8x ----

// TestControlHandlersFrameWorkFlat is the doubling test of every control
// request that runs on the frame (Control.Show as text, the review, a file,
// references; Comment; Files; Resolve): the most work one frame does while
// it is served (internal/work: rows, items, shaped lines, build ticks) at a
// review of 2000 changed files is at most a quarter over the most at 250
// (and a few rows of the screen). Counts, not time: no load makes it flake.
// The review text of 2000 files is more than one frame: it comes in pages.
func TestControlHandlersFrameWorkFlat(t *testing.T) {
	sizes := []int{250, 2000}
	type req struct {
		name  string
		do    func(t *testing.T, g *gui, ctl *Control) error
		setup func(g *gui) // on the UI goroutine, before; not measured
	}
	ctx := context.Background()
	at := func(g *gui, rel string, from, to int) wire.Ref {
		return wire.Ref{Path: filepath.Join(g.w.cfg.Root, filepath.FromSlash(rel)), Lines: &wire.LineRange{From: from, To: to}}
	}
	reqs := []req{
		{"frames alone (logged, not asserted)", func(t *testing.T, g *gui, ctl *Control) error {
			time.Sleep(300 * time.Millisecond)
			return nil
		}, nil},
		{"review text", func(t *testing.T, g *gui, ctl *Control) error {
			v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			if err == nil && v.Text == "" {
				err = errors.New("no text")
			}
			return err
		}, nil},
		{"review text, page 2 of 4 KiB frames", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Show(wire.WithFrameMax(ctx, 4096), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 2})
			return err
		}, nil},
		{"show review", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
			return err
		}, nil},
		{"show file", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: at(g, "p01/f00001.go", 3, 4)})
			return err
		}, nil},
		{"show refs", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{at(g, "main.go", 1, 1), at(g, "p02/f00002.go", 3, 3)}})
			return err
		}, nil},
		{"comment", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Comment(ctx, wire.CommentRequest{Ref: at(g, "main.go", 3, 3), Body: "why?"})
			return err
		}, nil},
		{"save-all", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Files(ctx, wire.FilesRequest{Do: "save-all"})
			return err
		}, nil},
		{"resolve", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Resolve(ctx, wire.ResolveRequest{Refs: []wire.Ref{at(g, "main.go", 1, 1)}})
			return err
		}, nil},
		{"show review again, its tab closed", func(t *testing.T, g *gui, ctl *Control) error {
			_, err := ctl.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
			return err
		}, func(g *gui) {
			if g.w.reviewTab() == nil {
				panic("premise: the review tab is open")
			}
			g.w.Run(g.h, CmdReviewPane)
			g.w.Run(g.h, CmdTabClose)
			if g.w.reviewTab() != nil {
				panic("premise: the review tab closed")
			}
			g.rest()
			g.settle(g.tb.(*testing.T))
		}},
	}
	got := make([][]work.Counts, len(reqs))
	pages := make([]int, len(sizes))
	for i, n := range sizes {
		base, wk := rtFiles(n)
		g := rtOpen(t, base, wk)
		ctl := NewControl(g.w, wire.NewHub(nil))
		for k, r := range reqs {
			if r.setup != nil {
				r.setup(g)
			}
			c, _, err := g.serve(t, func() error { return r.do(t, g, ctl) })
			if err != nil {
				t.Fatalf("%d files, %s: %v", n, r.name, err)
			}
			got[k] = append(got[k], c)
			g.rest()
			g.settle(t)
		}
		var v wire.ViewInfo
		if _, _, err := g.serve(t, func() (err error) {
			v, err = ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		pages[i] = v.Pages
	}
	var tab strings.Builder
	fmt.Fprintf(&tab, "most one frame did while a request was served (%d files → %d files):", sizes[0], sizes[1])
	for k, r := range reqs {
		fmt.Fprintf(&tab, "\n  %-34s", r.name)
		for kind, name := range work.Names {
			fmt.Fprintf(&tab, " %s %d→%d", name, got[k][0][kind], got[k][1][kind])
		}
	}
	t.Log(tab.String())
	const slack = 64 // a few rows of the screen
	for k, r := range reqs {
		if k == 0 {
			continue // frames alone: what a frame does with no request, for the log
		}
		for kind, name := range work.Names {
			// what a frame does with no request (the pane painted) is the
			// floor: a request's frames may or may not include such a frame
			lo, hi := max(got[k][0][kind], got[0][0][kind]), got[k][1][kind]
			if kind == work.Build {
				continue // a build's slice bounds its ticks (codeStep), at any size past one slice
			}
			if hi > lo+lo/4+slack {
				t.Errorf("%s: %s in one frame grow with the review: %d at %d files, %d at %d\n%s", r.name, name, lo, sizes[0], hi, sizes[1], tab.String())
			}
		}
	}
	if pages[1] < 2 {
		t.Errorf("premise: the review text of %d files is more than one frame (got %d page(s))", sizes[1], pages[1])
	}
	t.Logf("review text pages: %d files %d, %d files %d", sizes[0], pages[0], sizes[1], pages[1])
}

// ---- events while the text is being made ----

// rtHold makes every review text build wait, as it starts, until release
// is closed or the window is closing; builds counts the builds and most
// how many ran at once.
type rtHold struct {
	release        chan struct{}
	builds, active atomic.Int32
	most           atomic.Int32
	once           sync.Once
}

func holdReviewText(t *testing.T, w *Workspace) *rtHold {
	h := &rtHold{release: make(chan struct{})}
	testReviewTextBuild = func() func() {
		h.builds.Add(1)
		if a := h.active.Add(1); a > h.most.Load() {
			h.most.Store(a)
		}
		for {
			select {
			case <-h.release:
				return func() { h.active.Add(-1) }
			case <-time.After(time.Millisecond):
				if w.isClosed() {
					return func() { h.active.Add(-1) }
				}
			}
		}
	}
	t.Cleanup(func() { testReviewTextBuild = nil; h.free() })
	return h
}

func (h *rtHold) free() { h.once.Do(func() { close(h.release) }) }

// asText asks for the review text (page 1) on its own goroutine.
func asText(ctx context.Context, ctl *Control) chan rtAnswer {
	ch := make(chan rtAnswer, 1)
	go func() {
		v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		ch <- rtAnswer{v, err}
	}()
	return ch
}

type rtAnswer struct {
	v   wire.ViewInfo
	err error
}

// frameUntil frames g until ok or 60 s.
func (g *gui) frameUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not in 60 s", what)
		}
		g.frame()
		time.Sleep(200 * time.Microsecond)
	}
}

func (g *gui) answer(t *testing.T, ch chan rtAnswer) rtAnswer {
	t.Helper()
	var a rtAnswer
	g.frameUntil(t, "the answer", func() bool {
		select {
		case a = <-ch:
			return true
		default:
			return false
		}
	})
	return a
}

// TestReviewTextEventsDuringBuild: while a text is being made, a mark, a
// reload that lands, an agent's edit on disk that a reload takes in, and
// the review tab closing change what the pane shows; the text answered is
// the text of what was shown when it was asked (its snapshot), byte for
// byte, and the next request's is of the new document. A second request
// for the same text shares the build; one for another waits for it: never
// two builds at once.
func TestReviewTextEventsDuringBuild(t *testing.T) {
	base, wk := rtFiles(30)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	h := holdReviewText(t, g.w)
	ctx := context.Background()

	asked := oldReviewText(g.w)
	first := asText(ctx, ctl)
	g.frameUntil(t, "the build starts", func() bool { return h.builds.Load() == 1 })
	twin := asText(ctx, ctl) // the same text: shares the build
	g.frameUntil(t, "the twin joins the build", func() bool {
		g.w.rtext.mu.Lock()
		defer g.w.rtext.mu.Unlock()
		return g.w.rtext.run != nil && g.w.rtext.run.waiters == 2
	})

	// a mark: another document of the same load
	it := g.w.rv.shown.Items[0]
	if err := g.w.rv.sess.Mark(it.Content); err != nil {
		t.Fatal(err)
	}
	g.w.refreshReview()
	g.frame()
	if g.w.rv.shown == nil || oldReviewText(g.w) == asked {
		t.Fatal("premise: the mark changed the text")
	}
	marked := asText(ctx, ctl) // another text: waits for the build under way
	for i := 0; i < 20; i++ {  // its frame job takes the marked document; it waits its turn, not counted as the build's
		g.frame()
		time.Sleep(time.Millisecond)
	}
	// an agent's edit on disk, and a reload that lands
	gwrite(t, g.w.cfg.Root, map[string]string{"p00/f00000.go": "package p00\n\nfunc Edited() {}\n"})
	loads := g.w.ReviewLoads()
	g.w.reviewDirty.Store(true)
	g.frameUntil(t, "the reload lands", func() bool { return g.w.ReviewLoads() > loads && !g.w.rv.loading })
	// the review tab closes
	g.w.Run(g.h, CmdReviewPane)
	g.frame()
	g.w.Run(g.h, CmdTabClose)
	g.frame()
	if h.most.Load() != 1 || h.builds.Load() != 1 {
		t.Fatalf("while one build was held: %d builds, %d at once", h.builds.Load(), h.most.Load())
	}
	h.free()
	a := g.answer(t, first)
	if a.err != nil || a.v.Text != asked {
		t.Fatalf("the first answer is not the text asked (err %v; %d vs %d bytes)", a.err, len(a.v.Text), len(asked))
	}
	if b := g.answer(t, twin); b.err != nil || b.v.Text != asked || b.v.Version != a.v.Version {
		t.Fatalf("the twin did not share the first text (err %v)", b.err)
	}
	m := g.answer(t, marked)
	if m.err != nil || m.v.Version == a.v.Version {
		t.Fatalf("the request after the mark: err %v, version %s (first %s)", m.err, m.v.Version, a.v.Version)
	}
	if h.most.Load() != 1 {
		t.Errorf("%d builds ran at once", h.most.Load())
	}
	now := oldReviewText(g.w)
	if !strings.Contains(now, "Edited") {
		t.Fatalf("premise: the reload took in the edit")
	}
	var got string
	if _, _, err := g.serve(t, func() (err error) { got, _, err = allPages(ctx, ctl, wire.MaxFrame); return err }); err != nil || got != now {
		t.Fatalf("after the events: err %v; the text is not the document's now (%d vs %d bytes)", err, len(got), len(now))
	}
	t.Logf("builds %d, most at once %d", h.builds.Load(), h.most.Load())
}

// TestReviewTextCallerGoes: a caller that gives up (its context ends: a
// disconnect, a cancel frame, a deadline) is answered at once, and a build
// no one waits for any more stops and keeps nothing; the next request
// builds again.
func TestReviewTextCallerGoes(t *testing.T) {
	base, wk := rtFiles(10)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	h := holdReviewText(t, g.w)
	ctx, cancel := context.WithCancel(context.Background())
	ch := asText(ctx, ctl)
	g.frameUntil(t, "the build starts", func() bool { return h.builds.Load() == 1 })
	cancel()
	a := g.answer(t, ch)
	if a.err == nil {
		t.Fatal("a cancelled request was answered with the text")
	}
	h.free()
	g.frameUntil(t, "the build ends", func() bool { return h.active.Load() == 0 })
	g.w.rtext.mu.Lock()
	kept, running := g.w.rtext.done, g.w.rtext.run
	g.w.rtext.mu.Unlock()
	if kept != nil || running != nil {
		t.Fatalf("a build no one waited for: kept %v, running %v", kept != nil, running != nil)
	}
	b := g.answer(t, asText(context.Background(), ctl))
	if b.err != nil || b.v.Text != oldReviewText(g.w) || h.builds.Load() != 2 {
		t.Fatalf("the next request: err %v, builds %d", b.err, h.builds.Load())
	}
}

// TestReviewTextEditorCloses: Close while a text is being made ends the
// build (it asks at once whether the window is closing) and answers its
// caller "closed"; Close does not wait for the text. A request after Close
// has begun is refused at once.
func TestReviewTextEditorCloses(t *testing.T) {
	base, wk := rtFiles(10)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	h := holdReviewText(t, g.w)
	ch := asText(context.Background(), ctl)
	g.frameUntil(t, "the build starts", func() bool { return h.builds.Load() == 1 })
	closed := make(chan struct{})
	go func() { g.w.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not return in 20 s while a review text was being made")
	}
	var a rtAnswer
	select {
	case a = <-ch:
	case <-time.After(20 * time.Second):
		t.Fatal("the caller was not answered after Close")
	}
	if we, ok := a.err.(*wire.Error); !ok || we.Code != wire.CodeClosed {
		t.Fatalf("the caller of a build Close ended: %v", a.err)
	}
	_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err == nil {
		t.Fatal("a request after Close was answered")
	}
}

// TestReviewTextTooBigIsPaged: a text bigger than the stream's frame is
// answered in pages at once, never "larger than a frame"; a page past the
// last, and a version that is no longer the text's, are refused with what
// to ask instead.
func TestReviewTextTooBigIsPaged(t *testing.T) {
	base, wk := rtFiles(40)
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	ctx := wire.WithFrameMax(context.Background(), 2048)
	var v wire.ViewInfo
	if _, _, err := g.serve(t, func() (err error) {
		v, err = ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if v.Pages < 2 || v.Page != 1 || len(v.Version) != wire.TextVersionLen {
		t.Fatalf("page 1: %d of %d, version %q", v.Page, v.Pages, v.Version)
	}
	ask := func(r wire.ShowRequest) error {
		_, _, err := g.serve(t, func() error { _, err := ctl.Show(ctx, r); return err })
		return err
	}
	err := ask(wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: v.Pages + 1})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d page(s)", v.Pages)) {
		t.Fatalf("a page past the last: %v", err)
	}
	err = ask(wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 2, Version: "0123456789abcdef"})
	if err == nil || !strings.Contains(err.Error(), "ask again from page 1") {
		t.Fatalf("a stale version: %v", err)
	}
}
