package embed

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// rev2-tabs-d: promise 7, "restart shows what was there", for a layout
// the person makes in three keys: the review on the left, the files on the
// right (the review moved to the first side, then the file to the second).
// The session keeps sides[0] with no file, sides[1] = [a.go], reviewSide 0.
// PutSides leaves a file where it is when it is "the first side's last
// tab", and then putReview moves the review into the first side: one side,
// [review, a.go], not the two sides the person left.
func TestRev2TabsDSessionReviewLeftFilesRight(t *testing.T) {
	var tabsBefore, tabsAfter []ui.SideState
	before, after, on := layoutAfterRestart(t, func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdReviewPane)
		ws.Run(h, ui.CmdTabToFirst)  // [a.go, review]
		ws.Run(h, ui.CmdTabPrevious) // a.go
		ws.Run(h, ui.CmdTabToSecond) // [review] | [a.go]
		tabsBefore = ws.TabsState()
	})
	on(func(ws *ui.Workspace, _ port.Host) { tabsAfter = ws.TabsState() })
	if len(tabsBefore) != 2 || len(tabsBefore[0].Tabs) != 0 || before.ReviewSide != 0 {
		t.Fatalf("setup: %+v %+v", tabsBefore, before)
	}
	if fmt.Sprint(sidePaths(tabsAfter)) != fmt.Sprint(sidePaths(tabsBefore)) || after.ReviewSide != before.ReviewSide {
		t.Fatalf("restart moved the tabs: before %v review side %d; after %v review side %d", sidePaths(tabsBefore), before.ReviewSide, sidePaths(tabsAfter), after.ReviewSide)
	}
}

func sidePaths(ss []ui.SideState) [][]string {
	var out [][]string
	for _, s := range ss {
		var ps []string
		for _, t := range s.Tabs {
			ps = append(ps, t.Path)
		}
		out = append(out, ps)
	}
	return out
}
