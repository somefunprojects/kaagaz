package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// 1. w.tabs entries that are stale (held only by a closed review, or discarded after Discard all).
// awayWarning walks w.tabs without checking whether any open tab shows the document (w.shownBy)
// or whether the user already discarded it (CloseState().Kept == KeptDiscarded).
func TestZZRev2ConflictAwayStaleOrReleased(t *testing.T) {
	t.Run("discarded_review_held_binary_conflict_after_review_close", func(t *testing.T) {
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "package b\nfunc B() {}\n",
		})
		if err := os.WriteFile(filepath.Join(w.cfg.Root, "b.go"), []byte("package b\nfunc B() {}\n// changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.Run(s.h, CmdReviewReload)
		s.settle()
		bt := w.tabs["b.go"]
		if bt == nil || bt.holds == 0 || w.fileTab(bt) != nil {
			t.Fatalf("premise: b.go not held by review alone (tab=%v)", bt != nil)
		}
		rcEdit(t, bt.doc, bt.doc.Buf.Snapshot().Text().Len(), "unsaved\n")
		if err := os.WriteFile(filepath.Join(w.cfg.Root, "b.go"), []byte("\x80\x81\xff\xfe binary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		bt.doc.CheckDisk()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !bt.doc.DiskConflict(); time.Sleep(5 * time.Millisecond) {
			s.frame()
		}
		if !bt.doc.DiskConflict() {
			t.Fatal("premise: invalid-UTF-8 b.go did not enter DiskConflict")
		}
		rv := w.reviewTab()
		if rv == nil {
			t.Fatal("premise: no review tab")
		}
		w.closeReview(s.h, w.whereIs(rv), rv)
		s.frame()
		if !w.CloseModalOpen() {
			t.Fatalf("premise: closing review over conflicted b.go did not ask (msg=%q)", w.Message())
		}
		w.TestAnswerCloseModal(ChooseDiscardAll)
		s.settle()
		if b := w.tabs["b.go"]; b != nil {
			s.until("discard flight settled", func() bool { return !b.doc.Busy() })
		}
		if w.reviewTab() != nil || w.fileTab(w.tabs["b.go"]) != nil {
			t.Fatalf("premise: review (%v) or file tab (%v) still open", w.reviewTab() != nil, w.fileTab(w.tabs["b.go"]) != nil)
		}
		if b := w.tabs["b.go"]; b != nil && b.doc.CloseState().Kept != view.KeptDiscarded {
			t.Fatalf("premise: b.go CloseState.Kept = %v, want KeptDiscarded", b.doc.CloseState().Kept)
		}
		hint := cnHint(w, s, 1100)
		if strings.Contains(hint, "CONFLICT") || strings.Contains(hint, "b.go:") {
			t.Fatalf("after closing review with Discard all, discarded b.go still warns on key line: %q", hint)
		}
	})

	t.Run("discarded_file_tab_binary_still_held_by_closed_review", func(t *testing.T) {
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "package b\nfunc B() {}\n",
		})
		if err := os.WriteFile(filepath.Join(w.cfg.Root, "b.go"), []byte("package b\nfunc B() {}\n// changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.Run(s.h, CmdReviewReload)
		s.settle()
		rv := w.reviewTab()
		bt := w.tabs["b.go"]
		if rv == nil || bt == nil {
			t.Fatal("premise: review does not hold b.go")
		}
		s.open("b.go")
		s.settle()
		w.closeReview(s.h, w.whereIs(rv), rv)
		s.frame()
		if w.reviewTab() != nil || w.CloseModalOpen() {
			t.Fatalf("premise: closing review failed or asked: %q", w.ModalText())
		}
		rcEdit(t, bt.doc, bt.doc.Buf.Snapshot().Text().Len(), "unsaved\n")
		if err := os.WriteFile(filepath.Join(w.cfg.Root, "b.go"), []byte("\x80\x81\xff\xfe binary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		bt.doc.CheckDisk()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !bt.doc.DiskConflict(); time.Sleep(5 * time.Millisecond) {
			s.frame()
		}
		if !bt.doc.DiskConflict() {
			t.Fatal("premise: invalid-UTF-8 b.go did not enter DiskConflict")
		}
		if err := w.CloseFile(s.h, "b.go"); err != errAsking {
			t.Fatalf("premise: CloseFile(b.go) = %v, want errAsking", err)
		}
		s.frame()
		if !w.CloseModalOpen() {
			t.Fatal("premise: close modal not open")
		}
		w.TestAnswerCloseModal(ChooseDiscardAll)
		s.settle()
		if b := w.tabs["b.go"]; b != nil {
			s.until("discard flight settled", func() bool { return !b.doc.Busy() })
		}
		if w.fileTab(w.tabs["b.go"]) != nil || w.reviewTab() != nil {
			t.Fatalf("premise: tab still open")
		}
		if b := w.tabs["b.go"]; b != nil && b.doc.CloseState().Kept != view.KeptDiscarded {
			t.Fatalf("premise: b.go CloseState.Kept = %v, want KeptDiscarded", b.doc.CloseState().Kept)
		}
		hint := cnHint(w, s, 1100)
		if strings.Contains(hint, "CONFLICT") || strings.Contains(hint, "b.go:") {
			t.Fatalf("after closing b.go with Discard all (held only by closed review), key line still warns: %q", hint)
		}
	})

	t.Run("clean_doc_held_only_by_closed_review_deleted_on_disk", func(t *testing.T) {
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "package b\nfunc B() {}\n",
		})
		if err := os.WriteFile(filepath.Join(w.cfg.Root, "b.go"), []byte("package b\nfunc B() {}\n// changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.Run(s.h, CmdReviewReload)
		s.settle()
		rv := w.reviewTab()
		bt := w.tabs["b.go"]
		if rv == nil || bt == nil || w.fileTab(bt) != nil {
			t.Fatalf("premise: b.go not held by review alone")
		}
		w.closeReview(s.h, w.whereIs(rv), rv)
		s.settle()
		if w.reviewTab() != nil {
			t.Fatal("premise: review did not close")
		}
		if err := os.Remove(filepath.Join(w.cfg.Root, "b.go")); err != nil {
			t.Fatal(err)
		}
		bt.doc.CheckDisk()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !bt.doc.DiskConflict(); time.Sleep(5 * time.Millisecond) {
			s.frame()
		}
		if !bt.doc.DiskConflict() {
			t.Fatalf("premise: deleted b.go did not enter DiskConflict (status=%v)", func() view.SaveState { st, _ := bt.doc.Status(); return st }())
		}
		if w.shownBy(bt, true, nil) {
			t.Fatal("premise: b.go should not be shown by any open tab")
		}
		hint := cnHint(w, s, 1100)
		if strings.Contains(hint, "CONFLICT") || strings.Contains(hint, "b.go:") {
			t.Fatalf("clean doc held only by closed review (no open tab shows it) warns on key line after disk deletion: %q", hint)
		}
	})
}

// 2. Workspace-path name for a held-only file outside the workspace root (absolute lib key)
// and untrusted control/bidi characters in a held-only workspace path:
// when at == nil, awayWarning returns raw w.tabs key without w.pathText or display.SafeLine.
func TestZZRev2ConflictAwayOutsideWorkspacePath(t *testing.T) {
	t.Run("untrusted_bidi_and_control_in_held_only_path", func(t *testing.T) {
		bad := "sub/a\u202eb\x1bc.go"
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			bad:    "package bad\n",
		})
		if err := w.OpenMultibuffer(s.h, []string{bad + ":1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		if w.tabs[bad] == nil || w.fileTab(w.tabs[bad]) != nil {
			t.Fatalf("premise: %q not held-only by results", bad)
		}
		revCAConflictDoc(t, w, s, bad)
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft)
		s.frame()
		k := w.awayWarning()
		if k.Name != display.SafeLine(bad) {
			t.Fatalf("awayWarning returned unsanitized held-only path %q, want display.SafeLine %q", k.Name, display.SafeLine(bad))
		}
	})
}

// 3. Away warning placed before the agent state when the agent asks a question:
// at narrow widths where both fit on the key line, awayWarning takes room first
// and starves "agent asks: <title>" below len("agent asks: "), disarming sawQuestion
// so CmdAllow/CmdDeny refuse to answer ("Agent request is not visible yet") and
// allow once / deny hints disappear.
func TestZZRev2ConflictAwayBeforeAgentQuestion(t *testing.T) {
	t.Run("away_conflict_starves_agent_question_at_W360", func(t *testing.T) {
		w, s := caHidden(t, "a.go")
		w.cfg.Port = sizeAnswers{w.cfg.Port}
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run tests"))

		const W = float32(360)
		sp := &w.th.Space
		for range 2 {
			c := &fcCanvas{}
			c.keep = true
			w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
		}
		hint := cnHint(w, s, W)
		offered := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
		w.Run(s.h, CmdAllow)
		w.ag.mu.Lock()
		answered := len(w.ag.questions) == 0 || w.ag.questions[0].busy
		w.ag.mu.Unlock()
		if !offered || !answered {
			t.Fatalf("W=%v (limit-x=%v): away CONFLICT before agent question starved/disarmed question: offered=%v answered=%v hint=%q hints=%q msg=%q",
				W, W-2*sp.Side, offered, answered, hint, w.Hints(), w.Message())
		}
	})

	t.Run("away_save_failed_starves_agent_question_at_W420", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes into a read-only folder")
		}
		w, s := revCNWorkspace(t, map[string]string{
			"a.go":     searchA,
			"b.go":     "beta one\n",
			"sub/c.go": "gamma\n",
		}, "sub/c.go")
		revCAFailSave(t, w, s, "sub/c.go")
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)
		w.cfg.Port = sizeAnswers{w.cfg.Port}
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run tests"))

		const W = float32(420)
		sp := &w.th.Space
		for range 2 {
			c := &fcCanvas{}
			c.keep = true
			w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
		}
		hint := cnHint(w, s, W)
		offered := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
		w.Run(s.h, CmdAllow)
		w.ag.mu.Lock()
		answered := len(w.ag.questions) == 0 || w.ag.questions[0].busy
		w.ag.mu.Unlock()
		if !offered || !answered {
			t.Fatalf("W=%v (limit-x=%v): away SAVE FAILED before agent question starved/disarmed question: offered=%v answered=%v hint=%q hints=%q msg=%q",
				W, W-2*sp.Side, offered, answered, hint, w.Hints(), w.Message())
		}
	})

	t.Run("background_tab_conflict_starves_agent_question_at_W360", func(t *testing.T) {
		// a.go (cur of paneLeft) is CLEAN; c.go is a background tab in CONFLICT.
		// On origin/editor, a.go had no warning so agent's question got full room and worked at W=360.
		w, s := caHidden(t, "c.go")
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
		w.focusSide(s.h, paneRight)
		w.cfg.Port = sizeAnswers{w.cfg.Port}
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run tests"))

		const W = float32(360)
		sp := &w.th.Space
		for range 2 {
			c := &fcCanvas{}
			c.keep = true
			w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
		}
		hint := cnHint(w, s, W)
		offered := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
		w.Run(s.h, CmdAllow)
		w.ag.mu.Lock()
		answered := len(w.ag.questions) == 0 || w.ag.questions[0].busy
		w.ag.mu.Unlock()
		if !offered || !answered {
			t.Fatalf("W=%v (limit-x=%v): background tab CONFLICT before agent question starved/disarmed question: offered=%v answered=%v hint=%q hints=%q msg=%q",
				W, W-2*sp.Side, offered, answered, hint, w.Hints(), w.Message())
		}
	})

	t.Run("background_tab_save_failed_starves_agent_question_at_W420", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes into a read-only folder")
		}
		// a.go (cur of paneLeft) is CLEAN; sub/c.go is a background tab in SAVE FAILED.
		// On origin/editor, a.go had no warning so agent's question got full room and worked at W=420.
		w, s := revCNWorkspace(t, map[string]string{
			"a.go":     searchA,
			"b.go":     "beta one\n",
			"sub/c.go": "gamma\n",
		}, "a.go", "sub/c.go")
		revCAFailSave(t, w, s, "sub/c.go")
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)
		w.cfg.Port = sizeAnswers{w.cfg.Port}
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run tests"))

		const W = float32(420)
		sp := &w.th.Space
		for range 2 {
			c := &fcCanvas{}
			c.keep = true
			w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
		}
		hint := cnHint(w, s, W)
		offered := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
		w.Run(s.h, CmdAllow)
		w.ag.mu.Lock()
		answered := len(w.ag.questions) == 0 || w.ag.questions[0].busy
		w.ag.mu.Unlock()
		if !offered || !answered {
			t.Fatalf("W=%v (limit-x=%v): background tab SAVE FAILED before agent question starved/disarmed question: offered=%v answered=%v hint=%q hints=%q msg=%q",
				W, W-2*sp.Side, offered, answered, hint, w.Hints(), w.Message())
		}
	})

	t.Run("shown_file_plus_away_conflict_starves_agent_question_at_W520", func(t *testing.T) {
		// LayoutSplit: paneLeft shows a.go (narrow header, in CONFLICT -> nk carried),
		// c.go is a background tab in CONFLICT (-> away carried), and agent asks a question.
		// Together nk + away consume 172px of room before agent, disarming the question even at W=520.
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\n",
			"c.go": "gamma one\n",
		}, "a.go", "c.go")
		cnConflict(t, w, s, "a.go")
		cnConflict(t, w, s, "c.go")
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.cfg.Layout = LayoutSplit
		w.split = 0.35
		w.focusSide(s.h, paneLeft)
		w.cfg.Port = sizeAnswers{w.cfg.Port}
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run tests"))

		const W = float32(520)
		sp := &w.th.Space
		for range 2 {
			c := &fcCanvas{}
			c.keep = true
			w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
		}
		hint := cnHint(w, s, W)
		offered := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
		w.Run(s.h, CmdAllow)
		w.ag.mu.Lock()
		answered := len(w.ag.questions) == 0 || w.ag.questions[0].busy
		w.ag.mu.Unlock()
		if !offered || !answered {
			t.Fatalf("W=%v (limit-x=%v): nk + away CONFLICT before agent question starved/disarmed question: offered=%v answered=%v hint=%q hints=%q msg=%q",
				W, W-2*sp.Side, offered, answered, hint, w.Hints(), w.Message())
		}
	})
}
