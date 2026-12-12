package main

import (
	"fmt"
	"strings"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/embed"
)

// batchLine is the window's status line for the newest batch: one plain
// statement of where its comments are, from its delivery state and how the
// terminal was given it (host.Terminal.LastHanded at the time). It stays
// honest about the route (R26): text given to a terminal ends at "handed
// over", so it says what was done (pasted, copied) and what the person does
// next, never that the agent got it. A batch held back says what it waits
// for: the terminal to run, or the person's Enter (or Taken) on the
// earlier comments; heldAlone is the line when nothing earlier waits.
// batchLine is the window's line about batch l. how is how Type gave it;
// for a batch held behind an earlier one (Held, Sealed), how the earlier
// one was given (Terminal.WaitingOn), HandedNot if unknown.
func batchLine(l embed.BatchState, how host.Handed) string {
	n := commentCount(l.Comments)
	them := "them"
	if l.Comments == 1 {
		them = "it"
	}
	switch l.Delivery {
	case comments.HandedOver:
		switch how {
		case host.HandedPasted:
			return n + " pasted into the terminal. Press Enter there to send."
		case host.HandedSubmitted:
			return n + " pasted into the terminal, and Enter pressed."
		case host.HandedClipboard:
			return n + " copied to the clipboard, since the terminal cannot take a paste right now. Paste " + them + " where you want, then press Taken."
		case host.HandedOneLine:
			return n + " typed into the terminal as one line. Check it, then press Enter."
		}
		return n + " given to the terminal."
	case comments.Sealed, comments.Held:
		if strings.Contains(l.Detail, "disconnected") { // Deliver said ErrNotSent: no shell
			return n + " waiting to be sent, once the terminal is running."
		}
		// Kept back by the outbox: the earlier comments sit in the
		// terminal's line or on the clipboard until the person sends them
		// (HandedOverWait). Say so, and say what to press for where they
		// are: for a held batch how is the earlier batch's route
		// (Terminal.WaitingOn; main says a plainer line when nothing
		// earlier waits). Enter in the terminal never takes a batch on
		// the clipboard: only Taken does.
		follow := "these follow"
		if l.Comments == 1 {
			follow = "it follows"
		}
		switch how {
		case host.HandedClipboard:
			return n + " waiting for the earlier comments, which are on the clipboard: paste them where you want, then press Taken, and " + follow + "."
		case host.HandedPasted, host.HandedOneLine:
			return n + " waiting for the earlier comments in the terminal's line: press Enter there to send them (or Taken if you sent them another way), and " + follow + "."
		}
		return n + " waiting for the earlier comments: press Enter in the terminal to send them, or, if they are on the clipboard, paste them and press Taken once you have; then " + follow + "."
	case comments.Sending:
		return "Sending " + n + " to the terminal."
	case comments.Uncertain:
		return n + " may have been pasted only in part. Check the terminal" + why(l.Detail) + "."
	case comments.Failed:
		return n + " not sent" + why(l.Detail) + "."
	case comments.Rejected:
		return n + " refused" + why(l.Detail) + "."
	case comments.Withdrawn:
		return n + " withdrawn before sending."
	case comments.Queued:
		return n + " queued."
	case comments.Delivered:
		return n + " delivered."
	case comments.Done:
		return n + " answered."
	}
	return fmt.Sprintf("%s: %s.", n, l.Delivery)
}

// commentCount is "1 comment", "3 comments"; capitalised, as it starts the line.
func commentCount(k int) string {
	switch {
	case k == 1:
		return "1 comment"
	case k > 1:
		return fmt.Sprintf("%d comments", k)
	}
	return "Comments"
}

// why is ": detail" for a reason worth showing, without a trailing period.
func why(detail string) string {
	d := strings.TrimRight(strings.TrimSpace(detail), ".")
	if d == "" {
		return ""
	}
	return ": " + d
}

// heldAlone reports whether l is held with nothing earlier in the
// terminal's line or on the clipboard (earlierWaits: host.Terminal.Waiting):
// the outbox is about to send it, and the line says only that.
func heldAlone(l embed.BatchState, how host.Handed, earlierWaits bool) bool {
	return (l.Delivery == comments.Sealed || l.Delivery == comments.Held) && how == host.HandedNot &&
		!earlierWaits && !strings.Contains(l.Detail, "disconnected")
}
