package agentport

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// The compact form (the text route's) says changed-since as the rich one
// does, and neither calls it current.
func TestG84ChangedSinceBothForms(t *testing.T) {
	const quote = "target new"
	b := comments.Batch{ID: "b_1", Items: []comments.Item{{Comment: "c_1", Path: "a.go", Author: comments.Human, Body: "words",
		Status: comments.ChangedSince, Anchor: comments.Anchor{Quote: quote, QuoteLen: len(quote), Lines: comments.Lines{First: 10, Last: 10}}}}}
	p := Render(b, RenderOptions{})
	for name, text := range map[string]string{"rich": p.Text, "compact": p.Compact} {
		for _, want := range []string{"changed since the comment was written", quote, "words", "10"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, text)
			}
		}
		if strings.Contains(text, `status="current"`) || strings.Contains(text, `status="unchecked"`) || strings.Contains(text, "not open in the editor") {
			t.Errorf("%s claims otherwise:\n%s", name, text)
		}
	}
}
