package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZPOJumpAfterReloadBeforeNextFrameOnUnpaintedCopy checks that jumping
// onto an unpainted copy (landItem / itemStep / landPlace) after a disk-change
// reload commits to src.Current() — before the next frame paints the new
// snapshot into List.snap — lands on the item's text instead of calling stale
// lv1.ensure() on List.snap (which returns nil) and stranding the caret off
// the text editor.
func TestZZPOJumpAfterReloadBeforeNextFrameOnUnpaintedCopy(t *testing.T) {
	r := newCLLateRig(t)
	w, s := r.w, r.s

	if _, docNil, hasEnsure := textItemDocNil(w, r.modContent); !docNil || !hasEnsure {
		t.Fatalf("premise: r.modContent should be unpainted")
	}

	modDisk := filepath.Join(r.root, r.modPath)
	raw, err := os.ReadFile(modDisk)
	if err != nil {
		t.Fatal(err)
	}
	// Update r.modPath on disk, wait for the background loader to deliver the
	// new reviewdoc, and finish the composite build via stepCode WITHOUT calling
	// List.Frame (so List.Painted() still holds the previous snapshot while
	// src.Current() holds the new snapshot with a fresh deferred excerpt).
	updated := strings.Replace(string(raw), "return 2", "return 84 // disk_v2", 1)
	if err := os.WriteFile(modDisk, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	prevDoc := w.rv.shown
	w.Run(s.h, CmdReviewReload)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.poll(s.h)
		if w.rv.shown != nil && w.rv.shown != prevDoc {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if w.rv.shown == nil || w.rv.shown == prevDoc {
		t.Fatal("premise: loader did not produce reloaded doc in time")
	}
	for range 1000 {
		if !w.codeBuilding() {
			break
		}
		w.rv.code.spent = 0
		w.stepCode()
	}
	if w.codeBuilding() {
		t.Fatal("premise: composite build did not finish")
	}
	if w.ReviewList().Painted() == w.ReviewComposite() {
		t.Fatal("premise: List.Painted() already matches src.Current(); expected pre-paint window")
	}

	var v2Mod *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.NewPath == r.modPath {
			v2Mod = it
			break
		}
	}
	if v2Mod == nil {
		t.Fatalf("premise: %s missing after reload", r.modPath)
	}
	w.setFocus(s.h, paneRight)
	if !w.landItem(s.h, v2Mod.Content) {
		t.Fatal("landItem(v2Mod) returned false")
	}
	if id, ed := w.ReviewList().Focused(); id == 0 || ed == nil {
		t.Fatalf("landItem on unpainted copy after reload (before next paint) failed to focus text editor (id=%d ed=%v); stale lv1.ensure() returned nil", id, ed)
	}
}
