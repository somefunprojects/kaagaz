package ui

// The rig of TestZZCloseAnswerR1NormalEditorCmdSNotDroppedAfterTabCloseModalCmdSNoKeyUp:
// ui/close_answer_current_test.go lines 1-69 at bc5edb689 (branch
// rv/close-answer-r1), its imports cut to what these lines use. That file
// holds tests of t3/close-answer-current, not on editor.

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// The close prompt answers for what it said (t3/close-answer-current): an
// answer is for the documents at the revisions held when its words were
// made, and no key but Cancel is taken before a frame on screen has ended
// since it opened (or a join). A refused key asks its own host for a frame.
// Keys are sent as raw events: a press, and a key-up only where a keyboard
// sends one (macOS sends none for a cmd chord, only the modifier's change).

// answerHost counts the frames asked of it.
type answerHost struct {
	testHost
	asks int
}

func (h *answerHost) Invalidate() { h.asks++ }

type answerRig struct {
	t     *testing.T
	w     *Workspace
	s     *surface
	h     *answerHost
	top   string
	quits int
}

func newAnswerRig(t *testing.T, files []string, dirty ...string) *answerRig {
	w, s, top := dirtyTabs(t, files, dirty...)
	r := &answerRig{t: t, w: w, s: s, h: &answerHost{}, top: top}
	w.cfg.Quit = func() { r.quits++ }
	return r
}

// frame is a frame on screen, on the rig's host.
func (r *answerRig) frame() {
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.s.size, Scale: 2}, r.s.c, testShaper{W: 8})
}

func (r *answerRig) down(spec string) {
	k, ok := ParseKey(spec)
	if !ok {
		r.t.Fatalf("bad key %q", spec)
	}
	r.w.Event(r.h, k)
}

func (r *answerRig) up(spec string) {
	k, _ := ParseKey(spec)
	r.w.Event(r.h, port.KeyRelease{Key: k.Key, Rune: k.Rune})
}

// press is a key pressed and let go.
func (r *answerRig) press(spec string) { r.down(spec); r.up(spec) }

// mods is the modifiers' change alone (flagsChanged).
func (r *answerRig) mods(m port.Mods) { r.w.Event(r.h, port.Stroke{Key: port.KeyNone, Mods: m}) }
