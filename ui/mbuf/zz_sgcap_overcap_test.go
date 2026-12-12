package mbuf

import (
	"errors"
	"testing"
)

// TestZZSGCapOverCapAgreesWithFileAtZeroMax: OverCap is documented as
// "whether file p is past maxFiles by cap position". With Begin(0) the
// builder's own File places every file past the cap (counted 1 > 0:
// ErrTooMany), but OverCap returns false for maxFiles <= 0 without asking.
// reviewcomp normalises MaxFiles 0 to 64 before Begin, so no caller hits
// it today; the exported pair still disagree about the same file.
func TestZZSGCapOverCapAgreesWithFileAtZeroMax(t *testing.T) {
	d := newDisk(map[string]string{"a": five})
	b := NewBuilder[*live](d)
	t.Cleanup(b.Close)
	b.Begin(0)
	f := b.File("a")
	var tooMany ErrTooMany
	if !errors.As(f.Err, &tooMany) {
		t.Fatalf("premise: File(a) with Begin(0) is not past the cap (err %v)", f.Err)
	}
	if b.OverCap("a", false) != true {
		t.Errorf("Begin(0): File(a) is past the cap (%v) but OverCap(a, full) = false", f.Err)
	}
	b.Done()
	if b.OverCap("a", true) != true {
		t.Errorf("Begin(0), after Done: the build placed a past the cap but OverCap(a, patch) = false")
	}
}
