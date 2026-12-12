package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Reviewer tests, round 3 (walk-removed-lines, 7fb640131). Promise: every
// stop of the agent-ordered walk either highlights exactly the lines its
// status names, or puts the caret on the anchor line and the status says
// so; it never claims lines that are not shown. The status names only the
// lines it lights.

// (Q2) A base stop on a read-only copy (base line 6 is a line with a
// hidden character, so the item is a copy): the caret is on the copy row of
// base line 6, as it should be, but the status calls that row "anchor line
// 2", its row number in the copy, while f.txt's anchor line is another (6)
// and the caret is not on it.
func TestZZWR3CopyStopAnchorLineIsCopyRow(t *testing.T) {
	base := wrLines(40, nil, func(i int) string {
		if i == 5 {
			return "hid\u200bden\n"
		}
		return ""
	})
	r := wrRig(t, base, wrLines(40, func(i int) bool { return i == 6 || i == 7 }, nil))
	if _, err := r.order("base:f.txt:6-7\n"); err != nil {
		t.Fatal(err)
	}
	msg, _ := r.step(CmdCallNext)
	anchor := r.w.rv.agentWalk.places[0].anchor
	_, ed := r.w.rv.code.list.Focused()
	if ed == nil {
		t.Fatalf("status %q: no caret in a copy", msg)
	}
	txt := ed.TextView().Text
	ln := txt.OffsetToPoint(ed.Selections().Main().Head).Line
	end := txt.Len()
	if ln+1 < txt.LineCount() {
		end = txt.LineStart(ln + 1)
	}
	row := txt.Slice(txt.LineStart(ln), end).String()
	if !strings.HasPrefix(row, "-hid") {
		t.Fatalf("premise: caret row %q is base line 6; copy:\n%s", row, txt.String())
	}
	if want := fmt.Sprintf("at anchor line %d", anchor); strings.Contains(msg, "at anchor line") && !strings.Contains(msg, want) {
		t.Fatalf("status %q: the caret is on removed base line 6, f.txt's anchor line is %d; copy:\n%s", msg, anchor, txt.String())
	}
}

// (Q3) A failed base read: the file's diff has no base, the item draws the
// review's own removed rows for base lines 30-32, yet the stop says
// "removed lines not shown" (the noBase highlight branch was cut).
func TestZZWR3FailedBaseReadSaysNotShownWhileDrawn(t *testing.T) {
	r := newGitOrderRig(t)
	if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), errors.New("git read failed"))
	defer release()
	r.w.Run(r.s.h, CmdCallNext)
	<-started
	release()
	r.s.until("wait ended after failed base read", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
	r.frames()
	msg := r.w.Message()
	drawn := map[int]bool{}
	snap := r.w.ReviewComposite()
	for i := range snap.Len() {
		x := snap.Item(i)
		it := snap.ItemOf(x.ID)
		if it == nil || it.NewPath != "notes.txt" || x.Text == nil || x.Text.Doc == nil || x.Text.Window == nil || x.Folded {
			continue
		}
		win, ok := x.Text.Window(x.Text.Doc.Buf.Snapshot())
		if !ok || win.Hide {
			continue
		}
		for _, b := range win.Blocks {
			if !b.Note && b.BaseLine >= 0 {
				for k := range b.Lines {
					drawn[b.BaseLine+1+k] = true
				}
			}
		}
	}
	if strings.Contains(msg, "not shown") && drawn[30] && drawn[31] && drawn[32] {
		t.Fatalf("status %q, but the item draws removed base lines 30-32 (own rows, no base)", msg)
	}
}
