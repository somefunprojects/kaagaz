package view

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Reviewer (decide-then-commit #1): a reopen merge judges clashed on one
// snapshot (external.go:333-340), then applies edits in a retry loop against
// fresh snapshots (355-382) and commits seen=id and SaveIdle (392-419).
//
// If the person types on a line the recreated file also changed after the
// initial clash check and before applyExact commits, applyExact returns Stale
// and the loop recomputes merge3.Keep on the new snapshot: the agent's
// clashing line is dropped, the agent's other lines are committed into the
// buffer, seen advances to the recreated file, and the tab goes SaveIdle with
// no clash question. That breaks the 2026-12-04 ruling: "a reopen merge that
// clashes commits nothing (no text, no seen, no base)."
func TestZZDCReopenMergeMidMergeClash(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\nthree\n")

	d, _ := slOpen(t, p)
	r39Type(t, d, "one", "MINE ")

	d.mu.Lock()
	oldBase := d.base
	oldSeen := d.seen
	d.mu.Unlock()
	if !oldBase.ok {
		t.Fatal("premise: the tab has a base")
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Agent changed lines 2 and 3; line 1 is untouched, so the pre-loop clash
	// check sees no clash with "MINE one\ntwo\nthree\n".
	writeAside(t, p, "one\nTWO\nTHREE\n")

	var typed, typedOK atomic.Bool
	mergeBeforeCommit = func(hd *Document) {
		if hd == d && typed.CompareAndSwap(false, true) {
			cur := hd.Buf.Snapshot().Text().String()
			at := strings.Index(cur, "two")
			if at >= 0 && r3type(hd, at, "USER ") {
				typedOK.Store(true)
			}
		}
	}
	t.Cleanup(func() { mergeBeforeCommit = nil })

	reopenLook(t, d, true)

	if !typed.Load() || !typedOK.Load() {
		t.Fatalf("premise: mergeBeforeCommit did not inject mid-merge edit (fired=%v ok=%v)", typed.Load(), typedOK.Load())
	}

	gotText := r39Text(d)
	st, why := d.Status()
	asking := zzAsking(d)
	d.mu.Lock()
	gotBase := d.base
	gotSeen := d.seen
	d.mu.Unlock()

	const wantText = "MINE one\nUSER two\nthree\n"
	if gotText != wantText || !gotSeen.SameContent(oldSeen) || !sameBase(gotBase, oldBase) || !asking || st != SaveDiskChanged || !clashAsked(why) {
		t.Fatalf("reopen merge committed a mid-merge clash: text=%q (want %q), seenUnchanged=%v, baseUnchanged=%v, asking=%v, state=%v, why=%q",
			gotText, wantText, gotSeen.SameContent(oldSeen), sameBase(gotBase, oldBase), asking, st, why)
	}
}
