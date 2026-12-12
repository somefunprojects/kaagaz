package main

// Linux review 2 (2026-11-20, d-rev2-pane at ba5d305). Finding: a batch
// sent while the previous one sits pasted in the terminal's line (waiting
// for the person's Enter, HandedOverWait) is Held, and the status line
// says it waits "once the terminal is ready". The terminal is ready; what
// it waits on is the person pressing Enter on the earlier paste (or
// Taken). The line also replaces the earlier "Press Enter there to send",
// so nothing on screen says what unblocks it.
//
//	cd cmd/miniharness && go test -run ZZLinuxReview2 .

import (
	"bytes"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/embed"
)

func TestZZLinuxReview2HeldBehindAPasteSaysWhatUnblocksIt(t *testing.T) {
	tty := &host.Terminal{}
	tty.SetTerminal(&bytes.Buffer{})
	tty.Output([]byte("\x1b[?2004h")) // the shell at its prompt: bracketed paste on
	if err := tty.Type("batch 1"); err != nil || !tty.Waiting() {
		t.Fatalf("batch 1 not pasted and waiting: %v %v", err, tty.Waiting())
	}
	// Batch 2: held by the outbox behind batch 1 (detail "waiting to send");
	// main records host.HandedNot for it, as Deliver was never called.
	line := batchLine(embed.BatchState{Seq: 2, Comments: 1, Delivery: comments.Held, Detail: "waiting to send"}, host.HandedNot)
	if strings.Contains(line, "once the terminal is ready") || !strings.Contains(line, "Enter") {
		t.Errorf("status while the earlier paste waits for Enter: %q; want it to say the earlier comments need Enter (or Taken) first", line)
	}
}
