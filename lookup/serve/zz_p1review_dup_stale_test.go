package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

type dupWindowLS struct {
	top   string
	calls atomic.Int32
}

func (g *dupWindowLS) Definition(_ context.Context, _ lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	n := g.calls.Add(1)
	hit := lookup.Loc{Path: filepath.Join(g.top, "b.go"), Line: 3, Col: 6}
	if n <= 2 { // call 1: warmup walk; call 2: leg 1 fast
		return lookup.Answer{Locs: []lookup.Loc{hit}}, nil
	}
	// call 3 (confirm re-ask): duplicate locations while b.go shifts on disk
	// (FedMoved) and another hit is dropped in a gitignored file (Dropped=1, Outside=0).
	_ = os.WriteFile(filepath.Join(g.top, "b.go"), []byte("package p\n\n\nfunc Helper() {}\n"), 0o644)
	return lookup.Answer{Locs: []lookup.Loc{
		hit, hit,
		{Path: filepath.Join(g.top, "ignored.go"), Line: 3, Col: 6},
	}}, nil
}

func (*dupWindowLS) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

// TestZZP1ReviewWindowDuplicateFedMovedConfirmSilentlyAccepted proves end-to-end
// in a real window that when confirm's re-ask returns duplicate locations for the
// same place alongside FedMoved + Dropped=1 (gitignored), index/lookup/service.go:168
// skips its guard (len(again.Hits) == 2 != 1), ui/definition.go:475 deduplicates
// them down to 1 hit, and ui/defconfirm.go:105 silently confirms the stale jump!
func TestZZP1ReviewWindowDuplicateFedMovedConfirmSilentlyAccepted(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{
		".gitignore": "ignored.go\n",
		"ignored.go": afDef,
		"a.go":       afUse,
		"b.go":       afDef,
		"c.go":       "package p\n\n// v1\n",
	})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	ls := &dupWindowLS{top: r.top}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
	lk := lookupwire.New(lookup.New(ws, ls), f.sync).(lookupwire.Fast)
	r.l.W.SetDefFast(defFastFunc(lk, context.Background()))

	// Warmup (walk-first, establishes Last).
	r.def()
	// Change c.go so the next confirm re-asks gopls (call 3).
	r.disk("c.go", "package p\n\n// v2\n")
	msg := r.def()
	if !strings.Contains(msg, "Stale") {
		t.Fatalf("duplicate FedMoved+Dropped confirm was silently accepted as confirmed: strip=%q (want Stale)", msg)
	}
}

// TestZZP1ReviewWindowTypedOverSymbolKeepsStalePinned reproduces the raw-offset
// bug in ui/defconfirm.go:166-169 (onPlace): after a fast jump to Helper in b.go
// is marked Stale, replacing the selected symbol by typing shorter text ("Foo")
// leaves the caret inside [c.a, c.b], so keepStale keeps pinning "Stale · Helper ..."
// forever past msgFor even though Helper has been edited away.
func TestZZP1ReviewWindowTypedOverSymbolKeepsStalePinned(t *testing.T) {
	var moved atomic.Bool
	r := afWindow(t, func(c lookupwire.Confirm) lookupwire.Confirm {
		return func(ctx context.Context) (wire.LookupResult, bool, error) {
			v, _, err := c(ctx)
			if !moved.Load() {
				return v, true, err
			}
			v.Groups = append([]wire.HitGroup(nil), v.Groups...)
			for i := range v.Groups {
				hs := append([]wire.LookupHit(nil), v.Groups[i].Hits...)
				for j := range hs {
					hs[j].Line = 7
				}
				v.Groups[i].Hits = hs
			}
			return v, false, err
		}
	})
	r.def() // establish Last
	moved.Store(true)
	if msg := r.def(); msg != "Stale · Helper now b.go:7" {
		t.Fatalf("setup stale: %q", msg)
	}
	// Type "Foo" over the selected "Helper": caret lands at c.a+3 <= c.b.
	r.sf.Type("Foo")
	r.frame()
	if !strings.Contains(r.text(), "func Foo() {}") {
		t.Fatalf("expected edit to replace Helper with Foo, got %q", r.text())
	}
	// Advance past msgFor (6s): Stale mark about Helper must not stay pinned.
	r.sf.Frame(time.Now().Add(30 * time.Second))
	r.sf.Frame(time.Now().Add(31 * time.Second))
	if r.shows("Stale") {
		t.Fatalf("Stale mark stayed pinned after user edited over the jumped symbol (strip=%q)", r.l.W.Message())
	}
}

// TestZZP1ReviewWindowZeroHitsConfirmHidesNoneBehindNote reproduces the n==0
// message bug in ui/defconfirm.go:110-111: when confirm finds 0 definitions
// (Fallback == "") in a repo with a gitignored Go file (so Notes carries NoteUnfed),
// cmp.Or(d.said, "no definition found for X") prints NoteUnfed instead of saying
// no definition was found.
func TestZZP1ReviewWindowZeroHitsConfirmHidesNoneBehindNote(t *testing.T) {
	var zero atomic.Bool
	r := afWindow(t, func(c lookupwire.Confirm) lookupwire.Confirm {
		return func(ctx context.Context) (wire.LookupResult, bool, error) {
			if !zero.Load() {
				return c(ctx)
			}
			return wire.LookupResult{
				Layer: wire.LayerGopls,
				Notes: []string{lookup.NoteUnfed + " (1 here)"},
			}, false, nil
		}
	})
	r.def() // establish Last
	zero.Store(true)
	msg := r.def()
	if !strings.Contains(msg, "no definition found") {
		t.Fatalf("0-hit confirm hid 'no definition found' behind informational note: %q", msg)
	}
}

// TestZZP1ReviewWindowEscInOtherFileMarksOldConfirm reproduces the cross-tab
// Esc leak in ui/frame.go:1273 + ui/defconfirm.go:96,116: after a fast jump to
// b.go, the user switches back to a.go while confirm is still running and
// presses Esc in a.go. escConfirm() cancels b.go's old confirm with errConfirmEsc,
// flashing "Stale · Helper · not confirmed: cancelled" in the strip over a.go.
func TestZZP1ReviewWindowEscInOtherFileMarksOldConfirm(t *testing.T) {
	var block atomic.Bool
	entered := make(chan struct{}, 1)
	r := afWindow(t, func(c lookupwire.Confirm) lookupwire.Confirm {
		return func(ctx context.Context) (wire.LookupResult, bool, error) {
			if !block.Load() {
				return c(ctx)
			}
			entered <- struct{}{}
			<-ctx.Done()
			return wire.LookupResult{}, false, ctx.Err()
		}
	})
	r.def() // establish Last
	block.Store(true)
	r.open("a.go")
	r.ask("Helper()")
	r.land()
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("no confirm")
	}
	// User moves away to a.go and presses Esc there.
	r.open("a.go")
	r.key("Escape")
	r.until("confirm ends", func() bool { return !r.l.W.Busy() })
	r.frame()
	if msg := r.l.W.Message(); strings.Contains(msg, "Stale") {
		t.Fatalf("Esc in another file flashed old lookup's cancelled Stale message: %q", msg)
	}
}
