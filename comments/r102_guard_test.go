package comments

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// TestR102JournalWritesAreSeenAndAllowed: a comment added on the host's UI
// thread writes and fsyncs the journal through a file opened earlier. The
// guard sees both (a file opened earlier is a call all the same) as the
// named exception (allowed: not a failure of a run), until the state writer
// moves them off the thread (ui/DECISIONS.md, R102).
func TestR102JournalWritesAreSeenAndAllowed(t *testing.T) {
	name := filepath.Join(t.TempDir(), "c.jsonl")
	b := must(OpenBook(must(OpenFileJournal(name, FileOptions{}))(t), testOptions()))(t)
	defer b.Close()
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	diskguard.Arm(nil)
	diskguard.Take()
	done := diskguard.UI("Event")
	must(b.Add("main.go", sel(buf, 0, 4), "why?", Human))(t)
	done()
	seen := map[string]bool{}
	for _, h := range diskguard.Take() {
		if h.Path != name {
			continue
		}
		if !h.Allowed {
			t.Errorf("%s %s on the UI thread, not allowed", h.Op, h.Path)
		}
		seen[h.Op] = true
	}
	if !seen["write"] || !seen["fsync"] {
		t.Fatalf("the guard saw %v of the journal's append", seen)
	}
}
