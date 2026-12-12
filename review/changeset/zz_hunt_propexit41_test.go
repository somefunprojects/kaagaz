package changeset_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// Hunt of TestPropertyNoUnshownChangeAtExitZero/41. Right after git's
// first list an agent writes a listed file (so the load lists again) and
// makes a new file. The second list names the new file; the load compares
// only the rows of the late files, drops the new row, and returns a
// change set that is not torn and does not hold the new file.
func TestHuntPropExit41RelistNamesANewFileTheLoadDrops(t *testing.T) {
	f := relistFix(t)
	g := &hookGit{GitList: gitsource.Git, after: func() {
		for _, p := range []string{"f.txt", "new.txt"} {
			if err := os.WriteFile(f.abs(p), []byte("agent\n"), 0o644); err != nil {
				t.Error(err)
			}
		}
	}}
	f.opts.MaxScans = 3
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	if cs.Torn || fileAt(cs, "new.txt") != nil {
		return // said so, or shown
	}
	moved, merr := cs.Moved(ctx)
	t.Errorf("not torn, and new.txt (named by the load's own second list) is not in it: %q (Moved afterwards: %q %v)", rows(cs), moved, merr)
}
