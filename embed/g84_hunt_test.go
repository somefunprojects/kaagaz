package embed

// R84, past the brief's list: the nineteenth.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// What the poll says afterwards never takes a refusal's place unread.
func TestG84HuntRefusalOutlastsThePoll(t *testing.T) {
	for name, do := range map[string]func(p *ev12){
		"changed": func(p *ev12) { baseWrite(p.t, p.root, ev12Path, "agent\n"+ev12Twenty(ev12Fresh)) },
		"deleted": func(p *ev12) {
			if err := os.Remove(filepath.Join(p.root, filepath.FromSlash(ev12Path))); err != nil {
				p.t.Fatal(err)
			}
		},
		"not text": func(p *ev12) { baseWrite(p.t, p.root, ev12Path, "\xff\xfe\x00\x01\x02not text") },
	} {
		for _, s := range ev12CodeSurfaces {
			t.Run(name+"/"+string(s), func(t *testing.T) {
				root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
				p := ev12New(t, root, head, "")
				p.comment12(s, 10, g84Words)
				do(p)
				p.send()
				if len(p.deliveries()) > 0 {
					return // the poll was first, and the matrix checks that
				}
				first := p.note()
				time.Sleep(900 * time.Millisecond)
				p.settle()
				if !strings.Contains(p.note(), "not sent") {
					t.Errorf("SILENT: said %q, and a second later only %q", first, p.note())
				}
			})
		}
	}
}

// What a refusal tells the person to do works.
func TestG84HuntWhatItSaysWorks(t *testing.T) {
	t.Run("not text, then settled", func(t *testing.T) {
		root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
		p := ev12New(t, root, head, "")
		p.comment12(ev12File, 10, g84Words)
		baseWrite(t, root, ev12Path, "\xff\xfe\x00\x01\x02not text")
		time.Sleep(2600 * time.Millisecond) // past settleCut: it is asked about
		p.settle()
		p.send()
		if len(p.deliveries()) > 0 {
			t.Fatal("sent lines of a text the file does not hold")
		}
		if strings.Contains(p.note(), "changed on disk: send again") {
			t.Errorf("says send again, which cannot work while the change is not brought in: %q", p.note())
		}
	})
	t.Run("over a MiB, changed, send again", func(t *testing.T) {
		tail := strings.Repeat(strings.Repeat("x", 99)+"\n", 11000)
		now := ev12Twenty(ev12Fresh) + tail
		root, head := ev12Repo(t, map[string]string{"big.txt": now}, map[string]string{"big.txt": now})
		p := ev12New(t, root, head, "big.txt")
		at, _ := p.seeLine(10, ev12Fresh)
		p.press(at, 1, 0)
		p.commentKey()
		p.say(g84Words)
		edited := "agent\n" + now
		baseWrite(t, root, "big.txt", edited)
		p.send()
		if len(p.deliveries()) == 0 {
			p.agent("big.txt", edited)
			p.send()
		}
		p.wantOne(ev12Want{path: "big.txt", first: 11, last: 11, quote: ev12Fresh, body: g84Words})
	})
}

// A removed run taller than the pane, above line 1 and in the middle.
func TestG84HuntTallRemovedRuns(t *testing.T) {
	var run strings.Builder
	for i := 1; i <= 90; i++ {
		run.WriteString("removed " + strconv.Itoa(100+i) + "\n")
	}
	for name, c := range map[string]struct {
		base, now string
		skip      int
	}{
		"above line 1":  {run.String() + "k1\nk2\n", "k1\nk2\n", 0},
		"in the middle": {"k1\n" + run.String() + "k2\n", "k1\nk2\n", 1},
	} {
		for _, n := range []int{1, 45, 90} {
			t.Run(name+"/"+strconv.Itoa(n), func(t *testing.T) {
				root, head := ev12Repo(t, map[string]string{"r.txt": c.base}, map[string]string{"r.txt": c.now})
				p := ev12New(t, root, head, "", ev12Size(900, 400))
				p.reviewKey()
				text := "removed " + strconv.Itoa(100+n)
				at, _ := p.seeRemoved(text, 0)
				p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
				p.say(g84Words)
				p.send()
				p.wantOne(ev12Want{path: "r.txt", first: c.skip + n, last: c.skip + n, quote: text + "\n", body: g84Words, removed: true})
			})
		}
	}
}

// Two opens, two shows, while a comment is being typed.
func TestG84HuntTwiceBehindABox(t *testing.T) {
	for name, twice := range map[string]func(p *ev12){
		"two opens": func(p *ev12) { p.open("other.go", Lines{}); p.open(ev12Path, Lines{}) },
		"open, then show": func(p *ev12) {
			p.open("other.go", Lines{})
			p.g84Show("other.go:1-3")
		},
		"two shows": func(p *ev12) {
			p.g84Show("other.go:1-2")
			p.g84Show("other.go:1-3")
		},
	} {
		for _, s := range ev12Surfaces {
			t.Run(name+"/"+string(s), func(t *testing.T) {
				root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
				p := ev12New(t, root, head, "")
				p.begin(s, 10)
				p.typeOK("half ")
				twice(p)
				p.settle()
				p.typeOK(g84Words)
				p.sf.event(port.PasteEvent{Text: g84Words})
				p.sf.key(port.KeyEnter, 0)
				p.g84Clean(g84Words)
				var dirty []string
				p.ui(func(ws *ui.Workspace) { dirty = ws.Dirty() })
				if len(dirty) > 0 {
					t.Errorf("TYPED INTO CODE: %v edited", dirty)
				}
			})
		}
	}
}

func (p *ev12) g84Show(spec string) {
	p.t.Helper()
	p.sf.on(func(_ port.Client, h port.Host) {
		if err := p.ed.cl.ws.Load().OpenMultibuffer(h, []string{spec}); err != nil {
			p.t.Error(err)
		}
	})
	p.settle()
}

// Close while a send is reading: the comment is not dropped unsaid.
func TestG84HuntCloseWhileSending(t *testing.T) {
	ev12Each(t, ev12Surfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, g84Words)
		p.sendKey()
		p.closeNow()
		if len(p.deliveries()) == 0 && p.ed.Err() == nil {
			t.Error("SILENT: neither sent nor said")
		}
	})
}
