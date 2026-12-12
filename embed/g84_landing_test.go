package embed

// R84: a host's command that goes to a pane over an open box goes there,
// and the words that follow still edit nothing.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestG84CommandOverABox(t *testing.T) {
	for _, id := range []string{CmdReviewPane, CmdFilePane, CmdReviewReload} {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.begin(s, 10)
			p.typeOK("half ")
			if err := p.ed.Run(id); err != nil {
				t.Fatal(err)
			}
			p.settle()
			p.typeOK(g84Words)
			p.sf.event(port.PasteEvent{Text: g84Words})
			p.g84Clean(g84Words)
			if n := p.ed.State().Drafts; n != 1 {
				t.Errorf("KEPT: %d drafts", n)
			}
		})
	}
}
