package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZSGFixPastCapRebuildAfterDiskEditDropsPastCapFlag checks Q5 + promise #2:
// When a past-cap modified file has an agent disk edit merged (or a save) before
// reload lands AND then gets an unsaved edit, ticking another item fails
// s.liveSame() (past-cap file now modified) and triggers a full rebuild.
// In that rebuild:
//   - b.pastCap sees d.Modified() == true and returns false (trying to make it live),
//   - b.bind sees !b.stillHas ("changed on disk") and returns no live excerpts,
//   - b.bindCopy binds it as a read-only copy with st.pastCap == false.
//
// IsPastCapCopy then returns false AND Drifted returns false, so changedFolded()
// drops the file: a ticked copy flips back to MarkDone and an unticked one is
// ticked over unsaved + not-yet-reloaded edits.
func TestZZSGFixPastCapRebuildAfterDiskEditDropsPastCapFlag(t *testing.T) {
	holdNextReload := func(t *testing.T) {
		t.Helper()
		release := make(chan struct{})
		var calls atomic.Int32
		was := testHookTreeRead
		testHookTreeRead = func() {
			if calls.Add(1) == 1 {
				<-release
			}
		}
		t.Cleanup(func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		})
	}

	r := newCLLateRig(t)

	// Find another clean item (m00.go) whose tick will trigger a rebuild once
	// the past-cap file becomes modified.
	var otherIt *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath != "" && x.NewPath != r.modPath && !r.w.ReviewComposite().IsPastCapCopy(x.Content) {
			otherIt = x
			break
		}
	}
	if otherIt == nil {
		t.Fatal("premise: no live item found")
	}

	// Open the past-cap file.
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })
	r.s.frame()
	if !r.w.ReviewComposite().IsPastCapCopy(r.modContent) {
		t.Fatalf("premise: %q is not IsPastCapCopy initially", r.modPath)
	}

	// Hold the next review reload, then overwrite the changed line on disk (agent
	// edit), merge it into the open tab, and make an unsaved edit on top.
	holdNextReload(t)
	newBody := "package p\n\nfunc M_replaced() int {\n\t// agent replaced hunk\n\treturn 999\n}\n"
	if err := os.WriteFile(filepath.Join(r.root, r.modPath), []byte(newBody), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.CheckDisk(r.modPath)
	r.s.until("tab merged agent edit", func() bool {
		tb := r.w.tabs[r.modPath]
		return tb != nil && !tb.doc.Modified() && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "return 999")
	})
	r.s.driver().Type("/*unsaved-on-top*/ ")
	r.s.frame()
	if !r.w.tabs[r.modPath].doc.Modified() {
		t.Fatal("premise: tab not modified after typing")
	}

	// Ticking an unrelated live item fails liveSame() (past-cap file is now
	// modified) and triggers a full composite rebuild while reload is still held.
	r.w.markItem(otherIt)
	r.s.until("rebuild finished", func() bool {
		return !r.w.codeBuilding() && r.w.rv.code.doc == r.w.rv.shown
	})
	r.s.frame()

	// The past-cap file could not bind live ("changed on disk"), so it is still a
	// read-only copy while its open tab has both disk-merged and unsaved edits.
	// markItem must still refuse to tick it.
	modIt, _ := r.w.rv.shown.Item(r.modContent)
	r.w.markItem(modIt)
	r.s.frame()
	if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State == reviewdoc.Reviewed {
		snap := r.w.ReviewComposite()
		t.Errorf("after rebuild with changed-on-disk + unsaved edits, markItem ticked past-cap copy %q (IsCopy=%v, IsPastCapCopy=%v, Drifted=%v, msg=%q)",
			r.modPath, snap.IsCopy(r.modContent), snap.IsPastCapCopy(r.modContent), snap.Drifted(r.modContent), r.w.Message())
	}
}
