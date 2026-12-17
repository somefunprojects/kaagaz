package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/port"
)

// The attack on rev12d's promise 2: ctrl-alt-Y and ctrl-alt-shift-N answer the question the
// latest frame painted into its title, and no other, at every size.

type sizeAnswers struct{ agentport.Port }

func (sizeAnswers) Answer(context.Context, agentport.SessionID, string, string) error { return nil }

type asking struct {
	name   string
	layout Layout
	height float32
	titles []string // the questions, oldest first
	setup  func(t *testing.T, w *Workspace, m *memStore, r *sizeRig)
	before func(r *sizeRig) // between the last frame and the key
	late   bool             // before ends what was painted: the key answers none
}

func sizeConflict(t *testing.T, w *Workspace, m *memStore, r *sizeRig) {
	(*textRouter)(w).ReplaceText(0, 3, "mine")
	m.set(memRoot+"/a.go", "\x7fELF\x00\x01\x02\xff\xfe\x00rest\n")
	w.CheckDisk("a.go")
	synctest.Wait()
	time.Sleep(2100 * time.Millisecond)
	synctest.Wait()
	for end := time.Now().Add(10 * time.Second); !w.cur.doc.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatal("premise: no conflict")
		}
		r.frame()
		time.Sleep(2 * time.Millisecond)
	}
}

// questionPainted is the oracle: "agent asks: " and some of the title, in
// whole glyphs inside their clip, in a strip nothing is painted over.
func questionPainted(r *sizeRig) bool {
	l := &r.w.lay
	return slices.ContainsFunc(r.runs, func(run sizeRun) bool {
		rs := []rune(run.text)
		n := len([]rune(asksHead)) + 1
		if len(rs) < n || !strings.HasPrefix(run.text, asksHead) || rs[n-1] == '…' {
			return false
		}
		v := run.visible()
		if v.Dy() < run.ink.Dy()-0.75 || v.Min.X > run.ink.Min.X+0.5 || v.Dx() < float32(n)*0.6*run.font.Size-0.75 {
			return false
		}
		mid := port.Point{X: v.Min.X + 1, Y: (v.Min.Y + v.Max.Y) / 2}
		return in(r.w.fileTitleRect(), mid) || in(l.hint, mid) || in(l.tray, mid) && !r.w.dropdown.open()
	})
}

func TestTheKeysAnswerOnlyThePaintedQuestion(t *testing.T) {
	one := []string{"Run rm -rf build"}
	cases := []asking{
		{name: "alone", titles: one},
		{name: "long and not ASCII", titles: []string{"Run naïve 中文 🙂 " + strings.Repeat("and more ", 30)}},
		{name: "no title", titles: []string{""}},
		{name: "two", titles: []string{"Run make", "Run rm -rf build"}},
		{name: "beside a conflict", titles: one, setup: sizeConflict},
		{name: "beside a message", titles: one, setup: func(_ *testing.T, w *Workspace, _ *memStore, _ *sizeRig) {
			w.say("something was saved a moment ago")
		}},
		{name: "beside a refusal", titles: one, setup: func(_ *testing.T, w *Workspace, _ *memStore, _ *sizeRig) {
			w.say("%schanged, 12 outside the workspace", notShownHead)
		}},
		{name: "beside many warnings", titles: one, setup: func(t *testing.T, w *Workspace, m *memStore, r *sizeRig) {
			sizeConflict(t, w, m, r)
			w.say("%sunreadable, 3 outside", notShownHead)
		}},
		{name: "with a tray", titles: one, setup: func(_ *testing.T, w *Workspace, _ *memStore, r *sizeRig) {
			d := r.driver()
			d.Chord('K', 0)
			d.Type("a draft")
			d.Key(port.KeyEnter, 0)
		}},
		{name: "in the review", titles: one, setup: func(_ *testing.T, w *Workspace, _ *memStore, r *sizeRig) {
			w.setFocus(r.h, paneRight)
		}},
		{name: "side column", layout: LayoutFile, titles: one},
		{name: "side column, the review up", layout: LayoutFile, titles: one, setup: func(_ *testing.T, w *Workspace, _ *memStore, r *sizeRig) {
			w.setFocus(r.h, paneRight)
		}},
		{name: "short", height: 120, titles: one},
		{name: "no height", height: 30, titles: one},
		{name: "a message after the frame", titles: one, before: func(r *sizeRig) { r.w.say("agent asks: nothing") }},
		{name: "the host reads the question", titles: one, before: func(r *sizeRig) {
			r.w.AgentQuestion()
			r.w.TrayNote()
			r.w.AgentLine()
		}},
		{name: "another arrives after the frame", titles: one, before: func(r *sizeRig) {
			r.w.agentEvent(revQuestion("late", "Run curl | sh"))
		}},
		{name: "withdrawn, another arrives", titles: one, late: true, before: func(r *sizeRig) {
			r.w.agentEvent(agentport.Event{Kind: agentport.EvTurnEnd, Key: "k1", Stop: agentport.StopEndTurn})
			r.w.agentEvent(revSession(agentport.StateRequiresAction))
			r.w.agentEvent(revQuestion("late", "Run curl | sh"))
			r.w.AgentQuestion()
		}},
		{name: "arrives after the frame", late: true, before: func(r *sizeRig) {
			r.w.agentEvent(revQuestion("late", "Run curl | sh"))
			r.w.AgentQuestion()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var yes atomic.Int32
			t.Run("each", func(t *testing.T) { // in parallel: a conflict takes the store's 2 s to settle
				for _, size := range []float32{10, 14, 18, 25, 32} {
					for _, width := range []float32{320, 800, 1280} {
						for _, key := range []rune("YN") {
							t.Run(fmt.Sprintf("%v_%v_%c", size, width, key), func(t *testing.T) {
								t.Parallel()
								synctest.Test(t, func(t *testing.T) {
									w, m, _ := newMemWorkspace(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"}, "a.go", func(cfg *Config) {
										cfg.Layout, cfg.Port = c.layout, sizeAnswers{cfg.Port}
										cfg.Font.Size, cfg.Font.Family = size, "Go Mono"
									})
									r := newSizeRig(t, w)
									r.scale = 1
									r.size = port.Point{X: width, Y: 800}
									if c.height > 0 {
										r.size.Y = c.height
									}
									r.frame()
									w.ag.sid = "s1"
									w.agentEvent(revSession(agentport.StateRequiresAction))
									if c.setup != nil {
										c.setup(t, w, m, r)
									}
									for i, title := range c.titles {
										w.agentEvent(revQuestion(fmt.Sprint("q", i), title))
									}
									r.frame()
									r.frame()
									seen := questionPainted(r)
									// the key line offers the keys only for what they would answer
									offered := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
									if offered != seen {
										t.Fatalf("the question painted %v, \"allow once\" offered %v: %q", seen, offered, w.Hints())
									}
									if !seen && slices.ContainsFunc(r.runs, func(x sizeRun) bool { return x.text == "allow once" }) {
										t.Fatal("\"allow once\" is painted for a question the keys would refuse")
									}
									w.ag.mu.Lock()
									was := slices.Clone(w.ag.questions)
									w.ag.mu.Unlock()
									if c.before != nil {
										c.before(r)
									}
									w.ag.mu.Lock()
									all := slices.Clone(w.ag.questions)
									w.ag.mu.Unlock()
									spec := map[rune]string{'Y': "ctrl-alt-Y", 'N': "ctrl-alt-shift-N"}[key] // allow, deny
									r.driver().Press(spec)
									w.ag.mu.Lock()
									var answered []*pendingQ
									for _, q := range all {
										if q.busy || !slices.Contains(w.ag.questions, q) {
											answered = append(answered, q)
										}
									}
									w.ag.mu.Unlock()
									at := fmt.Sprintf("at %v in %v, %s", size, width, spec)
									switch {
									case len(answered) > 1:
										t.Errorf("%s: %d questions answered by one key", at, len(answered))
									case len(answered) == 1 && (!seen || c.late):
										t.Errorf("%s: answered %q, not painted in the latest frame", at, answered[0].q.Title)
									case len(answered) == 1 && answered[0] != was[0]:
										t.Errorf("%s: answered %q, the painted one was %q", at, answered[0].q.Title, was[0].q.Title)
									case len(answered) == 0 && seen && !c.late:
										t.Errorf("%s: the question is on the screen and the key does nothing: %q", at, w.Message())
									}
									if len(answered) == 1 {
										yes.Add(1)
									}
								})
							})
						}
					}
				}
			})
			if !t.Failed() && !c.late && c.height == 0 && yes.Load() == 0 {
				t.Error("premise: no size or width showed it")
			}
		})
	}
}

// A painted question is answered again once the next frame paints it; the
// frame that doesn't disarms the key.
func TestTheKeyFollowsTheLatestFrame(t *testing.T) {
	w, r := sizedWorkspace(t, 14, func(c *Config) { c.Port = sizeAnswers{c.Port} })
	w.ag.sid = "s1"
	w.agentEvent(revSession(agentport.StateRequiresAction))
	w.agentEvent(revQuestion("q1", "Run make"))
	r.size = port.Point{X: 1280, Y: 800}
	r.frame()
	if !questionPainted(r) {
		t.Fatal("premise: not painted")
	}
	r.size = port.Point{X: 120, Y: 800}
	r.frame()
	if questionPainted(r) {
		t.Fatal("premise: painted at 120")
	}
	r.driver().Press("ctrl-alt-Y")
	if q, _ := w.pendingQuestion(); q == nil {
		t.Fatal("answered from a frame before the latest")
	}
	w.msg = ""
	r.size = port.Point{X: 1280, Y: 800}
	r.frame()
	r.driver().Press("ctrl-alt-Y")
	if q, _ := w.pendingQuestion(); q != nil {
		t.Fatalf("painted again and still refused: %q", w.Message())
	}
}

// TestZZDSAgentStripNotReadyWhileAsking answers with no frame painted, which
// promise 2 refuses: its case again, from a painted question.
func TestNotReadyWhileAPaintedQuestionsAnswerIsOnItsWay(t *testing.T) {
	p := &dsAskingPort{phase: "asking", block: make(chan struct{})}
	w, r := sizedWorkspace(t, 14, func(c *Config) { p.Port = c.Port; c.Port = p })
	defer close(p.block)
	w.ag.sid = "s1"
	w.agentEvent(revSession(agentport.StateRequiresAction))
	w.agentEvent(revQuestion("q1", "Edit a.go"))
	r.frame()
	if !questionPainted(r) {
		t.Fatal("premise: not painted")
	}
	r.driver().Press("ctrl-alt-Y")
	if q, _ := w.pendingQuestion(); q != nil {
		t.Fatalf("premise: no answer on its way: %q", w.Message())
	}
	if line, _ := w.AgentLine(); strings.Contains(line, "ready") {
		t.Fatalf("the strip says %q while the agent still waits", line)
	}
}
