package history

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

var (
	simSeeds    = flag.Int("sim.seeds", 40, "seeds for the deterministic simulation")
	simSteps    = flag.Int("sim.steps", 600, "scheduler steps per deterministic seed")
	simDuration = flag.Duration("sim.duration", 3*time.Second, "wall time of the concurrent simulation")
)

// The simulation: one human typing in bursts with undo and redo, two
// agents submitting patches against stale revisions in turns (some on the
// human's line, so they overlap), undoing whole turns, and everyone adding
// markers. After every step the acting goroutine checks the snapshot it
// sees: its text is the replay of its log from the start, every entry's
// inverse undoes it, its markers are their creation stamps mapped through
// the log, the old snapshots it holds are unchanged, and the human's
// selection (moved by a subscriber) matches a model.

const (
	agentA buffer.ActorID = 2
	agentB buffer.ActorID = 3
)

// world is the state shared by all actors.
type world struct {
	b     *buffer.Buffer
	h     *History
	init  string
	clock func() time.Time

	mu      sync.Mutex
	markers map[marker.ID]stampedMark // every marker ever added, as added
	caret   int                       // the human's caret, as the subscriber keeps it
	sel     selection.Set             // the human's selection; foreign edits move it
	selRev  buffer.Rev
	subRev  buffer.Rev // last revision delivered to onApply
	bad     string     // first invariant violation seen by the subscriber

	stats struct{ applied, conflicts, undos, turnUndos, partial atomic.Int64 }
}

type stampedMark struct {
	rev  buffer.Rev
	mark marker.Mark
}

func newWorld(seed uint64, clock func() time.Time) *world {
	r := rand.New(rand.NewPCG(seed, 1))
	var lines []string
	for i := range 20 + r.IntN(20) {
		lines = append(lines, fmt.Sprintf("line %d: héllo wörld 😀 %s", i, strings.Repeat("x", r.IntN(10))))
	}
	sep := "\n"
	if r.IntN(3) == 0 {
		sep = "\r\n"
	}
	w := &world{init: strings.Join(lines, sep) + sep, clock: clock, markers: map[marker.ID]stampedMark{}}
	w.b = buffer.New(rope.FromString(w.init), buffer.Options{Now: clock})
	w.h = New(w.b, Options{})
	w.sel, _ = selection.New(0, selection.Caret(0))
	w.b.Subscribe(w.onApply)
	return w
}

// onApply moves the human's selection: its own edits carry the caret
// after the inserted text, others' edits move it by selection.Map. A model
// mapping each end naively checks the result.
func (w *world) onApply(ev buffer.Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	e := ev.Entry
	if e.Rev != w.subRev+1 && w.bad == "" {
		w.bad = fmt.Sprintf("subscriber saw rev %d after %d", e.Rev, w.subRev)
	}
	w.subRev = e.Rev
	if e.Rev <= w.selRev {
		return // a click already placed w.sel at or past this revision
	}
	w.selRev = e.Rev
	old := w.sel.Ranges()
	if e.Actor == human {
		p, _ := e.Changes.MapPos(w.sel.Main().Head, rope.Right, change.Simple)
		w.sel, _ = selection.New(0, selection.Caret(p))
		return
	}
	w.sel = w.sel.Map(e.Changes)
	// Model: each range by the rule, written out.
	var want []selection.Range
	for _, rg := range old {
		if rg.Empty() {
			want = append(want, selection.Caret(naivePos(e.Changes, rg.Head, rope.Left)))
			continue
		}
		from, to := naivePos(e.Changes, rg.From(), rope.Right), naivePos(e.Changes, rg.To(), rope.Left)
		from = min(from, to)
		if rg.Head < rg.Anchor {
			from, to = to, from
		}
		want = append(want, selection.Range{Anchor: from, Head: to})
	}
	ws, _ := selection.New(0, want...)
	if !slices.Equal(ws.Ranges(), w.sel.Ranges()) && w.bad == "" {
		w.bad = fmt.Sprintf("selection %v mapped over %v: got %v, want %v", old, e.Changes, w.sel.Ranges(), ws.Ranges())
	}
}

// naivePos maps pos over cs by the closed-region rule.
func naivePos(cs change.Set, pos int, b rope.Bias) int {
	delta := 0
	for _, e := range cs.Edits() {
		if pos < e.Start {
			break
		}
		if pos <= e.End {
			if b == rope.Left {
				return e.Start + delta
			}
			return e.Start + delta + len(e.Text)
		}
		delta += len(e.Text) - (e.End - e.Start)
	}
	return pos + delta
}

// checker verifies snapshots seen by one goroutine.
type checker struct {
	w       *world
	rev     buffer.Rev
	text    string
	held    []heldSnap
	nChecks int
}

type heldSnap struct {
	s    *buffer.Snapshot
	text string
}

func (c *checker) check(where string) error {
	s := c.w.b.Snapshot()
	c.nChecks++
	if s.Rev() < c.rev {
		return fmt.Errorf("%s: revision went back from %d to %d", where, c.rev, s.Rev())
	}
	for e := range s.Entries(c.rev) {
		next := applyNaive(c.text, e.Changes)
		if applyNaive(next, e.Inverse) != c.text {
			return fmt.Errorf("%s: inverse of entry %d does not undo it", where, e.Rev)
		}
		c.text, c.rev = next, e.Rev
	}
	if got := s.Text().String(); got != c.text {
		return fmt.Errorf("%s: text at %d differs from the replay of the log", where, s.Rev())
	}
	if !utf8.ValidString(c.text) {
		return fmt.Errorf("%s: invalid UTF-8", where)
	}
	for _, h := range c.held {
		if h.s.Text().String() != h.text {
			return fmt.Errorf("%s: held snapshot of rev %d changed", where, h.s.Rev())
		}
	}
	if len(c.held) < 8 {
		c.held = append(c.held, heldSnap{s, c.text})
	} else {
		c.held[c.nChecks%8] = heldSnap{s, c.text}
	}
	return c.checkMarkers(s, where)
}

// checkMarkers checks M1 on s: every marker in s is its creation stamp
// mapped through the log, entry by entry, and found there by ID; s holds
// no marker the model does not know.
func (c *checker) checkMarkers(s *buffer.Snapshot, where string) error {
	c.w.mu.Lock()
	all := make(map[marker.ID]stampedMark, len(c.w.markers))
	for id, m := range c.w.markers {
		all[id] = m
	}
	c.w.mu.Unlock()
	present := 0
	for id, sm := range all {
		if _, _, ok := s.Markers().Stamp(id); !ok {
			continue // added after s, or removed
		}
		present++
		if sm.rev > s.Rev() {
			continue // buffer restamped this marker to a newer rev than s
		}
		want := sm.mark
		for e := range s.Entries(sm.rev) {
			want = want.Through(e.Step()) // b-ghost: through the entry, ghosts and all
		}
		if got, ok := s.Marker(id); !ok || got != want.Plain() {
			return fmt.Errorf("%s: Marker(%d) = %+v,%v; model %+v", where, id, got, ok, want)
		}
	}
	if present != s.Markers().Len() {
		return fmt.Errorf("%s: %d known markers in the set, set has %d", where, present, s.Markers().Len())
	}
	return nil
}

// human types in bursts at a caret, moves the caret, deletes, and undoes.
type humanBot struct {
	w              *world
	c              checker
	burst          int
	sleep          bool
	afterAddMarker func() // test hook called after AddMarker, while w.mu is still held
}

func (hb *humanBot) step(r *rand.Rand) error {
	w := hb.w
	if hb.sleep {
		time.Sleep(time.Duration(r.IntN(200)) * time.Microsecond)
	}
	switch op := r.IntN(100); {
	case op < 4:
		res, err := w.h.Undo(human)
		if err != nil && !errors.Is(err, ErrNothing) {
			return err
		}
		w.stats.undos.Add(1)
		if err == nil && !res.Applied.IsEmpty() {
			// H4: the undo deleted only the group's own bytes.
			snap := w.b.Snapshot()
			u, _ := snap.Entry(res.Rev)
			w.h.mu.Lock()
			g := u.Note.(*note).g
			w.h.mu.Unlock()
			if bad := foreignBytes(snap, g.Entries, u); bad != "" {
				return fmt.Errorf("H4: %s", bad)
			}
		}
	case op < 6:
		if _, err := w.h.Redo(human); err != nil && !errors.Is(err, ErrNothing) {
			return err
		}
	case op < 9:
		// Click somewhere: a new caret and the end of the burst.
		w.mu.Lock()
		s := w.b.Snapshot()
		w.sel, _ = selection.New(0, selection.Caret(s.Text().ClipOffset(r.IntN(s.Text().Len()+1), rope.Left)))
		w.selRev = s.Rev()
		w.mu.Unlock()
		hb.burst = 0
	case op < 11:
		hb.addMarker(r)
	default:
		if err := hb.key(r); err != nil {
			return err
		}
	}
	return hb.c.check("human")
}

func (hb *humanBot) addMarker(r *rand.Rand) {
	w := hb.w
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.b.Snapshot()
	a := s.Text().ClipOffset(r.IntN(s.Text().Len()+1), rope.Left)
	mk, err := w.b.AddMarker(marker.Spec{Start: a, End: s.Text().ClipOffset(a+r.IntN(20), rope.Left),
		Layer: marker.Layer(r.IntN(2)), Stick: marker.Stickiness(r.IntN(4)), OnDelete: marker.OnDelete(r.IntN(3))})
	if err == nil {
		if hb.afterAddMarker != nil {
			hb.afterAddMarker()
		}
		rev, stamped, _ := w.b.Snapshot().Markers().Stamp(mk.ID)
		w.markers[mk.ID] = stampedMark{buffer.Rev(rev), stamped}
	}
}

// key types one key at the caret, at the head, retrying if an agent got
// there first.
func (hb *humanBot) key(r *rand.Rand) error {
	w := hb.w
	if hb.burst == 0 {
		hb.burst = 1 + r.IntN(30)
	}
	hb.burst--
	for {
		w.mu.Lock()
		s := w.b.Snapshot()
		caret := w.sel.Main().Head
		rev := w.selRev
		w.mu.Unlock()
		if rev != s.Rev() {
			continue // the subscriber has not caught up with this snapshot yet
		}
		var rp change.Replace
		if r.IntN(8) == 0 && caret > 0 {
			prev := s.Text().ClipOffset(caret-1, rope.Left)
			rp = change.Replace{Start: prev, End: caret} // backspace
		} else {
			rp = change.Replace{Start: caret, End: caret, Text: []string{"a", "b", "é", " ", "\n", "😀", "{", "}"}[r.IntN(8)]}
		}
		cs, err := change.New(s.Text().Len(), rp)
		if err != nil {
			return err
		}
		res, err := w.b.Apply(buffer.Tx{Actor: human, Base: s.Rev(), Changes: cs})
		if err != nil {
			return err
		}
		if len(res.Conflicts) == 0 {
			return nil
		}
	}
}

// agentBot reads the text, thinks for a while (the human keeps typing),
// and submits a patch against what it read, in turns.
type agentBot struct {
	w     *world
	id    buffer.ActorID
	c     checker
	read  *buffer.Snapshot
	turn  buffer.TurnID
	turns []buffer.TurnID
	think int
	sleep bool
}

func (ab *agentBot) step(r *rand.Rand) error {
	w := ab.w
	if ab.sleep {
		time.Sleep(time.Duration(r.IntN(2000)) * time.Microsecond)
	}
	switch {
	case ab.turn == 0:
		ab.turn = w.b.BeginTurn(ab.id)
		ab.read = w.b.Snapshot()
		ab.think = r.IntN(10)
	case ab.think > 0:
		ab.think--
	case r.IntN(6) == 0:
		if err := w.b.EndTurn(ab.turn); err != nil {
			return err
		}
		ab.turns = append(ab.turns, ab.turn)
		ab.turn = 0
	default:
		if err := ab.patch(r); err != nil {
			return err
		}
		ab.read = w.b.Snapshot()
		ab.think = r.IntN(10)
	}
	if len(ab.turns) > 0 && r.IntN(40) == 0 {
		t := ab.turns[r.IntN(len(ab.turns))]
		res, err := w.h.UndoTurn(t)
		if err == nil {
			w.stats.turnUndos.Add(1)
			if len(res.Conflicts) > 0 {
				w.stats.partial.Add(1)
			}
		} else if !errors.Is(err, ErrNothing) {
			return err
		}
	}
	return ab.c.check(fmt.Sprintf("agent %d", ab.id))
}

// patch edits one line of the text the agent read: rewrites it, appends
// to it, or inserts a line after it. Half the time it picks the line the
// human's caret is on, to provoke conflicts.
func (ab *agentBot) patch(r *rand.Rand) error {
	w := ab.w
	text := ab.read.Text()
	line := r.IntN(text.LineCount())
	if r.IntN(2) == 0 {
		w.mu.Lock()
		caret := w.sel.Main().Head
		cur := w.b.Snapshot()
		w.mu.Unlock()
		if st, err := cur.Resolve(buffer.Stamped{Rev: cur.Rev(), Off: min(caret, cur.Text().Len())}); err == nil && st <= text.Len() {
			line = text.OffsetToPoint(text.ClipOffset(st, rope.Left)).Line
		}
	}
	start, end := text.LineStart(line), text.LineEnd(line)
	var rp change.Replace
	switch r.IntN(3) {
	case 0:
		rp = change.Replace{Start: start, End: end, Text: fmt.Sprintf("agent %d rewrote this", ab.id)}
	case 1:
		rp = change.Replace{Start: end, End: end, Text: fmt.Sprintf(" // %d", ab.id)}
	default:
		rp = change.Replace{Start: end, End: end, Text: fmt.Sprintf("%sinserted by %d", ab.read.Format().EOL, ab.id)}
	}
	cs, err := change.New(text.Len(), rp)
	if err != nil {
		return err
	}
	res, err := w.b.Apply(buffer.Tx{Actor: ab.id, Base: ab.read.Rev(), Turn: ab.turn, Changes: cs})
	if err != nil {
		return err
	}
	if len(res.Conflicts) > 0 {
		w.stats.conflicts.Add(1)
		// What an agent would do: check the payload against the head.
		head := w.b.Snapshot()
		for _, c := range res.Conflicts {
			if c.Head > head.Rev() || c.Head == head.Rev() && head.Text().String()[c.Start:c.End] != c.Current {
				return fmt.Errorf("agent %d: conflict payload %+v does not match the head", ab.id, c)
			}
		}
	} else {
		w.stats.applied.Add(1)
	}
	return nil
}

type stepper interface {
	step(r *rand.Rand) error
}

// TestSimulation runs the simulation with a seeded scheduler: one
// goroutine picks which actor steps next, so every run is reproducible
// from its seed.
func TestSimulation(t *testing.T) {
	seeds, steps := *simSeeds, *simSteps
	if testing.Short() {
		seeds, steps = 5, 200
	}
	for seed := range uint64(seeds) {
		clk := newClock()
		w := newWorld(seed, clk.now)
		actors := []stepper{
			&humanBot{w: w, c: checker{w: w, text: w.init}},
			&agentBot{w: w, id: agentA, c: checker{w: w, text: w.init}},
			&agentBot{w: w, id: agentB, c: checker{w: w, text: w.init}},
		}
		r := rand.New(rand.NewPCG(seed, 2))
		for step := range steps {
			clk.tick(time.Duration(r.IntN(300)) * time.Millisecond)
			i := 0
			if r.IntN(10) >= 6 {
				i = 1 + r.IntN(2)
			}
			if err := actors[i].step(r); err != nil {
				t.Fatalf("seed %d step %d: %v", seed, step, err)
			}
			if w.bad != "" {
				t.Fatalf("seed %d step %d: %s", seed, step, w.bad)
			}
		}
		t.Logf("seed %d: rev %d, %d agent patches applied, %d refused, %d human undos, %d turn undos (%d partial)",
			seed, w.b.Snapshot().Rev(), w.stats.applied.Load(), w.stats.conflicts.Load(),
			w.stats.undos.Load(), w.stats.turnUndos.Load(), w.stats.partial.Load())
	}
}

// TestSimulationConcurrent runs the actors on their own goroutines, plus
// readers that hold snapshots, for -sim.duration. Run it with -race. The
// interleaving is the scheduler's, so a failure is reproduced by rerunning
// with the printed seed and hoping (KAAGAZ_SIM_SEED=<seed> sets it); the
// deterministic test covers seeds.
func TestSimulationConcurrent(t *testing.T) {
	d := *simDuration
	if testing.Short() {
		d = 300 * time.Millisecond
	}
	seed := uint64(time.Now().UnixNano())
	if v := os.Getenv("KAAGAZ_SIM_SEED"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			t.Fatalf("KAAGAZ_SIM_SEED=%q: %v", v, err)
		}
		seed = n
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("replay: KAAGAZ_SIM_SEED=%d go test ./text/history -run TestSimulationConcurrent (the interleaving still varies)", seed)
		}
	})
	w := newWorld(seed, time.Now)
	deadline := time.Now().Add(d)
	var wg sync.WaitGroup
	var failed atomic.Value
	run := func(name string, s stepper, sd uint64) {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(sd, 3))
			for time.Now().Before(deadline) && failed.Load() == nil {
				if err := s.step(r); err != nil {
					failed.Store(fmt.Sprintf("%s (seed %d): %v", name, sd, err))
					return
				}
			}
		})
	}
	run("human", &humanBot{w: w, c: checker{w: w, text: w.init}, sleep: true}, seed)
	run("agent A", &agentBot{w: w, id: agentA, c: checker{w: w, text: w.init}, sleep: true}, seed+1)
	run("agent B", &agentBot{w: w, id: agentB, c: checker{w: w, text: w.init}, sleep: true}, seed+2)
	// Readers check snapshots off the writers' goroutines and hold old ones.
	readers := make([]checker, 2)
	for i := range readers {
		readers[i] = checker{w: w, text: w.init}
		c := &readers[i]
		run(fmt.Sprintf("checker %d", i), readerFunc(func(r *rand.Rand) error {
			time.Sleep(time.Duration(r.IntN(1000)) * time.Microsecond)
			return c.check("reader")
		}), seed+10+uint64(i))
	}
	wg.Wait()
	if f := failed.Load(); f != nil {
		t.Fatalf("seed %d: %s", seed, f)
	}
	w.mu.Lock()
	bad := w.bad
	w.mu.Unlock()
	if bad != "" {
		t.Fatalf("seed %d: %s", seed, bad)
	}
	t.Logf("seed %d: %v, rev %d, %d agent patches applied, %d refused, %d human undos, %d turn undos (%d partial), %d reader checks",
		seed, d, w.b.Snapshot().Rev(), w.stats.applied.Load(), w.stats.conflicts.Load(),
		w.stats.undos.Load(), w.stats.turnUndos.Load(), w.stats.partial.Load(), readers[0].nChecks+readers[1].nChecks)
}

type readerFunc func(r *rand.Rand) error

func (f readerFunc) step(r *rand.Rand) error { return f(r) }
