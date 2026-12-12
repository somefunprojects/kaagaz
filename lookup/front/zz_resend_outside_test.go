package front

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// SMALL: lookup/front/query.go:101-113 calls fr.send (sending didChangeWatchedFiles
// and updating f.sent = cur, returning batch b), then checks outsideFile when
// at.Outside is true and returns lookup.ErrOutside WITHOUT calling fr.recheck(f, cl, b, false).
// Because no question was answered (and the batch was already sent to gopls),
// any file in b that changed to G before gopls read it and later returned to W
// stays in f.sent as W and is never re-sent.
func TestZZResendOutsideErrSkipsRecheck(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	snap := r.snap()

	// Disk changes to G before gopls reads the batch sent by the outside query.
	write(t, r.x(), srcG)
	outPath := filepath.Join(t.TempDir(), "elsewhere.go")
	write(t, outPath, "package other\n\nfunc F() {}\n")
	_, err := r.h.Definition(context.Background(), lookup.Loc{Path: outPath, Line: 3, Col: 6, Outside: true}, snap)
	if !errors.Is(err, lookup.ErrOutside) {
		t.Fatalf("outside query err = %v, want ErrOutside", err)
	}

	// Undo x.go back to the walk's bytes (W). Because b was never rechecked,
	// f.sent still holds W while gopls received the batch and read G.
	write(t, r.x(), srcW)
	r.wantAgain("x.go:2")
}
