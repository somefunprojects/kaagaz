package testrig

// Ruling R61: the review's claim is of the tree as the load read it. The
// pane looks at the tree again (names, sizes, times) when a load is let in,
// when the review pane gets the keys, when the editor's surface gets the
// keyboard back, and before a mark; a change found withdraws the verdict
// for "changed since loaded: ctrl-alt-L reloads" until a load is let in. No
// watcher, no timer: between the moments the claim stands as it was.

import "testing"

// r61Setup: a review of one changed file (f000.go, open) and an unopened
// file f001.go; then f001.go changes on disk after the load has ended.
const r61Setup = `size 120 30
loop f000.go
disk write f000.go "package f\n\nvar X0 = 2\n"
wait idle
wait items == 1
expect coverage !~ "changed since"
disk write f001.go "package f\n\nvar X1 = 2\n"
wait idle
tick 1m
frame 3
# no moment yet: no watcher, no timer
expect coverage !~ "changed since"
expect items == 1
`

const r61Files = `
-- f000.go --
package f

var X0 = 1
-- f001.go --
package f

var X1 = 1
`

const r61Notice = `expect coverage ~ "changed since loaded: ctrl-alt-L reloads"
expect message ~ "f001.go changed since the review loaded"
expect items == 1
`

// ctrl-alt-L reloads: the notice goes, the change is in the review, and the
// verdict comes back once the look at the new load found nothing.
const r61Reload = `key ctrl-alt-l
wait idle
wait items == 2
expect coverage !~ "changed since"
expect coverage !~ "changed since loaded"
`

func playR61(t *testing.T, name, steps string) {
	t.Helper()
	sc, err := ParseText(name, steps+r61Files)
	if err != nil {
		t.Fatal(err)
	}
	RunScenario(t, sc, Options{})
}

func TestR61ReviewPaneFocusWithdrawsClaimAndCmdRClearsIt(t *testing.T) {
	playR61(t, "r61-focus.txt", r61Setup+"key cmd-alt-R\nwait idle\n"+r61Notice+r61Reload)
}

// The window's return or, embedded, a click from the host's terminal into
// the editor: the surface gets the keyboard back. The file pane keeps the
// keys; the look is of the whole tree all the same.
func TestR61KeyboardBackWithdrawsClaim(t *testing.T) {
	steps := `size 120 30
loop f000.go
disk write f000.go "package f\n\nvar X0 = 2\n"
wait idle
wait items == 1
keyboard off
disk write f001.go "package f\n\nvar X1 = 2\n"
wait idle
expect coverage !~ "changed since"
keyboard on
wait idle
` + r61Notice + `expect summary File ~ "f000.go"
` + r61Reload
	playR61(t, "r61-keyboard.txt", steps)
}

// Before a mark is recorded: the mark is made at once (R55, never refused)
// and the look withdraws the claim.
func TestR61MarkLooksAndIsStillAccepted(t *testing.T) {
	steps := `size 120 30
loop f000.go
disk write f000.go "package f\n\nvar X0 = 2\n"
wait idle
wait items == 1
key cmd-alt-R
wait idle
expect coverage !~ "changed since"
disk write f001.go "package f\n\nvar X1 = 2\n"
wait idle
frame 2
expect coverage !~ "changed since"
code-mark 1
expect summary Reviewed == 1
wait idle
expect summary Reviewed == 1
` + r61Notice + r61Reload + `expect summary Reviewed == 1
`
	playR61(t, "r61-mark.txt", steps)
}
