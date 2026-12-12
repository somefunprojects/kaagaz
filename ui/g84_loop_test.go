package ui

// R84 through standalone dt's route: OpenLoop, the session snapshot as the
// base, and the text route's compact form.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
)

// g84Port keeps what the route was handed.
type g84Port struct {
	mu   sync.Mutex
	root string
	busy bool
	got  []agentport.Prompt
	fn   func(agentport.Event)
}

func (p *g84Port) info() agentport.SessionInfo {
	return agentport.SessionInfo{ID: "g84", Title: "the terminal", Root: p.root, State: agentport.StateIdle, Active: true, Caps: agentport.Caps{Queue: true}}
}

func (p *g84Port) Sessions(context.Context) ([]agentport.SessionInfo, error) {
	return []agentport.SessionInfo{p.info()}, nil
}

func (p *g84Port) Send(_ context.Context, _ agentport.SessionID, pr agentport.Prompt) (agentport.Acceptance, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy {
		return agentport.Acceptance{}, agentport.ErrBusy
	}
	p.got = append(p.got, pr)
	return agentport.Acceptance{HandedOver: true}, nil
}

func (p *g84Port) Subscribe(_ agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	p.mu.Lock()
	p.fn = fn
	p.mu.Unlock()
	fn(agentport.Event{Kind: agentport.EvSession, Session: p.info()})
	return func() {}, nil
}

func (p *g84Port) ready() {
	p.mu.Lock()
	p.busy = false
	fn := p.fn
	p.mu.Unlock()
	fn(agentport.Event{Kind: agentport.EvSession, Session: p.info()})
}

func (p *g84Port) prompts() []agentport.Prompt {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]agentport.Prompt(nil), p.got...)
}

const (
	g84LoopOld = "one\ntwo\ntarget old\nfour\nfive\n"
	g84LoopNew = "one\ntwo\ntarget new\nfour\nfive\n"
)

// g84Loop opens dt at root, which is below sub levels of a repository's
// top, then has the agent change f.txt.
func g84Loop(t *testing.T, sub string) (*Loop, *surface, *g84Port, string) {
	t.Helper()
	dir := t.TempDir()
	top := filepath.Join(dir, "top")
	root := filepath.Join(top, sub)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Skipf("no git: %v %s", err, out)
	}
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(g84LoopOld)
	gitIn := func(args ...string) {
		cmd := testgit.Command(top, append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	gitIn("add", "-A")
	gitIn("commit", "-q", "-m", "base")
	p := &g84Port{}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "f.txt", Font: testFont(), Port: p, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	p.root = root
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	write(g84LoopNew)
	l.W.checkDisk()
	s.until("the agent's edit", func() bool {
		return strings.Contains(l.W.DocumentOf("f.txt").Buf.Snapshot().Text().String(), "target new") && len(l.W.ReviewItems()) > 0
	})
	s.settle()
	return l, s, p, root
}

func TestG84LoopRoute(t *testing.T) {
	for _, sub := range []string{"", "a/b"} {
		for _, pane := range []string{"file", "review", "removed"} {
			t.Run(sub+"/"+pane, func(t *testing.T) {
				l, s, p, _ := g84Loop(t, sub)
				d := s.driver()
				switch pane {
				case "file":
					if err := d.GoTo("target new"); err != nil {
						t.Fatal(err)
					}
					l.W.Run(s.h, CmdComment)
				case "review":
					if err := l.W.CodeGoTo(s.h, "target new"); err != nil {
						t.Fatal(err)
					}
					s.frame()
					l.W.Run(s.h, CmdComment)
				case "removed":
					at, ok := l.W.CodeRemovedPoint("target old")
					if !ok {
						t.Fatal("the removed row is not painted")
					}
					l.W.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
					l.W.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
				}
				s.frame()
				if !l.W.Composing() {
					t.Fatalf("no box: %q", l.W.Message())
				}
				d.Type("the words")
				d.Press("ctrl-alt-enter")
				s.until("the hand-over", func() bool { return len(p.prompts()) == 1 })
				pr := p.prompts()[0]
				if len(pr.Items) != 1 {
					t.Fatalf("%d items", len(pr.Items))
				}
				it := pr.Items[0]
				want, quote := comments.Lines{First: 3, Last: 3}, "target new"
				if pane == "removed" {
					quote = "target old\n"
					if it.Base == nil || it.Anchor.Lines != want {
						t.Fatalf("not the snapshot's line: %+v", it)
					}
					if !strings.Contains(pr.Compact, "[on removed lines, as in base ") {
						t.Errorf("compact does not say the base:\n%s", pr.Compact)
					}
				} else if it.Status != comments.Current || it.Now != want {
					t.Fatalf("%s on %v, want current on 3", it.Status, it.Now)
				}
				if it.Path != "f.txt" || it.Anchor.Quote != quote {
					t.Errorf("%q %q", it.Path, it.Anchor.Quote)
				}
				for _, text := range []string{pr.Text, pr.Compact} {
					if !strings.Contains(text, "f.txt") || !strings.Contains(text, strings.TrimSuffix(quote, "\n")) || !strings.Contains(text, "the words") {
						t.Errorf("a form lacks file, quote or words:\n%s", text)
					}
				}
				if !strings.Contains(pr.Compact, "f.txt:3") {
					t.Errorf("compact:\n%s", pr.Compact)
				}
			})
		}
	}
}

func TestG84LoopHeldThenDeleted(t *testing.T) {
	l, s, p, root := g84Loop(t, "")
	p.busy = true
	d := s.driver()
	if err := d.GoTo("target new"); err != nil {
		t.Fatal(err)
	}
	l.W.Run(s.h, CmdComment)
	d.Type("the words")
	d.Press("ctrl-alt-enter")
	s.until("held", func() bool {
		bs := l.Book.Batches()
		return len(bs) == 1 && bs[0].Delivery == comments.Held && bs[0].Detail == "agent is working"
	})
	if err := os.Remove(filepath.Join(root, "f.txt")); err != nil {
		t.Fatal(err)
	}
	p.ready()
	s.until("the hand-over", func() bool { return len(p.prompts()) == 1 })
	pr := p.prompts()[0]
	if it := pr.Items[0]; it.Status != comments.ChangedSince || it.Anchor.Quote != "target new" {
		t.Fatalf("%+v", it)
	}
	for _, text := range []string{pr.Text, pr.Compact} {
		if !strings.Contains(text, "changed since the comment was written") || !strings.Contains(text, "target new") {
			t.Errorf("a form does not say it:\n%s", text)
		}
	}
}
