package changeset_test

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// skewGit runs first right after git's first list, and second right
// before its second list.
type skewGit struct {
	changeset.GitList
	first, second func()
	lists         int
}

func (g *skewGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	if g.lists++; g.lists == 2 && g.second != nil {
		g.second()
	}
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if g.lists == 1 && g.first != nil {
		g.first()
	}
	return wl, err
}

// Hunt of TestConcurrentWriter's "a state that never existed". A writer
// writes a.txt, then z.txt, over and over. After git's first list it
// writes z.txt (late: read again after a re-list). a.txt was read before
// that and is not late; the writer then writes a.txt before the re-list.
// z.txt's second read is settled (written before the re-list began); a.txt
// is never looked at again. The load is clean and shows a.txt at 0 and
// z.txt at 1: z at 1 means a was already 1.
func TestHuntConcWriterSettledEarlyFileGoesStale(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("z.txt", "base\n")
	f.commit()
	f.write("a.txt", "0\n")
	f.write("z.txt", "0\n")
	time.Sleep(20 * time.Millisecond) // both written well before the first list
	g := &skewGit{GitList: gitsource.Git,
		first:  func() { f.write("z.txt", "1\n") },
		second: func() { f.write("a.txt", "1\n") }}
	f.opts.MaxScans = 3
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	if g.lists < 2 {
		t.Fatalf("git listed %d times: no re-list", g.lists)
	}
	if cs.Torn {
		return
	}
	a, z := fileAt(cs, "a.txt"), fileAt(cs, "z.txt")
	if a != nil && z != nil && string(a.New.Data) == "0\n" && string(z.New.Data) == "1\n" {
		t.Errorf("clean load shows a.txt at 0 and z.txt at 1, a state that never existed: %q", rows(cs))
	}
}
