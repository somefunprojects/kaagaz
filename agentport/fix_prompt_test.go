package agentport_test

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
)

// The root in the preamble is read by Markdown's rules: a code span, or a
// Go literal in one when it cannot be shown as is; never entities.
func TestRootIsACodeSpan(t *testing.T) {
	for root, want := range map[string]string{
		"/home/me/R&D \"v2\"": "Paths are relative to `/home/me/R&D \"v2\"`.",
		"/w/a`b":              "Paths are relative to ``/w/a`b``.",
		"/w/`x`":              "Paths are relative to `` /w/`x` ``.",
		"/w/caf\xe9":          "Paths are relative to the directory written as this Go string literal: `\"/w/caf\\xe9\"`.",
	} {
		text := agentport.Render(zzPromptBatch("a.go", "fix"), agentport.RenderOptions{Root: root}).Text
		if !strings.Contains(text, "\n"+want+"\n") {
			t.Errorf("root %q: want line %q in\n%s", root, want, text)
		}
		rv, err := readPrompt(text)
		if err != nil {
			t.Fatal(err)
		}
		if rv.Root != root {
			t.Errorf("root %q read back as %q", root, rv.Root)
		}
	}
}
