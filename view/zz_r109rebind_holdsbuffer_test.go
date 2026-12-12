package view

import (
	"context"
	"math/rand/v2"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Review of R109's rebind re-check (t3/save-entry-race, e222e14bd), Q1: a
// "clean" reading taken outside the d.mu section that acts on it.
//
// merge's first branch (external.go:205-218) asks holdsBuffer under one
// d.mu section and, in a second one, cleanAsFileLocked marks the buffer's
// CURRENT snapshot saved and baseFromReadLocked moves the base. Typing
// takes no d.mu: a keystroke between the two sections is marked saved
// without being written. The tab then shows unsaved text as clean, so the
// next look's quiet rebind (the very cond this fix added) follows the path
// with an edited tab, and the merge from the other file replaces the
// keystroke (its base text is the keystroke's revision).
//
// There is no seam in that window (the store's read hook fires before
// holdsBuffer), so this is a stress test: each trial lands one keystroke at
// a random moment beside back-to-back merges; it skips if the window is
// never hit before the deadline.
func TestZZR109HoldsBufferKeystrokeMarkedSaved(t *testing.T) {
	const other, third = "one\n", "three\n"
	top, d, _ := seSetupWith(t, other, third)
	ctx := context.Background()
	apply := func(start, end int, text string) bool {
		cur := d.Buf.Snapshot()
		cs, err := change.New(cur.Text().Len(), change.Replace{Start: start, End: end, Text: text})
		if err != nil {
			return false
		}
		res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew, HeadOnly: true})
		return err == nil && !res.Stale && len(res.Conflicts) == 0
	}
	deadline := time.Now().Add(4 * time.Second)
	trials := 0
	for ; time.Now().Before(deadline); trials++ {
		if r39Text(d) != other || d.Modified() {
			t.Fatalf("premise: trial %d starts from %q, modified %v", trials, r39Text(d), d.Modified())
		}
		var typed atomic.Bool
		spin := rand.IntN(4000)
		go func() {
			for i := 0; i < spin; i++ {
				_ = i * i
			}
			apply(0, 0, "x") // the person types, taking no d.mu
			typed.Store(true)
		}()
		for !typed.Load() {
			d.merge(ctx, Agent) // the file holds the buffer's bytes until the keystroke
		}
		if r39Text(d) != "x"+other {
			t.Fatalf("premise: keystroke not in the buffer: %q", r39Text(d))
		}
		if d.Modified() {
			// not hit: undo the keystroke the person's way and let a merge
			// call the tab clean again
			apply(0, 1, "")
			d.merge(ctx, Agent)
			continue
		}
		// Hit: the keystroke is shown as saved; other/a.go still holds "one".
		var savedText string
		d.locked(func() {
			if s, err := d.Buf.SnapshotAt(d.savedRev); err == nil {
				savedText = s.Text().String()
			}
		})
		heldBefore := shortDir(d.HeldAt())
		seSwap(t, top)
		d.CheckDisk() // the poll's look: the tab looks clean, so it follows
		if d.MergeDisk(Agent) {
			d.WaitSave()
		}
		t.Fatalf("trial %d: a keystroke made after merge's holdsBuffer (external.go:205) was marked saved by cleanAsFileLocked (external.go:214): "+
			"buffer %q, saved revision's text %q, other/a.go %q, Modified() false. After a link swap and a look: held %s -> %s, buffer %q (the keystroke %s)",
			trials, "x"+other, savedText, readFile(t, filepath.Join(top, "other", "a.go")),
			heldBefore, shortDir(d.HeldAt()), r39Text(d), map[bool]string{true: "kept", false: "lost"}[len(r39Text(d)) > 0 && r39Text(d)[0] == 'x'])
	}
	t.Skipf("the window between holdsBuffer and cleanAsFileLocked was not hit in %d trials", trials)
}
