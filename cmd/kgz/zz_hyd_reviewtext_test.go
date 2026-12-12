package main

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/wire"
)

type alwaysChangingEd struct {
	wire.Editor
	n int
}

func (e *alwaysChangingEd) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	e.n++
	// Always >= 2 pages at MinMaxFrame / MaxFrame, and changes on every call.
	text := strings.Repeat("line of review "+strings.Repeat("x", 100)+"\n", 20000+e.n)
	v := wire.ViewInfo{ID: r.ID, Kind: wire.ShowReview}
	return v, wire.PageText(ctx, &v, text, wire.TextVersion(text), r.Page, r.Version)
}

func TestHydKgzReviewTextEdgeCases(t *testing.T) {
	text := strings.Repeat("a\r\n😀b\n", 100000)
	ed := &pagedEd{text: text}
	c := pagedClient(t, ed)

	// --all joins all pages byte-for-byte (with display.Safe).
	all, errs, err := runReviewText(t, c, "--all")
	if err != nil || errs != "" || all != display.Safe(text) {
		t.Fatalf("--all mismatch: err=%v stderr=%q len=%d want=%d", err, errs, len(all), len(display.Safe(text)))
	}

	// Asking for a page past the last must fail.
	v1, err := c.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runReviewText(t, c, "--page", strconv.Itoa(v1.Pages+1), "--version", v1.Version); err == nil {
		t.Fatalf("page past last succeeded")
	}

	// Stale/malformed version must fail.
	if _, _, err := runReviewText(t, c, "--page", "1", "--version", "0000000000000000"); err == nil {
		t.Fatal("stale version succeeded")
	}

	// --all stops after reviewTextTries if the review keeps changing every page.
	c2 := pagedClient(t, &alwaysChangingEd{})
	var out, errb bytes.Buffer
	o, err := reviewTextFlags([]string{"--all"})
	if err != nil {
		t.Fatal(err)
	}
	if err := reviewText(context.Background(), c2, clientEnv{stdout: &out, stderr: &errb}, wire.Origin{}, o); err == nil {
		t.Fatal("--all succeeded despite review changing on every page")
	}
}
