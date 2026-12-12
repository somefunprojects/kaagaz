package embed

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// The attack file: line 10 is changed, and its removed line is the base's
// line 10. Line 3 is far above it, line 16 far below.
func ev12Twenty(target string) string {
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		if i == 10 {
			b.WriteString(target + "\n")
		} else {
			b.WriteString("body" + string(rune('A'+i-1)) + "\n")
		}
	}
	return b.String()
}

const (
	ev12Path  = "src/work.go"
	ev12Old   = "target old"
	ev12Fresh = "target new"
)

var ev12Surfaces = []ev12Surface{ev12File, ev12Multi, ev12Review, ev12Removed}

func ev12Each(t *testing.T, surfaces []ev12Surface, fn func(t *testing.T, p *ev12, s ev12Surface), opts ...ev12Opt) {
	for _, s := range surfaces {
		t.Run(string(s), func(t *testing.T) {
			root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
			fn(t, ev12New(t, root, head, "", opts...), s)
		})
	}
}

// begin opens the box on the target line of surface s, which is now at line.
func (p *ev12) begin(s ev12Surface, line int) {
	p.t.Helper()
	p.into(s, ev12Path)
	if s == ev12Removed {
		at, _ := p.seeRemoved(ev12Old, 0)
		p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
	} else {
		at, _ := p.seeLine(line, ev12Fresh)
		p.press(port.Point{X: at.X + 10, Y: at.Y}, 1, 0)
		p.commentKey()
	}
	p.needBox()
}

func (p *ev12) comment12(s ev12Surface, line int, body string) {
	p.t.Helper()
	p.begin(s, line)
	p.say(body)
}

func ev12At(s ev12Surface, line int, body string) ev12Want {
	if s == ev12Removed {
		return ev12Want{path: ev12Path, first: 10, last: 10, quote: ev12Old + "\n", body: body, removed: true}
	}
	return ev12Want{path: ev12Path, first: line, last: line, quote: ev12Fresh, body: body}
}

// typeAbove puts two unsaved lines above the target, in the file pane.
func (p *ev12) typeAbove() {
	p.t.Helper()
	p.into(ev12File, ev12Path)
	_, end := p.seeLine(3, "bodyC")
	p.press(port.Point{X: end.X + 1, Y: end.Y}, 1, 0)
	p.typeOK("\nextra one\nextra two")
	p.settle()
	if !p.ed.State().Dirty {
		p.t.Fatal("the typing left no unsaved edit")
	}
}

func ev12Insert(text, after, add string) string {
	return strings.Replace(text, after+"\n", after+"\n"+add, 1)
}

func TestEv12AttackUnsavedEditsAbove(t *testing.T) {
	t.Run("before the comment", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.typeAbove()
			p.comment12(s, 12, "words")
			p.send()
			p.wantOne(ev12At(s, 12, "words"))
		})
	})
	t.Run("after the comment", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			p.typeAbove()
			p.send()
			p.wantOne(ev12At(s, 12, "words"))
		})
	})
}

func TestEv12AttackAgentEditAbove(t *testing.T) {
	edited := ev12Insert(ev12Twenty(ev12Fresh), "bodyC", "agent one\nagent two\n")
	t.Run("before the comment", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.into(s, ev12Path)
			p.agent(ev12Path, edited)
			p.comment12(s, 12, "words")
			p.send()
			p.wantOne(ev12At(s, 12, "words"))
		})
	})
	t.Run("while the box is open", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.begin(s, 10)
			p.typeOK("half ")
			p.agent(ev12Path, edited)
			p.say("typed")
			p.send()
			p.wantOne(ev12At(s, 12, "half typed"))
		})
	})
	t.Run("before sending", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			p.agent(ev12Path, edited)
			p.send()
			p.wantOne(ev12At(s, 12, "words"))
		})
	})
	t.Run("directly above", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			p.agent(ev12Path, ev12Insert(ev12Twenty(ev12Fresh), "bodyI", "agent\n"))
			p.send()
			p.wantOne(ev12At(s, 11, "words"))
		})
	})
}

// An agent edit inside the commented line: the comment still names that line
// and says it changed, with what was quoted.
func TestEv12AttackAgentEditOnLine(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		p.agent(ev12Path, ev12Twenty("target very new"))
		p.send()
		if s == ev12Removed {
			p.wantOne(ev12At(s, 10, "words"))
			return
		}
		p.quiet()
		ds := p.deliveries()
		if len(ds) != 1 || len(ds[0].Items) != 1 {
			t.Fatalf("REACH: %d deliveries; the editor says %q", len(ds), p.note())
		}
		it := ds[0].Items[0]
		if it.Path != ev12Path || it.Lines != (Lines{10, 10}) || it.Quote != ev12Fresh || it.Status != string(comments.Changed) {
			t.Errorf("item %+v, want line 10, quote %q, changed", it, ev12Fresh)
		}
		for _, w := range []string{`status="changed"`, `lines="10"`, ev12Fresh, "target very new", "<ask>words</ask>"} {
			if !strings.Contains(ds[0].Text, w) {
				t.Errorf("Batch.Text lacks %q:\n%s", w, ds[0].Text)
			}
		}
	})
}

var ev12CodeSurfaces = []ev12Surface{ev12File, ev12Multi, ev12Review}

// keptAndSaid: what was not sent is still a draft, and the strip says that
// it was not sent (or that its text is gone), not that there was none.
func (p *ev12) keptAndSaid(drafts int) {
	p.t.Helper()
	if got := p.ed.State().Drafts; got != drafts {
		p.t.Errorf("KEPT: %d drafts, want %d", got, drafts)
	}
	n := strings.ToLower(p.note())
	ok := false
	for _, w := range []string{"gone", "not sent", "left out", "kept"} {
		ok = ok || strings.Contains(n, w)
	}
	if !ok {
		p.t.Errorf("SILENT: a comment was not sent and the editor says %q", p.note())
	}
}

func TestEv12AttackAgentDeletesTheLine(t *testing.T) {
	deleted := strings.Replace(ev12Twenty(ev12Fresh), ev12Fresh+"\n", "", 1)
	t.Run("the only comment", func(t *testing.T) {
		ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			p.agent(ev12Path, deleted)
			p.send()
			p.quiet()
			ds := p.deliveries()
			if len(ds) > 0 { // delivered: then marked as lost, never on another line
				if it := ds[0].Items[0]; it.Status != string(comments.Orphaned) {
					t.Errorf("POINTS ELSEWHERE: %+v", it)
				}
				return
			}
			p.keptAndSaid(1)
		})
	})
	t.Run("beside one that can be sent", func(t *testing.T) {
		ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "on the deleted line")
			p.into(ev12File, ev12Path)
			at, _ := p.seeLine(16, "bodyP")
			p.press(at, 1, 0)
			p.commentKey()
			p.say("on line 16")
			p.agent(ev12Path, deleted)
			p.send()
			p.wantOne(ev12Want{path: ev12Path, first: 15, last: 15, quote: "bodyP", body: "on line 16"})
			p.keptAndSaid(1)
		})
	})
	t.Run("while the box is open", func(t *testing.T) {
		ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.begin(s, 10)
			p.typeOK("words")
			p.agent(ev12Path, deleted)
			p.sf.spec("ctrl-alt-enter")
			p.quiet()
			ds := p.deliveries()
			if len(ds) > 0 {
				if it := ds[0].Items[0]; it.Status != string(comments.Orphaned) {
					t.Errorf("POINTS ELSEWHERE: %+v", it)
				}
				return
			}
			p.keptAndSaid(1)
		})
	})
}

// Of two lines with the same text the commented one is deleted: the comment
// never moves to the other.
func TestEv12AttackTwinDeleted(t *testing.T) {
	two := ev12Insert(ev12Twenty(ev12Fresh), "bodyD", ev12Fresh+"\n") // lines 5 and 11
	one := ev12Insert(ev12Twenty(ev12Fresh), "bodyD", ev12Fresh+"\n")
	i := strings.LastIndex(one, ev12Fresh+"\n")
	one = one[:i] + one[i+len(ev12Fresh)+1:]
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.agent(ev12Path, two)
		p.ed.Run(CmdReviewReload)
		p.settle()
		p.comment12(s, 11, "this one")
		p.agent(ev12Path, one)
		p.send()
		p.quiet()
		for _, g := range p.deliveries() {
			for _, it := range g.Items {
				if it.Lines.From == 5 {
					t.Errorf("POINTS ELSEWHERE: moved to the twin: %+v", it)
				}
			}
		}
	})
}

func TestEv12AttackReload(t *testing.T) {
	t.Run("after the comment", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			if err := p.ed.Run(CmdReviewReload); err != nil {
				t.Fatal(err)
			}
			p.settle()
			p.send()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
	t.Run("cmd-R, twice", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			p.ed.SetCapture(true)
			p.frame()
			p.sf.spec("ctrl-alt-L")
			p.sf.spec("ctrl-alt-L")
			p.settle()
			p.ed.SetCapture(false)
			p.frame()
			p.send()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
	t.Run("cmd-R in the box", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.begin(s, 10)
			p.typeOK("words")
			p.ed.SetCapture(true)
			p.frame()
			p.sf.spec("ctrl-alt-L") // leaves the box: what was typed is a draft
			p.settle()
			p.ed.SetCapture(false)
			p.frame()
			p.send()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
}

func TestEv12AttackAgentCommits(t *testing.T) {
	commit := func(p *ev12) {
		baseGit(p.t, p.root, "add", "-A")
		baseGit(p.t, p.root, "commit", "-q", "-m", "agent")
		p.ed.Run(CmdReviewReload)
		p.settle()
	}
	t.Run("before the comment", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			commit(p)
			p.comment12(s, 10, "words")
			p.send()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
	t.Run("before sending", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			commit(p)
			p.send()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
}

// The agent puts the changed line back: nothing is removed there any more,
// and the comment is still one on the base.
func TestEv12AttackRevertedBeforeSending(t *testing.T) {
	ev12Each(t, []ev12Surface{ev12Removed}, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		p.agent(ev12Path, ev12Twenty(ev12Old))
		p.ed.Run(CmdReviewReload)
		p.settle()
		p.send()
		p.wantOne(ev12At(s, 10, "words"))
	})
}

func TestEv12AttackUndo(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.typeAbove()
		p.comment12(s, 12, "words")
		p.into(ev12File, ev12Path)
		gone := func() bool { return !strings.Contains(p.text(), "extra one") }
		for i := 0; i < 4 && !gone(); i++ { // an undo out of sight takes two presses (R52)
			p.sf.chord('Z', 0)
			p.settle()
		}
		if !gone() {
			t.Fatalf("cmd-Z did not undo; the editor says %q", p.note())
		}
		p.send()
		p.wantOne(ev12At(s, 10, "words"))
	})
}

func TestEv12AttackFold(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		switch s {
		case ev12Multi:
			at, _ := p.seeLine(10, ev12Fresh)
			p.press(at, 1, 0)
			// changed (job B): the excerpt fold command retired; one fold command
			if err := p.ed.Run(ui.CmdFoldItem); err != nil {
				t.Fatal(err)
			}
		default:
			p.reviewKey()
			at, _ := p.seeLine(10, ev12Fresh)
			p.press(at, 1, 0)
			p.ed.Run(CmdMarkReviewed)
			p.settle()
			if p.ed.State().Pane == "review" && ev12ShowsLine(p, 10) { // not folded by the mark itself
				p.ed.Run(ui.CmdFoldItem)
			}
		}
		p.settle()
		if ev12ShowsLine(p, 10) {
			t.Fatalf("the test did not fold the line; the editor says %q; the screen:\n%s", p.note(), p.scr)
		}
		p.send()
		p.wantOne(ev12At(s, 10, "words"))
	})
}

func TestEv12AttackTwoOnOneLine(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "first")
		second := ev12At(s, 10, "second")
		p.into(s, ev12Path)
		if s == ev12Removed {
			at, _ := p.seeRemoved(ev12Old, 0)
			p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
		} else {
			a, z := p.seeLine(10, "get ne")
			p.drag(a, z)
			p.commentKey()
			second.quote = "get ne"
		}
		p.say("second")
		p.send()
		p.wantOne(ev12At(s, 10, "first"), second)
	})
}

func TestEv12AttackDraftReopenedAndEdited(t *testing.T) {
	// removed lines: a draft there is not edited in place (ui/DECISIONS.md, Doubt)
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "first")
		p.begin(s, 10) // the same gesture opens the draft (R56a)
		p.say(" and more")
		p.send()
		p.wantOne(ev12At(s, 10, "first and more"))
	})
}

func TestEv12AttackSendPressedTwice(t *testing.T) {
	t.Run("keys", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			p.sendKey()
			p.sendKey()
			p.sendKey()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
	t.Run("in the box", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.begin(s, 10)
			p.typeOK("words")
			p.sf.spec("ctrl-alt-enter")
			p.sendKey()
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
	t.Run("the host's button", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.comment12(s, 10, "words")
			for range 8 {
				go p.ed.Send()
			}
			p.wantOne(ev12At(s, 10, "words"))
		})
	})
	t.Run("while a save is under way", func(t *testing.T) {
		ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
			p.typeAbove()
			p.comment12(s, 12, "words")
			p.sendKey()
			p.sendKey()
			p.wantOne(ev12At(s, 12, "words"))
		})
	})
}

func TestEv12AttackHeldThenReady(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.answers(func(int, Batch) (Reach, error) { return HandedOverWait, nil })
		p.open("other.go", Lines{})
		p.settle()
		at, _ := p.seeLine(3, "var unrelated")
		p.press(at, 1, 0)
		p.commentKey()
		p.say("the first batch")
		p.send()
		p.state("the first handed over", func(st State) bool { return st.Last.Delivery == comments.HandedOver })
		p.comment12(s, 10, "words")
		p.send()
		p.state("the second held", func(st State) bool { return st.Last.Delivery == comments.Held })
		p.agent(ev12Path, ev12Insert(ev12Twenty(ev12Fresh), "bodyC", "agent one\nagent two\n"))
		if n := len(p.deliveries()); n != 1 {
			t.Fatalf("REACH: %d deliveries before Ready, want 1", n)
		}
		p.ed.Ready()
		p.ed.Ready()
		waitFor(t, "the held batch", func() bool { return len(p.deliveries()) >= 2 })
		p.ed.Ready()
		p.quiet()
		ds := p.deliveries()
		if len(ds) != 2 {
			t.Fatalf("REACH: %d deliveries, want 2", len(ds))
		}
		p.check(ds[1], ev12At(s, 12, "words"))
	})
}

func TestEv12AttackDeliverFailing(t *testing.T) {
	for _, c := range []struct {
		name  string
		err   error
		state comments.DeliveryState
		again int // calls of Deliver after Ready
		said  []string
	}{
		{"not sent", ErrNotSent, comments.Held, 2, []string{"queued", "waiting", "held"}},
		{"busy", ErrBusy, comments.Held, 2, []string{"queued", "waiting", "held"}},
		{"refused", ErrRefused, comments.Rejected, 1, []string{"rejected", "refused", "not sent", "draft"}},
		{"broke mid-write", errors.New("link broke"), comments.Uncertain, 1, []string{"uncertain"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
				p.answers(func(n int, _ Batch) (Reach, error) {
					if n == 1 {
						return 0, c.err
					}
					return HandedOver, nil
				})
				p.comment12(s, 10, "words")
				p.send()
				p.state(string(c.state), func(st State) bool { return st.Last.Delivery == c.state })
				p.into(ev12File, ev12Path) // where the comments' strip is
				screen := strings.ToLower(p.scr.String())
				if !slices.ContainsFunc(c.said, func(w string) bool { return strings.Contains(screen, w) }) {
					t.Errorf("SILENT: %s, and nothing on the screen says so:\n%s", c.state, p.scr)
				}
				if c.state == comments.Rejected {
					kept := false
					p.ui(func(*ui.Workspace) {
						for _, v := range slices.Concat(p.ed.book.List(""), p.ed.book.ListBase("")) {
							kept = kept || v.State == comments.Open && v.Body == "words"
						}
					})
					if !kept {
						t.Error("KEPT: the refused comment is not a draft again")
					}
				}
				p.ed.Ready()
				waitFor(t, "calls of Deliver", func() bool { return len(p.deliveries()) >= c.again })
				p.quiet()
				ds := p.deliveries()
				if len(ds) != c.again {
					t.Fatalf("REACH: %d calls of Deliver, want %d", len(ds), c.again)
				}
				for _, g := range ds {
					p.check(g, ev12At(s, 10, "words"))
					if g.ID != ds[0].ID {
						t.Error("REACH: the same batch went again under another ID")
					}
				}
			})
		})
	}
}

func TestEv12AttackNowhereToSend(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		p.send()
		p.quiet()
		if !strings.Contains(p.note(), "not sent") {
			t.Errorf("SILENT: the editor says %q", p.note())
		}
		if n := len(p.ed.book.Draft()); n != 1 {
			t.Errorf("KEPT: %d drafts in the Book, want 1", n)
		}
	}, ev12With(func(o *Options) { o.Deliver = nil }))
}

// Close with one queued, the host keeping the Book: the next Editor over it
// delivers it, once.
func TestEv12AttackCloseWithOneQueued(t *testing.T) {
	for _, s := range ev12Surfaces {
		t.Run(string(s), func(t *testing.T) {
			book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { book.Close() })
			root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
			keep := ev12With(func(o *Options) { o.Book = book })
			p := ev12New(t, root, head, "", keep)
			p.answers(func(int, Batch) (Reach, error) { return 0, ErrBusy })
			p.comment12(s, 10, "words")
			p.send()
			p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
			p.closeNow()

			q := ev12New(t, root, head, ev12Path, keep)
			q.reviewKey() // the review gives the Book the base's text again
			q.ed.Ready()
			q.wantOne(ev12At(s, 10, "words"))
		})
	}
}

// Close with one queued and the default Book: the comment cannot be sent any
// more and nothing is kept, so the host has to be told.
func TestEv12AttackCloseWithOneQueuedDefaultBook(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.answers(func(int, Batch) (Reach, error) { return 0, ErrBusy })
		p.comment12(s, 10, "words")
		p.send()
		p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
		p.closeNow()
		if p.ed.Err() == nil {
			t.Error("SILENT: Close dropped a queued comment; Err() is nil and the Book is gone with the Editor")
		}
	})
}

func TestEv12AttackNarrowWhileTyping(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.begin(s, 10)
		p.typeOK("wo")
		p.resize(320, 500)
		p.say("rds")
		p.send()
		p.wantOne(ev12At(s, 10, "words"))
	})
}

func TestEv12AttackWholeEndToEndInOneBatch(t *testing.T) {
	root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh), "added.go": "brand new\n"})
	p := ev12New(t, root, head, "")
	var want []ev12Want
	press := func(s ev12Surface, line int, text, body string) {
		p.into(s, ev12Path)
		at, _ := p.seeLine(line, text)
		p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
		p.commentKey()
		p.say(body)
		want = append(want, ev12Want{path: ev12Path, first: line, last: line, quote: text, body: body})
	}
	press(ev12File, 3, "bodyC", "from the file")
	press(ev12Review, 10, ev12Fresh, "from the review")
	p.comment12(ev12Removed, 10, "from the base")
	want = append(want, ev12At(ev12Removed, 10, "from the base"))
	press(ev12Multi, 16, "bodyP", "from the multibuffer")
	p.send()
	p.wantOne(want...)
}

// ev12ShowsLine: the target, as code of that line, is on the screen.
func ev12ShowsLine(p *ev12, line int) bool {
	for _, r := range p.scr.read() {
		if ev12Numbered(line)(r) && strings.Contains(r.text, ev12Fresh) {
			return true
		}
	}
	return false
}
