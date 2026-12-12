package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// MUST BE TRUE (manager, 2026-12-03, from the review of 5a01efc05): a
// file's diff off the UI goroutine (its tint unknown) is cancelled when a
// reload makes the file a new tint: no recompute of a tint nobody reads
// runs on till the source closes.
func TestZZTintReloadStopsOldRecompute(t *testing.T) {
	var old, neu strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&old, "line_%05d\n", i)
		if i == 10 {
			fmt.Fprintf(&neu, "added_%05d\n", i)
		} else {
			fmt.Fprintf(&neu, "line_%05d\n", i)
		}
	}
	doc1, vd, bufs := buildReviewDocSplit(t, "big.txt", old.String(), neu.String(), false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, tintOpts(th))

	// every line from line 20 on changed in one edit: too big for a frame
	s0 := vd.Buf.Snapshot()
	text := s0.Text().String()
	at := strings.Index(text, "line_00020\n")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: at, End: len(text), Text: strings.ReplaceAll(text[at:], "line_", "LINE_")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	src.SettleTints()
	ft := src.tints[vd]
	if ft == nil || !ft.unknown || ft.job == nil {
		t.Fatal("premise: the edit did not leave the file's tint unknown with a diff under way")
	}
	j := ft.job

	doc2 := reviewOf(t, "big.txt", old.String(), vd.Buf.Snapshot().Text().String())
	src.Update(doc2, tintOpts(th))
	if src.tints[vd] == ft {
		t.Fatal("premise: the reload kept the old tint")
	}
	if ft.job != nil || j.ctx.Err() == nil {
		t.Error("the replaced tint's diff off the UI goroutine was not stopped")
	}
}
