package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/view"
)

// The state of a comment handed to a route that cannot report arrival
// (R26) is short and says no more than the route knows: whether the text
// still waits for the person, and where.
func TestHandedLabel(t *testing.T) {
	th := view.DefaultTheme(true)
	term := string(agentport.Routed(agentport.RouteText, "t1"))
	clip := string(agentport.Routed(agentport.RouteText, textsink.ClipboardSession))
	for _, c := range []struct {
		b    comments.Batch
		want string
	}{
		{comments.Batch{Target: term}, "pasted, not yet sent"},
		{comments.Batch{Target: term, Taken: true}, "entered in the terminal"},
		{comments.Batch{Target: clip}, "copied, not yet pasted"},
		{comments.Batch{Target: clip, Taken: true}, "pasted"},
	} {
		got, _ := handedLabel(&th, c.b)
		if got != c.want {
			t.Errorf("%+v: %q, want %q", c.b, got, c.want)
		}
		for _, claim := range []string{"deliver", "arriv", "agent"} {
			if strings.Contains(got, claim) {
				t.Errorf("%q says something of the agent's side, which this route cannot know", got)
			}
		}
		if len(got) > 24 {
			t.Errorf("%q is long for a state", got)
		}
	}
}
