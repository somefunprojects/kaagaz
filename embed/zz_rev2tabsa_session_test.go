package embed

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Second reviewer of tabs-a (job A): the session's new fields.

// SMALL: the new fields are optional and version 1 stays; a value of the
// wrong type in one of them (a hand edit, another tool, a newer build that
// widened a field) fails json.Unmarshal of the whole file, and every tab
// is lost ("damaged: no tabs reopened"), where an unknown field or a focus
// out of range keeps them (TestTabsASessionOldAndNewFiles). The opening
// goes on; the tabs the old fields hold should too.
func TestRev2TabsASessionGarbageInNewFieldsKeepsTabs(t *testing.T) {
	for _, c := range []struct{ name, json string }{
		{"focus a string", `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"b.go"}],"active":0}],"focus":"1"}`},
		{"focus a fraction", `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"b.go"}],"active":0}],"focus":1.5}`},
		{"review a string", `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"b.go"}],"active":0}],"review":"yes"}`},
		{"review an object", `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"b.go"}],"active":0}],"review":{"open":true}}`},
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
			if !slices.Equal(tabPaths(after), []string{"a.go", "b.go"}) || r.keysSide() != 0 {
				t.Fatalf("tabs %v, keys in side %d: an optional field of the wrong type threw the kept tabs away", tabPaths(after), r.keysSide())
			}
		})
	}
}

// BIG: a host's Open right after New is shown "with its lines and the
// keyboard" (TestStateDirHostOpenRightAfterNew). With "focus":1 kept, the
// restore's PutKeysSide(1) lands after the host's Open (the tabs load off
// the UI goroutine first) and moves the keys to the review side: only the
// person's own act (w.touches) stops it, not a host's Open. The agent or
// terminal opens b.go at line 3, the person starts typing, and the keys go
// to the review instead of the file the host just showed.
func TestRev2TabsASessionFocusDoesNotTakeAHostOpensKeys(t *testing.T) {
	root, dir := stateRoot(t)
	const kept = `{"version":1,"sides":[{"tabs":[{"path":"a.go"},{"path":"c.go"},{"path":"b.go"}],"active":1}],"focus":1,"review":true}`
	for i := range 10 {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(kept), 0o600); err != nil {
			t.Fatal(err)
		}
		r := newRig(t, Options{Root: root, StateDir: dir})
		if err := r.ed.Reveal("b.go", Lines{From: 3, To: 3}); err != nil {
			t.Fatal(err)
		}
		r.saw(EvOpened)
		after := r.reopened()
		if r.shown() != "b.go" {
			t.Fatalf("run %d: shown %s, tabs %v", i, r.shown(), tabPaths(after))
		}
		if k := r.keysSide(); k != 0 {
			t.Fatalf("run %d: the host opened b.go at line 3 right after New; the kept \"focus\":1 then moved the keys to side %d (the review): the host's Open is shown with the keyboard (TestStateDirHostOpenRightAfterNew)", i, k)
		}
		r.closeNow()
	}
}
