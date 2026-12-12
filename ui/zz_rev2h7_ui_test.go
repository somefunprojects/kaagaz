package ui

import (
	"strings"
	"testing"
)

// rev2-h7-ime: the second fresh reviewer's attacks at the workspace.

// Promise 4 (and 1), in the file pane: the input method selects a clause
// of its marked text (Kotoeri converting), then commits the marked text
// unchanged. The caret goes after the committed text; the next plain key,
// typed where the platform is told the caret is, replaces none of it.
func TestRev2H7FileCommitEqualAfterClause(t *testing.T) {
	r := newDefRig(t)
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	before := r.text()
	s, e := h7Compose(r) // "ni" marked
	ti := r.w.TextInput()
	ti.SetSelection(s, s+1) // the first clause
	r.frame()
	h7Commit(r, s, e, "ni") // committed as it was
	r.settle()
	ti = r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(min(a, b), max(a, b), "z")
	r.settle()
	if got, want := r.text(), before[:at]+"niz"+before[at:]; got != want {
		t.Fatalf("the next key after the commit: %q, want %q", got[at-5:at+10], want[at-5:at+10])
	}
}
