package main

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/embed"
)

func TestBatchLine(t *testing.T) {
	cases := []struct {
		n      int
		d      comments.DeliveryState
		how    host.Handed
		detail string
		want   string
	}{
		{1, comments.HandedOver, host.HandedPasted, "handed to the terminal", "1 comment pasted into the terminal. Press Enter there to send."},
		{3, comments.HandedOver, host.HandedPasted, "", "3 comments pasted into the terminal. Press Enter there to send."},
		{2, comments.HandedOver, host.HandedSubmitted, "", "2 comments pasted into the terminal, and Enter pressed."},
		{1, comments.HandedOver, host.HandedClipboard, "", "1 comment copied to the clipboard, since the terminal cannot take a paste right now. Paste it where you want, then press Taken."},
		{4, comments.HandedOver, host.HandedClipboard, "", "4 comments copied to the clipboard, since the terminal cannot take a paste right now. Paste them where you want, then press Taken."},
		{1, comments.HandedOver, host.HandedOneLine, "", "1 comment typed into the terminal as one line. Check it, then press Enter."},
		{2, comments.Held, host.HandedNot, "waiting to send", "2 comments waiting for the earlier comments: press Enter in the terminal to send them, or, if they are on the clipboard, paste them and press Taken once you have; then these follow."},
		{1, comments.Held, host.HandedClipboard, "waiting to send", "1 comment waiting for the earlier comments, which are on the clipboard: paste them where you want, then press Taken, and it follows."},
		{3, comments.Held, host.HandedPasted, "waiting to send", "3 comments waiting for the earlier comments in the terminal's line: press Enter there to send them (or Taken if you sent them another way), and these follow."},
		{2, comments.Held, host.HandedNot, "disconnected", "2 comments waiting to be sent, once the terminal is running."},
		{1, comments.Sending, host.HandedNot, "", "Sending 1 comment to the terminal."},
		{1, comments.Uncertain, host.HandedNot, "write: broken pipe", "1 comment may have been pasted only in part. Check the terminal: write: broken pipe."},
		{5, comments.Failed, host.HandedNot, "abandoned.", "5 comments not sent: abandoned."},
		{1, comments.Failed, host.HandedNot, "", "1 comment not sent."},
		{1, comments.Withdrawn, host.HandedNot, "", "1 comment withdrawn before sending."},
		{2, comments.Rejected, host.HandedNot, "", "2 comments refused."},
	}
	for _, c := range cases {
		got := batchLine(embed.BatchState{Seq: 7, Comments: c.n, Delivery: c.d, Detail: c.detail}, c.how)
		if got != c.want {
			t.Errorf("%d %s %d:\n got %q\nwant %q", c.n, c.d, c.how, got, c.want)
		}
	}
}

// Every state reads as plain words: no state names, no batch numbers, no
// "1 comments", and nothing claims the agent got it (R26).
func TestBatchLinePlain(t *testing.T) {
	states := []comments.DeliveryState{comments.Sealed, comments.Held, comments.Sending, comments.Queued, comments.Delivered,
		comments.Uncertain, comments.Done, comments.Failed, comments.Rejected, comments.Withdrawn, comments.HandedOver}
	for _, d := range states {
		for _, how := range []host.Handed{host.HandedNot, host.HandedPasted, host.HandedSubmitted, host.HandedClipboard, host.HandedOneLine} {
			for _, n := range []int{1, 3} {
				s := batchLine(embed.BatchState{Seq: 9, Comments: n, Delivery: d}, how)
				for _, bad := range []string{"handed-over", "handed over", "batch", "9", "arrival", "  ", "..", "1 comments"} {
					if strings.Contains(s, bad) {
						t.Errorf("%s/%d/%d: %q contains %q", d, how, n, s, bad)
					}
				}
				if !strings.HasSuffix(s, ".") {
					t.Errorf("%s/%d/%d: %q is not a sentence", d, how, n, s)
				}
				if d == comments.HandedOver && strings.Contains(s, "delivered") {
					t.Errorf("%q claims delivery for text given to a terminal", s)
				}
			}
		}
	}
}
