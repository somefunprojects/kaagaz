package giosurface

import "testing"

// rev12: View's methods may be called from any goroutine. A host goroutine
// calls Blur then Focus; the main thread drains the queued gain between the
// two calls (Blur's apply not yet run). The gain is judged stale (a Blur
// "still waiting"), then Focus takes the Blur back: no blur is ever applied,
// no loss follows, and the host never hears the gain the view holds.
func TestRev12GainLostWhenBlurTakenBackOffMain(t *testing.T) {
	for _, c := range []struct {
		name       string
		away, back func(v *View)
	}{
		{"Blur Focus", (*View).Blur, (*View).Focus},
		{"Blur Restore", (*View).Blur, (*View).Restore},
		{"hide show", func(v *View) { v.SetHidden(true) }, func(v *View) { v.SetHidden(false) }},
	} {
		var l causeLog
		v, p, m := truthView(t, false, l.on)
		p.press() // queued: the gain's settle
		c.away(v) // host goroutine; queues an apply
		// the main thread runs the first queued function (the gain's report)
		m.mu.Lock()
		first := m.queue[0]
		m.queue = m.queue[1:]
		m.mu.Unlock()
		first()
		c.back(v) // host goroutine, same turn of its own
		drain(m)
		if !v.Focused() || !p.owning() {
			t.Fatalf("%s: view not focused", c.name)
		}
		if len(l.has) == 0 || !l.has[len(l.has)-1] {
			t.Errorf("%s: view holds the keyboard but host heard %v %v", c.name, l.has, l.cause)
		}
	}
}
