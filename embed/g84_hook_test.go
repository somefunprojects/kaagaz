package embed

// R84, the check when a batch goes out (the outbox hook): a held batch is
// still sent, with the text as written; it says current only if the file
// read then bears that out.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// g84Still is the local disk with no poll inside a test: what an agent
// writes is not in the editor until something reads it.
func g84Still() ev12Opt {
	return ev12With(func(o *Options) { o.Store = filestore.Local{Poll: time.Hour} })
}

const g84Since = "changed since the comment was written"

// g84Hold sends what is drafted, which Deliver refuses as busy, then lets
// fn change the world, then releases it; it returns what went out then.
func (p *ev12) g84Hold(fn func()) ev12Got {
	p.t.Helper()
	p.answers(func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			return 0, ErrBusy
		}
		return HandedOver, nil
	})
	p.send()
	p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
	fn()
	p.ed.Ready()
	waitFor(p.t, "the held batch", func() bool { return len(p.deliveries()) >= 2 })
	p.quiet()
	ds := p.deliveries()
	if len(ds) != 2 {
		p.t.Fatalf("%d calls of Deliver, want 2", len(ds))
	}
	p.state("handed over, not held again or uncertain", func(st State) bool { return st.Last.Delivery == comments.HandedOver })
	return ds[1]
}

// g84Stale: every item of g says it changed since, in Items and in Text,
// with the quote and lines as written, and none says current.
func g84Stale(t *testing.T, g ev12Got, want ...ev12Want) {
	t.Helper()
	if len(g.Items) != len(want) {
		t.Fatalf("DROPPED: %d items, want %d", len(g.Items), len(want))
	}
	blocks := strings.Split(g.Text, "\n<comment id=\"")[1:]
	for i, w := range want {
		it := g.Items[i]
		if it.Status != string(comments.ChangedSince) || it.Path != w.path || it.Quote != w.quote || it.Body != w.body || it.Lines != (Lines{w.first, w.last}) {
			t.Errorf("item %d: %+v, want changed-since %+v as written", i, it, w)
		}
		b := blocks[i]
		tag, rest, _ := strings.Cut(b, ">\n")
		if !strings.Contains(tag, `status="changed-since"`) || strings.Contains(tag, ` lines="`) || !strings.Contains(tag, `was_lines="`) {
			t.Errorf("Text's tag claims a place: %q", tag)
		}
		if !strings.Contains(rest, g84Since) || !strings.Contains(rest, w.quote) || !strings.Contains(rest, "<ask>"+w.body+"</ask>") || strings.Contains(rest, "<now ") {
			t.Errorf("Text does not say it changed since, with the text as written:\n%s", b)
		}
	}
}

func TestG84HookHeldBatch(t *testing.T) {
	fresh := ev12Twenty(ev12Fresh)
	write := func(text string) func(t *testing.T, abs string) {
		return func(t *testing.T, abs string) {
			if err := os.WriteFile(abs, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		do   func(t *testing.T, abs string)
		same bool // the anchored text still stands on its lines
	}{
		{"untouched", func(*testing.T, string) {}, true},
		{"changed below", write(strings.Replace(fresh, "bodyP", "agent P", 1)), true},
		{"changed on the line", write(ev12Twenty("target very new")), false},
		{"the line grew at its end", write(ev12Twenty(ev12Fresh + "er")), false},
		{"changed above", write("agent\n" + fresh), false},
		{"changed above, as many lines", write(strings.Replace(fresh, "bodyC", "agent C", 1)), false},
		{"the same text now on another line", write(strings.Replace(fresh, "bodyD", ev12Fresh, 1)), false},
		{"the line deleted", write(strings.Replace(fresh, ev12Fresh+"\n", "", 1)), false},
		{"emptied", write(""), false},
		{"cut short", write(fresh[:20]), false},
		{"made CRLF", write(strings.ReplaceAll(fresh, "\n", "\r\n")), false},
		{"made binary", write("\xff\xfe\x00\x01\x02"), false},
		{"deleted", func(t *testing.T, abs string) { must(t, os.Remove(abs)) }, false},
		{"renamed", func(t *testing.T, abs string) { must(t, os.Rename(abs, abs+".moved")) }, false},
		{"its directory renamed", func(t *testing.T, abs string) { must(t, os.Rename(filepath.Dir(abs), filepath.Dir(abs)+".moved")) }, false},
		{"a directory in its place", func(t *testing.T, abs string) { must(t, os.Remove(abs)); must(t, os.Mkdir(abs, 0o755)) }, false},
		// Promise: an unreadable file never reads as current. Under the
		// fallback (manager, 2026-11-28) it cannot be shown to have changed
		// either, so it goes as unchecked, which claims nothing (was
		// changed-since).
		{"unreadable", func(t *testing.T, abs string) {
			if os.Geteuid() == 0 {
				t.Skip("root reads everything")
			}
			must(t, os.Chmod(abs, 0))
			t.Cleanup(func() { os.Chmod(abs, 0o644) })
		}, false},
	} {
		for _, s := range ev12CodeSurfaces {
			t.Run(c.name+"/"+string(s), func(t *testing.T) {
				root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: fresh})
				p := ev12New(t, root, head, "", g84Still())
				p.comment12(s, 10, "words")
				g := p.g84Hold(func() { c.do(t, filepath.Join(root, filepath.FromSlash(ev12Path))) })
				if c.same {
					p.check(g, ev12At(s, 10, "words"))
					if g.Items[0].Status != string(comments.Current) {
						t.Errorf("status %q, the text still stands", g.Items[0].Status)
					}
					return
				}
				if c.name == "unreadable" {
					g84Unchecked(t, g, ev12At(s, 10, "words"))
					return
				}
				g84Stale(t, g, ev12At(s, 10, "words"))
			})
		}
	}
}

// g84Unchecked: every item of g goes as unchecked, claiming no place, with
// the quote and lines as written.
func g84Unchecked(t *testing.T, g ev12Got, want ...ev12Want) {
	t.Helper()
	if len(g.Items) != len(want) {
		t.Fatalf("DROPPED: %d items, want %d", len(g.Items), len(want))
	}
	blocks := strings.Split(g.Text, "\n<comment id=\"")[1:]
	for i, w := range want {
		it := g.Items[i]
		if it.Status != string(comments.Unchecked) || it.Path != w.path || it.Quote != w.quote || it.Body != w.body || it.Lines != (Lines{w.first, w.last}) {
			t.Errorf("item %d: %+v, want unchecked %+v as written", i, it, w)
		}
		tag, rest, _ := strings.Cut(blocks[i], ">\n")
		if !strings.Contains(tag, `status="unchecked"`) || strings.Contains(tag, ` lines="`) || strings.Contains(rest, "<now ") {
			t.Errorf("Text claims a place: %q", blocks[i])
		}
	}
}

// A review reload reads the tree, not the buffers: the place is still not
// vouched for.
func TestG84HookHeldAcrossReviewReload(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		g := p.g84Hold(func() {
			baseWrite(t, p.root, ev12Path, "agent\n"+ev12Twenty(ev12Fresh))
			if err := p.ed.Run(CmdReviewReload); err != nil {
				t.Fatal(err)
			}
			p.settle()
		})
		g84Stale(t, g, ev12At(s, 10, "words"))
	}, g84Still())
}

// The Editor is made again over the same Book; the file is open or not.
func TestG84HookHeldAcrossRestart(t *testing.T) {
	const name = "plain.txt" // not in the review, so nothing holds it open
	text := ev12Twenty(ev12Fresh)
	for _, c := range []struct {
		name, open, now string
		same            bool
	}{
		{"closed, untouched", "other.go", text, true},
		{"closed, changed above", "other.go", "agent\n" + text, false},
		{"closed, changed on the line", "other.go", ev12Twenty("target very new"), false},
		{"open, untouched", name, text, true},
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
			at, _ := p.seeLine(10, ev12Fresh)
			p.press(at, 1, 0)
			p.commentKey()
			p.say("words")
			p.send()
			p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
			p.closeNow()
			baseWrite(t, root, name, c.now)

			q := ev12New(t, root, head, c.open, keep)
			q.ed.Ready()
			waitFor(t, "the held batch", func() bool { return len(q.deliveries()) >= 1 })
			q.quiet()
			w := ev12Want{path: name, first: 10, last: 10, quote: ev12Fresh, body: "words"}
			if c.same {
				q.check(q.deliveries()[0], w)
				if st := q.deliveries()[0].Items[0].Status; st != string(comments.Current) {
					t.Errorf("status %q of an untouched file", st)
				}
				return
			}
			g84Stale(t, q.deliveries()[0], w)
		})
	}
}

func (p *ev12) g84Add(line int, text, body string) {
	p.t.Helper()
	p.ui(func(ws *ui.Workspace) {
		snap := ws.DocumentOf(ev12Path).Buf.Snapshot()
		a := snap.Text().LineStart(line - 1)
		if _, err := p.ed.book.Add(ev12Path, comments.Selection{Rev: uint64(snap.Rev()), Start: a, End: a + len(text), Quote: text}, body, comments.Human); err != nil {
			p.t.Error(err)
		}
		ws.BookChanged()
	})
}

func TestG84HookTwoOnOneRange(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "first")
		p.g84Add(10, ev12Fresh, "second")
		p.settle()
		g := p.g84Hold(func() { baseWrite(t, p.root, ev12Path, ev12Twenty("target very new")) })
		g84Stale(t, g, ev12At(s, 10, "first"), ev12At(s, 10, "second"))
		if g.Items[0].Comment == g.Items[1].Comment {
			t.Error("the two are one")
		}
	}, g84Still())
}

// One stale item makes no other stale, and a comment on removed lines
// needs no file.
func TestG84HookEachItemOnItsOwn(t *testing.T) {
	root, head := ev12Repo(t,
		map[string]string{ev12Path: ev12Twenty(ev12Old), "b.txt": "k1\nwas\n"},
		map[string]string{ev12Path: ev12Twenty(ev12Fresh), "b.txt": "k1\nis\n"})
	p := ev12New(t, root, head, "", g84Still(), ev12Size(900, 1400))
	p.comment12(ev12Removed, 10, "on the base")
	p.comment12(ev12File, 10, "on work")
	p.into(ev12File, "b.txt")
	at, _ := p.seeLine(2, "is")
	p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
	p.commentKey()
	p.say("on b")
	g := p.g84Hold(func() {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(ev12Path))); err != nil {
			t.Fatal(err)
		}
	})
	var got []string
	for _, it := range g.Items {
		got = append(got, it.Body+"="+it.Status)
	}
	if want := []string{"on the base=removed", "on work=changed-since", "on b=current"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The hook reads: it never saves what the person typed.
func TestG84HookNeverSaves(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		g := p.g84Hold(p.typeAbove)
		g84Stale(t, g, ev12At(s, 10, "words"))
		d, err := os.ReadFile(filepath.Join(p.root, filepath.FromSlash(ev12Path)))
		if err != nil || string(d) != ev12Twenty(ev12Fresh) || !p.ed.State().Dirty {
			t.Errorf("the send's check saved or merged: %q %v", d, err)
		}
	}, g84Still())
}
