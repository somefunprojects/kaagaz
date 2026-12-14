package testrig

// Review rev-draft (2026-11-21). Found by hand by the owner in the file
// editor: a comment typed on a line and left by a click out ("you ·
// draft"); the comment gesture on the same line again (1) opened a NEW
// comment box under the draft instead of the draft, and (2) showed the
// draft but did not let him edit it where he clicked.
//
// Ruling (front): a line that already holds this person's draft never gets
// a second box from the same gesture; the gesture puts the caret in the
// existing draft. A visible draft is always editable: a click in it focuses
// it with the caret at the click. R56 stands (esc never deletes a draft; an
// empty box cancels).
//
// Each case is its own scenario, played through the real loop by the
// runner (layer C: pointer at coordinates, keys, typed text), so each
// passes or fails alone. Cases marked "guard" pass today and must stay so.
//
// File pane (size 100 24): line N is row N+1; the draft's box under line 4
// shows "you · draft" on row 6 and its text on row 7 from column 9, so
// 7:16 is on the "o" of "world" and the caret goes before it.
// Multibuffer (size 120 22, excerpts a.go 3-5 and b.go 3-6, no edge rows
// since piece 9): line 4 of b.go is row 11, its box's head row 12 and text row
// 13 from column 69, so 13:76 is on the "o" of "world"; row 5 is line 3 of
// a.go (fix-expand: rows moved by the edge rows, nothing else; note 14
// step 1: b.go's rows up one by the shorter gap above a file's head; note
// 14 step 3: rows moved by the 40 px header, nothing else; piece 9: edge
// rows removed, b.go's rows up three, nothing else; review heads: every row up
// one by the shorter heads, nothing else).

import (
	"strings"
	"testing"
)

const draftReopenFile = `
-- notes.txt --
first line
second line
third line
fourth line
fifth line
sixth line
seventh line
eighth line
ninth line
tenth line
`

const draftReopenMB = `
-- a.go --
package a

// A is the first.
func A() int {
	return 1
}
-- b.go --
package b

// B is the second.
func B() int {
	x := 2
	return x
}
`

// A draft "hello world" on line 4 of notes.txt, left unfinished by a click
// out of its box (parkClick) or by esc (parkEsc).
const (
	draftFileHead = `size 100 24
redact "c_[0-9a-f]{8}"
loop notes.txt
goto "fourth line"
key cmd-k
type "hello world"
`
	parkClick = `click 10:16
expect composing == false
expect mark "hello world" == draft
`
	parkEsc = `key esc
expect composing == false
expect mark "hello world" == draft
`
	// the gesture must land in the draft: its box says "Draft on", there is
	// no second box, and what is typed goes on the end of the draft
	inTheDraftFile = `expect composing == true
expect caret-in == comment
expect frame !~ "Comment on line 4"
expect frame ~ "Draft on line 4"
type "!"
key enter
expect comment "hello world!" count == 1
expect summary Drafts == 1
expect panics == 0
`
)

// A draft "hello world" on line 4 of b.go, typed in b.go's excerpt of a
// multibuffer through its comment button.
const (
	draftMBHead = `size 120 22
redact "c_[0-9a-f]{8}"
loop a.go
mb-open a.go:3-5 b.go:3-6
wait mb ~ "func B"
move 11:75
mb-button click
expect composer == 4
type "hello world"
`
	parkClickMB = `click 5:80
expect composing == false
expect comment "hello world" state == open
`
	parkEscMB = `key esc
expect composing == false
expect comment "hello world" state == open
`
	inTheDraftMB = `expect composing == true
expect caret-in == comment
expect frame !~ "Comment on line 4"
expect frame ~ "Draft on line 4"
type "!"
key enter
expect comment "hello world!" count == 1
expect summary Drafts == 1
expect panics == 0
`
	// a click at a column of the draft's text: typing lands there
	atTheClickMB = `expect composing == true
expect caret-in == comment
type "X"
key enter
expect comment "hello wXorld" count == 1
expect summary Drafts == 1
expect panics == 0
`
)

const atTheClickFile = `expect composing == true
expect caret-in == comment
type "X"
key enter
expect comment "hello wXorld" count == 1
expect summary Drafts == 1
expect panics == 0
`

func TestZZDraftReopen(t *testing.T) {
	cases := []struct{ name, script string }{
		// ---- the file pane: the gesture on a line holding a parked draft
		{"FileButtonAfterClickOut", draftFileHead + parkClick +
			"move 5:20\nbutton click\n" + inTheDraftFile + draftReopenFile},
		{"FileCmdKAfterClickOut", draftFileHead + parkClick +
			"goto \"fourth line\"\nkey cmd-k\n" + inTheDraftFile + draftReopenFile},
		{"FileButtonAfterEsc", draftFileHead + parkEsc +
			"move 5:20\nbutton click\n" + inTheDraftFile + draftReopenFile},
		{"FileCmdKAfterEsc", draftFileHead + parkEsc +
			"goto \"fourth line\"\nkey cmd-k\n" + inTheDraftFile + draftReopenFile},
		// the owner's sequence: the gesture twice, a click out between
		// (the empty second box cancels, R56; row 15 is a line of text below
		// the boxes); the second time is the draft
		{"FileButtonTwiceOwnerSequence", draftFileHead + parkClick +
			"move 5:20\nbutton click\nclick 15:16\nexpect composing == false\nexpect comment \"hello world\" count == 1\n" +
			"move 5:20\nbutton click\n" + inTheDraftFile + draftReopenFile},
		// a draft finished with enter (not parked): the gesture still
		// lands in it, never a second box
		{"FileButtonOnFinishedDraft", strings.Replace(draftFileHead, "type \"hello world\"\n", "type \"hello world\"\nkey enter\n", 1) +
			"expect mark \"hello world\" == draft\nmove 5:20\nbutton click\n" + inTheDraftFile + draftReopenFile},

		// ---- the file pane: a visible draft is editable at the click
		// the draft shown above the second box the gesture opens today: a
		// click on "world" must put the caret there
		{"FileClickDraftAboveNewBoxAtColumn", draftFileHead + parkClick +
			"move 5:20\nbutton click\nexpect frame ~ \"hello world\"\nclick 7:16\n" + atTheClickFile + draftReopenFile},
		// a finished draft's box opened by its mark: a click on "world"
		{"FileClickOpenDraftBoxAtColumn", strings.Replace(draftFileHead, "type \"hello world\"\n", "type \"hello world\"\nkey enter\n", 1) +
			"mark click \"hello world\"\nexpect box \"hello world\" == open\nexpect composing == false\nclick 7:16\n" + atTheClickFile + draftReopenFile},
		// guard: a parked draft's mark opens it in the comment box (caret at
		// the end); a click at a column of its typing area moves the caret
		{"FileParkedMarkThenClickAtColumn", draftFileHead + parkClick +
			"mark click \"hello world\"\nexpect frame ~ \"Draft on line 4\"\nclick 7:16\n" + atTheClickFile + draftReopenFile},
		// guard: ctrl-alt-shift-K (edit the draft at the caret) opens the draft
		{"FileCmdAltKAfterClickOut", draftFileHead + parkClick +
			"goto \"fourth line\"\nkey ctrl-alt-shift-k\n" + inTheDraftFile + draftReopenFile},

		// ---- a multibuffer excerpt: the same gestures
		{"MBButtonAfterClickOut", draftMBHead + parkClickMB +
			"move 11:75\nmb-button click\n" + inTheDraftMB + draftReopenMB},
		{"MBCmdKAfterClickOut", draftMBHead + parkClickMB +
			"mb-goto \"func B\"\nkey cmd-k\n" + inTheDraftMB + draftReopenMB},
		{"MBButtonAfterEsc", draftMBHead + parkEscMB +
			"move 11:75\nmb-button click\n" + inTheDraftMB + draftReopenMB},
		{"MBCmdKAfterEsc", draftMBHead + parkEscMB +
			"mb-goto \"func B\"\nkey cmd-k\n" + inTheDraftMB + draftReopenMB},
		// the mark of a parked draft in an excerpt opens it to go on typing,
		// as the file pane's does (today it only shows its box)
		{"MBMarkOnParkedDraftOpensIt", draftMBHead + parkClickMB +
			"mb-mark click \"hello world\"\n" + inTheDraftMB + draftReopenMB},
		// a draft's box shown in an excerpt: a click on "world" edits it there
		{"MBClickOpenDraftBoxAtColumn", draftMBHead + "key enter\nexpect composing == false\n" +
			"mb-mark click \"hello world\"\nexpect box \"hello world\" == open\nexpect mb ~ \"hello world\"\nclick 13:76\n" + atTheClickMB + draftReopenMB},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sc, err := ParseText("zz-draftreopen-"+c.name+".txt", c.script)
			if err != nil {
				t.Fatal(err)
			}
			RunScenario(t, sc, Options{})
		})
	}
}
