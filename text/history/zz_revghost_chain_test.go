package history

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
)

// rev-ghost: the comment shows "ta gamma" after a type-over of its first
// bytes (attached, as before the change). A second edit cuts its new first
// bytes. One undo must put it back on the text it was on just before that
// edit ("ta gamma"), attached, as it was.
func TestRevGhostUndoBackToShrunk(t *testing.T) {
	b, h, c := setup("alpha beta gamma\n")
	id := addComment(t, b, "beta gamma")
	i := strings.Index(text(b), "alpha be")
	edit(t, b, human, change.Replace{Start: i, End: i + len("alpha be"), Text: "Q"})
	before := on(t, b, id)
	if before == "" {
		t.Skip("type-over detaches: nothing to test")
	}
	c.tick(time.Second)
	cut(t, b, "Qta")
	c.tick(time.Second)
	gUndo(h, human)
	if got := on(t, b, id); got != before {
		t.Fatalf("undo of the second edit: on %q, want %q as just before it", got, before)
	}
}

// Backspace, one byte at a time, through a whole comment: one group of
// many entries. One undo brings it back; redo detaches; undo again.
func TestRevGhostBackspaceGroup(t *testing.T) {
	b, h, c := setup("x foo bar y\n")
	id := addComment(t, b, "foo bar")
	end := strings.Index(text(b), " y")
	for p := end; p > 1; p-- {
		edit(t, b, human, del(p-1, p))
		c.tick(50 * time.Millisecond)
	}
	if text(b) != "x y\n" || on(t, b, id) != "" {
		t.Fatalf("after backspace: %q on %q", text(b), on(t, b, id))
	}
	c.tick(time.Second)
	gUndo(h, human)
	if got := on(t, b, id); text(b) != "x foo bar y\n" || got != "foo bar" {
		t.Fatalf("undo: %q on %q", text(b), got)
	}
	gRedo(h, human)
	gUndo(h, human)
	if got := on(t, b, id); got != "foo bar" {
		t.Fatalf("redo, undo: on %q", got)
	}
}

// The person's undo and redo with the agent writing between every step:
// inside the restored text, beside it, over it. The comment is on its own
// text or detached, never on other text.
func TestRevGhostAgentInterleaved(t *testing.T) {
	type agentStep func(s string) []change.Replace
	steps := map[string]agentStep{
		"inside": func(s string) []change.Replace {
			if i := strings.Index(s, "foo bar"); i >= 0 {
				return []change.Replace{ins(i+4, "Z")}
			}
			return nil
		},
		"over-start": func(s string) []change.Replace {
			if i := strings.Index(s, "foo"); i >= 2 {
				return []change.Replace{{Start: i - 2, End: i + 2, Text: "fo"}} // same bytes "fo" back in a different spot
			}
			return nil
		},
		"retype": func(s string) []change.Replace {
			if i := strings.Index(s, "foo bar"); i >= 0 {
				return []change.Replace{{Start: i, End: i + 7, Text: "foo bar"}} // rewrite with equal bytes
			}
			return nil
		},
		"beside": func(s string) []change.Replace {
			i := strings.Index(s, "y")
			return []change.Replace{ins(i, "W"), ins(1, "V")}
		},
	}
	for name, ag := range steps {
		b, h, c := setup("x foo bar y\n")
		id := addComment(t, b, "foo bar")
		var want []string // the comment's text as the person last made it: "foo bar" with what the agent put inside it
		check := func(when string) {
			t.Helper()
			got := on(t, b, id)
			if got == "" {
				return
			}
			ok := false
			for _, w := range want {
				ok = ok || got == w
			}
			if !ok {
				t.Errorf("%s, %s: comment on %q in %q, want one of %q or detached", name, when, got, text(b), want)
			}
		}
		want = []string{"foo bar"}
		agentDo := func() {
			if e := ag(text(b)); len(e) > 0 {
				edit(t, b, agent, e...)
			}
			if g := on(t, b, id); g != "" {
				want = append(want, g) // the agent edited it in place: that is its text now
			}
		}
		cut(t, b, " foo bar")
		agentDo()
		c.tick(time.Second)
		for k := range 4 {
			gUndo(h, human)
			check("undo")
			agentDo()
			check("agent after undo")
			gRedo(h, human)
			check("redo")
			agentDo()
			check("agent after redo")
			_ = k
		}
	}
}

// A long chain with the re-stamp running between: ghosts carried by the
// sweep come back on their text after many undos and redos.
func TestRevGhostLongChainWithSweep(t *testing.T) {
	b, h, c := setup("aa bb cc dd ee ff\n")
	words := []string{"bb", "cc", "dd", "ee"}
	idOf := map[string]int{}
	var mids = make([]uint64, len(words))
	for k, w := range words {
		mids[k] = uint64(addComment(t, b, w))
		idOf[w] = k
	}
	for _, w := range words {
		c.tick(time.Second)
		cut(t, b, w+" ")
	}
	end := len(text(b)) - 1
	for i := range 3000 { // the agent at the end: the sweep re-stamps
		edit(t, b, agent, ins(end+i, "z"))
	}
	waitRestamp(b, addComment(t, b, "aa"))
	for range 4 {
		gUndo(h, human)
	}
	for k, w := range words {
		if got := on(t, b, markerID(mids[k])); got != w {
			t.Errorf("after 4 undos: %q on %q in %q", w, got, text(b))
		}
	}
	for range 4 {
		gRedo(h, human)
	}
	for i := range 3000 {
		edit(t, b, agent, ins(len(text(b))-1-i%3, "y"))
	}
	time.Sleep(200 * time.Millisecond)
	for range 4 {
		gUndo(h, human)
	}
	for k, w := range words {
		if got := on(t, b, markerID(mids[k])); got != w {
			t.Errorf("after redo, sweep, undo: %q on %q in %q", w, got, text(b))
		}
	}
}

var _ = buffer.Tx{}

func markerID(v uint64) marker.ID { return marker.ID(v) }
