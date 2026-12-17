package ui

// t3/conflict-away-2 (front 2026-12-17, "as before the piece"): the current
// file's own warning (fileNotes: SAVE WARNING, READ-ONLY, a conflict...) is
// said where editor said it at b4db43c9d, unless awayWarning names that same
// file; on the one-pane key line, away first, then the current file's
// warning, named as the away word is. Helpers: revCNWorkspace, cnConflict,
// cnHint, fcFrame, fcIn (conflict-names), rlNotDurable (the outside look's).

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// ca2Setup opens a.go, b.go and c.go; a.go's next save lands but is not
// confirmed on disk (its header says "saved (not confirmed on disk)": SAVE
// WARNING) unless notConfirmed is false; each of conflicts gets unsaved
// edits in conflict on disk.
func ca2Setup(t *testing.T, notConfirmed bool, conflicts ...string) (*Workspace, *surface) {
	t.Helper()
	w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "b.go": "beta one\n", "c.go": "gamma one\n"}, "c.go", "a.go")
	if notConfirmed {
		tb := w.tabs["a.go"]
		tb.doc.Store = rlNotDurable{tb.doc.Store}
		rcEdit(t, tb.doc, tb.doc.Buf.Snapshot().Text().Len(), "// more\n")
		if !tb.doc.Save(false) {
			t.Fatal("premise: save did not start")
		}
		s.settle()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if st, _ := tb.doc.Status(); st == view.SaveSaved {
				break
			}
			s.frame()
		}
		if n, warn := tb.ed.Notes(); !warn || !strings.Contains(n, "not confirmed") {
			t.Fatalf("premise: a.go's notes %q (warn %v)", n, warn)
		}
	}
	for _, name := range conflicts {
		cnConflict(t, w, s, name)
	}
	return w, s
}

// ca2OnePane: one pane at a time, results (b.go) shown, a.go the file side's
// current tab, not on the screen.
func ca2OnePane(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)
}

func ca2Keys(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	w.openKeys(s.h)
	s.settle()
	if !w.focusIs(kindKeys) || w.cur != w.tabs["a.go"] {
		t.Fatalf("premise: Keys over a.go: %v", w.Focus())
	}
}

// ca2Rows is the key line and the Keys side's header at width W.
func ca2Rows(w *Workspace, s *surface, W float32) (hint, head string) {
	w.msg = ""
	c := fcFrame(w, s.h, time.Now(), port.Point{X: W, Y: 900})
	return strings.Join(fcIn(c, w.lay.hint), " "), strings.Join(fcIn(c, w.lay.head[w.kside]), " ")
}

func TestZZConflictAway2OnePaneKeyLine(t *testing.T) {
	cases := []struct {
		name      string
		conflicts []string
		readOnly  bool
		want      map[float32]string // the key line starts so
		never     []string
	}{
		{"save_warning", nil, false, map[float32]string{1400: "a.go: SAVE WARNING cmd-", 900: "a.go: SAVE WARNING cmd-"}, nil},
		{"away_then_save_warning", []string{"c.go"}, false, map[float32]string{1400: "c.go: CONFLICT a.go: SAVE WARNING cmd-", 900: "c.go: CONFLICT a.go: SAVE WARNING"}, nil},
		{"read_only", nil, true, map[float32]string{1400: "a.go: READ-ONLY cmd-", 900: "a.go: READ-ONLY cmd-"}, nil},
		{"self_conflict_once", []string{"a.go"}, false, map[float32]string{1400: "a.go: CONFLICT cmd-", 900: "a.go: CONFLICT cmd-"}, []string{"CHANGED ON DISK", "SAVE WARNING", "not confirmed"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, s := ca2Setup(t, !tc.readOnly && tc.name != "self_conflict_once", tc.conflicts...)
			if tc.readOnly {
				w.tabs["a.go"].doc.SetFixed("")
			}
			ca2OnePane(t, w, s)
			for _, W := range []float32{1400, 900} {
				hint, _ := ca2Rows(w, s, W)
				t.Logf("W=%v key line %q", W, hint)
				if visible(w.lay.body[paneLeft]) {
					t.Fatalf("premise: a.go's side on the screen at %v", W)
				}
				if !strings.HasPrefix(hint, tc.want[W]) {
					t.Errorf("W=%v: key line %q, want it to start %q", W, hint, tc.want[W])
				}
				if n := strings.Count(hint, "CONFLICT"); n > len(tc.conflicts) {
					t.Errorf("W=%v: %d CONFLICT on %q, want %d", W, n, hint, len(tc.conflicts))
				}
				for _, s := range tc.never {
					if strings.Contains(hint, s) {
						t.Errorf("W=%v: key line %q says %q as well", W, hint, s)
					}
				}
			}
		})
	}
}

func TestZZConflictAway2KeysHeader(t *testing.T) {
	t.Run("save_warning", func(t *testing.T) {
		w, s := ca2Setup(t, true)
		ca2Keys(t, w, s)
		for W, want := range map[float32]string{1400: "Keys saved (not confirmed on disk) agent: idle", 900: "Keys saved (not confirmed on disk) +1"} {
			hint, head := ca2Rows(w, s, W)
			head = strings.TrimSuffix(head, " ?") // the help cap
			t.Logf("W=%v header %q key line %q", W, head, hint)
			if head != want {
				t.Errorf("W=%v: Keys header %q, want %q", W, head, want)
			}
		}
		// no room in the Keys header: the key line says it, named (a.go is not on the screen)
		if hint, head := ca2Rows(w, s, 364); strings.Contains(head, "SAVE WARNING") || !strings.HasPrefix(hint, "a.go: SAVE WARNING") {
			t.Errorf("W=364: header %q, key line %q: want a.go: SAVE WARNING on the key line", head, hint)
		}
	})
	t.Run("self_conflict", func(t *testing.T) {
		w, s := ca2Setup(t, false, "a.go")
		ca2Keys(t, w, s)
		for _, W := range []float32{1400, 900} {
			hint, head := ca2Rows(w, s, W)
			head = strings.TrimSuffix(head, " ?") // the help cap
			t.Logf("W=%v header %q key line %q", W, head, hint)
			if !strings.HasPrefix(head, "Keys CHANGED ON DISK") || strings.Count(head+" "+hint, "CHANGED ON DISK")+strings.Count(head+" "+hint, "CONFLICT") != 1 {
				t.Errorf("W=%v: Keys header %q, key line %q: want a.go's conflict once, in the Keys header (its own notes)", W, head, hint)
			}
		}
	})
}

// The agent's question with a SAVE WARNING carried: its keys are armed at
// the widths they were at b4db43c9d (measured there in a throwaway worktree,
// 2026-12-17: 464 to 1400 px in steps of 4 from 192, in both cases; on
// editor a0a50f895, which said no SAVE WARNING, from 248).
func TestZZConflictAway2QuestionArmedAsBefore(t *testing.T) {
	for _, keys := range []bool{false, true} {
		w, s := ca2Setup(t, true)
		if keys {
			ca2Keys(t, w, s)
		} else {
			ca2OnePane(t, w, s)
		}
		w.cfg.Port = sizeAnswers{w.cfg.Port}
		w.ag.sid = "s1"
		w.agentEvent(revSession(agentport.StateRequiresAction))
		w.agentEvent(revQuestion("q1", "Run tests"))
		var diff []float32
		for W := float32(192); W <= 1400; W += 4 {
			for range 2 {
				c := &fcCanvas{}
				c.keep = true
				w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
			}
			armed := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasSuffix(h, "allow once") })
			if armed != (W >= 464) {
				diff = append(diff, W)
			}
		}
		if hint, _ := ca2Rows(w, s, 1400); !strings.Contains(hint, "SAVE WARNING") && !keys {
			t.Errorf("premise: no SAVE WARNING on the key line at 1400: %q", hint)
		}
		if len(diff) > 0 {
			t.Errorf("keys=%v: the question is armed differently from b4db43c9d (from 464 px) at %v", keys, diff)
		}
	}
}

// A SHOWN file's warning that overflows its header onto the key line goes
// before the away word (front 2026-12-17, as landed at ac7e8c4ac): it is
// the file he is looking at and has no name, so after "c.go: CONFLICT" a
// bare "CONFLICT" would read as c.go's. One pane never overflows (its
// header keeps the file's CONFLICT down to 170 px): a.go is shown in a
// narrow split side, results on the other.
func TestZZConflictAway2ShownFileWarningBeforeAway(t *testing.T) {
	w, s := ca2Setup(t, false, "a.go", "c.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.cfg.Layout = LayoutSplit
	w.split = 0.15
	w.focusSide(s.h, paneLeft)
	var both []float32
	for W := float32(1100); W >= 600; W -= 20 {
		hint, _ := ca2Rows(w, s, W)
		if cur := w.sides[paneLeft].cur; !visible(w.lay.body[paneLeft]) || cur == nil || cur.file != w.tabs["a.go"] {
			t.Fatalf("premise: a.go not on the screen at %v", W)
		}
		if !strings.Contains(hint, "c.go: CONFLICT") || strings.Count(hint, "CONFLICT") != 2 {
			continue // a.go's header holds its words
		}
		both = append(both, W)
		if !strings.HasPrefix(hint, "CONFLICT c.go: CONFLICT") {
			t.Errorf("W=%v: key line %q: want a.go's bare CONFLICT first, then c.go: CONFLICT", W, hint)
		}
	}
	if len(both) == 0 {
		t.Fatal("premise: a.go's carried CONFLICT and c.go's away word on the key line together at no width")
	}
}
