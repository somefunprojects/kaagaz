package ui

import (
	"fmt"
	"strings"
)

// stuckState says which of the things a test waits on never settled: the
// code view's build, each part of Busy that holds, and the rows painted
// last. A wait that times out names it, so a stall seen once under a check
// (tint3's paste, 2026-12-03 and 12-07, never reproduced alone) can be
// told from the next sighting. It mirrors Busy's conditions as of editor
// 97ffd0d6e; a condition Busy gains later shows as "busy=true" with none
// named.
func stuckState(w *Workspace, rows []tintRow) string {
	var why []string
	add := func(on bool, name string) {
		if on {
			why = append(why, name)
		}
	}
	cv := &w.rv.code
	add(w.entries.Load() > 0, "entries")
	add(w.rechecks.Load() > 0, "rechecks")
	add(w.modal != nil && w.modal.busy, "modal")
	add(cv.foldJob != nil, "foldJob")
	add(w.bulkFolding(), "bulkFolding")
	add(cv.src != nil && cv.src.TintsBusy(), "tintsBusy")
	add(cv.dirty, "codeDirty")
	add(len(cv.tinted) > 0, fmt.Sprintf("tinted%v", cv.tinted))
	add(w.MarksSettling(), "marksSettling")
	add(w.blameBusy(), "blame")
	add(w.rv.loading, "reviewLoading")
	add(w.rv.git.running, "gitRunning")
	add(w.rv.looking, "reviewLooking")
	add(w.files.asking, "filesAsking")
	add(w.reviewDirty.Load(), "reviewDirty")
	add(w.rv.againNext, "reviewAgainNext")
	add(w.sendPending, "sendPending")
	add(w.sealing, "sealing")
	add(w.outboxBusy(), "outbox")
	w.mu.Lock()
	add(w.rvRes != nil, "rvRes")
	add(w.treeRes != nil, "treeRes")
	add(len(w.flights) > 0, "flights")
	add(w.checks > 0, "checks")
	add(w.copying > 0, "copying")
	w.mu.Unlock()
	for name, t := range w.tabs {
		hash, _ := t.doc.SeenHash()
		add(t.doc.Busy(), "tabBusy:"+name)
		add(t.doc.CanMergeDisk(), "tabMerge:"+name)
		add(hash != t.seen, "tabUnseen:"+name)
	}
	done, total, building := w.ReviewProgress()
	last := make([]string, 0, 3)
	for i := len(rows) - 1; i >= 0 && len(last) < 3; i-- {
		last = append(last, strings.TrimSpace(rows[i].text))
	}
	return fmt.Sprintf("building=%v (%d/%d) busy=%v [%s] rows=%d last=%q", building, done, total, w.Busy(), strings.Join(why, " "), len(rows), last)
}
