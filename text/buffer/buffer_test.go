package buffer

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// frozenSnap is a snapshot and what it held when taken.
type frozenSnap struct {
	s    *Snapshot
	text string
	rev  Rev
}

func (f frozenSnap) check(t *testing.T, where string) {
	t.Helper()
	if f.s.Text().String() != f.text || f.s.Rev() != f.rev {
		t.Fatalf("%s: snapshot of rev %d changed", where, f.rev)
	}
}

// TestLogModel checks B1-B4 against a model holding the text of every
// revision: random edits at the head and stale transactions under both
// policies, with every entry, SnapshotAt, ChangesSince and old snapshot
// checked after every step.
func TestLogModel(t *testing.T) {
	seeds := 200
	if testing.Short() {
		seeds = 20
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { runLogModel(t, uint64(seed), 150) })
	}
}

func runLogModel(t *testing.T, seed uint64, steps int) {
	r := rand.New(rand.NewPCG(seed, 11))
	texts := []string{randText(r, r.IntN(40))}
	b := New(rope.FromString(texts[0]), Options{})
	var events []Event
	b.Subscribe(func(ev Event) { events = append(events, ev) })
	var olds []frozenSnap
	var unpins []func()
	for step := range steps {
		where := fmt.Sprintf("seed %d step %d", seed, step)
		head := Rev(len(texts) - 1)
		before := b.Snapshot()
		nEvents := len(events)
		base := head
		if r.IntN(2) == 0 {
			base = Rev(r.IntN(len(texts)))
		}
		if r.IntN(10) == 0 {
			unpin, err := b.Pin(Rev(r.IntN(len(texts))))
			if err != nil {
				t.Fatalf("%s: Pin: %v", where, err)
			}
			unpins = append(unpins, unpin)
		}
		if len(unpins) > 0 && r.IntN(10) == 0 {
			i := r.IntN(len(unpins))
			unpins[i]()
			unpins[i]() // idempotent
			unpins = slices.Delete(unpins, i, i+1)
		}
		cs := randSet(r, texts[base])
		tx := Tx{Actor: ActorID(r.IntN(3)), Base: base, Changes: cs}
		res, err := b.Apply(tx)
		if err != nil {
			t.Fatalf("%s: Apply: %v", where, err)
		}

		// What the model expects.
		baseText := texts[base]
		trimmed := refine(cs, rope.FromString(baseText)).Edits()
		var l []change.Replace
		if base < head {
			lset := refine(composeSteps(t, before, base), rope.FromString(baseText))
			l = lset.Edits()
		}
		var keep []change.Replace
		var nConflicts int
		wordBad := wordConflictModel(trimmed, cs.Edits(), l, baseText)
		for ti, e := range trimmed {
			dup, bad := false, false
			for _, f := range l {
				dup = dup || e == f && e.End > e.Start
				bad = bad || conflicts(e, f)
			}
			switch {
			case dup:
			case bad || wordBad[ti]:
				nConflicts++
			default:
				keep = append(keep, e)
			}
		}
		if len(res.Conflicts) != nConflicts {
			t.Fatalf("%s: %d conflicts, model %d (tx %v at %d, L %v)", where, len(res.Conflicts), nConflicts, cs, base, l)
		}
		headText := texts[head]
		if nConflicts > 0 || len(keep) == 0 {
			// B4: nothing happened.
			if b.Snapshot() != before || res.Rev != head || len(events) != nEvents {
				t.Fatalf("%s: refused or empty tx changed the buffer", where)
			}
		} else {
			want := merge3(baseText, l, keep) // B3
			if res.Rev != head+1 {
				t.Fatalf("%s: rev %d, want %d", where, res.Rev, head+1)
			}
			if got := b.Snapshot().Text().String(); got != want {
				t.Fatalf("%s: head %q\nwant %q\n(base %q, L %v, tx %v)", where, got, want, baseText, l, keep)
			}
			if applyNaive(headText, res.Applied) != want {
				t.Fatalf("%s: Result.Applied does not produce the head", where)
			}
			if len(events) != nEvents+1 || events[nEvents].Before != before || events[nEvents].After != b.Snapshot() || events[nEvents].Entry.Rev != res.Rev {
				t.Fatalf("%s: event not delivered as expected", where)
			}
			texts = append(texts, want)
		}
		for _, c := range res.Conflicts {
			s := b.Snapshot()
			if c.Head != s.Rev() || c.Base != base || c.Current != s.Text().String()[c.Start:c.End] || len(c.By) == 0 {
				t.Fatalf("%s: bad conflict payload %+v", where, c)
			}
		}

		cur := b.Snapshot()
		olds = append(olds, frozenSnap{cur, cur.Text().String(), cur.Rev()})
		// Every entry replays, forwards and backwards.
		for e := range cur.Entries(0) {
			if applyNaive(texts[e.Rev-1], e.Changes) != texts[e.Rev] || applyNaive(texts[e.Rev], e.Inverse) != texts[e.Rev-1] {
				t.Fatalf("%s: entry %d does not replay", where, e.Rev)
			}
		}
		// B2 at a random revision, through the buffer and through the snapshot.
		rv := Rev(r.IntN(len(texts)))
		at, err := b.SnapshotAt(rv)
		if err != nil || at.Text().String() != texts[rv] || at.Rev() != rv {
			t.Fatalf("%s: SnapshotAt(%d) wrong (err %v)", where, rv, err)
		}
		at2, err := cur.At(rv)
		if err != nil || at2.Text().String() != texts[rv] {
			t.Fatalf("%s: Snapshot.At(%d) wrong (err %v)", where, rv, err)
		}
		// Net equals the composition trimmed against the text.
		if rv < cur.Rev() {
			net, err := cur.Net(rv, cur.Rev())
			want := composeSteps(t, cur, rv).Trim(rope.FromString(texts[rv]))
			if err != nil || net.String() != want.String() {
				t.Fatalf("%s: Net(%d) = %v, want %v (err %v)", where, rv, net, want, err)
			}
		}
		since, err := b.ChangesSince(rv)
		if err != nil || applyNaive(texts[rv], since) != cur.Text().String() {
			t.Fatalf("%s: ChangesSince(%d) does not lead to the head (err %v)", where, rv, err)
		}
	}
	// B1: nothing anyone held has changed.
	for _, f := range olds {
		f.check(t, fmt.Sprintf("seed %d end", seed))
	}
}

// composeSteps composes the entries of s after base, independently of
// composeEntries.
func composeSteps(t *testing.T, s *Snapshot, base Rev) change.Set {
	t.Helper()
	var acc change.Set
	first := true
	for e := range s.Entries(base) {
		if first {
			acc, first = e.Changes, false
		} else {
			acc = acc.Compose(e.Changes)
		}
	}
	return acc
}

// TestUntrusted checks that malformed transactions are refused with
// errors, never panics, and change nothing.
func TestUntrusted(t *testing.T) {
	b := New(rope.FromString("héllo\r\nworld"), Options{})
	if _, err := b.Apply(Tx{Changes: mustSet(t, 13, change.Replace{Start: 0, End: 0, Text: "x"})}); err != nil {
		t.Fatal(err)
	}
	head := b.Snapshot()
	turn := b.BeginTurn(2)
	cases := []struct {
		name string
		tx   Tx
		want error
	}{
		{"future base", Tx{Base: 5, Changes: mustSet(t, 14)}, ErrRev},
		{"wrong length", Tx{Base: 1, Changes: mustSet(t, 13)}, change.ErrMismatch},
		{"inside a rune", Tx{Base: 0, Changes: mustSet(t, 13, change.Replace{Start: 2, End: 2, Text: "x"})}, change.ErrMismatch},
		{"bad group hint", Tx{Base: 1, Group: 9, Changes: mustSet(t, 14)}, ErrTx},
		{"turn of another actor", Tx{Actor: 3, Base: 1, Turn: turn, Changes: mustSet(t, 14)}, ErrTurn},
		{"unknown turn", Tx{Actor: 2, Base: 1, Turn: 99, Changes: mustSet(t, 14)}, ErrTurn},
	}
	for _, c := range cases {
		res, err := b.Apply(c.tx)
		if !errors.Is(err, c.want) || res.Rev != 1 {
			t.Errorf("%s: got %v (rev %d), want %v", c.name, err, res.Rev, c.want)
		}
	}
	if _, err := change.New(3, change.Replace{Start: 0, End: 0, Text: "\xff"}); !errors.Is(err, change.ErrInvalidText) {
		t.Errorf("invalid UTF-8 text not refused by change.New: %v", err)
	}
	if b.Snapshot() != head {
		t.Error("a refused transaction changed the buffer")
	}
	if err := b.EndTurn(turn); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(Tx{Actor: 2, Base: 1, Turn: turn, Changes: mustSet(t, 14)}); !errors.Is(err, ErrTurn) {
		t.Errorf("closed turn: %v", err)
	}
	if err := b.EndTurn(turn); !errors.Is(err, ErrTurn) {
		t.Errorf("EndTurn twice: %v", err)
	}
	if _, err := b.SnapshotAt(9); !errors.Is(err, ErrRev) {
		t.Errorf("SnapshotAt(future): %v", err)
	}
	if _, err := b.Pin(9); !errors.Is(err, ErrRev) {
		t.Errorf("Pin(future): %v", err)
	}
	if _, err := b.ChangesSince(9); !errors.Is(err, ErrRev) {
		t.Errorf("ChangesSince(future): %v", err)
	}
	for _, p := range []Stamped{{Rev: 9}, {Rev: 0, Off: 14}, {Rev: 0, Off: -1}, {Rev: 0, Off: 2}, {Rev: 0, Bias: 5}} {
		if _, err := head.Resolve(p); err == nil {
			t.Errorf("Resolve(%+v) succeeded", p)
		}
	}
}

func rp(start, end int, text string) change.Replace {
	return change.Replace{Start: start, End: end, Text: text}
}

func mustSet(t *testing.T, n int, edits ...change.Replace) change.Set {
	t.Helper()
	cs, err := change.New(n, edits...)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// TestRebaseExamples pins down the rules of design §4.9 on small cases.
func TestRebaseExamples(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		human     []change.Replace // applied at head first
		agent     []change.Replace // based on rev 0
		want      string
		conflicts int
	}{
		{"disjoint", "aaaa bbbb", []change.Replace{rp(0, 0, "H")}, []change.Replace{rp(5, 9, "B")}, "Haaaa B", 0},
		{"agent after human at same point", "ab", []change.Replace{rp(1, 1, "H")}, []change.Replace{rp(1, 1, "A")}, "aHAb", 0},
		{"touching is fine", "abcd", []change.Replace{rp(0, 2, "X")}, []change.Replace{rp(2, 4, "Y")}, "XY", 0},
		{"overlap conflicts", "abcd", []change.Replace{rp(0, 3, "X")}, []change.Replace{rp(2, 4, "Y")}, "Xd", 1},
		{"insert inside a replaced range", "abcd", []change.Replace{rp(0, 4, "X")}, []change.Replace{rp(2, 2, "Y")}, "X", 1},
		{"human typed inside agent's range", "abcd", []change.Replace{rp(2, 2, "H")}, []change.Replace{rp(0, 4, "Y")}, "abHcd", 1},
		{"identical edits coalesce", "teh cat", []change.Replace{rp(0, 3, "the")}, []change.Replace{rp(0, 3, "the")}, "the cat", 0},
		{"identical insertions are both kept", "x", []change.Replace{rp(0, 0, "import\n")}, []change.Replace{rp(0, 0, "import\n")}, "import\nimport\nx", 0},
		{"identical deletions coalesce", "abcd", []change.Replace{rp(1, 3, "")}, []change.Replace{rp(1, 3, "")}, "ad", 0},
		{"insert before a replaced word", "f(a)", []change.Replace{rp(2, 3, "b")}, []change.Replace{rp(2, 2, "x, ")}, "f(x, b)", 0},
		{"insert after a replaced word", "f(a)", []change.Replace{rp(2, 3, "b")}, []change.Replace{rp(3, 3, ", x")}, "f(b, x)", 0},
		{"replace touching an insertion", "f(a)", []change.Replace{rp(2, 2, "x, ")}, []change.Replace{rp(2, 3, "b")}, "f(x, b)", 0},
		{"whole-file rewrite around a human line", "line1\nline2\nline3\nline4\n", []change.Replace{rp(12, 12, "H")}, []change.Replace{rp(0, 24, "LINE1\nline2\nline3\nLINE4\n")}, "LINE1\nline2\nHline3\nLINE4\n", 0},
		// Trimmed to "d" -> "D", which H does not touch; but both are inside
		// the one word "abcd" the agent restated: a conflict (the front's
		// ruling, 2026-11-24, "two edits inside one word conflict").
		{"rewrite with itself is trimmed, the word is not", "abcd", []change.Replace{rp(2, 2, "H")}, []change.Replace{rp(0, 4, "abcD")}, "abHcd", 1},
		{"rewrite with itself is trimmed away", "ab cd", []change.Replace{rp(1, 1, "H")}, []change.Replace{rp(0, 5, "ab cD")}, "aHb cD", 0},
	}
	for _, c := range cases {
		b := New(rope.FromString(c.text), Options{})
		if _, err := b.Apply(Tx{Actor: 1, Changes: mustSet(t, len(c.text), c.human...)}); err != nil {
			t.Fatal(err)
		}
		res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: mustSet(t, len(c.text), c.agent...)})
		if err != nil {
			t.Fatal(err)
		}
		if got := b.Snapshot().Text().String(); got != c.want || len(res.Conflicts) != c.conflicts {
			t.Errorf("%s: got %q with %d conflicts, want %q with %d", c.name, got, len(res.Conflicts), c.want, c.conflicts)
		}
		for _, cf := range res.Conflicts {
			if !slices.Equal(cf.By, []ActorID{1}) {
				t.Errorf("%s: conflict attributed to %v", c.name, cf.By)
			}
		}
	}
}

// TestConflictPayload checks the payload an agent gets: the contested
// region at the head and its text.
func TestConflictPayload(t *testing.T) {
	b := New(rope.FromString("func f() {\n\treturn 1\n}\n"), Options{})
	// Human changes "1" to "42"; agent, from rev 0, rewrites the return.
	if _, err := b.Apply(Tx{Actor: 1, Changes: mustSet(t, 23, change.Replace{Start: 19, End: 20, Text: "42"})}); err != nil {
		t.Fatal(err)
	}
	res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: mustSet(t, 23, change.Replace{Start: 12, End: 20, Text: "return 2"})})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	c := res.Conflicts[0]
	// The hunk is reported trimmed: "return 1" -> "return 2" is "1" -> "2".
	want := Conflict{Hunk: Hunk{0, change.Replace{Start: 19, End: 20, Text: "2"}}, Head: 1, Start: 19, End: 21, Current: "42", By: []ActorID{1}}
	if fmt.Sprint(c) != fmt.Sprint(want) {
		t.Errorf("got  %+v\nwant %+v", c, want)
	}
}
