package fyneembed

import (
	"fmt"
	"sync"
	"testing"

	"fyne.io/fyne/v2/test"
)

// h10 review. Promise (pane.go, Close): "Safe from any goroutine, more than
// once."
//
// Pane.close (pane.go:293) asks whether stop is closed and then closes it,
// in two steps with no lock: two goroutines that call Close (or Close and
// Sleep, or Close and CloseDiscard) in the same instant both find it open
// and both close it. The second close of a closed channel panics, on a
// goroutine of the host's: the process dies with every unsaved edit in
// every editor it holds (the harness closes a pane from its window's close
// handler and from the session switch).
func TestFableH10PaneCloseFromSeveralGoroutinesAtOnce(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	var mu sync.Mutex
	var first any
	rounds := 0
	for rounds = 0; rounds < 20000 && first == nil; rounds++ {
		p := newPane(win, &fakeNative{win: win}, Options{}, nil, nil, nil)
		p.ed = &fakeEditor{}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						mu.Lock()
						if first == nil {
							first = r
						}
						mu.Unlock()
					}
				}()
				<-start
				if g%2 == 0 {
					p.Close()
				} else {
					p.CloseDiscard()
				}
			}()
		}
		close(start)
		wg.Wait()
	}
	if first != nil {
		t.Fatalf("round %d: Close from several goroutines at once panicked: %v", rounds, fmt.Sprint(first))
	}
}
