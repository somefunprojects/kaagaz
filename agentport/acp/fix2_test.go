package acp_test

import (
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
)

// A subscriber that panics is recovered and counted; the other subscribers
// still get every event, and the process lives.
func TestSubscriberPanicIsRecovered(t *testing.T) {
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) { t.Say("hi"); t.End("end_turn") }
	})
	if _, err := r.client.Subscribe(r.sid, func(agentport.Event) { panic("subscriber exploded") }); err != nil {
		t.Fatal(err)
	}
	if err := r.send("k", "x"); err != nil {
		t.Fatal(err)
	}
	r.wait("turn-end[k]=end-turn session=idle")
	if st := r.client.Stats(); st.Panics == 0 {
		t.Fatalf("Stats = %+v: the panics were not counted", st)
	}
}
