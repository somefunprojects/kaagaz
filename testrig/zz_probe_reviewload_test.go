package testrig

// Probe probe-reviewload (2026-11-21): a file of the reviewed tree that is
// not open changes on disk after the review pane's load has ended. What
// does the person see?
//
// Honest behaviour (R48, "nothing is hidden"): either the pane shows the
// change (its items grow) or it says plainly that the tree changed since it
// was loaded. Silent: the pane keeps the old set of items, says nothing,
// and looks complete.
//
// Deterministic by ordering only: "wait idle" (ui.Loop.Busy: no review load
// in flight or due) ends before the second write, so the write is strictly
// after a finished load. "tick 1m" and frames give any clock-driven look at
// the tree its chance. The "during the load" case has no hook to hold
// changeset.Load part-way (the read gate holds only the file store's reads
// of open files), so it is not played here.
//
// Amended by rev-reviewload under R61's addendum: the claim is of the tree
// as loaded and is looked at again only at the person's moments, so the
// write is now made while the keyboard is away from the editor (the
// agent's terminal) and followed by the person's return ("keyboard on");
// after that return the pane must show the change or say so.

import (
	"regexp"
	"strings"
	"testing"
)

func TestZZProbeReviewLoadNoticesUnopenedFileChange(t *testing.T) {
	const script = `size 120 30
loop f000.go
disk write f000.go "package f\n\nvar X0 = 2\n"
wait idle
wait items == 1
keyboard off
disk write f001.go "package f\n\nvar X1 = 2\n"
keyboard on
wait idle
tick 1m
frame 5
wait idle
frame 5

-- f000.go --
package f

var X0 = 1
-- f001.go --
package f

var X1 = 1
`
	sc, err := ParseText("probe-reviewload.txt", script)
	if err != nil {
		t.Fatal(err)
	}
	type seen struct{ items, review, message, coverage string }
	look := func(probe func(string, ...string) (string, error)) seen {
		var s seen
		s.items, _ = probe("items")
		s.review, _ = probe("review")
		s.message, _ = probe("message")
		s.coverage, _ = probe("coverage")
		return s
	}
	var before, after seen
	n := 0
	RunScenario(t, sc, Options{
		Step: func(l Line, probe func(string, ...string) (string, error)) {
			n++
			switch {
			case strings.HasPrefix(l.Raw, "wait items == 1"):
				before = look(probe)
			case n == len(sc.Lines):
				after = look(probe)
			}
		}})
	t.Logf("before the write: items %s, message %q, coverage %q", before.items, before.message, before.coverage)
	t.Logf("after the write:  items %s, message %q, coverage %q\nreview:\n%s", after.items, after.message, after.coverage, after.review)
	if after.items == "2" {
		return // the full set appears
	}
	notice := regexp.MustCompile(`(?i)reload|changed since|out of date|stale|cmd-R`)
	if after.review != before.review && notice.MatchString(after.review) ||
		after.message != before.message && notice.MatchString(after.message) ||
		after.coverage != before.coverage && notice.MatchString(after.coverage) {
		return // a visible notice that the tree moved
	}
	t.Fatalf("f001.go changed on disk after the review loaded; the pane still shows %s item(s) and says nothing new (message %q, coverage %q): a stale set shown as if complete",
		after.items, after.message, after.coverage)
}
