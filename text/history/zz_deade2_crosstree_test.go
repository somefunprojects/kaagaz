package history_test

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// deade2Script runs one scripted session (person and stale agent edits,
// undo, redo, reloads, marker adds and removes, CRLF and non-ASCII text,
// edits aimed at marker ends) and returns every marker answer along the
// way. Run on editor 6370abcc and on this tree it must give the same
// lines (DEADE2_OUT writes them for a diff).
func deade2Script(seed uint64, steps int) []string {
	r := rand.New(rand.NewPCG(seed, 0xe2))
	line := "héllo wörld\r\n"
	b := buffer.New(rope.FromString(strings.Repeat(line, 40)), buffer.Options{})
	h := history.New(b, history.Options{GroupDelay: 1})
	defer h.Close()
	var ids []marker.ID
	var snaps []*buffer.Snapshot
	var out []string
	bound := func(s string, p int) int { // nearest rune boundary at or before p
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
	dump := func(step int) {
		s := b.Snapshot()
		hh := fnv.New64a()
		hh.Write([]byte(s.Text().String()))
		out = append(out, fmt.Sprintf("step %d rev %d text %x", step, s.Rev(), hh.Sum64()))
		for _, id := range ids {
			mk, ok := s.Marker(id)
			out = append(out, fmt.Sprintf("  %d %v [%d,%d] del=%v", id, ok, mk.Start, mk.End, mk.Deleted))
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
		case k < 12: // agent from a stale base
			edit(snaps[r.IntN(len(snaps))], 2)
		case k == 12 && os.Getenv("DEADE2_NOUNDO") == "":
			h.Undo(buffer.ActorID(1 + r.IntN(2)))
		case k == 13 && os.Getenv("DEADE2_NOUNDO") == "":
			h.Redo(buffer.ActorID(1 + r.IntN(2)))
		case k == 14: // reload: whole text, head only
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
			}
		default:
			if len(ids) > 0 {
				b.RemoveMarker(ids[r.IntN(len(ids))])
			}
		}
		if step%97 == 0 || os.Getenv("DEADE2_EVERY") != "" {
			dump(step)
		}
	}
	dump(steps)
	return out
}

func TestZZDeadE2CrossTreeScript(t *testing.T) {
	var all []string
	n := 6000
	if os.Getenv("DEADE2_STEPS") != "" {
		n = 120
	}
	for seed := range uint64(4) {
		all = append(all, deade2Script(seed, n)...)
	}
	if p := os.Getenv("DEADE2_OUT"); p != "" {
		os.WriteFile(p, []byte(strings.Join(all, "\n")+"\n"), 0o644)
	}
}
