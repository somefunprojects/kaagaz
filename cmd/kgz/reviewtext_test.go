package main

import (
	"bytes"
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/wire"
)

// pagedEd is an editor whose review text is text, given in pages as the
// editor gives it (wire.PageText); after changeAt answers the text becomes
// later (the review changed between two pages).
type pagedEd struct {
	wire.Editor
	text, later string
	changeAt    int32
	asked       atomic.Int32
}

func (e *pagedEd) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	text := e.text
	if n := e.asked.Add(1); e.changeAt > 0 && n > e.changeAt {
		text = e.later
	}
	v := wire.ViewInfo{ID: r.ID, Kind: wire.ShowReview}
	return v, wire.PageText(ctx, &v, text, wire.TextVersion(text), r.Page, r.Version)
}

func pagedClient(t *testing.T, ed wire.Editor) *wire.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	c1, c2 := net.Pipe()
	go func() { _ = wire.Serve(ctx, c2, ed, wire.Options{}) }()
	c, err := wire.NewClient(ctx, c1, wire.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func runReviewText(t *testing.T, c *wire.Client, args ...string) (string, string, error) {
	t.Helper()
	o, err := reviewTextFlags(args)
	if err != nil {
		return "", "", err
	}
	var out, errb bytes.Buffer
	err = reviewText(context.Background(), c, clientEnv{stdout: &out, stderr: &errb}, wire.Origin{}, o)
	return out.String(), errb.String(), err
}

// TestKgzReviewTextPages: a review text bigger than a frame (3 MB over the
// socket's 1 MiB frames): kgz review text prints page 1 and says on stderr
// how to ask for the next; --page N --version V prints that page; --all
// prints the text whole, byte for byte, and starts again when the review
// changes between pages; bad flags are usage errors.
func TestKgzReviewTextPages(t *testing.T) {
	text := strings.Repeat("a line of a big review, with ünïcødé and <&>\n", 70000)
	ed := &pagedEd{text: text}
	c := pagedClient(t, ed)
	out, errs, err := runReviewText(t, c)
	if err != nil || out == "" || len(out) >= len(text) || !strings.HasPrefix(text, out) {
		t.Fatalf("page 1: err %v, %d of %d bytes", err, len(out), len(text))
	}
	version := wire.TextVersion(text)
	if !strings.Contains(errs, "page 1 of ") || !strings.Contains(errs, "--page 2 --version "+version) {
		t.Fatalf("no footer naming the next page: %q", errs)
	}
	out2, _, err := runReviewText(t, c, "--page", "2", "--version", version)
	if err != nil || !strings.HasPrefix(text[len(out):], out2) || out2 == "" {
		t.Fatalf("page 2: err %v, %d bytes", err, len(out2))
	}
	all, errs, err := runReviewText(t, c, "--all")
	if err != nil || all != display.Safe(text) || errs != "" {
		t.Fatalf("--all: err %v, %d vs %d bytes, stderr %q", err, len(all), len(text), errs)
	}
	// the review changes after the first page of --all: page 1 was
	// printed as it came; it stops with "ask again", never printing a page
	// of the other version
	later := strings.Repeat("the review after a mark\n", 90000)
	ed2 := &pagedEd{text: text, later: later, changeAt: 1}
	all, _, err = runReviewText(t, pagedClient(t, ed2), "--all")
	if err == nil || !strings.Contains(err.Error(), "ask again") || all == "" || !strings.HasPrefix(display.Safe(text), all) || len(all) >= len(text) {
		t.Fatalf("--all over a change: err %v; printed %d bytes of the first version's %d", err, len(all), len(text))
	}
	for _, bad := range [][]string{{"--page", "0"}, {"--page"}, {"--all", "--page", "2"}, {"extra"}} {
		if _, err := reviewTextFlags(bad); err == nil {
			t.Errorf("%q: no usage error", bad)
		}
	}
}
