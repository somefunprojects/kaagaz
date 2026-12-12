package closegate

import (
	"sync"
	"testing"
)

func TestDecidedDropsEverything(t *testing.T) {
	g := New()
	n, ok := g.Look()
	if !ok || !g.Decide(n) {
		t.Fatal("an idle gate's check did not decide")
	}
	if g.Enter() {
		t.Error("a delivery was admitted after the check decided")
	}
	if _, ok := g.Hold("apply"); ok {
		t.Error("a hold was taken after the check decided")
	}
	if !g.Decided() {
		t.Error("not decided")
	}
}

func TestADeliveryDuringTheLookFailsTheDecision(t *testing.T) {
	g := New()
	n, _ := g.Look()
	if !g.Enter() {
		t.Fatal("a delivery during the look was refused: a refusing check must drop nothing")
	}
	g.Leave()
	if g.Decide(n) {
		t.Fatal("decided although a delivery came in during the look")
	}
	if g.State() != 0 || !g.Enter() {
		t.Fatal("the gate did not open again after the refused decision")
	}
	g.Leave()
}

func TestAHoldStopsTheCheckUntilReleased(t *testing.T) {
	g := New()
	release, ok := g.Hold("renaming Foo to Bar")
	if !ok {
		t.Fatal("hold refused")
	}
	if _, ok := g.Look(); ok {
		t.Fatal("a check looked while a multi-file apply held the gate")
	}
	if got := g.Holding(); len(got) != 1 || got[0] != "renaming Foo to Bar" {
		t.Fatalf("Holding %v", got)
	}
	release()
	release() // once
	if g.Busy() || len(g.Holding()) != 0 {
		t.Fatal("still held after release")
	}
	if !g.Check(func() bool { return true }) {
		t.Fatal("the check did not pass once the hold ended")
	}
}

func TestCheckThatRefusesLeavesItOpen(t *testing.T) {
	g := New()
	if g.Check(func() bool { return false }) {
		t.Fatal("decided although the check found something unsaved")
	}
	if !g.Enter() {
		t.Fatal("refused after a refusing check")
	}
	g.Leave()
}

func TestCloseForGoodWinsOverALook(t *testing.T) {
	g := New()
	n, _ := g.Look()
	g.CloseForGood()
	if !g.Decide(n) || g.Enter() || !g.ClosedForGood() {
		t.Fatal("a forced close was undone by a look")
	}
	if _, ok := g.Look(); ok {
		t.Fatal("looked after the close")
	}
}

// Deliveries and checks from many goroutines: whenever a check decides,
// no delivery is admitted after it (none runs past the decision).
func TestNoDeliveryAfterADecision(t *testing.T) {
	for range 200 {
		g := New()
		var mu sync.Mutex
		decided := false
		late := 0
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 50 {
					if g.Enter() {
						mu.Lock()
						if decided {
							late++
						}
						mu.Unlock()
						g.Leave()
					}
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				n, ok := g.Look()
				if !ok {
					continue
				}
				mu.Lock() // the check reads the state with nothing running
				mu.Unlock()
				if g.Decide(n) {
					mu.Lock()
					decided = true
					mu.Unlock()
					return
				}
			}
		}()
		wg.Wait()
		if late > 0 {
			t.Fatalf("%d deliveries admitted after the decision", late)
		}
	}
}

func TestNilGateAdmitsEverything(t *testing.T) {
	var g *Gate
	if !g.Enter() || g.Decided() || g.Busy() {
		t.Fatal("nil gate")
	}
	g.Leave()
	if r, ok := g.Hold("x"); !ok {
		t.Fatal("nil hold")
	} else {
		r()
	}
}
