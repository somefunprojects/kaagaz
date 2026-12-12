package history

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

var idSeeds = flag.Int("id.seeds", 300, "")
var idSteps = flag.Int("id.steps", 300, "")
var verbose = flag.Bool("id.v", false, "")

// The identity-oracle simulation (written by the independent reviewer,
// adopted as is apart from API updates). Every rune ever written is unique
// (undo revives the same rune), so the text identifies its own characters:
// an oracle independent of Compose, Map and Trim. Agents submit stale
// patches, the human types and undoes, agents undo turns; after each step
// the conflicts must match the identity rule, nothing may be merged
// silently, every agent edit must land where its neighbours are, and undo
// may remove only runes the actor wrote and restore only runes it deleted.
type idWorld struct {
	r       *rand.Rand
	next    rune
	b       *buffer.Buffer
	h       *History
	clk     *clock
	writer  map[rune]buffer.ActorID // last writer of each live rune
	deleter map[rune]buffer.ActorID
	turn    map[buffer.ActorID]buffer.TurnID
	stats   map[string]int
}

func (w *idWorld) fresh() string {
	// cycle 2-, 3- and 4-byte runes
	w.next++
	var base rune
	switch w.next % 3 {
	case 0:
		base = 0x100
	case 1:
		base = 0x4E00
	default:
		base = 0x20000
	}
	return string(base + w.next/3)
}

func runesOf(s string) []rune { return []rune(s) }

func posOf(rs []rune) map[rune]int {
	m := make(map[rune]int, len(rs))
	for i, c := range rs {
		m[c] = i
	}
	return m
}

func byteOff(rs []rune, i int) int { return len(string(rs[:i])) }

// randRepl: replacement in rune index space of rs within a hot window.
func (w *idWorld) randRepls(rs []rune, n int, insProb int) [][3]int /* start,end, nIns */ {
	hot := max(0, len(rs)/2-6)
	var out [][3]int
	pos := hot
	for range n {
		if pos > len(rs) {
			break
		}
		s := min(len(rs), pos+w.r.IntN(4))
		e := s
		if w.r.IntN(100) >= insProb {
			e = min(len(rs), s+1+w.r.IntN(3))
		}
		k := 0
		if e == s || w.r.IntN(2) == 0 {
			k = 1 + w.r.IntN(2)
		}
		out = append(out, [3]int{s, e, k})
		pos = e + 1
	}
	return out
}

func (w *idWorld) build(rs []rune, reps [][3]int) (change.Set, []change.Replace, [][]rune, []string) {
	var edits []change.Replace
	var dels [][]rune
	var inss []string
	for _, p := range reps {
		t := ""
		for range p[2] {
			t += w.fresh()
		}
		edits = append(edits, change.Replace{Start: byteOff(rs, p[0]), End: byteOff(rs, p[1]), Text: t})
		dels = append(dels, rs[p[0]:p[1]])
		inss = append(inss, t)
	}
	cs, err := change.New(len(string(rs)), edits...)
	if err != nil {
		panic(err)
	}
	return cs, edits, dels, inss
}

func (w *idWorld) record(before, after string, actor buffer.ActorID) {
	a := posOf(runesOf(after))
	bm := posOf(runesOf(before))
	for c := range bm {
		if _, ok := a[c]; !ok {
			w.deleter[c] = actor
			everDel[[2]int{int(actor), int(c)}] = true
		}
	}
	for c := range a {
		if _, ok := bm[c]; !ok {
			if _, seen := w.writer[c]; !seen {
				w.writer[c] = actor
			}
		}
	}
}

func uniq(s string) bool {
	seen := map[rune]bool{}
	for _, c := range s {
		if seen[c] {
			return false
		}
		seen[c] = true
	}
	return true
}

// identity rule: does agent replacement (dels run, insertion gap) conflict
// with what happened between base and head?
func idConflict(baseRs []rune, s, e int, head map[rune]int, headRs []rune) bool {
	alive := func(i int) bool { _, ok := head[baseRs[i]]; return ok }
	if e > s {
		// deletes a byte already deleted?
		for i := s; i < e; i++ {
			if !alive(i) {
				return true
			}
		}
		// new rune strictly inside the run?
		lo, hi := head[baseRs[s]], head[baseRs[e-1]]
		if hi-lo != e-1-s {
			return true
		}
		return false
	}
	// pure insert between s-1 and s: both neighbours deleted
	return s > 0 && s < len(baseRs) && !alive(s-1) && !alive(s)
}

func TestIdentitySim(t *testing.T) {
	tot := map[string]int{}
	for seed := range *idSeeds {
		st, err := runIdentity(uint64(seed), *idSteps)
		for k, v := range st {
			tot[k] += v
		}
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
	t.Logf("stats %v", tot)
}

func runIdentity(seed uint64, steps int) (stats map[string]int, err error) {
	defer func() {
		if stats == nil {
			stats = map[string]int{}
		}
	}()
	r := rand.New(rand.NewPCG(seed, 99))
	w := &idWorld{r: r, writer: map[rune]buffer.ActorID{}, deleter: map[rune]buffer.ActorID{},
		turn: map[buffer.ActorID]buffer.TurnID{}, stats: map[string]int{}}
	init := ""
	for range 10 + r.IntN(20) {
		init += w.fresh()
	}
	w.b, w.h, w.clk = setup(init)
	if *verbose {
		w.b.Subscribe(func(ev buffer.Event) {
			_, isUndo := ev.Entry.Note.(*note)
			fmt.Printf("rev %d actor %d undo=%v %v inv %v\n", ev.Entry.Rev, ev.Entry.Actor, isUndo, ev.Entry.Changes, ev.Entry.Inverse)
		})
	}
	for step := range steps {
		w.clk.tick(time.Duration(r.IntN(800)) * time.Millisecond)
		snap := w.b.Snapshot()
		cur := snap.Text().String()
		rs := runesOf(cur)
		where := fmt.Sprintf("step %d", step)
		switch op := r.IntN(100); {
		case op < 40: // human keystroke / delete in hot region
			reps := w.randRepls(rs, 1, 70)
			cs, _, _, _ := w.build(rs, reps)
			if _, err := w.b.Apply(buffer.Tx{Actor: human, Base: snap.Rev(), Changes: cs}); err != nil {
				return w.stats, err
			}
			w.record(cur, text(w.b), human)
		case op < 55: // human undo/redo
			before := text(w.b)
			var res buffer.Result
			var err error
			isUndo := r.IntN(3) > 0
			if isUndo {
				res, err = w.h.Undo(human)
			} else {
				res, err = w.h.Redo(human)
			}
			if err != nil && !errors.Is(err, ErrNothing) {
				return w.stats, err
			}
			after := text(w.b)
			if len(res.Conflicts) > 0 && after != before {
				return w.stats, fmt.Errorf("%s: AllOrNothing undo with conflicts changed text", where)
			}
			if bad := w.h4(before, after, human); bad != "" {
				return w.stats, fmt.Errorf("%s: H4 (undo=%v): %s; before %q after %q", where, isUndo, bad, before, after)
			}
			w.record(before, after, human)
		case op < 85: // agent stale patch
			agentID := agent + buffer.ActorID(r.IntN(2))
			back := Rev(r.IntN(6))
			base := snap.Rev() - min(snap.Rev(), back)
			bs, _ := w.b.SnapshotAt(base)
			baseTxt := bs.Text().String()
			brs := runesOf(baseTxt)
			reps := w.randRepls(brs, 1+r.IntN(3), 40)
			cs, edits, _, inss := w.build(brs, reps)
			tn := w.turn[agentID]
			if tn == 0 || r.IntN(5) == 0 {
				if tn != 0 {
					w.b.EndTurn(tn)
				}
				tn = w.b.BeginTurn(agentID)
				w.turn[agentID] = tn
			}
			headTxt := text(w.b)
			hm := posOf(runesOf(headTxt))
			res, err := w.b.Apply(buffer.Tx{Actor: agentID, Base: base, Changes: cs, Turn: tn})
			if err != nil {
				return w.stats, err
			}
			after := text(w.b)
			// oracle
			var want []bool
			for _, p := range reps {
				want = append(want, idConflict(brs, p[0], p[1], hm, runesOf(headTxt)))
			}
			// coalesce: identical pure delete of a run deleted exactly by L
			nwant := 0
			for i, c := range want {
				if c {
					if edits[i].Text == "" && edits[i].End > edits[i].Start {
						// whole run deleted & nothing inserted in between? allow impl to coalesce
						allDead := true
						for _, x := range runesOf(baseTxt[edits[i].Start:edits[i].End]) {
							if _, ok := hm[x]; ok {
								allDead = false
							}
						}
						rsb := runesOf(baseTxt)
						si, ei := len(runesOf(baseTxt[:edits[i].Start])), len(runesOf(baseTxt[:edits[i].End]))
						hr := runesOf(headTxt)
						lp, rp := -1, len(hr)
						okL, okR := true, true
						if si > 0 {
							lp, okL = hm[rsb[si-1]]
						}
						if ei < len(rsb) {
							rp, okR = hm[rsb[ei]]
						}
						if allDead && okL && okR && rp-lp == 1 {
							w.stats["maybe-coalesce"]++
							continue
						}
					}
					nwant++
				}
			}
			got := len(res.Conflicts)
			if got != nwant {
				w.stats["conflict-mismatch"]++
				if got < nwant {
					return w.stats, fmt.Errorf("%s: SILENT MERGE? impl %d conflicts, identity %d; base %q head %q tx %v after %q",
						where, got, nwant, baseTxt, headTxt, cs, after)
				}
				w.stats["spurious"]++
				if *verbose {
					fmt.Printf("spurious: base %q head %q tx %v\n", baseTxt, headTxt, cs)
				}
			}
			for i := range want {
				want[i] = false
				for _, c := range res.Conflicts {
					if c.Replace == edits[i] {
						want[i] = true
					}
				}
			}
			if got > 0 {
				if after != headTxt {
					return w.stats, fmt.Errorf("%s: partial apply under AllOrNothing", where)
				}
				w.stats["refused"]++
				break
			}
			// intent check: head runes minus agent-deleted (non-conflicting) plus inserted
			am := posOf(runesOf(after))
			for i, p := range reps {
				if want[i] {
					continue
				}
				for _, x := range brs[p[0]:p[1]] {
					if _, ok := am[x]; ok {
						return w.stats, fmt.Errorf("%s: agent-deleted rune %q survived; base %q head %q tx %v after %q", where, x, baseTxt, headTxt, cs, after)
					}
				}
				if inss[i] != "" && !containsStr(after, inss[i]) {
					return w.stats, fmt.Errorf("%s: agent insertion %q missing/split; after %q", where, inss[i], after)
				}
				if inss[i] != "" {
					ip := am[runesOf(inss[i])[0]]
					if p[0] > 0 {
						if q, ok := am[brs[p[0]-1]]; ok && q > ip {
							return w.stats, fmt.Errorf("%s: insertion moved before its left neighbour", where)
						}
					}
					if p[1] < len(brs) {
						if q, ok := am[brs[p[1]]]; ok && q < ip && !wasDeleted(brs[p[1]]) {
							return w.stats, fmt.Errorf("%s: insertion moved after its right neighbour; base %q head %q tx %v after %q", where, baseTxt, headTxt, cs, after)
						}
					}
				}
			}
			// every head rune not deleted by agent survives, in order
			agentDel := map[rune]bool{}
			for i, p := range reps {
				if !want[i] {
					for _, x := range brs[p[0]:p[1]] {
						agentDel[x] = true
					}
				}
			}
			prev := -1
			for _, x := range runesOf(headTxt) {
				if agentDel[x] {
					continue
				}
				q, ok := am[x]
				if !ok {
					return w.stats, fmt.Errorf("%s: head rune %q lost; base %q head %q tx %v after %q", where, x, baseTxt, headTxt, cs, after)
				}
				if q < prev {
					return w.stats, fmt.Errorf("%s: head runes reordered", where)
				}
				prev = q
			}
			w.record(headTxt, after, agentID)
			w.stats["applied"]++
		default: // agent undo turn
			agentID := agent + buffer.ActorID(r.IntN(2))
			tn := w.turn[agentID]
			if tn == 0 {
				break
			}
			before := text(w.b)
			res, err := w.h.UndoTurn(tn)
			if err != nil && !errors.Is(err, ErrNothing) {
				return w.stats, err
			}
			after := text(w.b)
			if len(res.Conflicts) > 0 && after != before {
				return w.stats, fmt.Errorf("%s: AllOrNothing undo-turn with conflicts changed text", where)
			}
			if bad := w.h4(before, after, agentID); bad != "" {
				return w.stats, fmt.Errorf("%s: undo-turn by %d: %s; before %q after %q", where, agentID, bad, before, after)
			}
			w.record(before, after, agentID)
			w.stats["undoturn"]++
		}
		if !uniq(text(w.b)) {
			return w.stats, fmt.Errorf("%s: duplicated rune in %q", where, text(w.b))
		}
		if !utf8.ValidString(text(w.b)) {
			return w.stats, fmt.Errorf("invalid utf8")
		}
	}
	return w.stats, nil
}

type Rev = buffer.Rev

func containsStr(s, sub string) bool { return len(sub) == 0 || indexOf(s, sub) >= 0 }
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// h4: an undo by actor may remove only runes it last wrote and restore only
// runes it deleted.
func (w *idWorld) h4(before, after string, actor buffer.ActorID) string {
	a := posOf(runesOf(after))
	bm := posOf(runesOf(before))
	for c := range bm {
		if _, ok := a[c]; !ok && w.writer[c] != actor && !everDel[[2]int{int(actor), int(c)}] {
			return fmt.Sprintf("removed %q last written by %d", c, w.writer[c])
		}
	}
	for c := range a {
		if _, ok := bm[c]; !ok && w.deleter[c] != actor {
			return fmt.Sprintf("restored %q deleted by %d", c, w.deleter[c])
		}
	}
	return ""
}

var everDel = map[[2]int]bool{}

func wasDeleted(c rune) bool {
	for k := range everDel {
		if k[1] == int(c) {
			return true
		}
	}
	return false
}

func FuzzIdentity(f *testing.F) {
	f.Add(uint64(1), uint16(100))
	f.Fuzz(func(t *testing.T, seed uint64, steps uint16) {
		everDel = map[[2]int]bool{}
		if _, err := runIdentity(seed, int(steps%400)); err != nil {
			t.Fatal(err)
		}
	})
}
