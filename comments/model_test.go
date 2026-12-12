package comments

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// modelComment is what the test expects of one comment, computed without
// the marker package.
type modelComment struct {
	id         ID
	start, end int
	quote      string
	orphan     bool
	exact      bool // start and end are predictions, not copies of what the Book said
}

// move predicts where the comment is after one replacement. Where the rule
// depends on how the marker package treats an edge (a replacement straddling
// one end, or touching a point), it sets exact to false and the test takes
// the Book's answer after checking the invariants.
func (m *modelComment) move(r change.Replace) {
	if m.orphan {
		return
	}
	d := len(r.Text) - (r.End - r.Start)
	s, e := m.start, m.end
	if s == e { // a point
		switch {
		case r.End < s:
			m.start, m.end = s+d, e+d
		case r.Start > s:
		case r.Start < s && r.End > s:
			m.orphan = true
		default:
			m.exact = false
		}
		return
	}
	switch {
	case r.End <= s: // before, or an insertion exactly at the start: outside
		m.start, m.end = s+d, e+d
	case r.Start >= e: // after, or an insertion exactly at the end: outside
	case r.Start <= s && r.End >= e:
		m.orphan = true
	case r.Start > s && r.End < e: // strictly inside
		m.end = e + d
	default:
		m.exact = false
	}
}

var alphabet = []string{"a", "b", "c", " ", "\n", "\n", "é", "世", "(", ")", "x"}

func randText(r *rand.Rand, n int) string {
	s := ""
	for range n {
		s += alphabet[r.IntN(len(alphabet))]
	}
	return s
}

// randOffset returns a rune boundary of s.
func randOffset(r *rand.Rand, s string) int {
	o := r.IntN(len(s) + 1)
	for o < len(s) && !utf8.RuneStart(s[o]) {
		o++
	}
	return o
}

func randRange(r *rand.Rand, s string, maxLen int) (int, int) {
	a := randOffset(r, s)
	b := min(len(s), a+r.IntN(maxLen+1))
	for b < len(s) && !utf8.RuneStart(s[b]) {
		b++
	}
	return a, b
}

func TestModelAnchoringUnderEdits(t *testing.T) {
	for seed := range uint64(24) {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) { runModel(t, seed, 200) })
	}
}

func runModel(t *testing.T, seed uint64, steps int) {
	r := rand.New(rand.NewPCG(seed, 77))
	text := randText(r, 60)
	j := &MemJournal{}
	opts := testOptions()
	opts.MaxQuote = 16 // so that long quotes are cut and compared by hash
	b := must(OpenBook(j, opts))(t)
	buf := newBuf(text)
	must(b.Attach("f", buf))(t)
	var model []*modelComment

	check := func(when string) {
		t.Helper()
		if got := str(buf); got != text {
			t.Fatalf("%s: the test's text and the buffer differ", when)
		}
		for _, m := range model {
			v, found := b.Get(m.id)
			if !found {
				t.Fatalf("%s: %s disappeared", when, m.id)
			}
			if v.Anchor.QuoteHash != hashString(m.quote) {
				t.Fatalf("%s: %s: the quote was rewritten", when, m.id)
			}
			if m.orphan {
				if v.Status != Orphaned {
					t.Fatalf("%s: %s is %s [%d,%d), want orphaned", when, m.id, v.Status, v.Start, v.End)
				}
				continue
			}
			if v.Status == Orphaned || v.Status == Unchecked {
				t.Fatalf("%s: %s is %s (%s), model has it at [%d,%d)", when, m.id, v.Status, v.Reason, m.start, m.end)
			}
			if v.Start < 0 || v.Start > v.End || v.End > len(text) {
				t.Fatalf("%s: %s at [%d,%d) of %d bytes", when, m.id, v.Start, v.End, len(text))
			}
			if !m.exact {
				m.start, m.end, m.exact = v.Start, v.End, true
			}
			if v.Start != m.start || v.End != m.end {
				t.Fatalf("%s: %s at [%d,%d), model says [%d,%d)", when, m.id, v.Start, v.End, m.start, m.end)
			}
			same := text[v.Start:v.End] == m.quote
			if same != (v.Status == Current || v.Status == Moved) || !same != (v.Status == Changed) {
				t.Fatalf("%s: %s is %s but range holds %q and the quote is %q", when, m.id, v.Status, text[v.Start:v.End], m.quote)
			}
			if (v.Status == Current) != (same && linesOf(buf.Snapshot().Text(), v.Start, v.End) == v.Anchor.Lines) {
				t.Fatalf("%s: %s: current/moved is wrong", when, m.id)
			}
		}
	}

	for step := range steps {
		when := fmt.Sprintf("seed %d step %d", seed, step)
		switch op := r.IntN(100); {
		case op < 60 && len(text) > 0 || len(text) > 400: // edit
			a, e := randRange(r, text, 6)
			if r.IntN(12) == 0 {
				a, e = randRange(r, text, len(text)/2)
			}
			if len(model) > 0 && r.IntN(4) == 0 { // aim at a comment's edges
				m := model[r.IntN(len(model))]
				if !m.orphan {
					switch r.IntN(4) {
					case 0:
						a, e = m.start, m.start
					case 1:
						a, e = m.end, m.end
					case 2:
						a, e = m.start, m.end
					case 3:
						a = m.start
						e = min(len(text), max(a, m.end-1))
						for e < len(text) && !utf8.RuneStart(text[e]) {
							e++
						}
					}
				}
			}
			ins := randText(r, r.IntN(4))
			if len(text) > 400 {
				ins = ""
			}
			applied := edit(t, buf, a, e, ins)
			for i := len(applied) - 1; i >= 0; i-- { // back to front: earlier offsets stay valid
				rp := applied[i]
				text = text[:rp.Start] + rp.Text + text[rp.End:]
				for _, m := range model {
					m.move(rp)
				}
			}
		case op < 80: // comment
			a, e := randRange(r, text, 12)
			if r.IntN(3) == 0 {
				a, e = randRange(r, text, 40)
			}
			v := must(b.Add("f", sel(buf, a, e), "c", Human))(t)
			if v.Start != a || v.End != e || v.Status != Current {
				t.Fatalf("%s: added at [%d,%d), got %s [%d,%d)", when, a, e, v.Status, v.Start, v.End)
			}
			model = append(model, &modelComment{id: v.ID, start: a, end: e, quote: text[a:e], exact: true})
		case op < 88: // save and reopen: everything is where it was
			check(when + " before reload")
			ok(t, b.Checkpoint("f", nil))
			checkReplay(t, b)
			b = must(OpenBook(copyJournal(t, j), opts))(t)
			j = b.j.(*MemJournal)
			buf = newBuf(text)
			must(b.Attach("f", buf))(t)
			check(when + " after reload")
		case op < 96: // the file changed behind our back: place exactly or orphan
			ok(t, b.Checkpoint("f", nil))
			other := text
			for range 1 + r.IntN(3) {
				a, e := randRange(r, other, 5)
				other = other[:a] + randText(r, r.IntN(4)) + other[e:]
			}
			b2 := must(OpenBook(copyJournal(t, j), opts))(t)
			must(b2.Attach("f", newBuf(other)))(t)
			for _, m := range model {
				v, _ := b2.Get(m.id)
				live, _ := b.Get(m.id)
				switch v.Status {
				case Orphaned:
				case Current, Moved:
					if other[v.Start:v.End] != m.quote {
						t.Fatalf("%s: %s placed on %q, quote is %q", when, m.id, other[v.Start:v.End], m.quote)
					}
				case Changed:
					// Only at the checkpoint's own text, found exactly.
					if other != text && (live.Status != Changed || other[v.Start:v.End] != text[live.Start:live.End]) {
						t.Fatalf("%s: %s placed on %q as changed", when, m.id, other[v.Start:v.End])
					}
				default:
					t.Fatalf("%s: %s is %s", when, m.id, v.Status)
				}
				if m.orphan && v.Status != Orphaned {
					t.Fatalf("%s: orphan %s came back as %s", when, m.id, v.Status)
				}
			}
		default: // seal what there is and fail it, so states move too
			if bt, err := b.Seal(SealOptions{}); err == nil {
				ok(t, b.SetDelivery(bt.ID, DeliveryUpdate{State: Failed}))
			}
		}
		check(when)
	}
	checkReplay(t, b)
}

// TestConcurrentEditsAndComments runs edits against Add, List, Seal and
// Checkpoint. It checks only what must hold whatever the interleaving; its
// main use is under -race.
func TestConcurrentEditsAndComments(t *testing.T) {
	b, _, _ := open1(t, src)
	text := ""
	for range 50 {
		text += src
	}
	buf := newBuf(text)
	must(b.Attach("main.go", buf))(t)
	var wg, typist sync.WaitGroup
	stop := make(chan struct{})
	typist.Add(1)
	go func() { // an agent typing at the top of the file
		defer typist.Done()
		for range 5000 {
			select {
			case <-stop:
				return
			default:
			}
			snap := buf.Snapshot()
			cs, _ := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// agent\n"})
			buf.Apply(buffer.Tx{Actor: 2, Base: snap.Rev(), Changes: cs})
			runtime.Gosched()
		}
	}()
	const word = "println(\"world\")"
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 25 {
				snap := buf.Snapshot()
				s := snap.Text().String()
				at := 0
				for range w*7 + i + 1 { // the n-th occurrence
					at += indexFrom(s, at, word) + 1
				}
				at--
				v, err := b.Add("main.go", Selection{Rev: uint64(snap.Rev()), Start: at, End: at + len(word)}, "c", Human)
				if err == ErrBusy {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				// Whatever was typed meanwhile, the comment is on the word it was made on.
				if v.Anchor.Quote != word || v.Status == Changed || v.Status == Orphaned {
					t.Errorf("comment made at rev %d landed on %q (%s)", snap.Rev(), v.Anchor.Quote, v.Status)
					return
				}
				b.List("")
				if i%10 == 0 {
					b.Checkpoint("main.go", nil)
					b.Draft()
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 10 {
			if bt, err := b.Seal(SealOptions{}); err == nil {
				b.SetDelivery(bt.ID, DeliveryUpdate{State: Withdrawn})
			}
		}
	}()
	wg.Wait()
	close(stop)
	typist.Wait()
	if n := len(b.List("")); n < 20 {
		t.Fatalf("only %d comments were made", n)
	}
	for _, v := range b.List("") {
		if v.Status != Current && v.Status != Moved {
			t.Fatalf("%s is %s", v.ID, v.Status)
		}
		if got := str(buf)[v.Start:v.End]; got != word {
			t.Fatalf("%s is on %q", v.ID, got)
		}
	}
	checkReplay(t, b)
}

func indexFrom(s string, from int, sub string) int {
	for i := from; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i - from
		}
	}
	return len(s) - from
}
