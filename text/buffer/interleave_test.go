package buffer

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/interleave"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// An agent write against an older revision, with every event a person or
// the app can cause (Fix, a keystroke, a save mark) placed at each pass
// of the buffer's head read (yield point buffer.head), and every pair of
// them. The test is not told any order; the rules come from the buffer's
// own docs, checked against what each call returned:
//   - Fix: "every edit is refused from now on": after Fix the buffer stays
//     Fixed and its text is the text Fix saw;
//   - every accepted keystroke and the agent write, if accepted, are in
//     the final text; a refused one was refused as read-only, after a Fix
//     had returned (nothing else here can refuse them);
//   - MarkSaved of the head never fails, and Saved is the last one's
//     revision.
//
// Each call's result is kept: an event may run twice in one order.
func TestInterleaveAgentWrite(t *testing.T) {
	res := interleave.Run(t, interleave.Scenario{
		Setup:  interleaveBufferWorld,
		Points: []string{"buffer.head"},
		Pairs:  true,
	})
	t.Log(res.Summary())
}

// interleaveBufferWorld: "hello world\n" + "a" + "b" as revs 1 and 2, so
// rev 1 is unpinned and an Apply against it replays the log.
func interleaveBufferWorld(t testing.TB) interleave.World {
	b := New(rope.FromString("hello world\n"), Options{})
	appendAt := func(actor ActorID, ins string) (Rev, error) {
		s := b.Snapshot()
		n := s.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: ins})
		if err != nil {
			t.Error(err)
			return 0, err
		}
		r, err := b.Apply(Tx{Actor: actor, Base: s.Rev(), Changes: cs})
		return r.Rev, err
	}
	r1, _ := appendAt(1, "a")
	if _, err := appendAt(1, "b"); err != nil {
		t.Fatal(err)
	}

	// every call's own result, in call order (an event may run twice)
	type call struct {
		err   error
		rev   Rev
		text  string // fix: the text it left; type: the text it added
		fixes int    // Fix calls completed when it returned
	}
	var fixes, typed, saved, agent []call
	return interleave.World{
		Op: func() {
			cs, err := change.New(len("hello world\na"), change.Replace{Start: 0, End: 0, Text: "AGENT"})
			if err != nil {
				t.Error(err)
				return
			}
			res, err := b.Apply(Tx{Actor: 2, Base: r1, Changes: cs})
			agent = append(agent, call{err: err, rev: res.Rev, text: "AGENT", fixes: len(fixes)})
		},
		Events: []interleave.Event{
			{Name: "fix", Do: func() {
				b.Fix()
				s := b.Snapshot()
				fixes = append(fixes, call{rev: s.Rev(), text: s.Text().String()})
			}},
			{Name: "type", Do: func() {
				mark := fmt.Sprintf("TYPED%d", len(typed))
				rev, err := appendAt(1, mark)
				typed = append(typed, call{err: err, rev: rev, text: mark, fixes: len(fixes)})
			}},
			{Name: "save", Do: func() {
				s := b.Snapshot()
				saved = append(saved, call{err: b.MarkSaved(s), rev: s.Rev()})
			}},
		},
		Check: func() error {
			s := b.Snapshot()
			txt := s.Text().String()
			for i, f := range fixes {
				switch {
				case !s.Fixed():
					return fmt.Errorf("Fix #%d ran but the buffer is editable again (rev %d, text %q)", i+1, s.Rev(), txt)
				case txt != f.text:
					return fmt.Errorf("an edit landed after Fix #%d: text %q, Fix left %q", i+1, txt, f.text)
				}
			}
			for _, w := range append(slices.Clone(typed), agent...) {
				switch {
				case w.err == nil && !strings.Contains(txt, w.text):
					return fmt.Errorf("an accepted write of %q (rev %d) is lost: %q", w.text, w.rev, txt)
				case w.err != nil && !(errors.Is(w.err, ErrReadOnly) && w.fixes > 0):
					return fmt.Errorf("the write of %q was refused other than as read-only after Fix (%d Fix calls had returned): %v", w.text, w.fixes, w.err)
				}
			}
			for i, sv := range saved {
				if sv.err != nil {
					return fmt.Errorf("MarkSaved #%d of the head (rev %d) failed: %v", i+1, sv.rev, sv.err)
				}
			}
			if n := len(saved); n > 0 && b.Saved() != saved[n-1].rev {
				return fmt.Errorf("MarkSaved(rev %d) returned last, but Saved is %d", saved[n-1].rev, b.Saved())
			}
			return nil
		},
	}
}
