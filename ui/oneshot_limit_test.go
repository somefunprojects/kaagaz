package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// The one-shot's limit is 60 s in production: nothing but a test writes it.
func TestOneshotLimitIs60s(t *testing.T) {
	if reviewTextOnceLimit != 60*time.Second {
		t.Fatalf("reviewTextOnceLimit = %v, want 60s", reviewTextOnceLimit)
	}
}

// A load that uses the whole (shortened) limit answers NOT CHECKED, as the
// 60 s case does, and in well under a second. Not parallel: it writes a
// package variable and restores it.
func TestOneshotLimitShortLoadAnswersNotChecked(t *testing.T) {
	was := reviewTextOnceLimit
	reviewTextOnceLimit = 150 * time.Millisecond
	t.Cleanup(func() { reviewTextOnceLimit = was })

	const vroot = "/remote/oneshot-limit"
	cs0, _ := makeSyntheticRemoteCS(vroot)
	l0, err := ledger.Build(cs0)
	if err != nil {
		t.Fatal(err)
	}
	store := reviewdoc.NewMemStore()
	sess, err := reviewdoc.Open(store, l0, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range sess.Doc().Items {
		if err := sess.Mark(it.Content); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	var looks atomic.Int32
	w, err := NewEmpty(Config{
		Root: vroot, RootCanonical: true, Remote: true, AutoBase: true,
		Layout: LayoutFile, Font: testFont(), Book: book, Marks: store,
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			<-ctx.Done() // the load uses the whole limit
			cs, f := makeSyntheticRemoteCS(vroot)
			return cs, f, nil
		},
		ReviewMoved: func(context.Context, *changeset.ChangeSet) (string, error) {
			looks.Add(1)
			return "", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	ctl := NewControl(w, wire.NewHub(nil))

	start := time.Now()
	v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	took := time.Since(start)
	if err != nil {
		t.Fatalf("ctl.Show: %v", err)
	}
	if want := oneshotHead(w, true); oneshotFirst(v.Text) != want {
		t.Fatalf("first line = %q (looks=%d), want %q:\n%s", oneshotFirst(v.Text), looks.Load(), want, v.Text)
	}
	if looks.Load() != 0 {
		t.Fatalf("looks = %d, want 0 (the limit was gone before the look)", looks.Load())
	}
	if took >= time.Second {
		t.Fatalf("answer took %v, want well under 1s with a 150ms limit", took)
	}
}
