package testrig

import "testing"

// rev11a: note 14 step 3, the pane header and the quiet key line (R66,
// R68), attacked through the loop. Each case is a scenario; a failing
// case is a finding.
func TestZZRev11aHeader(t *testing.T) {
	cases := []struct{ name, script string }{
		// BIG: the file is deleted on disk while the person has unsaved
		// text (a conflict). Before step 3 the header said "CONFLICT with
		// the file on disk" in red; now the whole status sentence ("CHANGED
		// ON DISK (deleted): cmd-S writes your text, cmd-alt-R loads the
		// file (file.reload)") is one counter with no shorter form, so in
		// a 1280 px window (file pane 640 px) it collapses to "+2", with no
		// dot and no word of the conflict.
		// (row 0: the header is 32 px since 2026-12-13; positions only)
		{"ConflictHiddenAsPlusN", `size 160 20
loop a.go
type "mine "
disk rm a.go
wait status ~ "CHANGED ON DISK"
wait idle
expect row 0 ~ "CHANGED ON DISK"
-- a.go --
package a

func A() {
	Helper()
}
`},
		// BIG: cmd-click with several definitions opens them as a
		// multibuffer (R62); ctrl-- goes back to the file (def-click-
		// many), but the key line in that multibuffer does not show back:
		// defHints shows back only in the file pane, and the multibuffer
		// branch shows it only for an entered file. R66: the multibuffer's
		// keys are enter, back, grow, comment.
		{"DefinitionsMultibufferHidesBack", `size 140 20
loop a.go
lookup def b.go:3:6 c.go:3:6
click 5:13 cmd
wait mb ~ "file: c.go"
expect focus == results
expect hints ~ "back"
key ctrl--
expect focus == file
expect file == a.go
-- a.go --
package a

func A() {
	Helper()
}
-- b.go --
package a

func Helper() {}
-- c.go --
package a

func Helper() {} // the other build
`},
		// SMALL: the key line shows "cmd-B definition" with the caret on a
		// blank line, where cmd-B only says "no name at the caret" (R66:
		// the keys for where the caret is).
		{"DefinitionShownWithNoNameAtCaret", `size 140 20
loop a.go
lookup def b.go:3:6
key down
expect sel == "2:1"
expect hints !~ "definition"
-- a.go --
package a

func A() {
	Helper()
}
-- b.go --
package a

func Helper() {}
`},
		// BIG: a file whose name holds a right-to-left override (U+202E)
		// is named raw in the file pane's header, so "evil\u202egol.go"
		// reads as "evilog.log" (any name the agent writes). Every message
		// naming a path escapes it (display.SafeLine); the header does not
		// (ui/frame.go paintHeaders: splitPath(w.cur.path) unescaped).
		{"BidiNameRaw", "size 140 20\nloop evil\u202egol.go\nexpect row 0 !~ \"\\u202e\"\n-- evil\u202egol.go --\npackage a\n"},
		// SMALL: in a conflict the key line shows cmd-S twice, "keep
		// yours" and then "save", for one key.
		{"ConflictSaveTwice", `size 300 20
loop a.go
type "mine "
disk rm a.go
wait status ~ "CHANGED ON DISK"
wait idle
expect hints !~ "cmd-S save"
-- a.go --
package a
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sc, err := ParseText("zz-rev11a-"+c.name+".txt", c.script)
			if err != nil {
				t.Fatal(err)
			}
			RunScenario(t, sc, Options{})
		})
	}
}
