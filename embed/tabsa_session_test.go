package embed

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Session state with sides (tabs-a): the file side's tabs as before, the
// side with the keys, the review open; results are not kept. Old files
// (no side) and newer ones (fields unknown here) load.

// keysSide is the workspace's side with the keys (0 files, 1 the review
// and results), read on the UI goroutine.
func (r *rig) keysSide() int {
	k := -1
	r.sf.on(func(port.Client, port.Host) {
		if ws := r.ed.cl.ws.Load(); ws != nil {
			k = ws.KeysSide()
		}
	})
	return k
}

func rawSession(t *testing.T, dir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestTabsASessionKeepsTheSideWithTheKeys(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{})
	r.open("a.go", Lines{From: 3, To: 3})
	r.sf.on(func(_ port.Client, h port.Host) {
		if ws := r.ed.cl.ws.Load(); ws != nil {
			if err := ws.OpenMultibuffer(h, []string{"a.go:1-2", "b.go:1-2"}); err != nil {
				t.Error(err)
			}
		}
	})
	r.settle()
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if k := r.keysSide(); k != 1 {
		t.Fatalf("premise: keys in side %d", k)
	}
	r.closeNow()
	m := rawSession(t, dir)
	if m["version"] != float64(1) || m["focus"] != float64(1) || m["review"] != true {
		t.Fatalf("session.json: %v", m)
	}
	if side := sessionOf(t, dir); !slices.Equal(tabPaths(side), []string{"a.go", "b.go"}) && !slices.Equal(tabPaths(side), []string{"b.go", "a.go"}) {
		t.Fatalf("saved tabs %v: results are not kept, files are", tabPaths(side))
	}
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	after := r2.reopened()
	if len(after.Tabs) != 2 || r2.keysSide() != 1 {
		t.Fatalf("reopened: tabs %v, keys in side %d", tabPaths(after), r2.keysSide())
	}
}

// An older file (no focus, no review) and a newer one (fields this build
// does not know, a focus out of range) load; neither stops the opening.
func TestTabsASessionOldAndNewFiles(t *testing.T) {
	for _, c := range []struct {
		name, json string
		keys       int
	}{
		{"older", `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"b.go"}],"active":1}]}`, 0},
		{"newer", `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"b.go"}],"active":0,"where":"bottom"},{"tabs":[{"path":"c.go"}]}],"focus":1,"review":true,"orientation":"top"}`, 1},
		{"focus out of range", `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"b.go"}],"active":0}],"focus":7}`, 0},
		{"gone file", `{"version":1,"sides":[{"tabs":[{"path":"gone.go"},{"path":"a.go"},{"path":"b.go"}],"active":1}],"focus":1}`, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, dir := stateRoot(t)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(c.json), 0o600); err != nil {
				t.Fatal(err)
			}
			r := newRig(t, Options{Root: root, StateDir: dir})
			after := r.reopened()
			if !slices.Equal(tabPaths(after), []string{"a.go", "b.go"}) || r.keysSide() != c.keys {
				t.Fatalf("tabs %v, keys in side %d (want %d)", tabPaths(after), r.keysSide(), c.keys)
			}
			if c.name == "gone file" {
				if note := r.state("the note", func(s State) bool { return s.Note != "" }).Note; !strings.Contains(note, "gone.go") || strings.Count(note, "\n") > 0 {
					t.Fatalf("note %q", note)
				}
			}
		})
	}
}

// Fix round 2: the kept side yields to anything that placed the keys
// first: a command (pane.file, as a host's palette would), a click before
// the first frame, a quick open's choice (a command too).
func TestTabsASessionFocusYields(t *testing.T) {
	const kept = `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"c.go"},{"path":"b.go"}],"active":1}],"focus":1,"review":true}`
	for _, c := range []struct {
		name  string
		first func(r *rig)
	}{
		{"a command", func(r *rig) {
			if err := r.ed.Run(CmdFilePane); err != nil {
				r.t.Fatal(err)
			}
		}},
		{"a click", func(r *rig) {
			r.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 10, Y: 60}, Clicks: 1})
			r.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 10, Y: 60}})
		}},
		{"nothing", func(*rig) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, dir := stateRoot(t)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(kept), 0o600); err != nil {
				t.Fatal(err)
			}
			r := newRig(t, Options{Root: root, StateDir: dir})
			c.first(r)
			r.reopened()
			want := 0
			if c.name == "nothing" {
				want = 1
			}
			if k := r.keysSide(); k != want {
				t.Fatalf("after %s first: keys in side %d, want %d", c.name, k, want)
			}
		})
	}
}
