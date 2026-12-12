package ui

// Reviewer (job F): the tray's "via <program>" label is "not cut for the
// path", so a short window, or a program name that grows when escaped
// (untrusted: R16), leaves the row with no place and no state, where the
// person's own comment's row keeps both. The state is what says "UNCERTAIN"
// (RISK row 3) and where it is: a comment's row must keep them.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// revfTrayHas reports whether the frame paints the row's place (main.go…)
// and its state ("draft", cut or not).
func revfTrayHas(r *rev12bRig) (place, state bool, runs []string) {
	for _, run := range rev12bPaint(r.s) {
		runs = append(runs, run.text)
		s := strings.TrimSuffix(run.text, "…")
		cut := s != run.text && len(s) >= 4 && strings.HasPrefix("main.go:1", s) // the pane header says "main.go", uncut
		place = place || strings.HasPrefix(run.text, "main.go:") || cut
		state = state || s != "" && strings.HasPrefix("draft", s)
	}
	return
}

func TestRevfTrayRowKeepsPlaceAndStateWhenVia(t *testing.T) {
	cases := []struct {
		name  string
		prog  string
		width float32
	}{
		{"dt at 320 px", "dt comment", 320},
		{"escaped name at 1200 px", strings.Repeat("\x01", 64), 1200},
		{"bidi name at 1200 px", strings.Repeat("‮", 21), 1200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// premise: the person's own draft keeps both at this width
			own := rev12bOpen(t, rev12bFiles, nil)
			snap := own.w.cur.doc.Buf.Snapshot()
			if _, err := own.w.cfg.Book.Add(own.w.cur.path, comments.Selection{Rev: uint64(snap.Rev()), Start: 0, End: 7}, "zebra body", comments.Human); err != nil {
				t.Fatal(err)
			}
			own.w.bookChanged()
			own.s.size = port.Point{X: c.width, Y: 700}
			own.s.frame()
			if p, s, runs := revfTrayHas(own); !p || !s {
				t.Fatalf("premise: the person's row lacks place %v or state %v: %q", p, s, runs)
			}

			r := rev12bOpen(t, rev12bFiles, nil)
			id := fViaComment(t, r, wire.Origin{Program: c.prog}, "zebra body")
			r.w.toggleBoxOf(id) // closed: the tray row is all that says it
			r.s.size = port.Point{X: c.width, Y: 700}
			r.s.frame()
			p, s, runs := revfTrayHas(r)
			if !p || !s {
				t.Errorf("the via row lost its place (%v) or its state (%v): %q", p, s, runs)
			}
		})
	}
}
