package embed

// The replacement beside each evidence test that demands success where R84
// refuses: the refusal is said where the person looks, what was typed edits
// no file, drafts stay, and nothing is sent.
//
//	TestEv12BeyondSendRightAfterAgentEdit    TestG84RefuseSendRightAfterAgentEdit
//	TestEv12BeyondPressBeforeTheFrame        TestG84RefusePressBeforeTheFrame
//	TestEv12ReachReviewCode (copies)         TestG84RefuseReviewCodeCopy
//	TestEv12ReachReviewRemoved (copies)      TestG84RefuseReviewRemovedCopy
//	TestEv12ReachReviewRemovedDeletedFile    TestG84RefuseDeletedFileCopy
//	TestEv12BeyondReviewPastTheFileCap       TestG84RefusePastTheFileCap

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

const g84Words = "words-for-the-box"

// g84Said: the note holds want, and the screen shows the part that says
// what to do.
func (p *ev12) g84Said(want, todo string) {
	p.t.Helper()
	if !strings.Contains(p.note(), want) {
		p.t.Errorf("SILENT: the editor says %q, want %q", p.note(), want)
	}
	p.frame()
	if screen := p.scr.String(); !strings.Contains(screen, todo) {
		p.t.Errorf("UNSEEN: %q is not on the screen:\n%s", todo, screen)
	}
}

// g84Clean: the words are in no file, on disk or unsaved.
func (p *ev12) g84Clean(words string) {
	p.t.Helper()
	p.settle()
	filepath.WalkDir(p.root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case d.IsDir() && d.Name() == ".git":
			return filepath.SkipDir
		case !d.IsDir():
			if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), words) {
				p.t.Errorf("TYPED INTO CODE: %s holds the words", path)
			}
		}
		return nil
	})
	p.ui(func(ws *ui.Workspace) {
		for _, name := range ws.Dirty() {
			if d := ws.DocumentOf(name); d != nil && strings.Contains(d.Buf.Snapshot().Text().String(), words) {
				p.t.Errorf("TYPED INTO CODE: unsaved %s holds the words", name)
			}
		}
	})
}

// g84Refused: the gesture opened no box; the person types on and sends.
func (p *ev12) g84Refused(want, todo string) {
	p.t.Helper()
	if p.composing() {
		p.t.Fatalf("a box opened; the editor says %q", p.note())
	}
	p.g84Said(want, todo)
	p.typeOK(g84Words)
	p.sf.event(port.PasteEvent{Text: g84Words})
	p.frame()
	p.g84Clean(g84Words)
	p.send()
	p.quiet()
	if n := len(p.deliveries()); n != 0 {
		p.t.Errorf("SENT: %d batches", n)
	}
}

func TestG84RefuseSendRightAfterAgentEdit(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.comment12(s, 10, "words")
		edited := ev12Insert(ev12Twenty(ev12Fresh), "bodyC", "agent one\nagent two\n")
		baseWrite(t, p.root, ev12Path, edited)
		p.send()
		if len(p.deliveries()) > 0 { // the poll got there first: then it must be right
			p.wantOne(ev12At(s, 12, "words"))
			return
		}
		p.g84Said("not sent, file changed on disk — resend", "resend")
		if n := p.ed.State().Drafts; n != 1 {
			t.Errorf("KEPT: %d drafts, want 1", n)
		}
		p.agent(ev12Path, edited)
		p.send() // what it said to do
		p.wantOne(ev12At(s, 12, "words"))
	})
}

// Changed (R84 round 7, front 2026-11-23: a press resolves against the rows
// painted): the agent puts two lines above line 10 and the person presses
// line 10 as painted before the next frame: the press is on that line (now
// line 12), or, in an excerpt, refused with "press again".
func TestG84RefusePressBeforeTheFrame(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.into(s, ev12Path)
		at, _ := p.seeLine(10, ev12Fresh)
		edited := ev12Insert(ev12Twenty(ev12Fresh), "bodyH", "agent one\nagent two\n")
		p.sf.on(func(c port.Client, h port.Host) { // no frame meanwhile
			baseWrite(t, p.root, ev12Path, edited)
			d := p.ed.cl.ws.Load().DocumentOf(ev12Path)
			move := port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: -5, Y: -5}}
			for i := 0; i < 400 && d.Buf.Snapshot().Text().String() != edited; i++ {
				c.Event(h, move)
				time.Sleep(5 * time.Millisecond)
			}
			c.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
			c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
		})
		p.frame()
		if strings.Contains(p.note(), "press again") {
			p.settle() // pressing again is right
			again, _ := p.seeLine(12, ev12Fresh)
			p.press(again, 1, 0)
		}
		p.commentKey()
		p.say("words")
		p.send()
		p.wantOne(ev12At(s, 12, "words"))
	})
}

const g84Copy = "Comment: read-only copy — open the file"

func g84CopyCases(t *testing.T, name string, pick func(c ev12Case) (pos string, removed bool), cases []ev12Case) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, head := c.repo(t)
			p := ev12New(t, root, head, "")
			p.reviewKey()
			text, removed := pick(c)
			var at port.Point
			if removed {
				at, _ = p.seeRemoved(text, 0)
			} else {
				at, _ = p.find(text, 0, ev12CopyRow('+'))
			}
			p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
			p.g84Said(g84Copy, "open the file") // at the press
			p.commentKey()
			p.g84Refused(g84Copy, "open the file")
		})
	}
}

var g84Odd = []ev12Case{
	// CRLF and no final newline are live since tf-review-ws round 2 when no ending changes:
	// a changed ending is a copy
	{name: "CRLF", path: "c.go", base: "k1\nolden\nk2\n", now: "k1\nfresh\r\nk2\n"},
	// a trailing tab was a copy until tf-review-ws (its blanks are drawn now): a hidden character is one
	{name: "zero-width space", path: "t.go", base: "k1\nolden\u200b\nk2\n", now: "k1\nfresh\u200b\nk2\n"},
	{name: "no final newline", path: "n.go", base: "k1\nk2\nolden\n", now: "k1\nk2\nfresh"},
	{name: "look-alike letters", path: "l.go", base: "k1\nolden паss\nk2\n", now: "k1\nfresh паss\nk2\n"},
}

func TestG84RefuseReviewCodeCopy(t *testing.T) {
	g84CopyCases(t, "code", func(ev12Case) (string, bool) { return "fresh", false }, g84Odd)
}

func TestG84RefuseReviewRemovedCopy(t *testing.T) {
	g84CopyCases(t, "removed", func(ev12Case) (string, bool) { return "olden", true }, g84Odd)
}

func TestG84RefuseDeletedFileCopy(t *testing.T) {
	root, head := ev12Repo(t, map[string]string{"gone.go": "farewell one\nfarewell two\n"}, map[string]string{})
	p := ev12New(t, root, head, "")
	p.reviewKey()
	at, _ := p.see("farewell two", 0)
	p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
	p.g84Said("Comment: deleted file", "deleted file")
	p.commentKey()
	p.g84Refused("Comment: deleted file", "deleted file")
}

func TestG84RefusePastTheFileCap(t *testing.T) {
	if testing.Short() {
		t.Skip("70 files")
	}
	base, now := map[string]string{}, map[string]string{}
	for i := range 70 {
		name := "many/f" + string(rune('A'+i/26)) + string(rune('a'+i%26)) + ".txt"
		base[name] = "k1\nk2\nwas\n"
		now[name] = "k1\nk2\nis " + filepath.Base(name) + "\n"
	}
	root, head := ev12Repo(t, base, now)
	p := ev12New(t, root, head, "")
	p.reviewKey()
	p.ui(func(ws *ui.Workspace) {
		l, sn := ws.ReviewList(), ws.ReviewComposite()
		l.ScrollToItem(sn.Item(sn.Len() - 1).ID)
	})
	p.settle()
	p.sf.event(port.ScrollEvent{Pos: port.Point{X: 700, Y: 350}, Delta: port.Point{Y: -200}})
	p.settle()
	at, _ := p.see("is fCr.txt", 0)
	p.press(at, 1, 0)
	p.g84Said(g84Copy, "open the file")
	p.commentKey()
	p.g84Refused(g84Copy, "open the file")
}
