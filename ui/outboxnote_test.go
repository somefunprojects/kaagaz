package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

// An uncertain batch is one quiet line in the comments strip, with the keys
// that settle it; cmd-alt-backspace abandons it and its comment is a draft
// again.
func TestUncertainBatchIsOneLineInTheStripAndCanBeAbandoned(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	l.Agent.Fake.Script(demoagent.Session, fake.Drop(false))
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	if note, _ := l.W.trayNote(); note != "" {
		t.Fatalf("a note with nothing to say: %q", note)
	}
	d.GoTo("func Dist")
	d.Chord('K', 0)
	d.Type("say the unit")
	d.Key(port.KeyEnter, 0)
	d.Press("ctrl-alt-enter")
	id := l.W.commentsBy("say the unit")[0].ID
	s.until("the batch to become uncertain", func() bool { return strings.HasPrefix(l.W.DeliveryOf(id), "UNCERTAIN") })
	note, _ := l.W.trayNote()
	if !strings.Contains(note, "uncertain") || !strings.Contains(note, "ctrl-alt-shift-enter") || !strings.Contains(note, "ctrl-alt-shift-backspace") || strings.Contains(note, "\n") {
		t.Fatalf("strip note %q", note)
	}
	d.Press("ctrl-alt-shift-backspace")
	s.until("the comment to be a draft again", func() bool { return l.W.DeliveryOf(id) == "draft" })
	if note, _ := l.W.trayNote(); note != "" {
		t.Fatalf("note after abandon: %q", note)
	}
	if n := len(l.Agent.Fake.Attempts()); n != 1 {
		t.Fatalf("%d sends, want 1", n)
	}
}
