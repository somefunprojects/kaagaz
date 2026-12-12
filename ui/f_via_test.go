package ui

// Job F: a comment that came through the control socket (dt comment) shows
// "via <program>" in a neutral style, never "you", never the person's or
// the agent's colour; it stays the person's draft to edit, send and delete.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func fViaComment(t *testing.T, r *rev12bRig, from wire.Origin, body string) comments.ID {
	t.Helper()
	ctl := NewControl(r.w, wire.NewHub(nil))
	var info wire.CommentInfo
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		info, err = ctl.Comment(ctx, wire.CommentRequest{
			Ref: wire.Ref{Path: "main.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: body, From: from})
		done <- err
	}()
	if err := r.s.pumpUntil(done); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	id := comments.ID(info.ID)
	if !r.w.BoxOpen(id) {
		r.w.toggleBoxOf(id)
	}
	r.s.frame()
	r.s.frame()
	return id
}

// fNotOurs fails if text is painted in the person's or the agent's colour,
// and reports whether it was painted at all.
func fNotOurs(t *testing.T, r *rev12bRig, text string) bool {
	t.Helper()
	seen := false
	for _, run := range rev12bPaint(r.s) {
		if !strings.Contains(run.text, text) {
			continue
		}
		seen = true
		if run.col == r.w.th.You || run.col == r.w.th.Agent {
			t.Errorf("%q is painted in %s", run.text, map[bool]string{true: "You", false: "Agent"}[run.col == r.w.th.You])
		}
	}
	return seen
}

func TestFViaLabelAndColours(t *testing.T) {
	cases := []struct {
		name string
		from wire.Origin
		want string // the box's first line starts with it
	}{
		{"kgz", wire.Origin{Program: "kgz comment", Session: "s1"}, "via kgz ·"},
		{"none", wire.Origin{}, "via kgz ·"},
		{"blank", wire.Origin{Program: "  \t "}, "via kgz ·"},
		{"you", wire.Origin{Program: "you"}, "via you ·"},
		{"agent", wire.Origin{Program: "agent"}, "via agent ·"},
		{"sentence", wire.Origin{Program: "comment added from dt"}, "via comment ·"},
		{"bidi", wire.Origin{Program: "‮you\x1b[31m"}, "via \\u{202e}you"},
		{"long", wire.Origin{Program: strings.Repeat("é", 200)}, "via " + strings.Repeat("é", 20) + "…"},
	}
	for _, dark := range []bool{false, true} {
		for _, c := range cases {
			t.Run(c.name+map[bool]string{false: "/light", true: "/dark"}[dark], func(t *testing.T) {
				r := rev12bOpen(t, rev12bFiles, nil)
				r.w.SetTheme(view.DefaultTheme(dark))
				id := fViaComment(t, r, c.from, "zebra body")
				got := r.w.BoxText(id)
				if !strings.HasPrefix(got, c.want) {
					t.Fatalf("box says %q, want it to start %q", got, c.want)
				}
				first := strings.SplitN(got, "\n", 2)[0]
				if strings.ContainsAny(first, "‮\x1b") || len(first) > 200 {
					t.Errorf("the program's name is not escaped or cut: %q", first)
				}
				if !fNotOurs(t, r, "via ") || !fNotOurs(t, r, "zebra") {
					t.Error("premise: label or body not painted")
				}
				if !r.w.isDraft(id) {
					t.Error("it is not the person's draft")
				}
			})
		}
	}
}

// The person's own comment still says "you" in You.
func TestFOwnCommentIsStillYou(t *testing.T) {
	r := rev12bOpen(t, rev12bFiles, nil)
	snap := r.w.cur.doc.Buf.Snapshot()
	v, err := r.w.cfg.Book.Add(r.w.cur.path, comments.Selection{Rev: uint64(snap.Rev()), Start: 0, End: 7}, "mine", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	r.w.bookChanged()
	r.w.toggleBoxOf(v.ID)
	r.s.frame()
	if got := r.w.BoxText(v.ID); !strings.HasPrefix(got, "you ·") {
		t.Fatalf("box says %q", got)
	}
	in := false
	for _, run := range rev12bPaint(r.s) {
		in = in || (run.text == "you" && run.col == r.w.th.You)
	}
	if !in {
		t.Error(`"you" is not painted in You`)
	}
}

// The tray names it too, at 320 px, and it is sealed, edited and deleted
// as the person's draft.
func TestFViaTrayEditSendDelete(t *testing.T) {
	r := rev12bOpen(t, rev12bFiles, nil)
	id := fViaComment(t, r, wire.Origin{Program: "kgz comment"}, "zebra body")
	r.w.toggleBoxOf(id) // closed: only the tray can say it
	if r.w.BoxOpen(id) {
		t.Fatal("premise: box open")
	}
	// At 320 px the label gives way to the place and the state (rev-fl12-f);
	// what is painted is still in neither colour.
	for _, width := range []float32{320, 1200} {
		r.s.size = port.Point{X: width, Y: 700}
		r.s.frame()
		if !fNotOurs(t, r, "via") && width > 320 {
			t.Errorf("%v px: nowhere says via kgz", width)
		}
		fNotOurs(t, r, "zebra")
	}
	if err := r.w.cfg.Book.EditBody(id, "zebra edited"); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.w.cfg.Book.Get(id); v.Via != "kgz" || v.Author != comments.Human {
		t.Fatalf("after an edit: via %q author %q", v.Via, v.Author)
	}
	b, err := r.w.cfg.Book.Seal(comments.SealOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 1 || b.Items[0].Body != "zebra edited" || b.Items[0].Author != comments.Human {
		t.Fatalf("sealed %+v", b.Items)
	}
	r.s.frame()
	if !fNotOurs(t, r, "via kgz") {
		t.Error("sent: the tray does not say via kgz")
	}
	id2 := fViaComment(t, r, wire.Origin{}, "second")
	if err := r.w.cfg.Book.Delete(id2); err != nil {
		t.Fatal(err)
	}
}
