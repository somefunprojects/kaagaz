package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func textItemDocNil(w *Workspace, c reviewdoc.ContentID) (exists bool, docNil bool, hasEnsure bool) {
	snap := w.ReviewComposite()
	for _, id := range snap.Texts(c) {
		i, ok := snap.Index(id)
		if !ok {
			continue
		}
		x := snap.Item(i)
		if x.Kind == view.TextWindow && x.Text != nil {
			return true, x.Text.Doc == nil, x.Text.EnsureDoc != nil
		}
	}
	return false, false, false
}

// End-to-end UI neighbour attacks for paint-only copies (R117 B ruling 2026-12-04):
//   - Order list counts and jumps to unpainted deleted (base: stop past cut) & past-cap copies
//   - Single, file, and section ticks on unpainted copies without forcing paint
//   - Jump to an unpainted copy item (landItem)
//   - Jump to a base comment (jumpToBase / BaseHome) on an unpainted copy
//   - CmdFind on review pane with unpainted copies refuses cleanly
func TestR117BPaintOnlyUIUnpaintedTickJumpOrderBaseAndFind(t *testing.T) {
	r := newCLLateRig(t)
	w, s := r.w, r.s

	// Pick several distinct unpainted deleted and past-cap modified items.
	snap := w.ReviewComposite()
	var unpaintedDel []*reviewdoc.Item
	var unpaintedMod []*reviewdoc.Item
	for i := range snap.Len() {
		x := snap.Item(i)
		if x.Kind != view.TextWindow || x.Text == nil || x.Text.Doc != nil || x.Text.EnsureDoc == nil {
			continue
		}
		ri := snap.ItemOf(x.ID)
		if ri == nil {
			continue
		}
		if ri.NewPath == "" && len(unpaintedDel) < 4 {
			unpaintedDel = append(unpaintedDel, ri)
		} else if ri.NewPath != "" && len(unpaintedMod) < 2 {
			unpaintedMod = append(unpaintedMod, ri)
		}
	}
	if len(unpaintedDel) < 4 || len(unpaintedMod) < 2 {
		t.Fatalf("premise: need >=4 unpainted deleted (%d) and >=2 unpainted past-cap modified (%d)", len(unpaintedDel), len(unpaintedMod))
	}

	// 1. Order list counts & jumps to unpainted deleted (base:50-55 past 10-row cut) and unpainted past-cap copy.
	or := &orderRig{foldRig: foldRig{t: t, l: r.l, w: w, s: s}, root: r.root, ctl: NewControl(w, wire.NewHub(nil))}
	orderText := fmt.Sprintf("base:%s:50-55\n%s:4-5\n", unpaintedDel[0].OldPath, unpaintedMod[0].NewPath)
	if _, err := or.order(orderText); err != nil {
		t.Fatal(err)
	}
	// Open Order list before painting either target copy and check its stop + leftover counts.
	if !w.Run(s.h, CmdReviewOrder) {
		t.Fatal("CmdReviewOrder returned false")
	}
	s.frame()
	op := w.orderPane()
	if op == nil {
		t.Fatal("Order results tab did not open")
	}
	if w.rv.agentWalk.nstops != 2 || w.rv.agentWalk.dropped != 0 || len(w.rv.agentWalk.places) < len(w.rv.shown.Items) {
		t.Fatalf("order walk counts wrong: nstops=%d dropped=%d places=%d items=%d",
			w.rv.agentWalk.nstops, w.rv.agentWalk.dropped, len(w.rv.agentWalk.places), len(w.rv.shown.Items))
	}
	if es := orderEntries(w.rv.agent, w.rv.agentWalk, w.rv.agentAt); len(es) != 4 {
		t.Fatalf("orderEntries = %d rows, want 4 (group + 2 stops + leftovers)", len(es))
	}
	if _, docNil, _ := textItemDocNil(w, unpaintedDel[0].Content); !docNil {
		t.Fatal("opening Order list prematurely materialized unpainted deleted copy")
	}
	// Step onto base:<del0>:50-55: opens cut run, highlights rows [49, 55), paints line 050.
	msg, _ := or.step(CmdCallNext)
	if !strings.Contains(msg, "1/2 base:"+unpaintedDel[0].OldPath+":50-55") {
		t.Fatalf("order step to unpainted deleted base stop: msg=%q", msg)
	}
	if w.rv.here == nil || w.rv.here.doc == nil || w.rv.here.from != 49 || w.rv.here.to != 55 {
		t.Fatalf("order base stop highlight wrong: %+v", w.rv.here)
	}
	// Step onto <mod0>:4-5: lands cleanly on unpainted past-cap modified copy.
	msg, _ = or.step(CmdCallNext)
	if !strings.Contains(msg, "2/2 "+unpaintedMod[0].NewPath+":4-5") {
		t.Fatalf("order step to unpainted past-cap copy: msg=%q", msg)
	}
	if _, docNil, _ := textItemDocNil(w, unpaintedMod[0].Content); docNil {
		t.Fatal("order step onto unpainted past-cap copy did not materialize it")
	}

	// 2. Tick unpainted past-cap copy (single tick) and unpainted deleted copy (file tick) without forcing paint.
	if _, docNil, _ := textItemDocNil(w, unpaintedMod[1].Content); !docNil {
		t.Fatal("premise: unpaintedMod[1] already painted")
	}
	w.markItem(unpaintedMod[1])
	s.frame()
	if it, ok := w.rv.shown.Item(unpaintedMod[1].Content); !ok || it.State != reviewdoc.Reviewed {
		t.Fatalf("single tick of unpainted past-cap copy failed: ok=%v state=%v msg=%q", ok, it.State, w.Message())
	}
	if _, docNil, _ := textItemDocNil(w, unpaintedMod[1].Content); !docNil {
		t.Fatal("single tick of unpainted past-cap copy unnecessarily materialized its Document")
	}

	if _, docNil, _ := textItemDocNil(w, unpaintedDel[1].Content); !docNil {
		t.Fatal("premise: unpaintedDel[1] already painted")
	}
	w.markMany([]*reviewdoc.Item{unpaintedDel[1]}, unpaintedDel[1].Header.Title)
	s.frame()
	if it, ok := w.rv.shown.Item(unpaintedDel[1].Content); !ok || it.State != reviewdoc.Reviewed {
		t.Fatalf("file tick of unpainted deleted copy failed: ok=%v state=%v msg=%q", ok, it.State, w.Message())
	}
	if _, docNil, _ := textItemDocNil(w, unpaintedDel[1].Content); !docNil {
		t.Fatal("file tick of unpainted deleted copy unnecessarily materialized its Document")
	}

	// 3. Jump to an unpainted deleted item via landItem: materializes on demand and lands caret on it.
	if _, docNil, _ := textItemDocNil(w, unpaintedDel[2].Content); !docNil {
		t.Fatal("premise: unpaintedDel[2] already painted")
	}
	if !w.landItem(s.h, unpaintedDel[2].Content) {
		t.Fatal("landItem on unpainted deleted copy returned false")
	}
	s.frame()
	if c := w.caretItem(); c == nil || c.Content != unpaintedDel[2].Content {
		t.Fatalf("landItem did not land caret on unpainted deleted copy: got %v", c)
	}

	// 4. Jump to a base comment on a STILL-unpainted deleted copy (BaseHome works before paint, jumpToBase opens box).
	del3 := unpaintedDel[3]
	if _, docNil, _ := textItemDocNil(w, del3.Content); !docNil {
		t.Fatal("premise: unpaintedDel[3] already painted")
	}
	basePath, baseBytes, ok := del3.BaseFile()
	if !ok {
		t.Fatal("premise: unpaintedDel[3] has no BaseFile")
	}
	off := strings.Index(string(baseBytes), "line 120\n")
	if off < 0 {
		t.Fatal("premise: line 120 not found in deleted base")
	}
	v, err := w.cfg.Book.AddBase(basePath, comments.BaseSelection{
		Base:  w.rv.shown.Scope,
		Label: "HEAD",
		Text:  string(baseBytes),
		Start: off,
		End:   off + len("line 120\n"),
	}, "comment on unpainted deleted copy", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	w.attachBasePath(basePath)
	// BaseHome must find del3 BEFORE it has ever painted.
	if _, ok := w.ReviewComposite().BaseHome(basePath, off); !ok {
		t.Fatal("BaseHome failed on unpainted deleted copy")
	}
	if _, docNil, _ := textItemDocNil(w, del3.Content); !docNil {
		t.Fatal("BaseHome materialized unpainted deleted copy")
	}
	w.jumpToComment(s.h, v.ID)
	s.frame()
	if !w.box.open[v.ID] {
		t.Fatalf("jumpToBase on unpainted deleted copy did not open comment box (msg=%q)", w.Message())
	}
	if strings.Contains(w.Message(), "no longer removed") {
		t.Fatalf("jumpToBase falsely reported no longer removed: %q", w.Message())
	}

	// 5. CmdFind on the review pane refuses cleanly without crashing on unpainted copies.
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdFind)
	s.frame()
	if !(w.inp != nil && w.inp.review()) {
		t.Fatalf("CmdFind in review pane: unexpected message %q", w.Message())
	}
}

// End-to-end UI attacks:
//   - A deleted file with an open tab (unsaved edits), NEVER painted: tick is refused
//     across single/file/section ticks while its review copy stays unpainted.
//   - Repaint after a painted past-cap copy changes on disk: viewport paints the new text.
func TestR117BPaintOnlyUIDeletedOpenTabUnpaintedAndDiskRepaint(t *testing.T) {
	r := newCLLateRig(t)
	w, s := r.w, r.s

	// 1. Open a tab for the unpainted deleted file and type unsaved edits.
	if _, docNil, _ := textItemDocNil(w, r.delContent); !docNil {
		t.Fatal("premise: r.delContent already painted")
	}
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, r.delPath, nil); err != nil {
		t.Fatal(err)
	}
	s.until("delPath tab open", func() bool { return w.cur != nil && w.cur.path == r.delPath })
	s.driver().Type("unsaved text in deleted file\n")
	s.frame()

	delIt, ok := w.rv.shown.Item(r.delContent)
	if !ok {
		t.Fatal("premise: r.delContent missing")
	}
	// Single tick refused; file tick skips it; copy STILL unpainted.
	w.markItem(delIt)
	s.frame()
	if cur, _ := w.rv.shown.Item(r.delContent); cur.State == reviewdoc.Reviewed {
		t.Fatalf("single tick succeeded on unpainted deleted copy with unsaved open tab (msg=%q)", w.Message())
	}
	w.markMany([]*reviewdoc.Item{delIt}, delIt.Header.Title)
	s.frame()
	if cur, _ := w.rv.shown.Item(r.delContent); cur.State == reviewdoc.Reviewed {
		t.Fatalf("file tick succeeded on unpainted deleted copy with unsaved open tab (msg=%q)", w.Message())
	}
	if _, docNil, _ := textItemDocNil(w, r.delContent); !docNil {
		t.Fatal("tick refusal on deleted file with open tab unnecessarily materialized its copy Document")
	}

	// 2. Scroll/paint r.modPath so it materializes with v1 text, then change it on disk
	//    and reload the review: next paint shows v2 text.
	if !w.landItem(s.h, r.modContent) {
		t.Fatal("landItem on r.modContent failed")
	}
	s.c.keep = true
	s.frame()
	if _, docNil, _ := textItemDocNil(w, r.modContent); docNil {
		t.Fatal("premise: r.modContent did not paint after landItem")
	}
	v1Texts := strings.Join(s.c.texts, "")
	if !strings.Contains(v1Texts, "return 2") {
		t.Fatalf("premise: painted v1 copy missing expected text; got:\n%s", v1Texts)
	}

	// Change r.modPath on disk and reload the review.
	modDisk := filepath.Join(r.root, r.modPath)
	raw, err := os.ReadFile(modDisk)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(raw), "return 2", "return 999 // disk_v2_repainted", 1)
	if err := os.WriteFile(modDisk, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	prevDoc := w.rv.shown
	w.Run(s.h, CmdReviewReload)
	s.until("review reloaded after disk change", func() bool {
		return w.rv.shown != nil && w.rv.shown != prevDoc && !w.Busy()
	})
	for range 3 {
		s.frame()
	}
	// Land on the updated item for r.modPath (its ContentID changed when disk text changed) and verify repaint.
	var newModID reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.NewPath == r.modPath {
			newModID = it.Content
			break
		}
	}
	if newModID == (reviewdoc.ContentID{}) {
		t.Fatalf("updated item for %s missing after reload", r.modPath)
	}
	if !w.landItem(s.h, newModID) {
		t.Fatal("landItem after disk change failed")
	}
	s.c.texts = nil
	s.frame()
	v2Texts := strings.Join(s.c.texts, "")
	if !strings.Contains(v2Texts, "disk_v2_repainted") {
		t.Fatalf("repainted past-cap copy did not show updated disk text; got:\n%s", v2Texts)
	}
}
