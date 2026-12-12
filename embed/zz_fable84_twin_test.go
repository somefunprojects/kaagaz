package embed

// Independent review of job G (R84), never wrong. See comments/zz_fable84_twin_test.go
// for the cause: Attach places a comment by its quote where "one whole side
// of the stored context stands", and near a file's end that side is a few
// bytes every block ends with.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// The person comments on the last block's "return total" and quits (the
// draft is kept by the host's Book). The agent deletes that block. The
// person starts the editor again and sends. The harness must not be told
// that the person commented on the first block's "return total".
func TestZZFable84DraftOnADeletedBlockGoesToItsTwin(t *testing.T) {
	const name = "plain.txt" // not in the review
	head := "start a\nreturn total\nend\n" + strings.Repeat("filler\n", 40)
	was := head + "start b\ncount\nreturn total\nend\n"
	for _, held := range []bool{false, true} {
		t.Run(map[bool]string{false: "a draft", true: "a held batch"}[held], func(t *testing.T) {
			book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { book.Close() })
			root, rev := ev12Repo(t, map[string]string{name: was}, map[string]string{name: was})
			keep := ev12With(func(o *Options) { o.Book = book })
			p := ev12New(t, root, rev, name, keep)
			p.answers(func(int, Batch) (Reach, error) { return 0, ErrBusy })
			at, _ := p.seeLine(46, "return total")
			p.press(at, 1, 0)
			p.commentKey()
			p.say("why is total returned here?")
			if held {
				p.send()
				p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
			}
			p.closeNow()
			baseWrite(t, root, name, head) // the agent deletes block b

			q := ev12New(t, root, rev, name, keep)
			q.ed.Ready()
			if !held {
				q.send()
			}
			waitFor(t, "a delivery, or a sentence", func() bool { return len(q.deliveries()) >= 1 || q.ed.State().Drafts > 0 && q.note() != "" })
			q.quiet()
			ds := q.deliveries()
			if len(ds) == 0 {
				return // refused, with a sentence: right
			}
			for _, it := range ds[0].Items {
				if it.Status == string(comments.Current) || it.Status == string(comments.Moved) {
					t.Errorf("BIG, WRONG LINES: the comment was on line 46 (block b, deleted since); it goes as %q on lines %+v, block a's line:\n%s",
						it.Status, it.Lines, ds[0].Text)
				}
			}
		})
	}
}
