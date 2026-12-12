package embed

// R84: the hook keeps or lowers what the Book recorded, never raises it.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

func TestG84LostNeverRaised(t *testing.T) {
	text := "one\ntwo\n\nfour\nfive\n"
	empty := map[string]string{
		"empty line typed on": "one\ntwo\nx\nfour\nfive\n",
		"empty line joined":   "one\ntwo\nfour\nfive\n",
		"empty line deleted":  "one\ntwo\nfour\nfive\n",
	}
	ranged := map[string]string{
		"line deleted":   "one\ntwo\n\nfive\n",
		"quote changed":  "one\ntwo\n\nFOUR\nfive\n",
		"emptied in two": "one\ntwo\n\nr\nfive\n",
	}
	for _, how := range []string{"open", "closed and restarted", "held across a reload"} {
		for name, now := range merged(empty, ranged) {
			t.Run(how+"/"+name, func(t *testing.T) {
				book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { book.Close() })
				root, head := ev12Repo(t, map[string]string{"e.txt": text}, map[string]string{"e.txt": text})
				keep := ev12With(func(o *Options) { o.Book = book })
				p := ev12New(t, root, head, "e.txt", keep)
				p.answers(func(int, Batch) (Reach, error) { return 0, ErrBusy })
				if _, ok := empty[name]; ok {
					_, end := p.seeLine(2, "two")
					p.press(port.Point{X: end.X + 1, Y: end.Y}, 1, 0)
					p.sf.key(port.KeyDown, 0)
					p.frame()
				} else {
					at, _ := p.seeLine(4, "four")
					p.press(at, 1, 0)
				}
				p.commentKey()
				p.say("words")
				p.send()
				p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
				p.agent("e.txt", now)
				if name == "emptied in two" {
					p.agent("e.txt", "one\ntwo\n\n\nfive\n")
				}
				q := p
				switch how {
				case "closed and restarted":
					p.closeNow()
					q = ev12New(t, root, head, "other.go", keep)
				case "held across a reload":
					p.ed.Run(CmdReviewReload)
					p.settle()
				}
				q.answers(nil)
				q.ed.Ready()
				waitFor(t, "the held batch", func() bool { return len(q.deliveries()) >= 1 })
				q.quiet()
				g := q.deliveries()[len(q.deliveries())-1]
				it := g.Items[0]
				switch comments.AnchorStatus(it.Status) {
				case comments.Current, comments.Moved:
					if _, gone := empty[name]; gone || name == "line deleted" || name == "emptied in two" {
						t.Errorf("RAISED: lost, yet sent %s on %v: %q", it.Status, it.Lines, g.Text)
					}
				}
				if strings.Contains(g.Text, `status="current"`) && it.Status != string(comments.Current) {
					t.Error("the forms disagree")
				}
			})
		}
	}
}

func merged(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
