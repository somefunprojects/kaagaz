package embed

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// The review as text over the control socket (kgz review text), off the
// host's frame: ui/reviewtext.go, ui/DECISIONS.md "the review text off the
// frame".

// serveSocket serves fr's editor's control channel on an in-process socket,
// as the host does for kgz (Editor.Serve, before the first Open), and
// returns a client of it, connected once the editor has its workspace.
func (fr *freezeRig) serveSocket(t *testing.T) func() *wire.Client {
	t.Helper()
	l := inproc.Listen(fmt.Sprintf("reviewtext-%p", fr))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := fr.ed.Serve(ctx, l, ServeOptions{Workspace: "rt"}); err != nil {
		t.Fatal(err)
	}
	return func() *wire.Client {
		c, err := dial(t, l, "rt", 30*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
}

// reviewTextAll asks for every page of the review text over c, as kgz
// review text --all does, while the person scrolls (the host's UI thread
// framing): the text whole and its pages.
func (fr *freezeRig) reviewTextAll(t *testing.T, c *wire.Client) (string, int) {
	t.Helper()
	type res struct {
		text  string
		pages int
		err   error
	}
	done := make(chan res, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		var b strings.Builder
		version := ""
		for page := 1; ; page++ {
			v, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: page, Version: version})
			if err != nil {
				done <- res{err: fmt.Errorf("page %d: %w", page, err)}
				return
			}
			version = v.Version
			b.WriteString(v.Text)
			if v.Page >= v.Pages {
				done <- res{text: b.String(), pages: v.Pages}
				return
			}
		}
	}()
	dy := float32(40)
	for {
		select {
		case r := <-done:
			if r.err != nil {
				t.Fatalf("kgz review text: %v", r.err)
			}
			return r.text, r.pages
		default:
		}
		fr.scroll(1, dy)
		dy = -dy
	}
}

// paneText is the review text as the pane's own build makes it (ReviewText,
// on the view's goroutine; not a timed call).
func (fr *freezeRig) paneText() string {
	var s string
	fr.sf.on(func(port.Client, port.Host) {
		if ws := fr.ed.cl.ws.Load(); ws != nil {
			s = ws.ReviewText()
		}
	})
	return s
}

// TestFreezeReviewText2000 is the host's issue 2 (notes/from-host-
// 2026-11-26.md): an agent runs `kgz review text` on the socket of an
// embedded, shown editor whose review has 2000 changed files. No call the
// host's UI thread waits for (Frame, Event) takes longer than the frame
// budget while the text is made and sent, the text comes back in pages that
// each fit a frame, never "larger than a frame", and put together they are
// the pane's text byte for byte. Wall clock: scripts/check.serial.
func TestFreezeReviewText2000(t *testing.T) {
	root, head := freezeRepo(t, 2000, 4)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	client := fr.serveSocket(t)
	fr.openFile(t, "a.go")
	fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	start := time.Now()
	for !fr.composed() || !fr.idle() {
		if time.Since(start) > 60*time.Second {
			t.Fatalf("the review shown did not land and build in 60 s (coverage %q)", fr.coverage())
		}
		fr.scroll(5, 120)
	}
	c := client()
	m := fr.rec.mark()
	t0 := time.Now()
	text, pages := fr.reviewTextAll(t, c)
	t.Logf("2000 files: %d bytes of review text in %d page(s), %v", len(text), pages, time.Since(t0).Round(time.Millisecond))
	fr.requireUnder(t, "kgz review text, 2000 files", m)
	if pages < 2 {
		t.Errorf("premise: the review text of 2000 files is more than a frame (%d page(s), %d bytes)", pages, len(text))
	}
	if want := fr.paneText(); text != want {
		t.Errorf("the pages put together are not the pane's text (%d vs %d bytes)", len(text), len(want))
	}
}
