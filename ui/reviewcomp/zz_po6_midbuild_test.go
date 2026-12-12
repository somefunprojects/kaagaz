package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZPO6MidBuildPaintSecondRunHeadStaysEmpty: a sliced reload build B
// passes Run 0 of a past-cap copy file (its head made "" — nothing painted
// yet). The reader then paints every item of the file on the shown snapshot
// and a frame settles it (SettleTints sets t.saidBadge = the badge). B then
// reaches Run 1: its bindCopy reuses the now painted excerpt and puts t in
// b.tints, and Run 1's head badgeOf sets t.saidBadge = t.badge() again. At
// commit b.tints already holds t, so commit()'s reset (saidBadge = "") does
// not fire. Run 0's head, made before the paint, says "" while saidBadge ==
// badge: SettleTints never names the file again and Run 0 stays without its
// badge until the next reload, though every item of the file is painted and
// its other head says the badge.
//
// Without the reload in between (paint, settle), both heads say the badge
// (TestZZPO5TwoRunsPatchLeavesOtherHeadStale's settled state).
//
// Promise: a painted copy's badge is late, never stale: once painted and
// settled, every head of the file says its tint's badge.
func TestZZPO6MidBuildPaintSecondRunHeadStaysEmpty(t *testing.T) {
	// Code section order (as TestZZPO5TwoRunsPatchLeavesOtherHeadStale):
	//   a_cap.go (Decisions, the live slot), b_file.go One() (Decisions,
	//   Run 0, past cap), m_mid.go (Decisions), b_file.go two() (Routine,
	//   Run 1), then pads so the stepped build has room to pause.
	old1 := map[string]string{
		"a_cap.go":  po4CapOld,
		"b_file.go": "package b\r\n\nfunc One() int {\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n",
		"m_mid.go":  "package m\n\nfunc M() int {\n\treturn 1\n}\n",
	}
	new1 := map[string]string{
		"a_cap.go":  po4CapNew,
		"b_file.go": "package b\n\nfunc One() int {\n\treturn 2 //nolint\n}\n\nfunc two() int {\n\treturn 2\n}\n",
		"m_mid.go":  "package m\n\nfunc M() int {\n\treturn 2 //nolint\n}\n",
	}
	for i := range 20 {
		p := fmt.Sprintf("z_pad_%02d.txt", i)
		old1[p] = "old\n"
		new1[p] = "new\n"
	}
	new2 := map[string]string{}
	for k, v := range new1 {
		new2[k] = v
	}
	new2["z_pad_19.txt"] = "newer\n" // b_file.go unchanged: its copies are reused

	doc1 := buildReviewDocWithDeletes(t, old1, new1)
	doc2 := buildReviewDocWithDeletes(t, old1, new2)

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	past := tintOpts(tintTheme())
	past.MaxFiles = 1
	src.Update(doc1, past)
	if heads := po4HeadBadges(src.Current(), "b_file.go"); len(heads) < 2 {
		t.Fatalf("premise: want >= 2 runs (file heads) of b_file.go, got %q", heads)
	}

	// Control: on a source with no build in flight, painting and settling
	// gives every head the badge.
	{
		ctl := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
		t.Cleanup(ctl.Close)
		ctl.Update(doc2, past)
		po5PaintCopy(t, ctl.Current(), "b_file.go")
		settle(t, ctl, doc2, past)
		for i, h := range po4HeadBadges(ctl.Current(), "b_file.go") {
			if h != "line endings changed" {
				t.Fatalf("premise: control run %d head = %q, want %q", i, h, "line endings changed")
			}
		}
	}

	// A sliced reload: step until Run 0 of b_file.go is built and the build
	// has moved on to m_mid.go, before Run 1.
	src.Begin(doc2, past)
	seenB, paused := false, false
	for !src.Step(1, 0) {
		if src.bd == nil {
			break
		}
		lt := src.bd.b.lastTitle
		if strings.Contains(lt, "b_file.go") {
			seenB = true
		} else if seenB && strings.Contains(lt, "m_mid.go") {
			paused = true
			break
		}
	}
	if !paused || !src.Building() {
		t.Fatalf("premise: the build did not pause between b_file.go's runs (seen b_file.go: %v)", seenB)
	}

	// The reader paints b_file.go on the shown snapshot; a frame settles.
	po5PaintCopy(t, src.Current(), "b_file.go")
	settle(t, src, doc1, past)
	for i, h := range po4HeadBadges(src.Current(), "b_file.go") {
		if h != "line endings changed" {
			t.Fatalf("premise: shown snapshot run %d head after paint+settle = %q, want %q", i, h, "line endings changed")
		}
	}

	// The build finishes; frames settle.
	for !src.Step(0, 0) {
	}
	if src.Building() {
		t.Fatal("premise: build did not finish")
	}
	settle(t, src, doc2, past)
	heads := po4HeadBadges(src.Current(), "b_file.go")
	if len(heads) < 2 {
		t.Fatalf("premise: want >= 2 heads after the reload, got %q", heads)
	}
	for i, h := range heads {
		if h != "line endings changed" {
			t.Errorf("after mid-build paint, commit and settle: run %d head = %q, want %q (all heads %q)", i, h, "line endings changed", heads)
		}
	}
}

// TestZZPO6MidBuildPaintSecondItemHeadStaysEmpty: the same as
// TestZZPO6MidBuildPaintSecondRunHeadStaysEmpty with one run: a past-cap
// file of two items under one head. A sliced reload passes the head and
// item 1 (unpainted: head ""), the reader paints the file and a frame
// settles, then the build reaches item 2, whose reused painted copy puts
// the tint in b.tints, so commit() does not reset saidBadge. The one head
// of the file says "" for good, its every item painted.
//
// Promise: a painted copy's badge is late, never stale.
func TestZZPO6MidBuildPaintSecondItemHeadStaysEmpty(t *testing.T) {
	old1 := map[string]string{
		"a_cap.go":  po4CapOld,
		"b_file.go": "package b\r\n\nfunc one() int {\n\treturn 1\n}\n\n// pad\n// pad\n// pad\n// pad\n// pad\n// pad\n// pad\n// pad\n\nfunc two() int {\n\treturn 1\n}\n",
	}
	new1 := map[string]string{
		"a_cap.go":  po4CapNew,
		"b_file.go": "package b\n\nfunc one() int {\n\treturn 2\n}\n\n// pad\n// pad\n// pad\n// pad\n// pad\n// pad\n// pad\n// pad\n\nfunc two() int {\n\treturn 2\n}\n",
	}
	for i := range 20 {
		p := fmt.Sprintf("z_pad_%02d.txt", i)
		old1[p] = "old\n"
		new1[p] = "new\n"
	}
	new2 := map[string]string{}
	for k, v := range new1 {
		new2[k] = v
	}
	new2["z_pad_19.txt"] = "newer\n"
	doc1 := buildReviewDocWithDeletes(t, old1, new1)
	doc2 := buildReviewDocWithDeletes(t, old1, new2)

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	past := tintOpts(tintTheme())
	past.MaxFiles = 1
	src.Update(doc1, past)
	if heads := po4HeadBadges(src.Current(), "b_file.go"); len(heads) != 1 {
		t.Fatalf("premise: want 1 head of b_file.go, got %q", heads)
	}
	var keys []string
	for _, it := range findFileTextItems(src.Current(), "b_file.go") {
		if lv := src.Current().liveOf(it.ID); lv != nil && it.Text.Doc == nil && it.Text.EnsureDoc != nil {
			keys = append(keys, lv.key)
		}
	}
	if len(keys) < 2 {
		t.Fatalf("premise: want >= 2 unpainted copy items of b_file.go, got %q", keys)
	}

	// step until the build has reused item 1's copy but not item 2's
	src.Begin(doc2, past)
	paused := false
	for !src.Step(1, 0) {
		if src.bd == nil {
			break
		}
		if u := src.bd.b.used; u[keys[0]] && !u[keys[len(keys)-1]] {
			paused = true
			break
		}
	}
	if !paused || !src.Building() {
		t.Fatal("premise: the build did not pause between b_file.go's items")
	}

	po5PaintCopy(t, src.Current(), "b_file.go")
	settle(t, src, doc1, past)
	if got := po4HeadBadges(src.Current(), "b_file.go"); got[0] != "line endings changed" {
		t.Fatalf("premise: shown head after paint+settle = %q", got)
	}
	for !src.Step(0, 0) {
	}
	settle(t, src, doc2, past)
	if got := po4HeadBadges(src.Current(), "b_file.go"); len(got) != 1 || got[0] != "line endings changed" {
		t.Errorf("after mid-build paint, commit and settle: head = %q, want [%q] (every item painted)", got, "line endings changed")
	}
}
