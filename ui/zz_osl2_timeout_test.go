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

// BIG: When loadReviewSpec finishes right as reviewTextOnce's 60 s runCtx
// deadline expires (e.g., changeset.Load finishes just before 60 s and
// ledger.Build/reviewdoc.Open, which take no ctx, finish just after) while the
// caller's ctx has not expired, runCtx.Err() != nil causes line 125 to skip the
// look with looked=false, and finishOnceResult checks only ctx.Err() (nil), so
// kgz review text answers a bare reviewed claim without NOT CHECKED even though
// time ran out and the look did not finish.
func TestZZOsl2LoadUses60sTimeoutAnswersNotChecked(t *testing.T) {
	was := reviewTextOnceLimit
	reviewTextOnceLimit = 150 * time.Millisecond
	t.Cleanup(func() { reviewTextOnceLimit = was })

	const vroot = "/remote/osl2-60s-timeout"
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

	var looks atomic.Int32
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := NewEmpty(Config{
		Root: vroot, RootCanonical: true, Remote: true, AutoBase: true,
		Layout: LayoutFile, Font: testFont(), Book: book, Marks: store,
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			<-ctx.Done()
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

	v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if err != nil {
		t.Fatalf("ctl.Show: %v", err)
	}
	wantHead := oneshotHead(w, true)
	if first := oneshotFirst(v.Text); first != wantHead {
		t.Fatalf("first line = %q (looks=%d), want %q — bare reviewed answer after 60s timeout skipped look:\n%s",
			first, looks.Load(), wantHead, v.Text)
	}
}
