package embed

import "testing"

// Suspicion 6: two Sleep calls at once (R89: the host may call it from any
// goroutine). Sleep's own steps, in an order the two calls can take: the
// first looks and shuts the gate (it has decided: input is dropped from
// now, the view is about to close); before it marks the editor asleep the
// second call reads asleep == false and begins its look, which reopens the
// gate. A key typed then must not reach the workspace that is closing (R73:
// no event after close has begun); and the second call's failed shut must
// not leave the gate open.
func TestZZNbSuspConcurrentSleepKeepsTheGateShut(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{From: 1, To: 1})
	r.settle()
	cl := r.ed.cl
	n, ok := cl.look() // first Sleep
	if !ok || !cl.shut(n) {
		t.Fatal("premise: the first Sleep did not decide")
	}
	decided := r.text()
	n2, _ := cl.look() // second Sleep, asleep not yet set
	r.typeOK("2")
	if r.text() != decided {
		t.Error("a key typed after the first Sleep decided reached the closing workspace")
	}
	cl.shut(n2)
	if g := cl.gate.Load(); g != 2 {
		t.Errorf("the gate is %d after the second Sleep gave up; the first is closing the view", g)
	}
	cl.gate.Store(0)
}
