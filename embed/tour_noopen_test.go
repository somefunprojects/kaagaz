package embed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// A refused tour (kgz tour; notes/design/22-tours.md promise 3) sent to an
// embedded editor with no file open opens no file tab, reads no file to
// open one, and is refused in the same words as with a file open (the
// rules of TestZZHydMailboxRestatedTableNoOpen, for the tour kind).
func TestTourRefusedWithNoFileOpen(t *testing.T) {
	fix := newTableNoOpenFixture(t)
	stop := func(text, path string, from, to int) wire.TourPart {
		return wire.TourPart{Text: text, Stop: &wire.Ref{Path: path, Lines: &wire.LineRange{From: from, To: to}}}
	}
	for _, c := range []struct {
		name, want string
		r          wire.ShowRequest
	}{
		{"past_the_end", "the file has", wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: []wire.TourPart{stop("why", "a.go", 1, 1), stop("late", "b.go", 2, 40)}}},
		{"missing", "missing.go", wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: []wire.TourPart{stop("why", "missing.go", 1, 1)}}},
		{"overlap", "overlaps", wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: []wire.TourPart{stop("a", "a.go", 1, 3), stop("b", "a.go", 3, 4)}}},
		{"no_title", "no title", wire.ShowRequest{Kind: wire.ShowTour, Tour: []wire.TourPart{stop("why", "a.go", 1, 1)}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var errs [2]error
			for i, open := range []bool{false, true} {
				r := newRig(t, Options{Root: fix.root})
				l := inproc.Listen("tour-noopen")
				if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "ws-1", Lookups: LookupIndex}); err != nil {
					t.Fatal(err)
				}
				if open {
					r.open("a.go", Lines{})
				}
				cl, err := dial(t, l, "ws-1", answerWait)
				if err != nil {
					t.Fatal(err)
				}
				var reads diskReads
				reads = observeReads(func() {
					_, errs[i] = answersWithin(t, c.name, func(ctx context.Context) (wire.ViewInfo, error) { return cl.Show(ctx, c.r) })
				})
				if errs[i] == nil || !strings.Contains(errs[i].Error(), c.want) {
					t.Fatalf("open=%v: %v", open, errs[i])
				}
				if open {
					continue
				}
				if ws := r.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
					t.Errorf("a refused tour opened a file tab")
				}
				if p := r.ed.State().Path; p != "" || len(r.h.seen(EvOpened)) != 0 {
					t.Errorf("a refused tour opened tab %q", p)
				}
				if len(reads.openat) != 0 || reads.pread != 0 {
					t.Errorf("a refused tour read files to open them (openat=%v pread=%d)", reads.openat, reads.pread)
				}
			}
			var a, b *wire.Error
			if !errors.As(errs[0], &a) || !errors.As(errs[1], &b) || a.Code != b.Code || a.Msg != b.Msg {
				t.Fatalf("refused differently with and without a file open:\n  %v\n  %v", errs[0], errs[1])
			}
		})
	}
}
