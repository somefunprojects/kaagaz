package view

import (
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Review 1: an agent writing from its own goroutine while the view handles
// events and frames. Run with -race. It checks that nothing panics, that no
// data race is reported and that the human's typed characters all arrive.
func TestReview1AgentOnAnotherGoroutine(t *testing.T) {
	x := newHarnessDoc(t, func(buffer.Options) *Document { return NewDocument(numbered(300), buffer.Options{}) })
	b := x.doc.Buf
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r := rand.New(rand.NewSource(1))
		for {
			select {
			case <-stop:
				return
			default:
			}
			s := b.Snapshot()
			n := s.Text().Len()
			at := s.Text().LineStart(r.Intn(s.Text().LineCount()))
			rep := change.Replace{Start: at, End: at, Text: "agent line\n"}
			cs, err := change.New(n, rep)
			if err != nil {
				continue
			}
			b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs})
			time.Sleep(50 * time.Microsecond)
		}
	}()
	r := rand.New(rand.NewSource(2))
	typed := 0
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		switch r.Intn(6) {
		case 0:
			x.doArgs("edit.insert", Args{Text: "Q"})
			typed++
		case 1:
			x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: (r.Float32() - 0.5) * 300}})
		case 2:
			x.do("cursor.lineDown")
		case 3:
			x.do("cursor.wordRight")
		case 4:
			x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 200, Y: r.Float32() * 400}, Clicks: 1})
			x.release()
		case 5:
			x.do("select.lineDown")
			x.do("select.collapse")
		}
		x.frame()
	}
	close(stop)
	wg.Wait()
	if got := strings.Count(x.text(), "Q"); got != typed { // the agent only inserts lines: nothing can conflict
		t.Errorf("%d of %d typed characters are in the text", got, typed)
	}
	t.Logf("%d typed, %d in the text, rev %d", typed, strings.Count(x.text(), "Q"), x.ed.rev)
}
