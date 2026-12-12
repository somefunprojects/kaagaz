package embed

// rev-fl12-g (fresh reviewer of job G, R84): attacks on the outbox hook.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// A comment on an empty line, held; the line is then typed on or joined to
// the one above, saved, and the editor is made again with the file closed.
// Open, the Book calls it orphaned (comments/DECISIONS.md: "typed on or
// joined to a neighbour it is orphaned"). At send the hook must not call it
// current or moved: the empty line it was on is no longer there.
func TestZZRev12gHookEmptyLineGoneWhileClosed(t *testing.T) {
	const name = "plain.txt"
	text := ev12Twenty("")
	for _, c := range []struct {
		name string
		edit func(p *ev12)
	}{
		{"typed on", func(p *ev12) { p.typeOK("x") }},
		{"joined to the line above", func(p *ev12) { p.sf.key(port.KeyBackspace, 0) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { book.Close() })
			root, head := ev12Repo(t, map[string]string{name: text}, map[string]string{name: text})
			keep := ev12With(func(o *Options) { o.Book = book })
			p := ev12New(t, root, head, name, keep)
			p.answers(func(int, Batch) (Reach, error) { return 0, ErrBusy })
			p.press(emptyTen(p), 1, 0)
			p.commentKey()
			p.say("add a function here")
			p.send()
			p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })

			p.press(emptyTen(p), 1, 0)
			c.edit(p)
			p.settle()
			if err := p.ed.Run(CmdSave); err != nil {
				t.Fatal(err)
			}
			p.state("saved", func(st State) bool { return !st.Dirty })
			for _, v := range book.List(name) {
				if v.Status != comments.Orphaned {
					t.Logf("open, the Book says %s at %+v (the empty line is gone)", v.Status, v.Now)
				}
			}
			p.closeNow()

			q := ev12New(t, root, head, "other.go", keep)
			q.ed.Ready()
			waitFor(t, "the held batch", func() bool { return len(q.deliveries()) >= 1 })
			q.quiet()
			g := q.deliveries()[0]
			if len(g.Items) != 1 {
				t.Fatalf("DROPPED: %d items", len(g.Items))
			}
			it := g.Items[0]
			if it.Status == string(comments.Current) || it.Status == string(comments.Moved) {
				t.Errorf("BIG: a comment on an empty line that is gone goes as %s on lines %+v (line 9 %q, line 10 %q):\n%s",
					it.Status, it.Lines, line(q, root, name, 9), line(q, root, name, 10), g.Text)
			}
		})
	}
}

func line(_ *ev12, root, name string, n int) string {
	d := readFile(root, name)
	ls := strings.Split(d, "\n")
	if n-1 < len(ls) {
		return ls[n-1]
	}
	return ""
}

func readFile(root, name string) string {
	b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	return string(b)
}

// emptyTen is the start of line 10, empty, between bodyI and bodyK.
func emptyTen(p *ev12) port.Point {
	a, _ := p.seeLine(9, "bodyI")
	b, _ := p.seeLine(11, "bodyK")
	return port.Point{X: a.X, Y: (a.Y + b.Y) / 2}
}
