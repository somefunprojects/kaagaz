package testrig

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// hungStore never answers a read of one file (a hung disk), until the
// read's context ends.
type hungStore struct {
	filestore.Store
	suffix string
}

func (s hungStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if strings.HasSuffix(filepath.ToSlash(name), s.suffix) {
		<-ctx.Done()
		return nil, filestore.Identity{}, ctx.Err()
	}
	return s.Store.Read(ctx, name)
}

// A read the scenario does not hold that never lands fails the next step
// by name (ErrReadNeverLanded) within the step's time: it does not hang.
func TestReadThatNeverLandsFailsTheStepByName(t *testing.T) {
	sc, err := ParseText("never-lands.txt", `loop a.go
mb-open c.go:1-1
key down
expect panics == 0

-- a.go --
package a
-- c.go --
c line 1
`)
	if err != nil {
		t.Fatal(err)
	}
	g := newReadGate()
	g.Store = hungStore{Store: g.Store, suffix: "/c.go"}
	r := &run{t: t, sc: sc, o: Options{WaitFor: 300 * time.Millisecond}, dir: t.TempDir(), cols: 100, rows: 30, clock: time.Now(), gate: g}
	defer r.close()
	var got error
	for _, l := range sc.Lines {
		if got = r.do(l); got != nil {
			if l.N != 3 {
				t.Fatalf("line %d failed, want line 3 (the step after mb-open): %v", l.N, got)
			}
			break
		}
	}
	if !errors.Is(got, ErrReadNeverLanded) || !strings.Contains(got.Error(), "c.go") {
		t.Fatalf("the step after a read that never lands: %v, want ErrReadNeverLanded naming c.go", got)
	}
}
