package embed

// R84 attacked: between gesture and Deliver anything may happen. Whatever
// it is, what goes out either is on its lines in the file as it was then or
// says that it is not, what does not go out is a draft and said, and the
// words are in no file.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/pairwise"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

type g84Op struct {
	name string
	do   func(p *ev12)
}

func g84Ops() []g84Op {
	write := func(fn func(string) string) func(p *ev12) {
		return func(p *ev12) { baseWrite(p.t, p.root, ev12Path, fn(ev12Twenty(ev12Fresh))) }
	}
	run := func(id string) func(p *ev12) {
		return func(p *ev12) { p.ed.Run(id) }
	}
	abs := func(p *ev12) string { return filepath.Join(p.root, filepath.FromSlash(ev12Path)) }
	return []g84Op{
		{"nothing", func(*ev12) {}},
		{"agent edits above", write(func(s string) string { return ev12Insert(s, "bodyC", "agent one\n") })},
		{"agent edits right above", write(func(s string) string { return ev12Insert(s, "bodyI", "agent one\n") })},
		{"agent edits on it", write(func(s string) string { return strings.Replace(s, ev12Fresh, "target very new", 1) })},
		{"agent deletes it", write(func(s string) string { return strings.Replace(s, ev12Fresh+"\n", "", 1) })},
		{"agent rewrites the file", write(func(string) string { return "all\nother\ntext\n" })},
		{"agent makes it CRLF", write(func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") })},
		{"deleted", func(p *ev12) { os.Remove(abs(p)) }},
		{"renamed", func(p *ev12) { os.Rename(abs(p), abs(p)+".moved") }},
		{"commit", func(p *ev12) {
			baseGit(p.t, p.root, "add", "-A")
			baseGit(p.t, p.root, "commit", "-q", "--allow-empty", "-m", "agent")
		}},
		{"checkout", func(p *ev12) { baseGit(p.t, p.root, "checkout", "-q", "--", ".") }},
		{"reload", run(CmdReviewReload)},
		{"fold", run(ui.CmdFoldItem)},
		{"zoom", run(ui.CmdExcerptZoom)},
		{"pane switch", run(CmdReviewPane)},
		{"scroll", func(p *ev12) {
			p.sf.event(port.ScrollEvent{Pos: port.Point{X: 400, Y: 300}, Delta: port.Point{Y: 200}})
		}},
		{"undo", func(p *ev12) { p.sf.chord('Z', 0) }},
		{"focus out and back", func(p *ev12) {
			p.sf.event(port.FocusEvent{Focused: false})
			p.sf.event(port.FocusEvent{Focused: true})
		}},
		{"narrower", func(p *ev12) { p.resize(320, 500) }},
		{"host opens another file", func(p *ev12) { p.open("other.go", Lines{}) }},
		{"a multibuffer is shown", func(p *ev12) {
			p.sf.on(func(_ port.Client, h port.Host) {
				if err := p.ed.cl.ws.Load().OpenMultibuffer(h, []string{"other.go:1-3"}); err != nil {
					p.t.Error(err)
				}
			})
		}},
		{"the multibuffer is closed", func(p *ev12) {
			p.sf.on(func(_ port.Client, h port.Host) {
				if ws := p.ed.cl.ws.Load(); ws.Multibuffer() != nil {
					ws.CloseMultibuffer(h)
				}
			})
		}},
	}
}

var g84Moments = []string{"box open", "typing", "entered", "held"}

// g84Holds is the promise, whatever happened.
func (p *ev12) g84Holds(body string) {
	p.t.Helper()
	p.quiet()
	p.g84Clean(g84Words)
	sent := 0
	for _, g := range p.deliveries() {
		if n := strings.Count(g.Text, "<comment id=\""); n != len(g.Items) {
			p.t.Errorf("FORMS DIFFER: %d items, %d in Text", len(g.Items), n)
		}
		for i, it := range g.Items {
			if it.Body != body {
				p.t.Errorf("WORDS: %q, want %q", it.Body, body)
			}
			if it.Path != ev12Path {
				p.t.Errorf("FILE: %q", it.Path)
			}
			tag, _, _ := strings.Cut(strings.Split(g.Text, "\n<comment id=\"")[i+1], ">\n")
			switch comments.AnchorStatus(it.Status) {
			case StatusRemoved:
				if it.Lines != (Lines{10, 10}) || it.Quote != ev12Old+"\n" || !strings.Contains(it.Base, p.head[:12]) || !strings.Contains(tag, `side="removed"`) {
					p.t.Errorf("BASE: %+v %q", it, tag)
				}
			case comments.Current, comments.Moved:
				p.onDisk(g, it)
				if it.Quote != ev12Fresh || !strings.Contains(tag, ` lines="`) {
					p.t.Errorf("CURRENT: %+v %q", it, tag)
				}
			case comments.Changed:
				ls := strings.Split(strings.ReplaceAll(g.disk[it.Path], "\r\n", "\n"), "\n")
				if it.Lines.From < 1 || it.Lines.From > len(ls) || !strings.Contains(tag, `status="changed"`) {
					p.t.Errorf("CHANGED ELSEWHERE: %+v %q", it, tag)
				} else if l := ls[it.Lines.From-1]; l != "" && !strings.Contains(g.Text, l) {
					p.t.Errorf("CHANGED: Text's now is not the disk's line %q", l)
				}
			case comments.ChangedSince, comments.Orphaned:
				if it.Quote != ev12Fresh || strings.Contains(tag, ` lines="`) {
					p.t.Errorf("LOST, yet placed: %+v %q", it, tag)
				}
			default:
				p.t.Errorf("STATUS %q", it.Status)
			}
		}
		sent = max(sent, len(g.Items))
	}
	if sent == 0 {
		if n := p.ed.State().Drafts; n != 1 {
			p.t.Errorf("KEPT: %d drafts and nothing sent; the editor says %q", n, p.note())
		}
		if n := strings.ToLower(p.note()); !strings.Contains(n, "not sent") && !strings.Contains(n, "kept") {
			p.t.Errorf("SILENT: not sent, and the editor says %q", p.note())
		}
	}
}

func TestG84AttackBetweenGestureAndDeliver(t *testing.T) {
	surfaces := ev12Surfaces
	if testing.Short() {
		surfaces = []ev12Surface{ev12Review, ev12Removed}
	}
	// Under -short, a pairwise set of surface x moment x op (over the -short
	// surfaces above); the full product runs without -short.
	// Audit (-short, counted 2026-12-07; the full -short product reaches the
	// same branches): every moment's path (each moment meets each op); a box
	// parked at box open (review code/box open/fold) and while typing (review
	// removed/typing/fold); in g84Holds: removed (review removed/box open/agent
	// edits above), current (review code/box open/a multibuffer is shown),
	// changed since or orphaned (review code/held/agent deletes it), nothing
	// sent and the draft kept (review code/box open/agent deletes it). Changed
	// is reached by neither set on these surfaces.
	ops := g84Ops()
	skip := func(m, op string) bool { return m == "typing" && op == "undo" }
	var keep func(...int) bool // nil at full size: every cell runs
	if testing.Short() {
		keep = pairwise.Keep([]int{len(surfaces), len(g84Moments), len(ops)}, func(i []int) bool { return !skip(g84Moments[i[1]], ops[i[2]].name) })
	}
	for si, s := range surfaces {
		for mi, m := range g84Moments {
			for oi, op := range ops {
				if keep != nil && !keep(si, mi, oi) {
					continue
				}
				if skip(m, op.name) {
					continue // cmd-Z in the box takes back the box's own words
				}
				t.Run(string(s)+"/"+m+"/"+op.name, func(t *testing.T) {
					root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
					p := ev12New(t, root, head, "")
					p.begin(s, 10)
					body := g84Words
					switch m {
					case "box open":
						op.do(p)
						p.frame()
						p.typeOK(g84Words)
					case "typing":
						p.typeOK("half ")
						op.do(p)
						p.frame()
						p.typeOK(g84Words) // wherever the keys are now
						body = "half " + g84Words
					case "entered", "held":
						p.typeOK(g84Words)
						p.sf.key(port.KeyEnter, 0)
						p.frame()
					}
					if m == "held" {
						p.answers(func(n int, _ Batch) (Reach, error) {
							if n == 1 {
								return 0, ErrBusy
							}
							return HandedOver, nil
						})
						p.send()
						p.state("held", func(st State) bool { return st.Last.Delivery == comments.Held })
						op.do(p)
						p.ed.Ready()
						waitFor(t, "the held batch", func() bool { return len(p.deliveries()) >= 2 })
						p.mu.Lock()
						p.got = p.got[1:] // the first was of the world before
						p.mu.Unlock()
					} else {
						if m == "entered" {
							op.do(p)
						}
						boxed := p.composing()
						p.send()
						if !boxed && m != "entered" {
							// the box was parked: what was typed then went nowhere
							p.g84Clean(g84Words)
							if m == "box open" {
								if len(p.deliveries()) != 0 {
									t.Error("SENT without words")
								}
								if p.note() == "" {
									t.Error("SILENT: the box went")
								}
								return
							}
							body = "half"
						}
					}
					p.g84Holds(body)
				})
			}
		}
	}
}

// A send pressed while the agent writes again and again, until it lands.
func TestG84AttackSendIntoAStream(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, g84Words)
		text := ev12Twenty(ev12Fresh)
		for range 12 {
			text = "agent\n" + text
			baseWrite(t, p.root, ev12Path, text)
			p.sendKey() // pressed before the editor has taken the write in
			// the press's outcome (refused, or sealed and handed to Deliver)
			// before the agent writes again: a write between the outbox's
			// re-read at send and Deliver's look at the disk makes the file
			// differ from what was checked, whatever the editor did (under
			// load "has 1 lines" was this rig reading its own write half
			// done). Was a 90 ms sleep.
			p.settle()
		}
		p.settle()
		if len(p.deliveries()) == 0 {
			time.Sleep(700 * time.Millisecond)
			p.send()
		}
		p.g84Holds(g84Words)
		if n := len(p.deliveries()); n != 1 {
			t.Errorf("%d deliveries, want one", n)
		}
	})
}

// The first and last line, an empty one, and the twin: each surface.
func TestG84AttackLines(t *testing.T) {
	text := "first new\n\ntwin\nmid\ntwin\n\nlast new\n"
	base := "first old\n\ntwin\nmid\ntwin\n\nlast old\n"
	for _, s := range ev12CodeSurfaces {
		for _, c := range []struct {
			name  string
			line  int
			quote string
		}{{"first", 1, "first new"}, {"last", 7, "last new"}, {"second twin", 5, "twin"}, {"empty", 6, ""}} {
			t.Run(string(s)+"/"+c.name, func(t *testing.T) {
				root, head := ev12Repo(t, map[string]string{"l.txt": base}, map[string]string{"l.txt": text})
				p := ev12New(t, root, head, "")
				p.into(s, "l.txt")
				if c.quote == "" {
					_, end := p.seeLine(5, "twin")
					p.press(port.Point{X: end.X + 1, Y: end.Y}, 1, 0)
					p.sf.key(port.KeyDown, 0)
					p.frame()
				} else {
					at, _ := p.seeLine(c.line, c.quote)
					p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
				}
				p.commentKey()
				p.say(g84Words)
				p.send()
				p.wantOne(ev12Want{path: "l.txt", first: c.line, last: c.line, quote: c.quote, body: g84Words})
			})
		}
	}
}

// Past the last line break, and in an empty file, there is no line.
func TestG84AttackNoLineThere(t *testing.T) {
	for name, text := range map[string]string{"past the end": "one\ntwo\n", "empty file": ""} {
		t.Run(name, func(t *testing.T) {
			root, head := ev12Repo(t, map[string]string{"e.txt": text}, map[string]string{"e.txt": text})
			p := ev12New(t, root, head, "e.txt")
			p.sf.key(port.KeyDown, port.ModCmd)
			p.frame()
			p.commentKey()
			p.g84Refused("Click a code line to comment", "code line")
		})
	}
}

func TestG84AttackRoots(t *testing.T) {
	old, now := ev12Twenty(ev12Old), ev12Twenty(ev12Fresh)
	shapes := map[string]func(t *testing.T) (root, head, path string){
		"a nested repository": func(t *testing.T) (string, string, string) {
			outer, _ := ev12Repo(t, map[string]string{ev12Path: old}, map[string]string{ev12Path: old})
			root := filepath.Join(outer, "inner")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			baseGit(t, root, "init", "-q", "-b", "main")
			baseGit(t, root, "config", "core.autocrlf", "false")
			baseWrite(t, root, "other.go", ev12Other)
			baseWrite(t, root, ev12Path, old)
			baseGit(t, root, "add", "-A")
			baseGit(t, root, "commit", "-q", "-m", "inner")
			head := baseGit(t, root, "rev-parse", "HEAD")
			baseWrite(t, root, ev12Path, now)
			return root, head, ev12Path
		},
		"two below the top, the same name at each": func(t *testing.T) (string, string, string) {
			top, head := ev12Repo(t,
				map[string]string{"a/b/" + ev12Path: old, "a/" + ev12Path: old, ev12Path: old, "a/b/other.go": ev12Other},
				map[string]string{"a/b/" + ev12Path: now, "a/" + ev12Path: now, ev12Path: now, "a/b/other.go": ev12Other})
			return filepath.Join(top, "a", "b"), head, ev12Path
		},
		"below, through a symlink": func(t *testing.T) (string, string, string) {
			top, head := ev12Repo(t, map[string]string{"pkg/" + ev12Path: old, "pkg/other.go": ev12Other},
				map[string]string{"pkg/" + ev12Path: now, "pkg/other.go": ev12Other})
			link := filepath.Join(filepath.Dir(top), "link")
			if err := os.Symlink(filepath.Join(top, "pkg"), link); err != nil {
				t.Fatal(err)
			}
			return link, head, ev12Path
		},
		"renamed below the top": func(t *testing.T) (string, string, string) {
			top, head := ev12Repo(t, map[string]string{"pkg/src/was.go": old, "pkg/other.go": ev12Other},
				map[string]string{"pkg/" + ev12Path: now, "pkg/other.go": ev12Other})
			return filepath.Join(top, "pkg"), head, "src/was.go"
		},
	}
	for name, mk := range shapes {
		for _, s := range []ev12Surface{ev12Review, ev12Removed} {
			t.Run(name+"/"+string(s), func(t *testing.T) {
				root, head, oldPath := mk(t)
				p := ev12New(t, root, head, "")
				p.reviewKey()
				want := ev12At(s, 10, g84Words)
				var at port.Point
				if s == ev12Removed {
					want.path = oldPath
					// Changed (2026-12-14: the shorter heads): the second item (a/src/work.go,
					// a read-only copy outside a/b) now fits on screen too, so count-1 hit it
					// instead of a/b/src/work.go (occurrence 0, as on editor) — positions only.
					at, _ = p.seeRemoved(ev12Old, 0)
				} else {
					at, _ = p.find(ev12Fresh, 0, ev12Numbered(10))
				}
				p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
				if s == ev12Review {
					p.commentKey()
				}
				if !p.composing() {
					if p.note() == "" {
						t.Fatal("SILENT")
					}
					p.g84Refused("no comment", "")
					return
				}
				p.say(g84Words)
				p.send()
				p.wantOne(want)
			})
		}
	}
}

func TestG84AttackOddBytes(t *testing.T) {
	for _, c := range []struct{ name, path, text, pick, quote string }{
		{"emoji", "e.txt", "one\nparty 🎉 now\n", "party", "party 🎉 now"},
		{"backslash in the name", `a\b.txt`, "one\nsecond\n", "second", "second"},
		{"colon in the name", "v:2.txt", "one\nsecond\n", "second", "second"},
		{"tab and spaces", "s.txt", "one\n\t  second  \n", "second", "\t  second  "},
		{"no final newline", "n.txt", "one\nsecond", "second", "second"},
		{"CRLF", "c.txt", "one\r\nsecond\r\n", "second", "second"},
		{"over a MiB", "big.txt", "one\nsecond\n" + strings.Repeat(strings.Repeat("x", 99)+"\n", 11000), "second", "second"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, head := ev12Repo(t, map[string]string{c.path: c.text}, map[string]string{c.path: c.text})
			p := ev12New(t, root, head, c.path)
			at, _ := p.seeLine(2, c.pick)
			p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
			p.commentKey()
			p.say(g84Words)
			p.send()
			p.wantOne(ev12Want{path: c.path, first: 2, last: 2, quote: c.quote, body: g84Words})
		})
	}
	t.Run("not UTF-8", func(t *testing.T) {
		root, head := ev12Repo(t, map[string]string{"b.txt": "one\nbad \xff\xfe line\n"}, map[string]string{"b.txt": "one\nbad \xff\xfe line\n"})
		p := ev12New(t, root, head, "b.txt")
		at, _ := p.seeLine(2, "bad")
		p.press(at, 1, 0)
		p.commentKey()
		p.g84Refused("Comment: file is read-only", "read-only")
	})
}

// A refusal is on the screen at any width and size: what to do, with it.
func TestG84AttackRefusalSeen(t *testing.T) {
	for _, w := range []float32{320, 480, 900} {
		for _, size := range []float32{14, 24} {
			for _, what := range []string{"copy", "send", "deleted"} {
				t.Run(fmt.Sprintf("%s/%v/%v", what, w, size), func(t *testing.T) {
					opts := []ev12Opt{ev12Size(w, 700), ev12With(func(o *Options) { o.Font.Size = size })}
					if what == "copy" {
						root, head := ev12Repo(t, map[string]string{"n.txt": "k1\nk2\nolden\n"}, map[string]string{"n.txt": "k1\nk2\nfresh"}) // the final newline goes: a copy
						p := ev12New(t, root, head, "", opts...)
						p.reviewKey()
						at, _ := p.see("+fresh", 0)
						p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
						p.g84Said(g84Copy, "open the file")
						return
					}
					root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
					p := ev12New(t, root, head, "", append(opts, g84Still())...)
					p.comment12(ev12File, 10, "w")
					if what == "deleted" {
						if err := os.Remove(filepath.Join(root, filepath.FromSlash(ev12Path))); err != nil {
							t.Fatal(err)
						}
						p.send()
						p.g84Said("file deleted or renamed — delete draft or restore file", "delete")
						return
					}
					baseWrite(t, root, ev12Path, "agent\n"+ev12Twenty(ev12Fresh))
					p.send()
					p.g84Said("file changed on disk — resend", "resend")
				})
			}
		}
	}
}

// A press, then the agent deletes the line before the button is let go.
func TestG84AttackButtonHeldWhileTheLineGoes(t *testing.T) {
	for _, s := range []ev12Surface{ev12File, ev12Multi} {
		for _, painted := range []bool{false, true} {
			name := string(s) + "/let go before the frame"
			if painted {
				name = string(s) + "/let go after the frame"
			}
			t.Run(name, func(t *testing.T) {
				root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
				p := ev12New(t, root, head, "")
				p.into(s, ev12Path)
				mid, _ := p.seeLine(10, ev12Fresh)
				p.sf.event(port.PointerEvent{Kind: port.PointerMove, Pos: mid})
				p.frame()
				at := p.plusAt(s, 10)
				p.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
				gone := strings.Replace(ev12Twenty(ev12Fresh), ev12Fresh+"\n", "", 1)
				if painted {
					p.agent(ev12Path, gone)
					p.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: at})
				} else {
					p.sf.on(func(c port.Client, h port.Host) {
						baseWrite(t, p.root, ev12Path, gone)
						d := p.ed.cl.ws.Load().DocumentOf(ev12Path)
						for i := 0; i < 400 && d.Buf.Snapshot().Text().String() != gone; i++ {
							c.Event(h, port.FocusEvent{Focused: true})
							time.Sleep(5 * time.Millisecond)
						}
						c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
					})
				}
				p.frame()
				if !p.composing() {
					if p.note() == "" {
						t.Error("SILENT")
					}
					return
				}
				p.say(g84Words)
				p.send()
				p.quiet()
				for _, g := range p.deliveries() {
					if g.Items[0].Quote != ev12Fresh {
						t.Errorf("OTHER LINES: pressed + beside %q, delivered %+v", ev12Fresh, g.Items[0])
					}
				}
			})
		}
	}
}
