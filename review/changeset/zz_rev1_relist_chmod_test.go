package changeset_test

import (
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// When an already-modified tracked file's executable bit is flipped (chmod +x)
// between git's first list and its re-list, git's second list reports the new
// mode (0100755 vs 0100644). Because chmod does not update mtime, the file is
// not marked late, readListed stamps the first list's mode onto it, and
// relisted masks Mode with 0o170000 (file type only), so the load exits clean
// with the stale 0100644 mode.
func TestZZRev1RelistChmodExecMidLoad(t *testing.T) {
	f := relistFix(t)
	time.Sleep(20 * time.Millisecond) // g.txt is settled before list 1

	cs, g := relistNewLoad(t, f, func() {
		f.write("f.txt", "agent\n") // late: triggers re-list
		if err := os.Chmod(f.abs("g.txt"), 0o755); err != nil {
			t.Error(err)
		}
	})
	if g.lists < 2 {
		t.Fatalf("git listed %d times: the load did not list again", g.lists)
	}
	if cs.Torn {
		return
	}
	fc := fileAt(cs, "g.txt")
	if fc == nil || fc.New.Mode != changeset.ModeExec {
		t.Errorf("not torn, and g.txt mode is %v (want ModeExec after chmod +x seen by git's second list): %q", fc.New.Mode, rows(cs))
	}
}
