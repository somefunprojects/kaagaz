package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (Q4): Now that a references list on an outside lib file settles and
// holds w.tabs[libPath] (t.holds == 1), the held document has SetFixed(libReadOnly)
// (ui/workspace.go:1192), which disables CanMergeDisk (view/external.go:116).
// When the file changes on disk (V1 -> V2):
//  1. Closing and reopening its file tab while the list is open keeps the held
//     V1 document (ui/buffers.go:361-364).
//  2. Even with NO file tab open, re-running CmdReferences on the same symbol
//     replaces the results tab via fresh=true (ui/mbview.go:247-258), which
//     calls w.fill -> Acquire(libPath) BEFORE defer old.close() releases the
//     old hold, and because index/lookup/finish.go:175 leaves hit.Disk zero for
//     external hits, sameText (ui/definition.go:1002) accepts V1. Thus both the
//     reopened file tab and a brand-new CmdReferences list show stale V1 text.
func TestZZLibLoopReviewStaleTextAfterDiskChangeAndRerun(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")

	v1 := "package http\n\nfunc Get(url string) {\n\t// V1_MARKER\n\tHelper()\n}\n" +
		strings.Repeat("// filler\n", 25) +
		"func Get2() {\n\tGet(\"x\")\n}\n"
	if err := os.WriteFile(r.client, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	line1, line2 := 3, 6+25+2

	r.answer("refs", a, 6, 7,
		lookup.Loc{Path: r.client, Line: line1, Col: 6},
		lookup.Loc{Path: r.client, Line: line2, Col: 2},
	)
	r.at("Get", CmdReferences)

	mb := w.listResults()
	if mb == nil {
		t.Fatalf("premise: no refs list, msg=%q", w.Message())
	}
	if states := mb.m.States(); len(states) != 2 || states[0] != mbuf.Live || states[1] != mbuf.Live {
		t.Fatalf("premise: initial states=%v", states)
	}

	// Open the lib file in a tab, modify disk to V2, notify CheckDisk, then
	// close and reopen the file tab.
	if err := w.Open(s.h, r.client, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	v2 := strings.ReplaceAll(v1, "V1_MARKER", "V2_MARKER")
	if err := os.WriteFile(r.client, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk(r.client)
	s.settle()

	if err := w.CloseFile(s.h, r.client); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, r.client, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	reopenedText := w.tabs[r.client].doc.Buf.Snapshot().Text().String()

	// Close the file tab again (now NO file tab is open) and re-run CmdReferences.
	if err := w.CloseFile(s.h, r.client); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	r.at("Get", CmdReferences)

	mb = w.listResults()
	if mb == nil {
		t.Fatalf("no refs list after rerun, msg=%q", w.Message())
	}
	var excerptText string
	snap := mb.m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc != nil {
			excerptText = it.Text.Doc.Buf.Snapshot().Text().String()
			break
		}
	}
	if strings.Contains(reopenedText, "V1_MARKER") || strings.Contains(excerptText, "V1_MARKER") {
		t.Fatalf("stale V1 text persisted after disk change: reopenedTabHasV2=%v rerunExcerptHasV2=%v",
			strings.Contains(reopenedText, "V2_MARKER"), strings.Contains(excerptText, "V2_MARKER"))
	}
}
