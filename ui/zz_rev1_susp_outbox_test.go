package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// The at-send check must not change what a comment the file still bears
// out sends: a Changed item nobody touched after the outbox read it goes
// as Changed with the same "now reads" text (R84: never rewritten, and a
// true "now reads" is not demoted to "changed since").
func TestZZRev1SuspOutboxUntouchedChangedKeepsNowReads(t *testing.T) {
	line := func(s string) string { return strings.Replace(g84LoopNew, "target new", s, 1) }
	long := "target " + strings.Repeat("x", 70<<10) // over the 64 KiB quote cut
	for _, c := range []struct{ name, first string }{
		{"short", line("target nEw")},
		{"long line, cut quote", line(long)},
		{"crlf file", strings.ReplaceAll(line("target nEw"), "\n", "\r\n")},
		{"no final newline", strings.TrimSuffix(line("target nEw"), "\n")},
		{"last line", "one\ntwo\ntarget nEw"},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, _, root, now, _ := heldChanged(t, c.first)
			if len(now.Items) != 1 || now.Items[0].Status != comments.Changed {
				t.Skipf("premise: the outbox read %+v, not one Changed item", now.Items)
			}
			got := bookSink{l.W}.AtSend(context.Background(), now)
			if len(got.Items) != 1 {
				t.Fatalf("items %d: a comment dropped", len(got.Items))
			}
			it, was := got.Items[0], now.Items[0]
			sentHolds(t, root, it)
			if it.Status != comments.Changed || it.NowText != was.NowText || it.NowTail != was.NowTail || it.NowLen != was.NowLen {
				t.Errorf("nothing changed after the read, yet it goes as %v (now %q…%q, %d), not Changed reading %q…%q",
					it.Status, clipR(it.NowText), clipR(it.NowTail), it.NowLen, clipR(was.NowText), clipR(was.NowTail))
			}
		})
	}
}

func clipR(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}
