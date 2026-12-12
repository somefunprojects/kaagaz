package zz_review2

import (
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Whoever finds no delivery in progress drains the event queue until it is
// empty. If that is the human's keystroke, and an agent commits while a
// subscriber is slow, the keystroke's Apply does not return until it has
// delivered every one of the agent's events too.
func TestKeystrokeCapturedByDrain(t *testing.T) {
	loadbudget.Watch(t)
	b := buffer.New(rope.FromString("hello\n"), buffer.Options{})
	started := make(chan struct{})
	var once sync.Once
	b.Subscribe(func(ev buffer.Event) {
		once.Do(func() { close(started) })
		time.Sleep(500 * time.Microsecond) // e.g. a view re-laying out
	})
	const agentEdits = 1000
	agentDone := make(chan time.Duration)
	go func() {
		<-started // the human's keystroke is now delivering
		t0 := time.Now()
		for range agentEdits {
			s := b.Snapshot()
			n := s.Text().Len()
			b.Apply(buffer.Tx{Actor: 2, Base: s.Rev(), Changes: mustSet(t, n, change.Replace{Start: n, End: n, Text: "a"})})
		}
		agentDone <- time.Since(t0)
	}()
	t0 := time.Now()
	b.Apply(buffer.Tx{Actor: 1, Changes: mustSet(t, 6, change.Replace{Text: "k"})})
	human := time.Since(t0)
	agent := <-agentDone
	t.Logf("human keystroke Apply took %v; the agent's %d Applies took %v in total", human, agentEdits, agent)
	if human > loadbudget.Budget(50*time.Millisecond) {
		t.Errorf("one keystroke's Apply took %v: it delivered the agent's events to the slow subscriber while the agent's own Applies returned at once", human)
	}
}
