package view

import "testing"

// The same without a band: a jump's fifteen-line selection (fits the
// twenty-line view) far below. If the jump's reveal leaves its start off
// the screen, "press again" must still end.
func TestZZRev3SeenJumpFittingPlacedNoLoop(t *testing.T) {
	x := newHarness(t, rev3sLines(200))
	e := x.ed
	from, to := e.text.LineStart(100), e.text.LineEnd(114)
	e.Jump(x.host, from, to)
	x.frame()
	for range 5 {
		if e.SeenAsIs(from, to, true) || !e.SelectionFits(from, to) {
			return
		}
		e.UncoverCaret(x.host)
		x.frame()
		x.frame()
	}
	t.Errorf("five presses of cmd-K on a jump's fitting selection all say \"press again\": top line %d", e.TopLine())
}
