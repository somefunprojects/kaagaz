package embed

// Independent review of job G (R84): Batch.Items and Batch.Text must agree. A
// comment the person deleted while its batch was held goes out all the same.
// Text says so (discarded_since="true", "the human discarded this comment").
// Items gives the same comment, with its words, as "unchecked": the status
// of any comment whose file is not open. A host that hands Items to its
// agent hands over a comment the person took back, with no word of it.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

func TestZZFable84DiscardedWhileHeldItemsSayNothing(t *testing.T) {
	const name = "plain.txt"
	text := ev12Twenty(ev12Fresh)
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	root, head := ev12Repo(t, map[string]string{name: text}, map[string]string{name: text})
	p := ev12New(t, root, head, name, ev12With(func(o *Options) { o.Book = book }))
	p.answers(func(int, Batch) (Reach, error) { return 0, ErrBusy })
	at, _ := p.seeLine(10, ev12Fresh)
	p.press(at, 1, 0)
	p.commentKey()
	p.say("words I take back")
	p.send()
	p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
	n := len(p.deliveries())
	// the person deletes it in the tray (cmd-shift-backspace); the Book's
	// Delete is what that key calls
	if err := p.ed.Run(CmdCommentDelete); err != nil || len(book.List(name)) > 0 {
		for _, v := range book.List(name) {
			if err := book.Delete(v.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	p.settle()
	p.answers(nil)
	p.ed.Ready()
	waitFor(t, "the held batch", func() bool { return len(p.deliveries()) > n })
	p.quiet()
	g := p.deliveries()[n]
	if !strings.Contains(g.Text, "discarded") {
		t.Logf("Text does not say discarded either:\n%s", g.Text)
	}
	for _, it := range g.Items {
		if it.Body != "" && it.Status != "discarded" {
			t.Errorf("SMALL, ITEMS AND TEXT DISAGREE: Text says the person discarded the comment; Items hands it over as %q on %s:%+v with its words %q", it.Status, it.Path, it.Lines, it.Body)
		}
	}
}
