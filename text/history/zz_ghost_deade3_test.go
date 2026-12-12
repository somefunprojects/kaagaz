package history_test

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// b-ghost (manager's ruling 3): TestZZDeadE3QueryMatchesOldTree is skipped
// because ghosts change answers after an undo, redo or move puts text back.
// This runs the same sessions (its script, copied, with one addition: it
// notes the first entry that carries Restores or Moves) and checks that
// every answer before that entry matches the old marker trees' hash for
// hash, and that the first answer that differs comes at or after it: all
// that changed comes from a restore or a move step. Beyond that point the
// sessions part (the person's pointer lands on other text), so every
// marker in every answer is also checked against the marker as added,
// moved entry by entry with Map alone (the old trees' rule): it must be
// equal unless an entry on its way carries Restores or Moves, and where it
// is not, the first entry where Through and Map part carries them.
func TestGhostDeade3SameUntilARestore(t *testing.T) {
	data, err := os.ReadFile("testdata/deade3_query.golden")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	at, checked, differ := 0, 0, 0
	for seed := range uint64(3) {
		got, clean, plain, ghosted, bad := ghostDeade3Script(seed, 3000)
		for _, b := range bad {
			t.Error(b)
		}
		if plain == 0 || ghosted == 0 {
			t.Errorf("seed %d: %d answers checked against Map alone, %d with a restore or move on the way: not a check", seed, plain, ghosted)
		}
		t.Logf("seed %d: %d marker answers equal to Map alone; %d had a restore or move on their way", seed, plain, ghosted)
		if at+len(got) > len(want) {
			t.Fatalf("seed %d: %d answers past the golden's %d", seed, at+len(got), len(want))
		}
		first := -1
		for i := range got {
			h := fnv.New64a()
			h.Write([]byte(got[i]))
			if fmt.Sprintf("%016x", h.Sum64()) != want[at+i] {
				first = i
				break
			}
		}
		if first >= 0 && first < clean {
			t.Errorf("seed %d: answer %d differs from the marker trees' before any restore or move (the first is at answer %d):\n%s", seed, first, clean, got[first])
		}
		if first >= 0 {
			differ++
		}
		checked += clean
		at += len(got)
	}
	if at != len(want) {
		t.Fatalf("%d answers, golden has %d", at, len(want))
	}
	if checked < 30 || differ == 0 {
		t.Fatalf("not a check: %d answers before a restore, %d seeds differing", checked, differ)
	}
	t.Logf("%d answers matched hash for hash before the first restore or move; %d of 3 seeds differ after it", checked, differ)
}

func ghostDeade3Script(seed uint64, steps int) (out []string, clean int, plain, ghosted int, bad []string) {
	r := rand.New(rand.NewPCG(seed, 0xe3))
	line := "héllo wörld\r\n"
	b := buffer.New(rope.FromString(strings.Repeat(line, 30)), buffer.Options{})
	h := history.New(b, history.Options{GroupDelay: 1})
	defer h.Close()
	var ids []marker.ID
	var snaps []*buffer.Snapshot
	clean = -1
	var seen buffer.Rev
	type added struct {
		rev buffer.Rev
		mk  marker.Mark
	}
	made := map[marker.ID]added{}
	bound := func(s string, p int) int {
		for p > 0 && p < len(s) && !utf8.RuneStart(s[p]) {
			p--
		}
		return p
	}
	pt := func(s *buffer.Snapshot, txt string) int {
		if len(ids) > 0 && r.IntN(3) > 0 {
			if mk, ok := s.Marker(ids[r.IntN(len(ids))]); ok {
				if r.IntN(2) == 0 {
					return mk.Start
				}
				return mk.End
			}
		}
		if r.IntN(8) == 0 {
			return len(txt)
		}
		return bound(txt, r.IntN(len(txt)+1))
	}
	ins := []string{"", "x", "é", "\r\n", "ab\r\ncd", "日本"}
	edit := func(s *buffer.Snapshot, actor buffer.ActorID) {
		txt := s.Text().String()
		var edits []change.Replace
		pos := 0
		for range 1 + r.IntN(3) {
			a := pt(s, txt)
			if a < pos {
				continue
			}
			e := a
			if r.IntN(2) == 0 {
				e = pt(s, txt)
				if r.IntN(4) == 0 {
					e = bound(txt, min(len(txt), a+r.IntN(200)))
				}
			}
			if e < a {
				continue
			}
			edits = append(edits, change.Replace{Start: a, End: e, Text: ins[r.IntN(len(ins))]})
			pos = e + 1
		}
		cs, err := change.New(len(txt), edits...)
		if err != nil || cs.IsEmpty() {
			return
		}
		b.Apply(buffer.Tx{Actor: actor, Base: s.Rev(), Changes: cs, Group: buffer.GroupNew})
	}
	query := func(step int, s *buffer.Snapshot) {
		txt := s.Text().String()
		for range 3 {
			l := marker.Layer(r.IntN(3))
			a, e := pt(s, txt), pt(s, txt)
			if r.IntN(4) == 0 {
				e = a
			}
			if r.IntN(10) == 0 {
				a, e = 0, len(txt)
			}
			ms := slices.Collect(deade3Query(s, l, a, e))
			// Each answer, against the marker as added moved by Map alone
			// (the old trees' rule): equal unless a step on its way put
			// text back or moved it.
			for _, m := range ms {
				ad := made[m.ID]
				want, dirty := ad.mk, false
				ghost, parted := ad.mk, false
				for en := range s.Entries(ad.rev) {
					dirty = dirty || len(en.Restores) > 0 || en.Moves
					want = want.Map(en.Changes)
					ghost = ghost.Through(en.Step())
					same := want.Start == ghost.Start && want.End == ghost.End && want.Deleted == ghost.Deleted
					if !same && !parted {
						parted = true // the first step where the two rules part
						if len(en.Restores) == 0 && !en.Moves {
							bad = append(bad, fmt.Sprintf("seed %d step %d marker %d: parts from Map alone at entry %d, which neither puts text back nor moves it", seed, step, m.ID, en.Rev))
						}
					}
				}
				if g := ghost.Plain(); g.Start != m.Start || g.End != m.End || g.Deleted != m.Deleted {
					bad = append(bad, fmt.Sprintf("seed %d step %d marker %d: answer %+v, its entries one by one %+v", seed, step, m.ID, m, g))
				}
				switch {
				case dirty:
					ghosted++
				case want.Start != m.Start || want.End != m.End || want.Deleted != m.Deleted:
					bad = append(bad, fmt.Sprintf("seed %d step %d marker %d: %+v, Map alone %+v, no restore or move on its way", seed, step, m.ID, m, want))
				default:
					plain++
				}
			}
			if !slices.IsSortedFunc(ms, func(x, y marker.Mark) int { return cmp.Compare(x.Start, y.Start) }) {
				out = append(out, "NOT IN START ORDER")
			}
			slices.SortFunc(ms, func(x, y marker.Mark) int { return cmp.Compare(x.ID, y.ID) })
			var sb strings.Builder
			fmt.Fprintf(&sb, "step %d rev %d q(%d,%d,%d):", step, s.Rev(), l, a, e)
			for _, m := range ms {
				fmt.Fprintf(&sb, " %d[%d,%d]%v", m.ID, m.Start, m.End, m.Deleted)
			}
			out = append(out, sb.String())
		}
	}
	for step := range steps {
		s := b.Snapshot()
		snaps = append(snaps, s)
		if len(snaps) > 40 {
			snaps = snaps[1:]
		}
		switch k := r.IntN(20); {
		case k < 8:
			edit(s, 1)
		case k < 12:
			edit(snaps[r.IntN(len(snaps))], 2)
		case k == 12:
			deade3Undo(h, buffer.ActorID(1+r.IntN(2)), false)
		case k == 13:
			deade3Undo(h, buffer.ActorID(1+r.IntN(2)), true)
		case k == 14:
			txt := s.Text().String()
			nt := strings.Replace(txt, "o", "0", 1)
			if r.IntN(2) == 0 {
				nt = strings.ReplaceAll(nt, "\r\n", "\n")
			}
			cs, _ := change.New(len(txt), change.Replace{Start: 0, End: len(txt), Text: nt})
			b.Apply(buffer.Tx{Actor: 3, Base: s.Rev(), Changes: cs, HeadOnly: true, Group: buffer.GroupNew})
		case k < 18:
			txt := s.Text().String()
			a, e := pt(s, txt), pt(s, txt)
			if r.IntN(3) == 0 {
				e = a
			}
			if e < a {
				a, e = e, a
			}
			if mk, err := b.AddMarker(marker.Spec{Start: a, End: e, Layer: marker.Layer(r.IntN(3)),
				Stick: marker.Stickiness(r.IntN(4)), OnDelete: [2]marker.OnDelete{marker.Shrink, marker.Collapse}[r.IntN(2)]}); err == nil {
				ids = append(ids, mk.ID)
				made[mk.ID] = added{b.Snapshot().Rev(), mk}
			}
		default:
			if len(ids) > 0 {
				b.RemoveMarker(ids[r.IntN(len(ids))])
			}
		}
		// b-ghost: the first entry that puts text back (an undo or redo with
		// Restores) or moves it: from here on the session may differ.
		if hs := b.Snapshot(); clean < 0 {
			for e := range hs.Entries(seen) {
				if len(e.Restores) > 0 || e.Moves {
					clean = len(out)
					break
				}
			}
			seen = hs.Rev()
		}
		if step%23 == 0 {
			query(step, b.Snapshot())
			query(step, snaps[r.IntN(len(snaps))])
		}
	}
	if clean < 0 {
		clean = len(out)
	}
	return out, clean, plain, ghosted, bad
}
