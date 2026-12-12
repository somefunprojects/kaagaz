package ui

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (Attack 4 — agent edits on disk to a folded file):
// When an open, clean tab's file is folded and an agent writes to it on disk,
// poll() runs MergeDisk(view.Agent), updating t.doc.Buf while keeping
// t.doc.Modified() == false. Until the async reload lands (or if reload fails):
//  1. AllTickedShowsSectionTickedFalsely: reviewedFoldedUnsaved relies solely on
//     t.doc.Modified() (false), so ReviewedDrifted() is 0 and sectionBoxOf
//     falsely shows MarkDone (whereas unfolded, driftSet sees the change and
//     shows MarkOpen).
//  2. UntickedFoldedFileAllowsStaleSectionTick: tickPlan sees Drifted == false
//     and unsavedFolded == false, so pressing the section box ticks the stale
//     bytes of the folded file instead of skipping it.
func TestZZFF3AgentDiskEditOnFoldedFileBeforeReload(t *testing.T) {
	t.Run("AllTickedShowsSectionTickedFalsely", func(t *testing.T) {
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W
		sec := reviewdoc.SectionCode

		// Open b/b.go in a clean tab (e.g. reader previously viewed it).
		if err := w.Open(s.h, "b/b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b/b.go tab open and settled", func() bool {
			tb := w.tabs["b/b.go"]
			if tb == nil || tb.doc == nil {
				return false
			}
			_, _, _, _, sure := tb.doc.StampSure() // the open's read has ended (ruling C: an unsure tab counts changed)
			return sure
		})

		// Tick all items of SectionCode, then fold b/b.go.
		ff3PressSectionBox(t, w, s, sec)
		// premise: the tick lands (under load it can take frames past the build)
		s.until("premise: SectionCode box ticked", func() bool { return !w.Busy() && sectionBoxOf(t, w, sec) == view.MarkDone })
		ffFold(t, w, s, "b/b.go", true)

		// Hold reload so we can observe the state after MergeDisk before reload lands.
		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		var calls atomic.Int32
		was := testHookTreeRead
		testHookTreeRead = func() {
			if calls.Add(1) == 1 {
				entered <- struct{}{}
				<-release
			}
		}
		defer func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		}()

		// Agent edits b/b.go on disk.
		fcWrite(t, w.cfg.Root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 999 // agent\n}\n")
		w.CheckDisk("b/b.go")
		s.until("MergeDisk updated b/b.go buffer", func() bool {
			tb := w.tabs["b/b.go"]
			return tb != nil && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "// agent")
		})
		s.until("reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		for range 3 {
			s.frame()
		}

		if w.ReviewComposite().ReviewedDrifted() == 0 {
			t.Fatalf("after agent disk edit on folded b/b.go: ReviewedDrifted() is 0 while b/b.go's buffer holds unreviewed agent bytes")
		}
		if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
			t.Fatalf("after agent disk edit on folded b/b.go: section box falsely showed %v (want MarkOpen)", b)
		}
	})

	t.Run("UntickedFoldedFileAllowsStaleSectionTick", func(t *testing.T) {
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W
		sec := reviewdoc.SectionCode

		if err := w.Open(s.h, "b/b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b/b.go tab open and settled", func() bool {
			tb := w.tabs["b/b.go"]
			if tb == nil || tb.doc == nil {
				return false
			}
			_, _, _, _, sure := tb.doc.StampSure() // the open's read has ended (ruling C: an unsure tab counts changed)
			return sure
		})
		ffFold(t, w, s, "b/b.go", true)

		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		var calls atomic.Int32
		was := testHookTreeRead
		testHookTreeRead = func() {
			if calls.Add(1) == 1 {
				entered <- struct{}{}
				<-release
			}
		}
		defer func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		}()

		// Agent edits b/b.go on disk; MergeDisk brings it into t.doc.Buf (Modified() stays false).
		fcWrite(t, w.cfg.Root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 999 // agent\n}\n")
		w.CheckDisk("b/b.go")
		s.until("MergeDisk updated b/b.go buffer", func() bool {
			tb := w.tabs["b/b.go"]
			return tb != nil && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "// agent")
		})
		s.until("reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		for range 3 {
			s.frame()
		}

		// Press SectionCode's box before reload lands: must not tick b/b.go's stale item.
		ff3PressSectionBox(t, w, s, sec)
		for _, it := range w.rv.shown.Items {
			if it.Header.Title == "b/b.go" && it.State == reviewdoc.Reviewed {
				t.Fatalf("section tick marked stale b/b.go item after agent disk edit (%q)", w.Message())
			}
		}
	})
}
