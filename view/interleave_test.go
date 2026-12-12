package view

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/interleave"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Rule W's reopen (a folder removed and made again, the file changed by an
// agent, the tab has unsaved text; then a disk check and a merge), with
// what a person or the app does to a tab (type on any line, save, check
// the disk again) placed at each pass of view's decide/commit points. The
// test is not told any order. The rules every order must keep come from
// view/DECISIONS and the 2026-12-04 ruling:
//   - nothing typed is lost, and nothing of the agent's is dropped without
//     a question: when the tab is not asking, every accepted insertion and
//     every line the agent changed are in the buffer;
//   - a reopen merge that clashes commits nothing (no text, no seen, no
//     base): while the tab asks anything, no line of the agent's is in the
//     buffer, and seen and base are what they were before the merge;
//   - no save writes over the agent's change: the file on disk holds every
//     line of theirs, and while the tab asks it is their bytes untouched.
func TestInterleaveReopenMerge(t *testing.T) {
	// The merge's settle waits are wall clock (settleRead, 50 ms) and were
	// most of each order's time; until view has a clock seam, shorten them
	// as other merge tests do.
	was := settleRead
	settleRead = time.Millisecond
	t.Cleanup(func() { settleRead = was })
	res := interleave.Run(t, interleave.Scenario{
		Setup:  reopenWorld,
		Points: []string{"view.mergeBeforeCommit"},
		Pairs:  true,
	})
	t.Log(res.Summary())
}

func reopenWorld(tb testing.TB) interleave.World {
	t := tb.(*testing.T)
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
	oldBase, oldSeen := d.base, d.seen
	d.mu.Unlock()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	agent := []string{"TWO", "THREE"} // lines the agent changed
	const theirFile = "one\nTWO\nTHREE\n"
	writeAside(t, p, theirFile)

	// every keystroke call's own result, with a mark no other call types
	type keystroke struct {
		mark string
		err  error
	}
	typed := []keystroke{{mark: "MINE one"}}
	typeOn := func(line int) func() {
		return func() {
			// one keystroke at the start of the line, against the snapshot
			// it was placed on (a later edit is rebased over, as for a person)
			snap := d.Buf.Snapshot()
			cur := snap.Text().String()
			k := keystroke{mark: fmt.Sprintf("U%d.%d ", line, len(typed))}
			at := 0
			for range line - 1 {
				i := strings.IndexByte(cur[at:], '\n')
				if i < 0 {
					k.err = fmt.Errorf("no line %d in %q", line, cur)
					typed = append(typed, k)
					return
				}
				at += i + 1
			}
			cs, err := change.New(len(cur), change.Replace{Start: at, End: at, Text: k.mark})
			if err == nil {
				var res buffer.Result
				res, err = d.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew})
				if err == nil && (len(res.Conflicts) > 0 || res.Applied.IsEmpty()) {
					err = fmt.Errorf("not applied: %d conflicts", len(res.Conflicts))
				}
			}
			k.err = err
			typed = append(typed, k)
		}
	}
	return interleave.World{
		// the look runs on its own goroutine (no point of it is used); the
		// merge is MergeDisk by the agent on the caller's goroutine (bringIn),
		// so its point is passed on the operation's
		Op: func() {
			<-zzLook(d)
			d.WaitSave()
			d.bringIn()
			d.WaitSave()
		},
		Events: []interleave.Event{
			{Name: "type1", Do: typeOn(1)},
			{Name: "type2", Do: typeOn(2)},
			{Name: "type3", Do: typeOn(3)},
			{Name: "save", Do: func() { d.Save(false) }},
			{Name: "check", Do: func() { d.CheckDisk() }},
		},
		Check: func() error {
			d.WaitSave()
			txt := r39Text(d)
			asking := zzAsking(d)
			st, why := d.Status()
			d.mu.Lock()
			base, seen := d.base, d.seen
			d.mu.Unlock()
			for _, k := range typed {
				switch {
				case k.err != nil: // nothing here may refuse a keystroke
					return fmt.Errorf("the keystroke %q was refused: %v", k.mark, k.err)
				case !strings.Contains(txt, k.mark):
					return fmt.Errorf("typed %q is lost: text %q (state %v %q)", k.mark, txt, st, why)
				}
			}
			if !asking {
				for _, l := range agent {
					if !strings.Contains(txt, l) {
						return fmt.Errorf("the agent's line %q was dropped and nothing asks: text %q, state %v %q", l, txt, st, why)
					}
				}
			}
			if asking {
				theirs := slices.ContainsFunc(agent, func(l string) bool { return strings.Contains(txt, l) })
				if theirs || !seen.SameContent(oldSeen) || !sameBase(base, oldBase) {
					return fmt.Errorf("the tab asks %q but the merge committed: text of theirs %v, seen moved %v, base moved %v, text %q",
						why, theirs, !seen.SameContent(oldSeen), !sameBase(base, oldBase), txt)
				}
			}
			disk := readFile(t, p)
			for _, l := range agent {
				if !strings.Contains(disk, l) {
					return fmt.Errorf("a save wrote over the agent's line %q: file %q", l, disk)
				}
			}
			if asking && disk != theirFile {
				return fmt.Errorf("the tab asks %q but the file changed: %q", why, disk)
			}
			return nil
		},
	}
}
