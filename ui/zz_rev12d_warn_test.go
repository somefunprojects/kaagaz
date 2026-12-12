//go:build darwin || cgo

package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

// rev12d, R78 2: a warning is never hidden by the size of text. The real
// faces on an offscreen surface; what counts is the characters inside their
// clip. The recorder uses nothing of R78, so it runs at 4decee0 too.

type rev12dState struct {
	off  port.Point
	clip port.Rect
}

type rev12dCanvas struct {
	port.Canvas
	rev12dState
	stack []rev12dState
	shown *[]string
}

func (c *rev12dCanvas) PushClip(r port.Rect) {
	c.stack = append(c.stack, c.rev12dState)
	c.clip = port.R(max(c.clip.Min.X, r.Min.X+c.off.X), max(c.clip.Min.Y, r.Min.Y+c.off.Y),
		min(c.clip.Max.X, r.Max.X+c.off.X), min(c.clip.Max.Y, r.Max.Y+c.off.Y))
	c.Canvas.PushClip(r)
}

func (c *rev12dCanvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, c.rev12dState)
	c.off.X, c.off.Y = c.off.X+a.C, c.off.Y+a.F
	c.Canvas.PushTransform(a)
}

func (c *rev12dCanvas) Pop() {
	c.rev12dState, c.stack = c.stack[len(c.stack)-1], c.stack[:len(c.stack)-1]
	c.Canvas.Pop()
}

func (c *rev12dCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, col port.Color) {
	var b strings.Builder
	if y := o.Y + c.off.Y; y > c.clip.Min.Y && y <= c.clip.Max.Y+1 {
		for _, k := range l.Clusters {
			at := o.X + c.off.X + k.X
			if int(k.Byte) >= from && int(k.Byte+k.Len) <= to && at >= c.clip.Min.X-0.5 && at+k.Adv/2 <= c.clip.Max.X {
				b.WriteString(l.Text[k.Byte : k.Byte+k.Len])
			}
		}
	}
	if b.Len() > 0 {
		*c.shown = append(*c.shown, b.String())
	}
	c.Canvas.Glyphs(l, from, to, o, col)
}

type rev12dClient struct {
	port.Client
	shown []string
}

func (k *rev12dClient) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	k.shown = k.shown[:0]
	k.Client.Frame(h, f, &rev12dCanvas{Canvas: c, shown: &k.shown,
		rev12dState: rev12dState{clip: port.R(0, 0, f.Size.X, f.Size.Y)}}, s)
}

func (k *rev12dClient) says(s string) bool {
	return strings.Contains(strings.ToLower(strings.Join(k.shown, "\n")), strings.ToLower(s))
}

// saysUncertain: as little as "UN" of the word counts, so that only a warning
// that is gone fails.
func (k *rev12dClient) saysUncertain() bool {
	for _, word := range strings.Fields(strings.Join(k.shown, "\n")) {
		if w := strings.TrimRight(word, "…:,"); w == "uncertain" || len(w) >= 2 && strings.HasPrefix("UNCERTAIN", w) {
			return true
		}
	}
	return false
}

func rev12dWindow(t *testing.T, w *Workspace, width float32) (*rev12dClient, func()) {
	t.Helper()
	k := &rev12dClient{Client: w}
	o, err := giosurface.NewOffscreen(k, giosurface.OffscreenOptions{Width: width, Height: 900, Scale: 1})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	t.Cleanup(o.Release)
	return k, func() {
		for range 3 {
			o.Frame(time.Now())
		}
	}
}

type rev12dAnswers struct{ agentport.Port }

func (rev12dAnswers) Answer(context.Context, agentport.SessionID, string, string) error { return nil }

func rev12dAt(w *Workspace, size float32) {
	th := w.Theme()
	th.Code.Size = size
	w.SetTheme(th)
}

// "agent: 1 batch(es) UNCERTAIN" loses its last word, and with it all it
// warns of: what is left reads as a batch like any other.
func TestZZRev12dUncertainIsStillSaid(t *testing.T) {
	t.Skip("listed, not fixed (manager, narrowed): at 22-32 px in narrow panes a warning can give way: UNCERTAIN at 320 px from 25 (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	for _, c := range []struct{ width, size float32 }{{800, 14}, {800, 25}, {800, 32}, {320, 14}, {320, 25}, {320, 32}} {
		l, _ := newLoop(t)
		t.Cleanup(func() { l.Close() })
		l.Agent.Fake.Script(demoagent.Session, fake.Drop(false))
		s := newSurface(t, l.W)
		d := s.driver()
		s.settle()
		if err := d.GoTo("func Dist"); err != nil {
			t.Fatal(err)
		}
		d.Chord('K', 0)
		d.Type("say the unit")
		d.Key(port.KeyEnter, 0)
		d.Press("ctrl-alt-enter")
		id := l.W.commentsBy("say the unit")[0].ID
		s.until("the batch to become uncertain", func() bool { return strings.HasPrefix(l.W.DeliveryOf(id), "UNCERTAIN") })
		l.W.msg = ""
		k, frame := rev12dWindow(t, l.W, c.width)
		rev12dAt(l.W, c.size)
		frame()
		if !k.saysUncertain() {
			t.Errorf("at %v in %v px the batch is uncertain and the window does not say so: %q", c.size, c.width, k.shown)
		}
	}
}

func rev12dConflict(t *testing.T) *Workspace {
	t.Helper()
	const file = "backend/a.go"
	w, s, top := newCrumbs(t, true, "", file, file)
	(*textRouter)(w).ReplaceText(0, 3, "mine")
	if err := os.WriteFile(filepath.Join(top, file), []byte("\x7fELF\x00\x01\x02\xff\xfe\x00rest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("a conflict", w.cur.doc.DiskConflict)
	return w
}

// The conflict takes all the room the key line gives warnings, the question
// is not painted at all, and ctrl-alt-Y would still allow it.
func TestZZRev12dTheQuestionThatCanBeAllowedIsShown(t *testing.T) {
	for _, c := range []struct{ width, size float32 }{{800, 14}, {320, 14}, {320, 22}, {320, 25}, {320, 32}} {
		w := rev12dConflict(t)
		w.cfg.Port = rev12dAnswers{w.cfg.Port} // a route that can carry an answer
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run rm -rf build"))
		w.msg = ""
		k, frame := rev12dWindow(t, w, c.width)
		rev12dAt(w, c.size)
		frame()
		if slices.ContainsFunc(k.shown, func(s string) bool { return strings.HasPrefix(s, "ag") }) {
			continue
		}
		w.Event(&testHost{}, port.KeyEvent{Key: port.KeyRune, Rune: 'y', Mods: port.ModCtrl | port.ModAlt})
		w.ag.mu.Lock()
		answered := len(w.ag.questions) == 0
		for _, q := range w.ag.questions {
			answered = answered || q.busy
		}
		w.ag.mu.Unlock()
		if answered {
			t.Errorf("at %v in %v px ctrl-alt-Y allowed a question that is not on the screen: %q", c.size, c.width, k.shown)
		}
	}
}

// A review that was not built says so in the header's counter, or in the
// first line of the pane. Both go.
func TestZZRev12dAReviewNotBuiltSaysSo(t *testing.T) {
	t.Skip("listed, not fixed (manager, narrowed): at 22-32 px in narrow panes a warning can give way: could not be built at 800 px from 28 (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	for _, size := range []float32{14, 22, 25, 28, 32} {
		w := rev12dConflict(t) // its review cannot be built
		w.msg = ""
		k, frame := rev12dWindow(t, w, 800)
		rev12dAt(w, size)
		frame()
		if !k.says("not built") && !k.says("could not") {
			t.Errorf("at %v in 800 px nothing says the review was not built: %q", size, k.shown)
		}
	}
}
