package embed

// R84: the last self-read's suspects.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// cmd-alt-K is the gesture for a draft: refused, its words edit nothing.
func TestG84LastRefusedDraftEdit(t *testing.T) {
	ev12Each(t, ev12CodeSurfaces, func(t *testing.T, p *ev12, s ev12Surface) {
		p.into(s, ev12Path)
		at, _ := p.seeLine(10, ev12Fresh)
		p.press(at, 1, 0)
		if err := p.ed.Run(ui.CmdCommentEdit); err != nil {
			t.Fatal(err)
		}
		p.frame()
		p.g84Refused("No draft comment on this line", "")
	})
}

// Several selections are several places: the comment never names one of
// them as if it were all.
func TestG84LastSeveralSelections(t *testing.T) {
	ev12Each(t, []ev12Surface{ev12File, ev12Multi}, func(t *testing.T, p *ev12, s ev12Surface) {
		p.into(s, ev12Path)
		a, _ := p.seeLine(3, "bodyC")
		b, _ := p.seeLine(6, "bodyF")
		p.press(a, 1, 0)
		p.press(b, 1, port.ModAlt)
		p.commentKey()
		p.g84Refused("Multiple selections — select one", "select one")
	})
}

// A base path is the base's name, not what that name leads to on disk now.
func TestG84LastBasePathIsTheBases(t *testing.T) {
	root, head := ev12Repo(t, map[string]string{"old/work.txt": ev12Twenty(ev12Old)}, map[string]string{"new/work.txt": ev12Twenty(ev12Fresh)})
	if err := os.RemoveAll(filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("new", filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	p := ev12New(t, root, head, "")
	p.reviewKey()
	at, _ := p.seeRemoved(ev12Old, 0)
	p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
	if !p.composing() {
		if p.note() == "" {
			t.Fatal("SILENT")
		}
		return
	}
	p.say(g84Words)
	p.send()
	p.wantOne(ev12Want{path: "old/work.txt", first: 10, last: 10, quote: ev12Old + "\n", body: g84Words, removed: true})
}
