package embed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// Root is a directory below the repository's top, and both levels have a
// file of one name: the review names paths from the top, the workspace from
// Root. A comment never lands on the other file.
func TestEv12MoreSameNameBelowTheTop(t *testing.T) {
	old, now := ev12Twenty(ev12Old), ev12Twenty(ev12Fresh)
	for _, c := range []struct{ name, sub string }{
		{"the same text", now},
		{"another text that holds the changed line", "# the package's own readme\n\nintro\n" + ev12Fresh + "\nmore\nend\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			top, head := ev12Repo(t,
				map[string]string{"README.md": old, "sub/README.md": c.sub, "sub/other.go": ev12Other},
				map[string]string{"README.md": now, "sub/README.md": c.sub, "sub/other.go": ev12Other}) // only the top's is changed
			for _, s := range []ev12Surface{ev12Review, ev12Removed} {
				t.Run(string(s), func(t *testing.T) {
					p := ev12New(t, filepath.Join(top, "sub"), head, "")
					p.reviewKey()
					var at port.Point
					if s == ev12Removed {
						at, _ = p.seeRemoved(ev12Old, 0)
					} else {
						at, _ = p.find(ev12Fresh, 0, func(r ev12Row) bool { return r.text != "" && r.text[0] >= '0' && r.text[0] <= '9' })
					}
					p.press(at, 1, 0)
					if s == ev12Review {
						p.commentKey()
					}
					if !p.composing() {
						if p.note() == "" {
							t.Error("SILENT: no box and no word")
						}
						return
					}
					p.say("about the top's README")
					p.send()
					p.quiet()
					for _, g := range p.deliveries() {
						for _, it := range g.Items {
							t.Errorf("WRONG FILE: pressed in the change of the repository's README.md; Deliver got %q lines %v of Root %s (that is sub/README.md), status %q, quote %q",
								it.Path, it.Lines, filepath.Base(p.root), it.Status, it.Quote)
						}
					}
				})
			}
		})
	}
}

// Two files with the same text: the one pressed is the one named.
func TestEv12MoreTwoFilesSameText(t *testing.T) {
	for _, s := range []ev12Surface{ev12Review, ev12Removed, ev12Multi} {
		t.Run(string(s), func(t *testing.T) {
			old, now := "k1\n"+ev12Old+"\nk3\n", "k1\n"+ev12Fresh+"\nk3\n"
			root, head := ev12Repo(t, map[string]string{"a.txt": old, "b.txt": old}, map[string]string{"a.txt": now, "b.txt": now})
			p := ev12New(t, root, head, "", ev12Size(900, 1400))
			want := ev12Want{path: "b.txt", first: 2, last: 2, quote: ev12Fresh, body: "words"}
			if s == ev12Multi {
				p.sf.on(func(_ port.Client, h port.Host) {
					if err := p.ed.cl.ws.Load().OpenMultibuffer(h, []string{"a.txt:1-3", "b.txt:1-3"}); err != nil {
						t.Error(err)
					}
				})
				p.settle()
			} else {
				p.reviewKey()
			}
			if s == ev12Removed {
				at, _ := p.seeRemoved(ev12Old, 1)
				p.press(at, 1, 0)
				want.quote, want.removed = ev12Old+"\n", true
			} else {
				at, _ := p.find(ev12Fresh, 1, ev12Numbered(2))
				p.press(at, 1, 0)
				p.commentKey()
			}
			p.say("words")
			p.send()
			p.wantOne(want)
		})
	}
}

// An agent's edit that keeps nothing of the commented line.
func TestEv12MoreAgentRewritesTheLine(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		p.agent(ev12Path, ev12Twenty("zq := 7"))
		p.send()
		p.quiet()
		ds := p.deliveries()
		if len(ds) == 0 {
			p.keptAndSaid(1)
			return
		}
		it := ds[0].Items[0]
		if it.Lines != (Lines{10, 10}) || it.Status != string(comments.Changed) || it.Quote != ev12Fresh {
			t.Errorf("item %+v, want line 10, changed, quote %q", it, ev12Fresh)
		}
	})
}

// Agents write a temporary file and rename it over the file.
func TestEv12MoreAgentReplacesTheFile(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		abs := filepath.Join(p.root, filepath.FromSlash(ev12Path))
		next := ev12Insert(ev12Twenty(ev12Fresh), "bodyC", "agent one\nagent two\n")
		if err := os.WriteFile(abs+".tmp", []byte(next), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(abs+".tmp", abs); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the replacement", func() bool {
			ok := false
			p.ui(func(ws *ui.Workspace) {
				d := ws.DocumentOf(ev12Path)
				ok = d == nil || d.Buf.Snapshot().Text().String() == next
			})
			return ok
		})
		p.settle()
		p.send()
		p.wantOne(ev12At(s, 12, "words"))
	})
}

// A held batch whose line is deleted while it waits still goes, marked.
func TestEv12MoreHeldThenLineDeleted(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.answers(func(n int, _ Batch) (Reach, error) {
			if n == 1 {
				return 0, ErrBusy
			}
			return HandedOver, nil
		})
		p.comment12(s, 10, "words")
		p.send()
		p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
		p.agent(ev12Path, strings.Replace(ev12Twenty(ev12Fresh), ev12Fresh+"\n", "", 1))
		p.ed.Ready()
		waitFor(t, "the held batch", func() bool { return len(p.deliveries()) == 2 })
		g := p.deliveries()[1]
		if it := g.Items[0]; it.Status != string(comments.Orphaned) || it.Quote != ev12Fresh || it.Body != "words" {
			t.Errorf("POINTS ELSEWHERE: %+v", it)
		}
		if !strings.Contains(g.Text, "anchor lost") || !strings.Contains(g.Text, ev12Fresh) {
			t.Errorf("Batch.Text does not say the line is gone:\n%s", g.Text)
		}
	})
}

// What is typed when the host shows another file or the pane closes.
func TestEv12MoreBoxLeft(t *testing.T) {
	t.Run("the host opens another file", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.begin(s, 10)
			p.typeOK("words")
			p.open("other.go", Lines{})
			p.settle()
			p.send()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
	t.Run("close", func(t *testing.T) {
		for _, s := range ev12Surfaces {
			t.Run(string(s), func(t *testing.T) {
				book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { book.Close() })
				root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
				p := ev12New(t, root, head, "", ev12With(func(o *Options) { o.Book = book }))
				p.begin(s, 10)
				p.typeOK("words")
				p.closeNow()
				if d := book.Draft(); len(d) != 1 || d[0].Body != "words" {
					t.Errorf("KEPT: %+v", d)
				}
				if len(p.deliveries()) != 0 {
					t.Error("Close sent a comment nobody sent")
				}
			})
		}
	})
}

// A line that wraps in a narrow pane: a press on its second row is that line.
func TestEv12MoreWrappedLineNarrow(t *testing.T) {
	long := func(head string) string { return head + " one two three four five six seven eight nine ten tailword" }
	for _, s := range ev12Surfaces {
		t.Run(string(s), func(t *testing.T) {
			root, head := ev12Repo(t, map[string]string{"w.txt": "k1\n" + long("was") + "\nk3\n"}, map[string]string{"w.txt": "k1\n" + long("is") + "\nk3\n"})
			p := ev12New(t, root, head, "", ev12Size(320, 900))
			p.into(s, "w.txt")
			want := ev12Want{path: "w.txt", first: 2, last: 2, quote: long("is"), body: "words"}
			if s == ev12File {
				// the file pane does not wrap: the visible part is pressed
				at, _ := p.seeLine(2, "is one")
				p.press(at, 1, 0)
			} else if s == ev12Removed {
				at, _ := p.see("tailword", 0)
				p.press(at, 1, 0)
				want.quote, want.removed = long("was")+"\n", true
			} else {
				nth := 0
				if s == ev12Review {
					nth = 1 // under the removed line's
				}
				at, _ := p.see("tailword", nth)
				p.press(at, 1, 0)
			}
			if s != ev12Removed {
				p.commentKey()
			}
			p.say("words")
			p.send()
			p.wantOne(want)
		})
	}
}

// Text typed into the review's own excerpt, then a comment on it.
func TestEv12MoreEditInThePaneThenComment(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.into(s, ev12Path)
		_, end := p.seeLine(10, ev12Fresh)
		p.press(port.Point{X: end.X + 1, Y: end.Y}, 1, 0)
		p.typeOK("!")
		p.commentKey()
		p.say("words")
		p.send()
		p.wantOne(ev12Want{path: ev12Path, first: 10, last: 10, quote: ev12Fresh + "!", body: "words"})
	})
}

// esc leaves the box a press on a removed row opened; the comment key again
// is that row or a refusal, not another line.
func TestEv12MoreKeyAfterEscOnRemovedRow(t *testing.T) {
	base := strings.Replace(ev12Twenty(ev12Old), "bodyP", "was P", 1)
	root, head := ev12Repo(t, map[string]string{ev12Path: base}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
	p := ev12New(t, root, head, "", ev12Size(900, 1400))
	p.reviewKey()
	at, _ := p.seeLine(16, "bodyP")
	p.press(at, 1, 0)
	at, _ = p.seeRemoved(ev12Old, 0)
	p.press(at, 1, 0)
	p.needBox()
	p.sf.key(port.KeyEscape, 0)
	p.settle()
	p.commentKey()
	if !p.composing() {
		return
	}
	p.say("words")
	p.send()
	p.wantOne(ev12At(ev12Removed, 10, "words"))
}

func TestEv12MoreOddFiles(t *testing.T) {
	for _, c := range []struct{ name, path, text, pick, quote string }{
		{"byte order mark", "bom.txt", "\ufefffirst line\nsecond\n", "second", "second"},
		{"path with markup", `a&b "c".txt`, "first\nsecond\n", "second", "second"},
		{"tabs at 320 px", "t.txt", "first\n\t\tsecond\n", "second", "\t\tsecond"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, head := ev12Repo(t, map[string]string{c.path: c.text}, map[string]string{c.path: c.text})
			p := ev12New(t, root, head, c.path, ev12Size(320, 700))
			at, _ := p.seeLine(2, c.pick)
			p.press(at, 1, 0)
			p.commentKey()
			p.say("words")
			p.send()
			p.quiet()
			ds := p.deliveries()
			if len(ds) != 1 {
				t.Fatalf("REACH: %d deliveries; %q", len(ds), p.note())
			}
			if it := ds[0].Items[0]; it.Path != c.path || it.Lines != (Lines{2, 2}) || it.Quote != c.quote {
				t.Errorf("item %+v", it)
			}
			if !strings.Contains(strings.NewReplacer("&amp;", "&", "&quot;", `"`).Replace(ds[0].Text), `file="`+c.path+`"`) {
				t.Errorf("Batch.Text does not name %q:\n%s", c.path, ds[0].Text)
			}
		})
	}
}

// Send with the box open and empty: the other draft is kept and that is said.
func TestEv12MoreSendWithEmptyBox(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		p.into(ev12File, ev12Path)
		at, _ := p.seeLine(3, "bodyC")
		p.press(at, 1, 0)
		p.commentKey()
		p.sf.spec("ctrl-alt-enter")
		time.Sleep(50 * time.Millisecond)
		p.settle()
		if len(p.deliveries()) == 0 {
			if p.note() == "" {
				t.Error("SILENT")
			}
			p.sf.key(port.KeyEscape, 0)
			p.send()
		}
		p.wantOne(ev12At(s, 10, "words"))
	})
}
