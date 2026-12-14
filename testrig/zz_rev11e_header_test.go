package testrig

import "testing"

// rev11e: fix11a (note 14 step 3) attacked through the loop. Each case is
// a scenario; a failing case is a finding.
func TestZZRev11eHeader(t *testing.T) {
	cases := []struct{ name, script string }{
		// BIG: fix11a's comment says a conflict "is named, never a bare
		// +N" (ui/frame.go paintHeaders). In a 44-column window (two panes,
		// the file pane ~22 columns) even "CHANGED ON DISK" does not fit
		// beside the name, so the conflict collapses to "+2" all the same:
		// no word of it on screen, and the key line has dropped "save"
		// ("cmd-S is keep yours above", frame.go paneHints). The shortest
		// form NotesAlts offers is still 15 runes. (Expects match a
		// substring, not a pattern: at 44 columns the conflict's short
		// word is what fits, so the header row must name it: row 0 since
		// the header is 32 px, 2026-12-13, positions only.)
		{"NarrowConflictIsABarePlusN", `size 44 20
loop a.go
type "mine "
disk rm a.go
wait status ~ "CHANGED ON DISK"
wait idle
expect row 0 ~ "CONFLICT"
-- a.go --
package a

func A() {}
`},
		// SMALL (f9ed84e): the key line carries the agent's state whenever
		// the file header did not place it, idle too, and takes up to 55%
		// of the row for it; the keys give way. In the multibuffer with an
		// unsaved edit, "cmd-S save this file" is dropped for "agent: idle"
		// (the regenerated frame mb-disk-dirty/merged shows it). R66: the
		// key line is the keys for where the caret is; a state nothing asks
		// of him should not push out the key for his unsaved work.
		{"IdleAgentPushesOutSave", `size 120 22
loop b.go
mb-open b.go:3-6
wait mb ~ "line 6"
wait idle
mb-goto "line 4"
type "typed "
disk write b.go @other-lines
wait doc b.go ~ "by disk"
wait idle
expect status ~ "agent changed"
expect modified == true
expect row 21 ~ "cmd-S save"
-- b.go --
line 1
line 2
line 3
line 4
line 5
line 6
line 7
line 8
-- @other-lines --
line 1
added by disk
line 2
line 3
line 4
line 5 by disk
line 6
line 7
line 8
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sc, err := ParseText("zz-rev11e-"+c.name+".txt", c.script)
			if err != nil {
				t.Fatal(err)
			}
			RunScenario(t, sc, Options{})
		})
	}
}
