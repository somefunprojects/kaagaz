package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// A layout switch takes the call order only where poll would: from a load
// let in whole (not torn, not a coarse one read again). Neon round 3 on
// t3/review-call-order (zz_callorderreview3_*_test.go) has the first case;
// these are the rest of the attack list.

// tornLoads is heldLoads whose next torn reads (torn) or coarse reads
// (coarse) miss srv/helper.go: torn ones say so (ChangeSet.Torn), coarse
// ones have every diff cut short by the clock.
type tornLoads struct {
	heldLoads
	mu           sync.Mutex
	torn, coarse int
}

func (h *tornLoads) take(n *int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if *n > 0 {
		*n--
		return true
	}
	return false
}

func (h *tornLoads) set(torn, coarse int) {
	h.mu.Lock()
	h.torn, h.coarse = torn, coarse
	h.mu.Unlock()
}

func (h *tornLoads) load(ctx context.Context, server, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
	cs, f, err := h.heldLoads.load(ctx, server, b, o)
	if err != nil {
		return cs, f, err
	}
	torn, coarse := h.take(&h.torn), false
	if !torn {
		coarse = h.take(&h.coarse)
	}
	if torn || coarse {
		cs.Torn = torn
		cs.Files = slices.DeleteFunc(slices.Clone(cs.Files), func(fc *changeset.FileChange) bool {
			return fc.NewPath == "srv/helper.go" || fc.OldPath == "srv/helper.go"
		})
		if coarse {
			for _, fc := range cs.Files {
				fc.Precision = diffcore.Coarse
			}
		}
	}
	return cs, f, nil
}

// tornRig is a layoutFiles review on a host load, with an agent order
// whose one stop is func helper.
type tornRig struct {
	t *testing.T
	h *tornLoads
	w *Workspace
	s *surface
	// before is the call order's keys before the load under test
	before []string
	// dropped: the agent order lost its stop at some frame
	dropped bool
}

func newTornRig(t *testing.T, cfg func(*Config)) *tornRig {
	t.Helper()
	dir := t.TempDir()
	server := filepath.Join(dir, "server")
	base, err := NewScratchWorkspace(server, layoutFiles(1))
	if err != nil {
		t.Fatal(err)
	}
	for p, data := range layoutFiles(2) {
		if err := os.WriteFile(filepath.Join(server, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	h := &tornLoads{}
	c := Config{
		Root: server, Base: base, Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(ctx context.Context, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return h.load(ctx, server, b, o)
		},
	}
	if cfg != nil {
		cfg(&c)
	}
	w, err := New(c, "cmd/main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	inRank(w) // its users switch from the rank and back
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.Run(s.h, CmdReviewPane)
	s.until("initial review", func() bool {
		return !w.Busy() && w.rv.shown != nil && len(w.rv.shown.Items) == 7 && w.rv.order != nil
	})
	return &tornRig{t: t, h: h, w: w, s: s}
}

// agentOrder sets an agent order of one stop, func helper.
func (r *tornRig) agentOrder() {
	r.t.Helper()
	ctl := NewControl(r.w, wire.NewHub(nil))
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{
			Kind: wire.ShowReviewOrder,
			Tour: []wire.TourPart{{Stop: &wire.Ref{Path: "srv/helper.go", Lines: &wire.LineRange{From: 3, To: 3}}}},
		})
		done <- err
	}()
	var err error
	r.s.until("the agent order", func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err != nil {
		r.t.Fatal(err)
	}
	if r.w.rv.agentWalk == nil || r.w.rv.agentWalk.dropped != 0 {
		r.t.Fatalf("premise: agent order %+v", r.w.rv.agentWalk)
	}
	r.before = slices.Clone(r.w.rv.order.keys)
	if !slices.ContainsFunc(r.before, func(k string) bool { return strings.Contains(k, "helper") }) {
		r.t.Fatalf("premise: no helper key in %q", r.before)
	}
}

// hold holds the next load; release is idempotent and runs at cleanup, so
// that a failure never leaves a load held (Close waits for it).
func (r *tornRig) hold() (release func(), entered chan struct{}) {
	rel, entered := r.h.holdNext()
	var once sync.Once
	release = func() { once.Do(rel) }
	r.t.Cleanup(release)
	return release, entered
}

// tornLaid: the session is in the layout chosen, and a torn document
// shown in the call layout has its code in layoutCode's order less func
// helper.
func tornLaid(w *Workspace) bool {
	noHelper := slices.DeleteFunc(slices.Clone(layoutCode), func(d string) bool { return d == "func helper" })
	return w.rv.sessCalls == w.rv.byCalls && (!w.rv.byCalls || slices.Equal(shownCodeDecls(w)[:4], noHelper))
}

// watch notes a dropped agent stop.
func (r *tornRig) watch() {
	if r.w.rv.agentWalk != nil && r.w.rv.agentWalk.dropped > 0 || strings.Contains(r.w.Message(), "no longer on changed lines") {
		r.dropped = true
	}
}

// until runs frames until cond, watching the agent order.
func (r *tornRig) until(what string, cond func() bool) {
	r.t.Helper()
	r.s.until(what, func() bool { r.watch(); return cond() })
	r.watch()
}

// settled waits for everything owed, then fails unless the order and the
// agent walk are the ones before, of the document shown, and that is in
// the layout chosen.
func (r *tornRig) settled(what string) {
	r.t.Helper()
	w := r.w
	r.until(what, func() bool {
		return !w.rv.loading && !w.rv.relaying && !w.rv.again && !w.reviewDirty.Load() && !w.Busy()
	})
	// Busy does not cover the agent walk made again (orderAgain): wait on the walk
	r.until(what+": the agent walk on the call order", func() bool {
		return w.rv.agent == nil || w.rv.agentWalk != nil && w.rv.agentWalk.co == w.rv.order
	})
	settledIn(r.t, w, r.s, what)
	if !slices.Equal(w.rv.order.keys, r.before) {
		r.t.Fatalf("%s: call order\n %q\nwant\n %q", what, w.rv.order.keys, r.before)
	}
	if r.dropped {
		r.t.Fatalf("%s: the agent order dropped its stop", what)
	}
	if w.rv.agentWalk == nil || w.rv.agentWalk.co != w.rv.order {
		r.t.Fatalf("%s: the agent walk is not on the call order", what)
	}
}

// orderUntouched: with the retry of a torn or coarse read held, the call
// order is still the one before.
func (r *tornRig) orderUntouched(what string) {
	r.t.Helper()
	if !slices.Equal(r.w.rv.order.keys, r.before) || r.dropped {
		r.t.Fatalf("%s: call order %q (want %q), agent stop dropped %v", what, r.w.rv.order.keys, r.before, r.dropped)
	}
}

// A torn read (or a coarse one read again) and its clean retry, with
// switches while the read runs and while the retry runs, end in the call
// order and agent walk of the same reads with no switch; and before the
// retry lands, the order is the one before.
func TestTornFixSwitchesDuringTornOrCoarseLoad(t *testing.T) {
	for _, tc := range []struct {
		name             string
		coarse           bool
		during, atRetry  []string
		wantRelaidAtHeld bool
	}{
		{name: "torn_no_switch"},
		{name: "torn_one_switch", during: []string{CmdOrderByCalls}, wantRelaidAtHeld: true},
		{name: "torn_many_switches", during: []string{CmdOrderByCalls, CmdOrderDefault, CmdOrderByCalls}, atRetry: []string{CmdOrderDefault, CmdOrderByCalls}, wantRelaidAtHeld: true},
		{name: "torn_switch_at_retry", atRetry: []string{CmdOrderByCalls}},
		{name: "coarse_no_switch", coarse: true},
		{name: "coarse_switch", coarse: true, during: []string{CmdOrderByCalls}, atRetry: []string{CmdOrderDefault, CmdOrderByCalls}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTornRig(t, nil)
			w, s := r.w, r.s
			r.agentOrder()
			if tc.coarse {
				r.h.set(0, 1)
			} else {
				r.h.set(1, 0)
			}
			release, entered := r.hold()
			w.Run(s.h, CmdReviewReload)
			s.frame()
			<-entered
			release2, entered2 := r.hold() // the retry
			for _, id := range tc.during {
				w.Run(s.h, id)
			}
			release()
			r.until("the retry", func() bool {
				select {
				case <-entered2:
					return !w.rv.relaying
				default:
					return false
				}
			})
			r.orderUntouched("retry held")
			if tc.coarse {
				if w.rv.coarse == 0 || w.rv.sess.Doc().Ledger == w.rv.load {
					t.Fatalf("premise: the coarse read was let in (coarse %d)", w.rv.coarse)
				}
			} else {
				if w.rv.torn == 0 || w.rv.sess.Doc().Ledger != w.rv.load || !w.rv.shown.Progress().Torn {
					t.Fatalf("premise: the torn read is not shown (torn %d)", w.rv.torn)
				}
				if tc.wantRelaidAtHeld && !tornLaid(w) {
					t.Fatalf("premise: the torn document is not relaid: %q", shownCodeDecls(w))
				}
			}
			if w.rv.order.doc.Ledger == w.rv.sess.Doc().Ledger {
				t.Fatal("the call order took the torn or coarse read")
			}
			for _, id := range tc.atRetry {
				w.Run(s.h, id)
			}
			release2()
			r.settled("the retry landed")
		})
	}
}

// A shown document that stays torn (retries spent) and no load running:
// switches leave the call order as it was, and the next whole load keeps
// it, as with no switch.
func TestTornFixSwitchWhileTornShownAtRest(t *testing.T) {
	for _, switches := range [][]string{nil, {CmdOrderByCalls}, {CmdOrderByCalls, CmdOrderDefault, CmdOrderByCalls}} {
		t.Run(strings.Join(append([]string{"switches"}, switches...), "_"), func(t *testing.T) {
			r := newTornRig(t, nil)
			w, s := r.w, r.s
			r.agentOrder()
			r.h.set(100, 0)
			w.Run(s.h, CmdReviewReload)
			r.until("the torn reads at rest", func() bool {
				return !w.rv.loading && !w.rv.again && !w.reviewDirty.Load() && !w.Busy()
			})
			if w.rv.sess.Doc().Ledger != w.rv.load || !w.rv.shown.Progress().Torn {
				t.Fatal("premise: the torn read is not shown")
			}
			for _, id := range switches {
				w.Run(s.h, id)
				r.until(id, func() bool { return !w.rv.relaying && !w.Busy() })
				r.orderUntouched(id)
				if w.rv.order.doc.Ledger == w.rv.load {
					t.Fatalf("%s: the call order took the torn document", id)
				}
				if !tornLaid(w) {
					t.Fatalf("%s: torn document not relaid: %q", id, shownCodeDecls(w))
				}
			}
			r.h.set(0, 0)
			w.Run(s.h, CmdReviewReload)
			r.settled("a whole load after the torn ones")
		})
	}
}

// A whole load shown: a switch remakes the order for the relaid rows (the
// new rule leaves this path as it was).
func TestTornFixSwitchOnWholeLoadRemakesOrder(t *testing.T) {
	r := newTornRig(t, nil)
	w, s := r.w, r.s
	r.agentOrder()
	prev := w.rv.order
	w.Run(s.h, CmdOrderByCalls)
	r.settled("switch")
	if w.rv.order == prev || w.rv.order.doc != w.rv.sess.Doc() {
		t.Fatal("a switch on a whole load did not remake the call order for its rows")
	}
}

// Busy is true at every frame while a reload is owed or running, behind a
// relayout and behind a load (again set while a load runs), and false once
// both have landed; it does not stick.
func TestTornFixBusyWhileReloadOwed(t *testing.T) {
	for _, behind := range []string{"relayout", "load"} {
		t.Run(behind, func(t *testing.T) {
			r := newTornRig(t, nil)
			w, s := r.w, r.s
			loads := w.rv.loads
			want := loads + 1
			release, entered := r.hold()
			if behind == "relayout" {
				w.Run(s.h, CmdOrderByCalls)
				if !w.rv.relaying {
					t.Fatal("premise: no relayout")
				}
				w.Run(s.h, CmdReviewReload)
				release()
			} else {
				w.Run(s.h, CmdReviewReload)
				s.frame()
				<-entered
				w.Run(s.h, CmdReviewReload)
				if !w.rv.again {
					t.Fatal("premise: the second reload is not owed")
				}
				want = loads + 2
				release()
			}
			s.until("the owed load landed", func() bool {
				if w.rv.loads < want && !w.Busy() && !w.Queued() {
					t.Fatalf("idle with a reload owed: loads %d of %d, again %v loading %v relaying %v", w.rv.loads, want, w.rv.again, w.rv.loading, w.rv.relaying)
				}
				return w.rv.loads >= want && !w.Busy()
			})
			for range 5 {
				s.frame()
				if w.Busy() || w.rv.again || w.rv.loads != want {
					t.Fatalf("after the loads: busy %v again %v loads %d (want %d)", w.Busy(), w.rv.again, w.rv.loads, want)
				}
			}
		})
	}
}

// A panic inside Relayout leaves the layout as it was (the choice put back,
// the session's document untouched) and the same command again lays it out.
func TestTornFixRelayoutPanicThenRetry(t *testing.T) {
	var downs []string
	var mu sync.Mutex
	r := newTornRig(t, func(c *Config) {
		c.Strict = false
		c.OnServiceDown = func(service, what string, _ any, _ []byte) {
			mu.Lock()
			downs = append(downs, service+": "+what)
			mu.Unlock()
		}
	})
	w, s := r.w, r.s
	rank := shownCodeDecls(w)
	real, doc := w.rv.sess, w.rv.sess.Doc()
	w.rv.sess = &reviewdoc.Session{} // its Relayout panics (no document)
	w.Run(s.h, CmdOrderByCalls)
	w.rv.sess = real
	s.until("the relayout's end", func() bool { return !w.rv.relaying && !w.Busy() })
	mu.Lock()
	n := len(downs)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("premise: %d panics reported", n)
	}
	if w.rv.byCalls || w.rv.sessCalls || real.Doc() != doc || !slices.Equal(shownCodeDecls(w), rank) {
		t.Fatalf("after a panic: byCalls %v sessCalls %v, document changed %v, shown %q", w.rv.byCalls, w.rv.sessCalls, real.Doc() != doc, shownCodeDecls(w))
	}
	w.Run(s.h, CmdOrderByCalls)
	settledIn(t, w, s, "the retry")
	if !w.rv.byCalls || !w.rv.sessCalls || w.rv.order.doc != real.Doc() {
		t.Fatalf("the retry: byCalls %v sessCalls %v, order of the document %v", w.rv.byCalls, w.rv.sessCalls, w.rv.order.doc == real.Doc())
	}
}
