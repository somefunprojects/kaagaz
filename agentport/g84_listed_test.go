package agentport

import (
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// R84, found and not fixed: a comment whose place is lost still gives the
// route a link to the line it was on (ACP's resource link).
func TestG84ListedLostCommentLinksNoLine(t *testing.T) {
	t.Skip("listed, not fixed (job G stopped growing, manager 2026-11-23): a lost comment still links its old line")
	for _, st := range []comments.AnchorStatus{comments.Orphaned, comments.ChangedSince} {
		p := Render(comments.Batch{ID: "b_1", Items: []comments.Item{{Comment: "c_1", Path: "a.go", Author: comments.Human, Body: "words",
			Status: st, Anchor: comments.Anchor{Quote: "was here", QuoteLen: 8, Lines: comments.Lines{First: 10, Last: 10}}}}}, RenderOptions{})
		if len(p.Files) != 1 || p.Files[0].Line != 0 {
			t.Errorf("%s: linked to %+v, a line it is not known to be on", st, p.Files)
		}
	}
}
