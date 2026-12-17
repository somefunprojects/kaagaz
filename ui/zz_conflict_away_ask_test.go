package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/port"
)

// The agent's question is armed (its answer keys act) at exactly the same
// widths with a file away in conflict as without one: the away warning
// never takes the question's room (cure C: the question goes first).
func TestZZConflictAwayQuestionArmedSameWidths(t *testing.T) {
	// set builds the workspace; conflict says whether its away document
	// (unsaved edits, not on the screen, a disk conflict) is made.
	cases := []struct {
		name string
		set  func(t *testing.T, conflict bool) (*Workspace, *surface)
	}{
		{"hidden_side_own_tab", func(t *testing.T, conflict bool) (*Workspace, *surface) {
			if conflict {
				return caHidden(t, "a.go") // a.go: the left side's own tab, hidden
			}
			return caHidden(t)
		}},
		{"background_tab", func(t *testing.T, conflict bool) (*Workspace, *surface) {
			var w *Workspace
			var s *surface
			if conflict {
				w, s = caHidden(t, "c.go")
			} else {
				w, s = caHidden(t)
			}
			w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
			w.focusSide(s.h, paneRight)
			return w, s
		}},
		{"split_clean_file_shown", func(t *testing.T, conflict bool) (*Workspace, *surface) {
			var w *Workspace
			var s *surface
			if conflict {
				w, s = caHidden(t, "c.go")
			} else {
				w, s = caHidden(t)
			}
			w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
			w.cfg.Layout = LayoutSplit
			w.split = 0.35
			w.focusSide(s.h, paneLeft)
			return w, s
		}},
	}
	armedAt := func(t *testing.T, w *Workspace, s *surface, conflict bool) map[float32]bool {
		w.cfg.Port = sizeAnswers{w.cfg.Port}
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run tests"))
		armed := map[float32]bool{}
		for W := float32(192); W <= 900; W += 4 {
			for range 2 {
				c := &fcCanvas{}
				c.keep = true
				w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
			}
			if hint := cnHint(w, s, W); conflict && W == 900 && !strings.Contains(hint, "CONFLICT") {
				t.Fatalf("premise: the key line at W=900 does not say the away CONFLICT: %q", hint)
			}
			armed[W] = slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
		}
		return armed
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w0, s0 := tc.set(t, false)
			without := armedAt(t, w0, s0, false)
			w1, s1 := tc.set(t, true)
			if k := w1.awayWarning(); k.Text != "CONFLICT" {
				t.Fatalf("premise: awayWarning = %+v, want CONFLICT", k)
			}
			with := armedAt(t, w1, s1, true)
			some := false
			var diff []float32
			for W := float32(192); W <= 900; W += 4 {
				some = some || without[W]
				if with[W] != without[W] {
					diff = append(diff, W)
				}
			}
			if !some {
				t.Fatal("premise: the question is armed at no width even without a conflict")
			}
			if len(diff) > 0 {
				t.Fatalf("question armed differently with an away conflict at widths %v (without: %v)", diff, without[diff[0]])
			}
			// the keys act: at the widest width the answer is taken
			w1.Run(s1.h, CmdAllow)
			w1.ag.mu.Lock()
			answered := len(w1.ag.questions) == 0 || w1.ag.questions[0].busy
			w1.ag.mu.Unlock()
			if !answered {
				t.Fatalf("allow at W=900 with an away conflict did not answer: msg=%q", w1.Message())
			}
		})
	}
}
