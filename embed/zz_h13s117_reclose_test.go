package embed

import (
	"testing"
)

// TestZZH13S117RecloseAfterRefusal: the close refused at seed 117's step
// 588 while it waited on a.go's own discard reload (h13s117Forced) is the
// only cost: closing again goes through, with nothing off disk.
func TestZZH13S117RecloseAfterRefusal(t *testing.T) {
	if !testing.Short() {
		t.Skip("a forced order of seed 117's; the full run plays seeds unforced")
	}
	var done bool
	var again error
	told, at, err, trace := h13s117Forced(t, func(m *h13Run) {
		done, again = m.closeR95()
	})
	refused := false
	for _, o := range told {
		refused = refused || o.Kind == CloseRefused
	}
	if !refused {
		t.Fatalf("the forced order was not reached: no CloseRefused at 588 (told %+v)", told)
	}
	if err != nil {
		t.Fatalf("seed 117 forced, step %d: %v\n%v", at, err, trace[max(0, len(trace)-2):])
	}
	if !done || again != nil {
		t.Fatalf("closing again after the refusal: closed %v, %v", done, again)
	}
}
