package ui

// R84: every refusal's to-do is readable in the key line at 320 px, at
// sizes 14 and 24, with glyphs as wide as a monospace face of that size.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// g84Refusals is every sentence a comment refusal says (the head as the
// strip begins it; what follows " · " is not the refusal's).
var g84Refusals = []string{
	notSentHead + ", file changed on disk — resend",
	notSentHead + ", disk conflict — resolve, resend",
	notSentHead + ", file not open — open it and resend",
	notSentHead + ", unsaved changes — save and resend",
	notSentHead + ", file deleted or renamed — delete draft or restore file",
	notSentHead + ", file unreadable — fix permissions, resend",
	notSentHead + ", file changed while sending — try again",
	notSentHead + ", commented text deleted — delete or re-comment",
	notSentHead + ", line not in base — delete or re-comment",
	"No drag on removed lines — click, then Shift-click",
	"No unsent draft on this line",
	"No draft comment on this line",
	"Click a code line to comment",
	"Comment: no base lines",
	"Base file changed — reload the review",
	"Only draft comments can be edited",
	"Multiple selections — select one",
	"Shift-click extends comment — click a line first",
	"Line changed — try again",
	"Comment: base file not text",
	"Lines changed — try again",
	"Comment: review has no base",
	"File not open — open it and retry",
	"Commented text deleted — remove or re-comment",
	"Comment: file is read-only: not valid UTF-8",
	copyNoComment,
	deletedNoComment,
	noCommentSel,
	"Input ignored: " + pressCodeFirst,
	pressCodeFirst,
	"Excerpt stale — comment in the file tab",
	"Open the file to edit this draft",
	"Click in an excerpt to edit",
	"Could not add comment: text too long",
	"No drafts to send — select text, press cmd-K",
}

func TestG84NarrowRefusalSaysWhatToDo(t *testing.T) {
	for _, size := range []float32{14, 24} {
		w, _ := sizedWorkspace(t, size, nil)
		h := &testHost{}
		frame := func() {
			w.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 320, Y: 700}, Scale: 1}, &testCanvas{}, testShaper{W: 0.6 * size})
		}
		frame()
		for _, s := range g84Refusals {
			t.Run(fmt.Sprintf("%v/%s", size, s), func(t *testing.T) {
				w.say("%s · kept as draft, work.go:10", s)
				frame()
				room := w.lay.hint.Dx() - 2*w.th.Space.Side
				sep, idx := ": ", strings.LastIndex(s, ": ")
				if j := strings.LastIndex(s, " — "); j > idx {
					sep, idx = " — ", j
				}
				todo := s
				if idx >= 0 {
					todo = s[idx+len(sep):]
				}
				todo = strings.TrimSpace(todo)
				got := w.refusal(room)
				if !strings.Contains(got, todo) {
					t.Fatalf("the key line would say %q", got)
				}
				rows := 1
				if w.lay.hint.Dy() > w.th.Space.KeyStrip {
					rows = 2
				}
				if rows*int(room) < int(w.width(got[:strings.Index(got, todo)+len(todo)])) {
					t.Errorf("%q does not fit %d rows of %v px", todo, rows, room)
				}
				if w.width(got) > room && (rows == 1 || !strings.HasPrefix(got, todo)) {
					t.Errorf("cut on %d rows, to-do first %v: %q", rows, strings.HasPrefix(got, todo), got)
				}
			})
		}
	}
}
