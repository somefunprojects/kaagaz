package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/wire"
)

// Facts for t3/text-lapsed-shown (the review text says lapsed where the
// pane does). Test-only: these settle three questions a reader could not,
// and assert what the code does today, or (fact 1) the good behaviour where
// today's is the bad one.

// ---------------------------------------------------------------- fact 1

// tlLapsedTruth is the items the pane shows lapsed now, each once: the
// reviewed items of the painted composite whose shown lines drifted
// (Snapshot.Drifted) or whose file's tab differs from the load while the
// file is folded or was opened from a fold (changedFolded). It is the set
// the planned ReviewedDriftedIDs must name.
func tlLapsedTruth(w *Workspace) []reviewdoc.ContentID {
	snap := w.ReviewComposite()
	cf := w.changedFolded()
	var out []reviewdoc.ContentID
	for _, it := range snap.Doc.Items {
		if it.State != reviewdoc.Reviewed {
			continue
		}
		if snap.Drifted(it.Content) || cf[it.Content] {
			out = append(out, it.Content)
		}
	}
	return out
}

// tlReport logs and returns what the pane counts against the truth.
func tlReport(t *testing.T, w *Workspace, at string) (got, truth int) {
	t.Helper()
	snap := w.ReviewComposite()
	cf := w.changedFolded()
	var rows []string
	for i, it := range snap.Doc.Items {
		_, folded := snap.FoldedHead(it.Content)
		rows = append(rows, fmt.Sprintf("item%d{%v drifted=%v changedFolded=%v fileFolded=%v}", i, it.State, snap.Drifted(it.Content), cf[it.Content], folded))
	}
	head, _ := w.coverageCounts()
	got, truth = snap.ReviewedDrifted(), len(tlLapsedTruth(w))
	t.Logf("%s: ReviewedDrifted=%d, true lapsed=%d, head %q; %s", at, got, truth, head, strings.Join(rows, " "))
	return got, truth
}

// tlEdit types text at the first match of at in the open file (the left
// pane), then gives the keys back to the review.
func tlEdit(t *testing.T, r *foldRig, at, text string) {
	t.Helper()
	w, s := r.w, r.s
	w.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo(at); err != nil {
		t.Fatal(err)
	}
	s.driver().Type(text)
	w.setFocus(s.h, paneRight)
	r.frames()
}

// TestTextLapsedFact1DoubleCount: does ReviewedDrifted (the head's
// "N lapsed", sectionNow) count an item once when both the drift set and
// the folded/opened whole-file check name it? Each case ticks the three
// items of one file (two or more ticked items in one file), then folds and
// edits in an order. The assertion is the good behaviour: ReviewedDrifted
// equals the number of distinct lapsed items. A case that fails shows a
// double (or missed) count today.
func TestTextLapsedFact1DoubleCount(t *testing.T) {
	setup := func(t *testing.T) (*foldRig, string) {
		r := threeItems(t, -1)
		r.mark(0, 1, 2)
		for i := range 3 {
			if r.w.ReviewComposite().Doc.Items[i].State != reviewdoc.Reviewed {
				t.Fatalf("premise: item %d not ticked (%q)", i, r.w.Message())
			}
		}
		return r, r.w.rv.shown.Items[0].Header.Title
	}
	check := func(t *testing.T, w *Workspace, at string) {
		t.Helper()
		got, truth := tlReport(t, w, at)
		if truth == 0 {
			t.Fatalf("%s: premise: no lapsed item at all", at)
		}
		if got != truth {
			t.Errorf("%s: ReviewedDrifted counts %d, the pane shows %d items lapsed", at, got, truth)
		}
	}
	t.Run("FoldedThenEdited", func(t *testing.T) {
		r, title := setup(t)
		ffFold(t, r.w, r.s, title, true)
		tlEdit(t, r, "// Point is", "/*x*/ ")
		check(t, r.w, "folded, then edited")
	})
	t.Run("FoldedThenEditedTwoPlaces", func(t *testing.T) {
		r, title := setup(t)
		ffFold(t, r.w, r.s, title, true)
		tlEdit(t, r, "// Point is", "/*x*/ ")
		tlEdit(t, r, "func Dist", "/*y*/ ")
		check(t, r.w, "folded, then edited in two items")
	})
	t.Run("EditedThenFolded", func(t *testing.T) {
		r, title := setup(t)
		tlEdit(t, r, "// Point is", "/*x*/ ")
		check(t, r.w, "edited (before the fold)")
		ffFold(t, r.w, r.s, title, true)
		check(t, r.w, "edited, then folded")
	})
	t.Run("OpenedFromFold", func(t *testing.T) {
		r, title := setup(t)
		ffFold(t, r.w, r.s, title, true)
		tlEdit(t, r, "// Point is", "/*x*/ ")
		ffFold(t, r.w, r.s, title, false)
		check(t, r.w, "folded, edited, opened")
		tlEdit(t, r, "// Point is", "/*z*/ ")
		check(t, r.w, "folded, edited, opened, edited in the excerpt again")
	})
	t.Run("EditedFoldedOpened", func(t *testing.T) {
		r, title := setup(t)
		tlEdit(t, r, "// Point is", "/*x*/ ")
		ffFold(t, r.w, r.s, title, true)
		ffFold(t, r.w, r.s, title, false)
		check(t, r.w, "edited, folded, opened")
	})
	t.Run("HiddenSectionEdited", func(t *testing.T) {
		r, _ := setup(t)
		sec := r.w.rv.shown.Items[0].Section()
		r.w.hideSection(sec, true)
		r.s.until("the section hidden", func() bool { return !r.w.codeBuilding() && r.w.rv.code.doc == r.w.rv.shown })
		r.frames()
		tlEdit(t, r, "// Point is", "/*x*/ ")
		check(t, r.w, "hidden section, edited")
	})
	t.Run("FoldedHiddenSectionEdited", func(t *testing.T) {
		r, title := setup(t)
		sec := r.w.rv.shown.Items[0].Section()
		ffFold(t, r.w, r.s, title, true)
		r.w.hideSection(sec, true)
		r.s.until("the section hidden", func() bool { return !r.w.codeBuilding() && r.w.rv.code.doc == r.w.rv.shown })
		r.frames()
		tlEdit(t, r, "// Point is", "/*x*/ ")
		check(t, r.w, "folded, hidden section, edited")
	})
}

// TestTextLapsedFact1UnfoldMidBuild: the Generated section's 100 items
// ticked, gen/g.go edited (unsaved), folded, then opened (a sliced build of
// several frames, during which the snapshot still has the file folded):
// ReviewedDrifted against the distinct lapsed items at every frame of the
// build. Asserts the good behaviour (equal).
func TestTextLapsedFact1UnfoldMidBuild(t *testing.T) {
	l, s := fcSurface(t, 100)
	defer l.Close()
	fcTabsCaughtUp(t, l, s, 100)
	w := l.W
	ff3PressSectionBox(t, w, s, reviewdoc.SectionGenerated)
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab active", func() bool { return w.cur != nil && w.cur.path == "gen/g.go" })
	if err := s.driver().GoTo("package gen"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*unsaved*/ ")
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}
	check := func(at string) {
		t.Helper()
		got, truth := tlReportCounts(w)
		head, _ := w.coverageCounts()
		t.Logf("%s: ReviewedDrifted=%d, true lapsed=%d, head %q, building %v", at, got, truth, head, w.codeBuilding())
		if got != truth {
			t.Errorf("%s: ReviewedDrifted counts %d, the pane shows %d items lapsed", at, got, truth)
		}
	}
	check("edited, open")
	ffFold(t, w, s, "gen/g.go", true)
	check("edited, folded")
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), reviewcomp.ActFoldFile)
	if !w.codeBuilding() {
		t.Fatal("premise: opening gen/g.go did not start a sliced build")
	}
	for i := 0; w.codeBuilding() && i < 200; i++ {
		check(fmt.Sprintf("opening, build frame %d", i))
		s.frame()
	}
	check("opened, built")
}

// tlReportCounts is tlReport's two numbers alone.
func tlReportCounts(w *Workspace) (got, truth int) {
	return w.ReviewComposite().ReviewedDrifted(), len(tlLapsedTruth(w))
}

// ---------------------------------------------------------------- fact 2

// tlStates is the item's state in the document shown (w.rv.shown, what the
// text prints) and in the painted composite (src.Current().Doc, what the
// pane's lapsed count reads), and whether a build is under way.
func tlStates(w *Workspace, c reviewdoc.ContentID) string {
	sh, pa := "none", "none"
	if it, ok := w.rv.shown.Item(c); ok {
		sh = it.State.String()
	}
	cur := w.rv.code.src.Current()
	if cur.Doc != nil {
		if it, ok := cur.Doc.Item(c); ok {
			pa = it.State.String()
		}
	}
	same := cur.Doc == w.rv.shown
	return fmt.Sprintf("shown=%s painted=%s sameDoc=%v building=%v", sh, pa, same, w.codeBuilding())
}

// tlJobStates runs a job through Control.do (the call serveReviewText makes)
// and returns what it saw; frames are run on this goroutine (the UI
// goroutine) until it answers, counting them.
func tlJobStates(t *testing.T, w *Workspace, s *surface, c reviewdoc.ContentID) (string, int) {
	t.Helper()
	ctl := NewControl(w, wire.NewHub(nil))
	var seen atomic.Pointer[string]
	done := make(chan error, 1)
	go func() {
		done <- ctl.do(context.Background(), func(port.Host) error {
			x := tlStates(w, c)
			seen.Store(&x)
			return nil
		})
	}()
	// let the job queue before the frame (the goroutine appends under w.mu)
	for end := time.Now().Add(5 * time.Second); ; {
		w.mu.Lock()
		n := len(w.jobs)
		w.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the job never queued")
		}
		time.Sleep(time.Millisecond)
	}
	frames := 0
	for {
		s.frame()
		frames++
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return *seen.Load(), frames
		default:
		}
		if frames > 100 {
			t.Fatal("the job did not run in 100 frames")
		}
	}
}

// TestTextLapsedFact2TickAndPaintedSnapshot: after each kind of tick, the
// item's state in rv.shown and in the painted composite, read straight
// after the tick's call (no frame between), by a Control.do job queued
// straight after the tick (it runs in the next frame, at runJobs, after
// poll and before refreshCode/stepCode and paint), and after one more
// frame. "A frame" is one Workspace.Frame call (surface.frame). It asserts
// what the code does today: with the default codeStep each tick's patch
// commits inside the tick's own call; with codeStep = 1 (a patch over its
// budget: a build of several frames) the two are apart until the build
// ends, and the job sees them apart.
func TestTextLapsedFact2TickAndPaintedSnapshot(t *testing.T) {
	type tick struct {
		name string
		do   func(r *foldRig)
	}
	ticks := []tick{
		{"BoxPress", func(r *foldRig) { r.w.codeAction(r.s.h, r.head(1), reviewcomp.ActMark) }},
		{"MarkCommand", func(r *foldRig) { r.w.Run(r.s.h, CmdMarkReviewed) }}, // the caret in item 1 first (below)
		{"FileTick", func(r *foldRig) {
			r.w.codeAction(r.s.h, fileHeadID(r.t, r.w, r.w.rv.shown.Items[1].Header.Title), reviewcomp.ActMarkFile)
		}},
		{"SectionTick", func(r *foldRig) {
			sec := r.w.rv.shown.Items[1].Section()
			id, _ := hsSectionRow(r.t, r.w, sec)
			r.w.codeAction(r.s.h, id, reviewcomp.ActMarkLane+strconv.Itoa(int(sec)))
		}},
	}
	for _, step := range []int{0, 1} {
		for _, k := range ticks {
			name := k.name
			if step != 0 {
				name += "_codeStep1"
			}
			t.Run(name, func(t *testing.T) {
				r := threeItems(t, -1)
				if step != 0 {
					was := codeStep
					codeStep = step
					t.Cleanup(func() { codeStep = was })
				}
				if k.name == "MarkCommand" {
					r.caret(1, false)
				}
				c := r.content(1)
				before := tlStates(r.w, c)
				k.do(r)
				inCall := tlStates(r.w, c)
				job, frames := tlJobStates(t, r.w, r.s, c)
				r.s.frame()
				after1 := tlStates(r.w, c)
				r.s.until("rest", func() bool { return !r.w.codeBuilding() && !r.w.Busy() })
				rest := tlStates(r.w, c)
				t.Logf("before: %s", before)
				t.Logf("in the tick's call, no frame: %s", inCall)
				t.Logf("in a c.do job queued after the tick (ran in frame %d after it): %s", frames, job)
				t.Logf("after one more frame: %s", after1)
				t.Logf("at rest: %s", rest)
				if !strings.HasPrefix(rest, "shown=reviewed painted=reviewed sameDoc=true") {
					t.Fatalf("premise: the tick did not take: %s (%q)", rest, r.w.Message())
				}
				apart := func(x string) bool { return !strings.Contains(x, "sameDoc=true") }
				if step == 0 && (apart(inCall) || apart(job)) {
					t.Errorf("default codeStep: the shown and painted documents are apart after the tick (in call %v, job %v)", apart(inCall), apart(job))
				}
				if step != 0 && (!apart(inCall) || !apart(job)) {
					t.Errorf("codeStep 1: the documents are not apart after the tick (in call %v, job %v)", apart(inCall), apart(job))
				}
			})
		}
	}
}

// TestTextLapsedFact2TickDuringAnotherBuild: at the default codeStep, a
// box press on a/a.go's item while another build is under way (gen/g.go's
// 100 items opened from a fold: a sliced build, as
// TestZZFF3UnfoldFallbackShowsSectionTickedFalsely makes). Asserts today's
// behaviour: the shown and painted documents are apart until that build
// ends, in the tick's call and in a Control.do job after it.
func TestTextLapsedFact2TickDuringAnotherBuild(t *testing.T) {
	l, s := fcSurface(t, 100)
	defer l.Close()
	fcTabsCaughtUp(t, l, s, 100)
	w := l.W
	ffFold(t, w, s, "gen/g.go", true)
	var c reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "a/a.go" {
			c = it.Content
			break
		}
	}
	hd, ok := w.ReviewComposite().Head(c)
	if !ok {
		t.Fatal("premise: a/a.go's item has no head")
	}
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), reviewcomp.ActFoldFile)
	if !w.codeBuilding() {
		t.Fatal("premise: opening gen/g.go did not start a sliced build")
	}
	before := tlStates(w, c)
	w.codeAction(s.h, hd, reviewcomp.ActMark)
	inCall := tlStates(w, c)
	job, frames := tlJobStates(t, w, s, c)
	s.until("rest", func() bool { return !w.codeBuilding() && !w.Busy() })
	rest := tlStates(w, c)
	t.Logf("before (a build under way): %s", before)
	t.Logf("in the tick's call, no frame: %s", inCall)
	t.Logf("in a c.do job queued after the tick (ran in frame %d after it): %s", frames, job)
	t.Logf("at rest: %s", rest)
	if !strings.HasPrefix(rest, "shown=reviewed painted=reviewed sameDoc=true") {
		t.Fatalf("premise: the tick did not take: %s (%q)", rest, w.Message())
	}
	if !strings.Contains(inCall, "shown=reviewed painted=unreviewed") || !strings.Contains(job, "shown=reviewed painted=unreviewed") {
		t.Errorf("today: a tick during another build is apart in its call and the next job; got in call %q, job %q", inCall, job)
	}
}

// ---------------------------------------------------------------- fact 3

// tlServePath asks for the review text as kgz does and says which path
// served it: "one-shot" when a load ran for it (reviewTextOnce loads the
// review itself; the pane's path never loads), else "pane". frames: run
// frames on this goroutine while it waits (frames live), or none.
func tlServePath(t *testing.T, w *Workspace, s *surface, frames bool) (path, text string, err error) {
	t.Helper()
	var reads atomic.Int32
	was := testHookTreeRead
	testHookTreeRead = func() { reads.Add(1) }
	defer func() { testHookTreeRead = was }()
	ctl := NewControl(w, wire.NewHub(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type res struct {
		v   wire.ViewInfo
		err error
	}
	done := make(chan res, 1)
	go func() {
		v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		done <- res{v, err}
	}()
	var got res
	if frames {
		for end := time.Now().Add(30 * time.Second); ; {
			s.frame()
			select {
			case got = <-done:
			default:
				if time.Now().After(end) {
					t.Fatal("no answer in 30 s")
				}
				time.Sleep(time.Millisecond)
				continue
			}
			break
		}
	} else {
		got = <-done
	}
	path = "pane"
	if reads.Load() > 0 {
		path = "one-shot"
	}
	return path, got.v.Text, got.err
}

// tlDoNoFrames runs a Control.do job with no frame at all and a short
// deadline: does the job run?
func tlDoNoFrames(w *Workspace) (ran bool, err error) {
	ctl := NewControl(w, wire.NewHub(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err = ctl.do(ctx, func(port.Host) error { ran = true; return nil })
	return ran, err
}

// TestTextLapsedFact3DoWithFramesNotLive: which path serveReviewText takes
// with the pane shown and frames live, the pane shown and frames not live
// (SetFrameLive(false)), and the pane hidden behind the file with tabs open;
// and whether Control.do runs a job with no frame. Asserts today's
// behaviour.
func TestTextLapsedFact3DoWithFramesNotLive(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	r.mark(0)

	path, text, err := tlServePath(t, w, s, true)
	t.Logf("pane shown, frames live: path %s, err %v, canFrame %v, reviewShown %v", path, err, w.canFrame(), w.reviewShown())
	if err != nil || path != "pane" {
		t.Errorf("pane shown, frames live: path %s, err %v; want the pane's path", path, err)
	}
	firstLine := func(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }
	t.Logf("  first line: %q", firstLine(text))

	w.SetFrameLive(false)
	ran, derr := tlDoNoFrames(w)
	t.Logf("frames not live: Control.do with no frame: ran %v, err %v", ran, derr)
	if ran || derr == nil {
		t.Errorf("frames not live, no frame: Control.do ran %v, err %v; want not run, the deadline's error", ran, derr)
	}
	path, text, err = tlServePath(t, w, s, false)
	t.Logf("pane shown, frames not live (no frame run): path %s, err %v, canFrame %v, reviewShown %v", path, err, w.canFrame(), w.reviewShown())
	t.Logf("  first line: %q", firstLine(text))
	if err != nil || path != "one-shot" {
		t.Errorf("pane shown, frames not live: path %s, err %v; want the one-shot", path, err)
	}
	w.SetFrameLive(true)

	w.cfg.Layout = LayoutFile
	w.Run(s.h, CmdFilePane)
	s.frame()
	if w.reviewTab() == nil || w.reviewShown() || !w.HasFile() {
		t.Fatalf("premise: the review tab open but hidden, a file open (tab %v, shown %v, file %v)", w.reviewTab() != nil, w.reviewShown(), w.HasFile())
	}
	path, text, err = tlServePath(t, w, s, true)
	t.Logf("pane hidden, tabs open, frames live: path %s, err %v, canFrame %v, reviewShown %v", path, err, w.canFrame(), w.reviewShown())
	t.Logf("  first line: %q", firstLine(text))
	if err != nil || path != "one-shot" {
		t.Errorf("pane hidden: path %s, err %v; want the one-shot", path, err)
	}
}

// TestTextLapsedFact2UntickDuringBuildHead: the head mixes two documents
// while they are apart. Item 1 ticked, then edited (lapsed in the pane:
// "0 reviewed · 3 open · 1 lapsed"), then unticked with codeStep = 1 (its
// patch over budget: a build of several frames). progressNow takes
// rv.shown's Progress (the untick in it) and subtracts the painted
// snapshot's ReviewedDrifted (the tick still in it). Asserts the good
// behaviour: no count below zero and the items counted once; it fails
// today if the head goes wrong in that window.
func TestTextLapsedFact2UntickDuringBuildHead(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(1)
	tlEdit(t, r, "// Point is", "/*x*/ ")
	head, _ := r.w.coverageCounts()
	t.Logf("ticked, edited: %s; head %q", tlStates(r.w, r.content(1)), head)
	if r.w.ReviewComposite().ReviewedDrifted() != 1 {
		t.Fatalf("premise: item 1 not lapsed (%q)", head)
	}
	was := codeStep
	codeStep = 1
	t.Cleanup(func() { codeStep = was })
	r.w.codeAction(r.s.h, r.head(1), reviewcomp.ActMark)
	head, _ = r.w.coverageCounts()
	p := r.w.progressNow()
	t.Logf("unticked, in the call: %s; head %q", tlStates(r.w, r.content(1)), head)
	bad := p.Reviewed < 0 || p.Reviewed+p.Unreviewed+p.LapsedItems != 3
	r.s.until("rest", func() bool { return !r.w.codeBuilding() && !r.w.Busy() })
	head2, _ := r.w.coverageCounts()
	t.Logf("at rest: %s; head %q", tlStates(r.w, r.content(1)), head2)
	if bad {
		t.Errorf("while the build runs the head says %q: reviewed %d, open %d, lapsed items %d of 3 items", head, p.Reviewed, p.Unreviewed, p.LapsedItems)
	}
}

// TestTextLapsedFact2UntickDuringAnotherBuildHead is the same at the
// default codeStep: a/a.go's items ticked, one edited (lapsed), then that
// one unticked while gen/g.go's 100 items open from a fold (a sliced
// build). Asserts the good behaviour (the head during the build is the
// head at rest); fails today if the head goes wrong.
func TestTextLapsedFact2UntickDuringAnotherBuildHead(t *testing.T) {
	l, s := fcSurface(t, 100)
	defer l.Close()
	fcTabsCaughtUp(t, l, s, 100)
	w := l.W
	w.codeAction(s.h, fileHeadID(t, w, "a/a.go"), reviewcomp.ActMarkFile)
	for range 3 {
		s.frame()
	}
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "a/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("a/a.go tab active", func() bool { return w.cur != nil && w.cur.path == "a/a.go" })
	if err := s.driver().GoTo("return 222"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*x*/ ")
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}
	var c reviewdoc.ContentID
	found := false
	snap := w.ReviewComposite()
	for _, it := range snap.Doc.Items {
		if it.State == reviewdoc.Reviewed && snap.Drifted(it.Content) {
			c, found = it.Content, true
		}
	}
	head, _ := w.coverageCounts()
	if !found {
		t.Fatalf("premise: no ticked, drifted item in a/a.go (%q, %q)", head, w.Message())
	}
	t.Logf("a/a.go ticked, one edited: head %q", head)
	ffFold(t, w, s, "gen/g.go", true)
	hd, ok := w.ReviewComposite().Head(c)
	if !ok {
		t.Fatal("premise: the edited item has no head")
	}
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), reviewcomp.ActFoldFile)
	if !w.codeBuilding() {
		t.Fatal("premise: opening gen/g.go did not start a sliced build")
	}
	w.codeAction(s.h, hd, reviewcomp.ActMark)
	head, _ = w.coverageCounts()
	p := w.progressNow()
	total := len(w.rv.shown.Items) - p.Unmarkable
	t.Logf("unticked during the build: %s; head %q", tlStates(w, c), head)
	s.until("rest", func() bool { return !w.codeBuilding() && !w.Busy() })
	head2, _ := w.coverageCounts()
	q := w.progressNow()
	t.Logf("at rest: %s; head %q", tlStates(w, c), head2)
	// nothing changed between the two but the build's end: the head of
	// rest is the true one for both moments
	if p.Reviewed != q.Reviewed || p.Reviewed+p.Unreviewed+p.LapsedItems != total {
		t.Errorf("while the build runs the head says %q, at rest %q (nothing changed but the build's end)", head, head2)
	}
}
