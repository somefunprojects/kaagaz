package testrig

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// slowStore is a store whose reads of one file take a while: a loaded
// machine, without hold-read.
type slowStore struct {
	filestore.Store
	suffix string
	d      time.Duration
}

func (s slowStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if strings.HasSuffix(filepath.ToSlash(name), s.suffix) {
		time.Sleep(s.d)
	}
	return s.Store.Read(ctx, name)
}

// rev5-fl2-box. Only mb probes and the mb verbs that press painted things
// let reads land first (mbSettled); the other steps do not. A step that
// acts on the multibuffer's caret right after mb-open (type, key, click,
// and frame-is, code, caret-in among the probes) still sees whichever read
// came back first: once both reads landed, "type" goes into c.go's excerpt
// (the caret nobody moved is the first excerpt's); before, it goes to
// d.go's excerpt or nowhere, by the machine's load (c.go slowed here; it
// fails without the slowing too, the type landing before any read). The
// class of the mb-fold flake, outside the mb probes.
func TestZZRev5TypeAfterMbOpenDoesNotDependOnLoad(t *testing.T) {
	sc, err := ParseText("zz-rev5-type-after-open.txt", `size 120 30
loop a.go
mb-open c.go:5-7 d.go:2-3
type "X"
expect doc c.go ~ "Xline 5"
expect doc d.go !~ "X"

-- a.go --
package a
-- c.go --
line 1
line 2
line 3
line 4
line 5
line 6
-- d.go --
d line 1
d line 2
d line 3
`)
	if err != nil {
		t.Fatal(err)
	}
	g := newReadGate()
	g.Store = slowStore{Store: g.Store, suffix: "/c.go", d: 300 * time.Millisecond}
	r := &run{t: t, sc: sc, o: Options{WaitFor: 5 * time.Second}, dir: t.TempDir(), cols: 100, rows: 30, clock: time.Now(), gate: g}
	defer r.close()
	for _, l := range sc.Lines {
		if err := r.do(l); err != nil {
			t.Fatalf("%s:%d: %s\n%v\nframe:\n%s", sc.Path, l.N, l.Raw, err, r.dump())
		}
	}
}
