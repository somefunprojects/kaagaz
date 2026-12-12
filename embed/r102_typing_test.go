package embed

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// TestR102TypingDuringA2000FileBuild: while the review of 2000 changed
// files is laid out (R102: a slice a frame), the person types into the
// open file, scrolls and opens another file, and the pane says how far the
// build is. No call the host's UI thread waits for (Frame, Event, Open)
// goes over the budget (zz_freeze_rig_test.go's rig and budget).
func TestR102TypingDuringA2000FileBuild(t *testing.T) {
	root, head := freezeRepo(t, 2000, 4)
	// side by side: the review builds on screen while the person types in
	// the file (LayoutFile shows one at a time, and a review not shown does
	// no work: hidden-review gate, 2026-11-26)
	fr := newFreezeRig(t, Options{Root: root, Base: head, Layout: LayoutSplit})
	m := fr.rec.mark()
	fr.openFile(t, "a.go")
	fr.sf.key(port.KeyUp, port.ModCmd) // the file's top: what is typed stays Go
	progress := func() (done, total int, building bool, cov string) {
		fr.sf.on(func(port.Client, port.Host) {
			if ws := fr.ed.cl.ws.Load(); ws != nil {
				done, total, building = ws.ReviewProgress()
				cov, _ = ws.Coverage()
			}
		})
		return
	}
	typed, opened, builds, reloads := 0, false, 0, 0
	var shown []string
	wasBuilding := false
	// each cmd-R lays the 2000 files out again: a build to type through
	for end := time.Now().Add(120 * time.Second); time.Now().Before(end) && (typed < 5 || !opened); {
		done, total, building, cov := progress()
		switch {
		case building && total > 0:
			shown = append(shown, cov)
			fr.typeOK("x")
			typed++
			fr.scroll(1, 60)
			if !opened && done > 0 {
				fr.openFile(t, fmt.Sprintf("pkg%03d/sub00/f%05d.go", 7, 7))
				opened = true
				fr.sf.key(port.KeyUp, port.ModCmd)
			}
		case !building && fr.idle():
			fr.host("Run(reload)", func() { _ = fr.ed.Run(CmdReviewReload) })
			reloads++
		default:
			fr.scroll(1, 10)
		}
		if wasBuilding && !building {
			builds++
		}
		wasBuilding = building
	}
	t.Logf("typed %d times and opened a file during %d build(s) of the review (%d reloads); it said %d progress lines, first %q, last %q",
		typed, builds, reloads, len(shown), first(shown), last(shown))
	if typed < 5 || !opened {
		t.Fatalf("the test did not type (%d times) and open (%v) during the builds", typed, opened)
	}
	fr.requireUnder(t, "typing, scrolling and an Open during a 2000-file build", m)
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func last(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}
