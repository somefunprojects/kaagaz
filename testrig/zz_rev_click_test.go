package testrig

import "testing"

// rev-click: go to the definition (ui/definition.go), attacked with the
// stand-in lookup. Each case is a scenario; a failing case is a finding.
func TestZZRevClick(t *testing.T) {
	cases := []struct{ name, script string }{
		// BIG: the agent edits the clicked buffer while the lookup runs
		// (no person input, so w.keys does not move). The answer was
		// computed against the old text; it lands anyway, on line 7 of
		// the new text ("}"), and the strip says "definition of Helper:
		// a.go:7". The answer is applied to a buffer edited since the
		// click.
		{"AgentEditWhileAsking", `size 100 20
loop a.go
lookup hold
lookup def a.go:7:6
click 5:13 cmd
expect message ~ "finding the definition of Helper"
agent edit "func A() {" "// one\n// two\nfunc A() {"
expect line 9 == "func Helper() {}"
lookup release
wait idle
expect selected != "}"
expect message !~ "definition of Helper: a.go:7"
expect panics == 0
-- a.go --
package a

func A() {
	Helper()
}

func Helper() {}
`},
		// the person leaves the editor for the host (its terminal takes
		// the keys) while the lookup runs: the jump still lands (R72; this
		// was a SMALL finding, the jump dropped, until Piyush ruled).
		{"KeyboardLeftWhileAsking", `size 100 16
loop a.go
lookup hold
lookup def b.go:3:6
click 5:13 cmd
keyboard off
lookup release
wait idle
expect file == b.go
expect panics == 0
-- a.go --
package a

func A() {
	Helper()
}
-- b.go --
package a

func Helper() {}
`},
		// BIG: f12 in a multibuffer with several definitions replaces
		// that multibuffer with the definitions'; back then "restores"
		// the review pane, which now holds the definitions, so back does
		// not return to where the lookup was made and the step is gone.
		{"BackFromDefinitionsMultibuffer", `size 100 24
loop a.go
mb-open a.go:3-5
mb-goto Helper
lookup def b.go:3:6 c.go:3:6
key f12
wait mb ~ "file: c.go"
key ctrl--
expect mb ~ "file: a.go"
expect panics == 0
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
		// SMALL: cmd-click in the empty space right of a line's last name
		// puts the caret at the line end and looks that name up: a click
		// on nothing jumps (nameAt also takes the name ending at off).
		{"ClickPastLineEndIsNotAName", `size 100 16
loop a.go
lookup def b.go:3:6
click 5:40 cmd
wait idle
expect file == a.go
expect panics == 0
-- a.go --
package a

func A() {
	x := Helper
	_ = x
}
-- b.go --
package a

var Helper = 1
`},
		// SMALL: "back" is offered while every step of the history is
		// dead (the jump's file closed): the hint promises a back that
		// does nothing.
		{"BackHintWithOnlyDeadSteps", `size 100 16
loop a.go
lookup def b.go:3:6
click 5:13 cmd
wait file == b.go
close a.go
expect hints !~ "back"
expect panics == 0
-- a.go --
package a

func A() {
	Helper()
}
-- b.go --
package a

func Helper() {}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sc, err := ParseText("zz-rev-click-"+c.name+".txt", c.script)
			if err != nil {
				t.Fatal(err)
			}
			RunScenario(t, sc, Options{})
		})
	}
}
