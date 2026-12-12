package main

// Linux review 3 (2026-11-20, d-rev3-pane at f275167): the held batch's
// status line. Both fail at f275167.
//
//	cd cmd/miniharness && go test -run ZZLinuxReview3 .

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/embed"
)

// One comment held behind earlier ones reads "... and these follow".
func TestZZLinuxReview3HeldLineOneComment(t *testing.T) {
	s := batchLine(embed.BatchState{Seq: 2, Comments: 1, Delivery: comments.Held, Detail: "waiting to send"}, host.HandedNot)
	if strings.Contains(s, "these follow") {
		t.Errorf("one comment held: %q (want \"it follows\")", s)
	}
}

// The earlier batch went to the clipboard (any shell without bracketed
// paste: dash, bash 3.2, so every batch there): Enter in the terminal never
// takes it (Terminal.takes ignores routeClip), even after the person pasted
// it into the terminal and pressed Enter. The held line tells them to press
// Enter in the terminal and keeps "Taken" for "pasted them elsewhere", so a
// person who does exactly that waits for ever.
func TestZZLinuxReview3HeldLineAfterClipboardBatch(t *testing.T) {
	tty := &host.Terminal{Clipboard: func(string) {}}
	tty.SetTerminal(&strings.Builder{})
	if err := tty.Type("first batch"); err != nil || tty.LastHanded() != host.HandedClipboard {
		t.Fatalf("precondition: first batch on the clipboard (%v, %v)", err, tty.LastHanded())
	}
	line := batchLine(embed.BatchState{Seq: 2, Comments: 2, Delivery: comments.Held, Detail: "waiting to send"}, host.HandedNot)
	// The person follows the line: pastes into the terminal, presses Enter.
	tty.UserInput([]byte("first batch\r"))
	if tty.Waiting() && strings.Contains(line, "press Enter in the terminal") && !strings.Contains(line, "Taken once") {
		t.Errorf("after a clipboard batch the held line says %q, but Enter in the terminal does not take it (still waiting)", line)
	}
}
