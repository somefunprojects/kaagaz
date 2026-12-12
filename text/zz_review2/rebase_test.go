// Package zz_review2 holds the second independent review's tests. They use
// only exported APIs.
package zz_review2

import (
	"fmt"
	"math/rand/v2"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func mustSet(t testing.TB, n int, e ...change.Replace) change.Set {
	t.Helper()
	cs, err := change.New(n, e...)
	if err != nil {
		t.Fatalf("change.New(%d, %v): %v", n, e, err)
	}
	return cs
}

func applyStr(s string, cs change.Set) string {
	out, _ := cs.Apply(rope.FromString(s))
	return out.String()
}

type sided struct {
	change.Replace
	x bool // the stale side
}

// modelConflict is the stated rule: a common deleted byte, or an insertion
// strictly inside the other's deleted range.
func modelConflict(a, b change.Replace) bool {
	if a.Start == a.End {
		return b.Start < a.Start && a.Start < b.End
	}
	if b.Start == b.End {
		return a.Start < b.Start && b.Start < a.End
	}
	return a.Start < b.End && b.Start < a.End
}

// modelMerge merges non-conflicting edits of both sides: texts go where
// their ranges start, ordered by (start, end), the log side first on ties.
func modelMerge(base string, l, x []change.Replace) string {
	var all []sided
	for _, e := range l {
		all = append(all, sided{e, false})
	}
	for _, e := range x {
		all = append(all, sided{e, true})
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		if a.End != b.End {
			return a.End < b.End
		}
		return !a.x && b.x
	})
	var sb strings.Builder
	k := 0
	for p := 0; p <= len(base); p++ {
		for k < len(all) && all[k].Start == p {
			sb.WriteString(all[k].Text)
			k++
		}
		if p < len(base) {
			del := false
			for _, e := range all {
				if e.Start <= p && p < e.End {
					del = true
				}
			}
			if !del {
				sb.WriteByte(base[p])
			}
		}
	}
	return sb.String()
}

// Every single human edit against every single stale agent edit on a text
// of unique bytes, through Buffer.Apply.
func TestRebaseExhaustiveSingle(t *testing.T) {
	const base = "abcde"
	n := len(base)
	for ls := 0; ls <= n; ls++ {
		for le := ls; le <= n; le++ {
			for _, lt := range []string{"", "L", "LM"} {
				l := change.Replace{Start: ls, End: le, Text: lt}
				if ls == le && lt == "" {
					continue
				}
				for xs := 0; xs <= n; xs++ {
					for xe := xs; xe <= n; xe++ {
						for _, xt := range []string{"", "1", "12"} {
							x := change.Replace{Start: xs, End: xe, Text: xt}
							if xs == xe && xt == "" {
								continue
							}
							b := buffer.New(rope.FromString(base), buffer.Options{})
							if _, err := b.Apply(buffer.Tx{Actor: 1, Changes: mustSet(t, n, l)}); err != nil {
								t.Fatal(err)
							}
							res, err := b.Apply(buffer.Tx{Actor: 2, Base: 0, Changes: mustSet(t, n, x)})
							if err != nil {
								t.Fatal(err)
							}
							got := b.Snapshot().Text().String()
							same := l == x && l.End > l.Start
							wantConflict := modelConflict(l, x) && !same
							switch {
							case same:
								if len(res.Coalesced) != 1 || len(res.Conflicts) != 0 {
									t.Errorf("l=%v x=%v: identical deletion not coalesced: %+v", l, x, res)
								}
							case wantConflict != (len(res.Conflicts) > 0):
								t.Errorf("l=%v x=%v: conflict=%v, want %v (text %q)", l, x, len(res.Conflicts) > 0, wantConflict, got)
							case wantConflict:
								if want := applyStr(base, mustSet(t, n, l)); got != want {
									t.Errorf("l=%v x=%v: conflict changed text to %q", l, x, got)
								}
								c := res.Conflicts[0]
								if c.Current != got[c.Start:c.End] {
									t.Errorf("l=%v x=%v: conflict Current %q is not text[%d:%d] of %q", l, x, c.Current, c.Start, c.End, got)
								}
							default:
								if want := modelMerge(base, []change.Replace{l}, []change.Replace{x}); got != want {
									t.Errorf("l=%v x=%v: merged %q, want %q", l, x, got, want)
								}
							}
						}
					}
				}
			}
		}
	}
}

// A stale agent Tx against a log of several human entries. Invariants that
// need no merge model: with no conflict reported, the agent's text is in
// the result whole, exactly the base bytes it deleted (and the head still
// had) are gone, everything else of the head survives in order; an
// insertion whose two neighbours were both deleted since must conflict; a
// deletion of a byte whose neighbourhood was rewritten must conflict.
func TestRebaseRandomMultiEntry(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const base = "abcdefghij"
	upper := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for iter := range 150000 {
		b := buffer.New(rope.FromString(base), buffer.Options{})
		next := 0
		for range 1 + r.IntN(3) {
			s := b.Snapshot()
			cur := s.Text().String()
			var edits []change.Replace
			pos := 0
			for range 1 + r.IntN(2) {
				if pos > len(cur) {
					break
				}
				st := pos + r.IntN(len(cur)-pos+1)
				en := st + r.IntN(min(3, len(cur)-st)+1)
				txt := ""
				if k := r.IntN(3); k > 0 && next+k < len(upper) {
					txt = upper[next : next+k]
					next += k
				}
				edits = append(edits, change.Replace{Start: st, End: en, Text: txt})
				pos = en + 1
			}
			if _, err := b.Apply(buffer.Tx{Actor: 1, Base: s.Rev(), Changes: mustSet(t, len(cur), edits...)}); err != nil {
				t.Fatal(err)
			}
		}
		head := b.Snapshot().Text().String()
		var xe []change.Replace
		pos, d := 0, 0
		for range 1 + r.IntN(3) {
			if pos > len(base) {
				break
			}
			st := pos + r.IntN(len(base)-pos+1)
			en := st + r.IntN(min(3, len(base)-st)+1)
			txt := ""
			if k := r.IntN(3); k > 0 || st == en {
				txt = strings.Repeat(fmt.Sprint(d), max(k, 1))
				d++
			}
			xe = append(xe, change.Replace{Start: st, End: en, Text: txt})
			pos = en + 2 // keep them apart so New does not merge them
		}
		x := mustSet(t, len(base), xe...)
		res, err := b.Apply(buffer.Tx{Actor: 2, Base: 0, Changes: x})
		if err != nil {
			t.Fatal(err)
		}
		got := b.Snapshot().Text().String()
		fail := func(f string, a ...any) {
			t.Fatalf("iter %d: base %q head %q x=%v -> %q res=%+v: %s", iter, base, head, x, got, res, fmt.Sprintf(f, a...))
		}
		if len(res.Conflicts) > 0 && got != head {
			fail("AllOrNothing with conflicts changed the text")
		}
		bad := map[change.Replace]bool{}
		for _, c := range res.Conflicts {
			bad[c.Replace] = true
			if c.Start < 0 || c.End > len(got) || c.Start > c.End || got[c.Start:c.End] != c.Current {
				fail("conflict region [%d,%d) %q does not match the text", c.Start, c.End, c.Current)
			}
		}
		co := map[change.Replace]bool{}
		for _, c := range res.Coalesced {
			co[c.Replace] = true
		}
		applied := len(res.Conflicts) == 0
		// Expected surviving bytes of head, and the agent texts that landed.
		gone := map[byte]bool{}
		for _, e := range x.Edits() {
			landed := applied && !bad[e] && !co[e]
			if landed {
				for p := e.Start; p < e.End; p++ {
					gone[base[p]] = true
				}
				if e.Text != "" && strings.Count(got, e.Text) != 1 {
					fail("agent text %q not in the result exactly once", e.Text)
				}
			} else if e.Text != "" && strings.Contains(got, e.Text) {
				fail("agent text %q landed though it was reported", e.Text)
			}
			if !bad[e] && !co[e] {
				// Must-conflict checks on what was not reported.
				if e.Start == e.End && e.Start > 0 && e.Start < len(base) &&
					!strings.ContainsRune(head, rune(base[e.Start-1])) && !strings.ContainsRune(head, rune(base[e.Start])) {
					fail("insertion at %d strictly inside deleted text was not a conflict", e.Start)
				}
				for p := e.Start; p < e.End; p++ {
					if !strings.ContainsRune(head, rune(base[p])) {
						fail("deletion of %q, already deleted since the base, was not a conflict or coalesced", base[p])
					}
				}
			}
		}
		var want strings.Builder
		for i := 0; i < len(head); i++ {
			if !gone[head[i]] {
				want.WriteByte(head[i])
			}
		}
		stripped := strings.Map(func(c rune) rune {
			if c >= '0' && c <= '9' {
				return -1
			}
			return c
		}, got)
		if stripped != want.String() {
			fail("without agent text the result is %q, want %q", stripped, want.String())
		}
		// Replaying the log from the opened text gives the head.
		s := b.Snapshot()
		replay := base
		for e := range s.Entries(0) {
			replay = applyStr(replay, e.Changes)
		}
		if replay != got {
			fail("log replay gives %q", replay)
		}
	}
}

// Edge shapes named in the brief, as a table: CRLF, multi-byte, offsets 0
// and len, empty document.
func TestRebaseEdgeTable(t *testing.T) {
	type tc struct {
		name, base string
		human      []change.Replace
		agent      []change.Replace
		want       string
		conflicts  int
		wantErr    bool
	}
	for _, c := range []tc{
		{"both append at len", "ab", []change.Replace{{Start: 2, End: 2, Text: "H"}}, []change.Replace{{Start: 2, End: 2, Text: "A"}}, "abHA", 0, false},
		{"both insert at 0", "ab", []change.Replace{{Start: 0, End: 0, Text: "H"}}, []change.Replace{{Start: 0, End: 0, Text: "A"}}, "HAab", 0, false},
		{"identical inserts both kept", "ab", []change.Replace{{Start: 1, End: 1, Text: "X"}}, []change.Replace{{Start: 1, End: 1, Text: "X"}}, "aXXb", 0, false},
		{"empty doc", "", []change.Replace{{Start: 0, End: 0, Text: "H"}}, []change.Replace{{Start: 0, End: 0, Text: "A"}}, "HA", 0, false},
		{"agent inside CRLF human deleted", "a\r\nb", []change.Replace{{Start: 1, End: 3, Text: ""}}, []change.Replace{{Start: 2, End: 2, Text: "X"}}, "ab", 1, false},
		{"agent splits rune", "é", nil, []change.Replace{{Start: 1, End: 1, Text: "X"}}, "é", 0, true},
		{"agent end inside rune", "aé", nil, []change.Replace{{Start: 0, End: 2, Text: ""}}, "aé", 0, true},
		{"human deletes all, agent inserts at 0", "abc", []change.Replace{{Start: 0, End: 3, Text: ""}}, []change.Replace{{Start: 0, End: 0, Text: "A"}}, "A", 0, false},
		{"human deletes all, agent inserts at len", "abc", []change.Replace{{Start: 0, End: 3, Text: ""}}, []change.Replace{{Start: 3, End: 3, Text: "A"}}, "A", 0, false},
		{"human deletes all, agent inserts mid", "abc", []change.Replace{{Start: 0, End: 3, Text: ""}}, []change.Replace{{Start: 1, End: 1, Text: "A"}}, "", 1, false},
		{"agent whole-file rewrite keeps human line", "a\nb\nc\n", []change.Replace{{Start: 2, End: 3, Text: "B"}}, []change.Replace{{Start: 0, End: 6, Text: "A\nb\nC\n"}}, "A\nB\nC\n", 0, false},
		{"agent rewrite CRLF file changes one line", "a\r\nb\r\nc\r\n", []change.Replace{{Start: 3, End: 4, Text: "B"}}, []change.Replace{{Start: 0, End: 9, Text: "A\r\nb\r\nc\r\n"}}, "A\r\nB\r\nc\r\n", 0, false},
		{"multi-range agent, one conflicts (all or nothing)", "abcdef", []change.Replace{{Start: 0, End: 2, Text: "H"}}, []change.Replace{{Start: 1, End: 2, Text: "1"}, {Start: 4, End: 5, Text: "2"}}, "Hcdef", 1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := buffer.New(rope.FromString(c.base), buffer.Options{})
			if c.human != nil {
				if _, err := b.Apply(buffer.Tx{Actor: 1, Changes: mustSet(t, len(c.base), c.human...)}); err != nil {
					t.Fatal(err)
				}
			}
			res, err := b.Apply(buffer.Tx{Actor: 2, Base: 0, Changes: mustSet(t, len(c.base), c.agent...)})
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if got := b.Snapshot().Text().String(); got != c.want || len(res.Conflicts) != c.conflicts {
				t.Errorf("text %q conflicts %d, want %q and %d (res %+v)", got, len(res.Conflicts), c.want, c.conflicts, res)
			}
		})
	}
}
