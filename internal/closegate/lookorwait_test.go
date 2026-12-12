package closegate

import "testing"

// isClosed reports whether ch is closed now, without waiting.
func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// TestLookOrWaitNeverMissesTheMoveAfterItsLook: the channel a refused
// LookOrWait gives is taken under the look's lock, so the delivery
// leaving after the look and before anyone waits on it closes it: a
// waiter wakes at once. A channel taken after the look (a separate call)
// would be a new one, open until a next move that may never come.
func TestLookOrWaitNeverMissesTheMoveAfterItsLook(t *testing.T) {
	g := New()
	if !g.Enter() {
		t.Fatal("refused")
	}
	_, ok, moved := g.LookOrWait()
	if ok || moved == nil {
		t.Fatal("looked with a delivery under way")
	}
	if isClosed(moved) {
		t.Fatal("moved is closed before any move")
	}
	g.Leave() // the move, between the look and the wait
	if !isClosed(moved) {
		t.Fatal("the last delivery left after the look and the look's channel was not closed: a waiter sleeps to its bound")
	}
	n, ok, moved := g.LookOrWait()
	if !ok || moved != nil {
		t.Fatal("an idle gate refused the look")
	}
	if !g.Decide(n) {
		t.Fatal("did not decide")
	}
}

// TestLookOrWaitWakesOnlyOnTheLastLeave: with two deliveries under way,
// the first leaving changes nothing a Look answers; the second does.
func TestLookOrWaitWakesOnlyOnTheLastLeave(t *testing.T) {
	g := New()
	g.Enter()
	g.Enter()
	_, _, moved := g.LookOrWait()
	g.Leave()
	if isClosed(moved) {
		t.Error("woke with a delivery still under way")
	}
	if _, ok, again := g.LookOrWait(); ok || again != moved {
		t.Error("a second waiter did not share the pending channel")
	}
	g.Leave()
	if !isClosed(moved) {
		t.Error("the last delivery left and the waiter was not woken")
	}
}

// TestLookOrWaitWakesOnEveryMoveThatChangesTheAnswer: another check
// ending (Unlook, a Decide either way), the gate closing for good or
// opening again (Reset), and a hold's release each wake a waiter.
func TestLookOrWaitWakesOnEveryMoveThatChangesTheAnswer(t *testing.T) {
	looking := func(t *testing.T) (*Gate, uint64, <-chan struct{}) {
		g := New()
		n, ok := g.Look()
		if !ok {
			t.Fatal("look refused")
		}
		_, ok, moved := g.LookOrWait()
		if ok || moved == nil || isClosed(moved) {
			t.Fatal("a second look passed during a check, or its channel is closed already")
		}
		return g, n, moved
	}
	t.Run("unlook", func(t *testing.T) {
		g, _, moved := looking(t)
		g.Unlook()
		if !isClosed(moved) {
			t.Error("not woken")
		}
	})
	t.Run("decide shuts", func(t *testing.T) {
		g, n, moved := looking(t)
		g.Decide(n)
		if !isClosed(moved) {
			t.Error("not woken (the waiter must see the close)")
		}
	})
	t.Run("decide reopens", func(t *testing.T) {
		g, n, moved := looking(t)
		g.Enter()
		g.Leave() // the move here woke nothing: the check still looks
		if isClosed(moved) {
			t.Fatal("woken while the check still looks")
		}
		g.Decide(n)
		if !isClosed(moved) {
			t.Error("not woken when the refused decision opened the gate")
		}
	})
	t.Run("close for good", func(t *testing.T) {
		g, _, moved := looking(t)
		g.CloseForGood()
		if !isClosed(moved) {
			t.Error("not woken")
		}
	})
	t.Run("reset", func(t *testing.T) {
		g, _, moved := looking(t)
		g.Reset()
		if !isClosed(moved) {
			t.Error("not woken")
		}
	})
	t.Run("hold released", func(t *testing.T) {
		g := New()
		release, ok := g.Hold("rename")
		if !ok {
			t.Fatal("hold refused")
		}
		_, _, moved := g.LookOrWait()
		release()
		if !isClosed(moved) {
			t.Error("not woken when the hold was released")
		}
	})
}

func TestLookOrWaitNilGate(t *testing.T) {
	var g *Gate
	if _, ok, moved := g.LookOrWait(); !ok || moved != nil {
		t.Error("a nil gate must admit the look")
	}
}
