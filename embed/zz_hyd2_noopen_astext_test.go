package embed

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Show with AsText=true on a non-review kind (ShowFile or ShowRefs) must be
// refused as wire.ErrBadRequest matching Control.Show and must not create a
// workspace or open any file.
func TestZZHyd2NoOpenShowAsTextNonReview(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()

	t.Run("show_file", func(t *testing.T) {
		r, l := serveNoFile(t, Options{Root: localRoot(t)})
		c, err := dial(t, l, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		_, earlyErr := c.Show(ctx, wire.ShowRequest{
			Kind:   wire.ShowFile,
			AsText: true,
			Ref:    wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}},
		})
		if !errors.Is(earlyErr, wire.ErrBadRequest) {
			t.Errorf("Show(ShowFile, AsText: true) err = %v, want ErrBadRequest", earlyErr)
		}
		if r.ed.cl.ws.Load() != nil {
			t.Errorf("Show(ShowFile, AsText: true) created a workspace and opened %q", r.ed.State().Path)
		}
	})

	t.Run("show_refs", func(t *testing.T) {
		root := localRoot(t)
		r1, l1 := serveNoFile(t, Options{Root: root})
		c1, err := dial(t, l1, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		r2, l2 := serveNoFile(t, Options{Root: root})
		c2, err := dial(t, l2, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		r2.open("b.go", Lines{})

		_, earlyErr := c1.Show(ctx, wire.ShowRequest{
			Kind:   wire.ShowRefs,
			AsText: true,
			Text:   "plain prose without refs",
		})
		_, lateErr := c2.Show(ctx, wire.ShowRequest{
			Kind:   wire.ShowRefs,
			AsText: true,
			Text:   "plain prose without refs",
		})
		if !errors.Is(earlyErr, wire.ErrBadRequest) || !errors.Is(lateErr, wire.ErrBadRequest) {
			t.Errorf("Show(ShowRefs, AsText: true): before = %v, after = %v (want both ErrBadRequest)", earlyErr, lateErr)
		}
		if r1.ed.cl.ws.Load() != nil {
			t.Errorf("Show(ShowRefs, AsText: true) created a workspace")
		}
	})
}
