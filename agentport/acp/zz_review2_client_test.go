package acp_test

// Independent review, round 2. Every test here FAILS on the code as reviewed
// and names the promise it holds the package to.

import (
	"testing"
	"unicode"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
)

func review2Unsafe(s string) []rune {
	var out []rune
	for _, r := range s {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			out = append(out, r)
		}
	}
	return out
}

// Promise broken: none written; the brief's attack "sends control characters
// that reach the screen". The agent's JSON-RPC error message and its
// permission question title are passed through verbatim: ESC/BEL sequences
// and a right-to-left override land in EvTurnEnd.Detail (which the Outbox
// stores as the batch's delivery Detail and the editor shows) and in
// Question.Title (shown as the permission prompt, where U+202E can disguise
// what the agent asks to run).
// Repro: agent asks permission titled "rm -rf ‮fdp.txt", then fails the
// prompt with message "\x1b[2J\x1b]0;owned\x07".
func TestReview2_AgentControlCharactersReachTheScreen(t *testing.T) {
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			t.AskPermission("rm -rf ‮fdp.txt", "allow")
			t.Fail(-32000, "\x1b[2J\x1b]0;owned\x07")
		}
	})
	if err := r.send("k", "x"); err != nil {
		t.Fatal(err)
	}
	r.wait("session=requires-action question=q1")
	r.mu.Lock()
	var q *agentport.Question
	for _, ev := range r.events {
		if ev.Kind == agentport.EvQuestion {
			q = ev.Question
		}
	}
	r.mu.Unlock()
	if err := r.client.Answer(t.Context(), r.sid, q.ID, "allow"); err != nil {
		t.Fatal(err)
	}
	r.wait("turn-end[k]=error session=idle")
	r.mu.Lock()
	defer r.mu.Unlock()
	var bad []string
	for _, ev := range r.events {
		if u := review2Unsafe(ev.Detail); ev.Kind == agentport.EvTurnEnd && len(u) > 0 {
			bad = append(bad, "turn-end detail "+string(u))
		}
		if ev.Kind == agentport.EvQuestion {
			if u := review2Unsafe(ev.Question.Title); len(u) > 0 {
				bad = append(bad, "question title "+string(u))
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("agent control runes passed to the screen: %q", bad)
	}
}
