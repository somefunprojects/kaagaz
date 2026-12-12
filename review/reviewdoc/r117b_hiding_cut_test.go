package reviewdoc

import (
	"context"
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// R117 B hiding #4 (front's ruling): "and N more" is never tickable to
// Done, at any count. Through git's list as the review loads, with a small
// cap (MaxNewFiles 3): every item that can be ticked is ticked, and the
// review is not done. Without the cut the same ticks make it done (the
// test is not vacuous).
func TestR117bHidingCutIsNeverDone(t *testing.T) {
	for _, tc := range []struct {
		max  int
		done bool
	}{{3, false}, {0, true}} {
		t.Run(fmt.Sprint("MaxNewFiles=", tc.max), func(t *testing.T) {
			dir, base := zzHidRepo(t, map[string]string{"a.txt": "a\n"}, nil)
			zzHidWrite(t, dir, "a.txt", "a, edited\n")
			for i := range 8 {
				zzHidWrite(t, dir, fmt.Sprintf("n%d.txt", i), fmt.Sprintf("new %d\n", i))
			}
			cs, err := changeset.Load(context.Background(), dir, base, "",
				changeset.Options{Git: gitsource.Git, BaseBlobs: gitguard.Blobs, MaxNewFiles: tc.max})
			if err != nil {
				t.Fatal(err)
			}
			s, err := Open(NewMemStore(), build(t, gounits.Split(cs)), Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range s.Doc().Items {
				if it.State != Unmarkable {
					if err := s.Mark(it.Content); err != nil {
						t.Fatalf("mark %v: %v", it.Content, err)
					}
				}
			}
			if p := s.Doc().Progress(); p.Done() != tc.done {
				t.Errorf("every tickable item ticked: Done %v, want %v (%s)", p.Done(), tc.done, p)
			}
		})
	}
}
