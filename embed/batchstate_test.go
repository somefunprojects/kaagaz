package embed

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
)

// rank orders the states: every move but a new Deliver (the batch goes out
// again) and a failed Deliver (the outbox owns it) goes forward.
var rank = map[bstate]int{
	bsNone: 0, bsSending: 1, bsSendingStart: 2, bsSendingEnd: 3,
	bsQueued: 4, bsStarted: 5, bsWaiting: 5, bsEnded: 6, bsHanded: 6, bsTaken: 6,
}

func TestBatchMovesOnlyForward(t *testing.T) {
	for from, row := range moves {
		for ev, m := range row {
			if ev == beDeliver || ev == beError {
				continue
			}
			if rank[m.to] < rank[from] {
				t.Errorf("%d --%d--> %d goes back", from, ev, m.to)
			}
		}
	}
	for _, s := range []bstate{bsEnded, bsHanded, bsTaken} {
		for ev := beQueued; ev <= beReady; ev++ {
			if m := step(s, ev); m.to != s || m.act != baNone {
				t.Errorf("final state %d moved on %d: %+v", s, ev, m)
			}
		}
	}
}

// outcome is what the outbox heard about one batch.
type outcome struct {
	starts, ends, taken int
	stop                agentport.StopReason
	order               bool // a start, if any, came before the end
}

func (o outcome) String() string {
	return fmt.Sprintf("starts %d ends %d (%s) taken %d", o.starts, o.ends, o.stop, o.taken)
}

// TestEveryOrderingOfDeliverTurnReady drives one batch through each
// ordering of Deliver's return, one Turn report and Ready (Deliver has
// always begun first) and checks what the outbox hears: each report is
// applied once, the turn ends at most once, and the order changes the
// result only where the host's own words came in that order.
func TestEveryOrderingOfDeliverTurnReady(t *testing.T) {
	reaches := map[string]bevent{"queued": beQueued, "started": beStarted, "handed": beHanded, "wait": beWait, "error": beError}
	turns := map[string]Turn{"start": TurnStarted, "done": TurnDone, "failed": TurnFailed, "lost": TurnLost}
	stops := map[Turn]agentport.StopReason{TurnDone: agentport.StopEndTurn, TurnFailed: agentport.StopError, TurnLost: agentport.StopLost}
	const D, T, R = 'D', 'T', 'R'
	orders := []string{"DTR", "DRT", "TDR", "TRD", "RDT", "RTD"}
	for rn, rev := range reaches {
		for tn, tv := range turns {
			for _, order := range orders {
				name := rn + "/" + tn + "/" + order
				p := newHostPort(&Editor{})
				var heard []agentport.Event
				p.apply("b", beDeliver, agentport.Event{})
				for _, c := range order {
					switch c {
					case D:
						heard = append(heard, p.apply("b", rev, agentport.Event{})...)
					case T:
						ev, rep := beTurnEnd, agentport.Event{Kind: agentport.EvTurnEnd, Key: "b", Stop: stops[tv]}
						if tv == TurnStarted {
							ev, rep = beTurnStart, agentport.Event{Kind: agentport.EvTurnStart, Key: "b"}
						}
						heard = append(heard, p.apply("b", ev, rep)...)
					case R:
						heard = append(heard, p.apply("b", beReady, agentport.Event{})...)
					}
				}
				var got outcome
				got.order = true
				for _, ev := range heard {
					switch ev.Kind {
					case agentport.EvTurnStart:
						got.starts++
						if got.ends > 0 {
							got.order = false
						}
					case agentport.EvTurnEnd:
						got.ends++
						got.stop = ev.Stop
					case agentport.EvTaken:
						got.taken++
					}
				}
				// Ready counts only once Deliver has returned, and only if no
				// end was reported before it.
				readyAfterD := indexOf(order, R) > indexOf(order, D)
				turnFirst := indexOf(order, T) < indexOf(order, R) || !readyAfterD
				var want outcome
				want.order = true
				switch rev {
				case beQueued, beStarted:
					switch {
					case tv == TurnStarted:
						// Deliver's answer Started already says it began;
						// after the idle end a start is too late.
						if rev == beQueued && (!readyAfterD || indexOf(order, T) < indexOf(order, R)) {
							want.starts = 1
						}
						if readyAfterD {
							want.ends, want.stop = 1, agentport.StopEndTurn
						}
					case turnFirst:
						want.ends, want.stop = 1, stops[tv]
					default: // the host said idle (turn over) first
						want.ends, want.stop = 1, agentport.StopEndTurn
					}
				case beHanded:
					want.taken = 1
				case beWait:
					if readyAfterD {
						want.taken = 1
					}
				case beError:
					// Whatever the host reported is passed on as it came:
					// the outbox judges it against the batch it holds.
					if tv == TurnStarted {
						want.starts = 1
					} else {
						want.ends, want.stop = 1, stops[tv]
					}
				}
				if got != want {
					t.Errorf("%s: heard %v, want %v (%v)", name, got, want, heard)
				}
				if len(p.early) != 0 {
					t.Errorf("%s: a kept report outlived Deliver's return", name)
				}
			}
		}
	}
}

func indexOf(s string, c rune) int {
	for i, x := range s {
		if x == c {
			return i
		}
	}
	return -1
}
