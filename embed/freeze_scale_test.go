package embed

import (
	"testing"
	"time"
)

// TestFreezeMassiveDiff2000 is the reviewer's TestZZFreezeMassiveDiff
// (zz_freeze_review_test.go) at 2000 changed files, 4x its largest size:
// the frame that takes the review in held the host's UI thread 13 s on
// editor e6d39bff. Not in -short (it makes 2000 files and 1500 siblings).
func TestFreezeMassiveDiff2000(t *testing.T) {
	if testing.Short() {
		t.Skip("2000 files: not in -short")
	}
	root, head := freezeRepo(t, 2000, 4)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	m := fr.rec.mark()
	fr.openFile(t, "a.go")
	loaded := fr.reviewIn(120 * time.Second)
	fr.scroll(30, 300)
	fr.scroll(30, -300)
	t.Logf("n=2000 changed files: review at rest after %v; coverage %q", loaded.Round(time.Millisecond), fr.coverage())
	fr.requireUnder(t, "massive diff, 2000 files", m)
}
