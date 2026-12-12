package ui

// Independent review of job G (R84), never typed into the code. After a refused
// comment gesture in the file pane the keys go nowhere "until a press or a
// pane's key" (noComment, holdKeys: focus = paneNone). A host's Open and a
// multibuffer shown by an agent keep that (showAt, openExcerpts). An agent's
// "show the review" (dt show --review; Control.Show, wire.ShowReview) does
// not: it gives the keys to the review pane, and the words the person types
// for the box that did not open are typed into the code at the review's caret.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZFable84AgentShowsReviewAfterARefusedCommentKey(t *testing.T) {
	l, s, _, _ := g84Loop(t, "")
	w := l.W
	// the person has a caret in the review's code, from before
	if err := w.CodeGoTo(s.h, "target new"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	// then works in the file pane: the caret past the last line, cmd-K
	w.Run(s.h, CmdFilePane)
	end := w.cur.doc.Buf.Snapshot().Text().Len()
	w.cur.ed.SelectRange(paneHost{s.h}, end, end)
	s.settle()
	before := w.cur.doc.Buf.Snapshot().Text().String()
	w.Run(s.h, CmdComment)
	if w.comp != nil || !strings.Contains(w.Message(), "Click a code line to comment") {
		t.Fatalf("setup: the key was not refused: box %v, %q", w.comp != nil, w.Message())
	}
	s.driver().Type("a")
	if got := w.cur.doc.Buf.Snapshot().Text().String(); got != before {
		t.Fatalf("setup: the refusal itself let a letter into the code")
	}
	// the agent, done with its turn, shows the review
	ctl := NewControl(w, wire.NewHub(nil))
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview})
		done <- err
	}()
	for end := time.Now().Add(10 * time.Second); ; {
		s.frame()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		default:
			if time.Now().After(end) {
				t.Fatal("the request did not end")
			}
			time.Sleep(time.Millisecond)
			continue
		}
		break
	}
	s.settle()
	// the person, who pressed nothing since the refusal, types the comment
	s.driver().Type("why is this new")
	if got := w.cur.doc.Buf.Snapshot().Text().String(); got != before {
		t.Errorf("BIG, TYPED INTO CODE: after a refused comment key and no press, an agent's show-review gave the keys to the review's code; f.txt is now\n%s\n(the editor says %q)", got, w.Message())
	}
}
