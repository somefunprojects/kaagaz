package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// slowPagesEd answers page k of pages (each "page k\n") after delay, telling
// what kgz had printed when it was asked; page block (if not 0) never comes;
// pages above wire.MaxAllPages are claimed without text.
type slowPagesEd struct {
	wire.Editor
	pages, block int
	delay        time.Duration
	out          *syncBuf
	mu           sync.Mutex
	printedAt    []string // what stdout held when page k was asked
}

func (e *slowPagesEd) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	k := max(r.Page, 1)
	e.mu.Lock()
	e.printedAt = append(e.printedAt, e.out.String())
	e.mu.Unlock()
	if k == e.block {
		<-ctx.Done()
		return wire.ViewInfo{}, ctx.Err()
	}
	time.Sleep(e.delay)
	return wire.ViewInfo{Kind: wire.ShowReview, Text: fmt.Sprintf("page %d\n", k), Page: k, Pages: e.pages, Version: "00000000000000aa"}, nil
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func runAll(t *testing.T, ed *slowPagesEd) (string, string, error) {
	t.Helper()
	var errb bytes.Buffer
	err := reviewText(context.Background(), pagedClient(t, ed), clientEnv{stdout: ed.out, stderr: &errb}, wire.Origin{}, reviewTextOpts{all: true})
	return ed.out.String(), errb.String(), err
}

// TestKgzReviewTextAllStreams: --all prints each page as it comes (page k
// is asked once page k-1 is on stdout), and its wait is per page: 8 pages
// of 150 ms each pass under a 400 ms page wait (1.2 s in all); a page that
// never comes fails that page, after the pages before it were printed; a
// text of more than wire.MaxAllPages pages is refused at once, nothing
// printed, naming its page count and how to read it a page at a time.
func TestKgzReviewTextAllStreams(t *testing.T) {
	old := reviewTextPageWait
	reviewTextPageWait = 400 * time.Millisecond
	t.Cleanup(func() { reviewTextPageWait = old })

	ed := &slowPagesEd{pages: 8, delay: 150 * time.Millisecond, out: &syncBuf{}}
	out, _, err := runAll(t, ed)
	var want strings.Builder
	for k := 1; k <= 8; k++ {
		fmt.Fprintf(&want, "page %d\n", k)
	}
	if err != nil || out != want.String() {
		t.Fatalf("8 slow pages: err %v, printed %q", err, out)
	}
	for k := 2; k <= 8; k++ {
		if !strings.HasSuffix(ed.printedAt[k-1], fmt.Sprintf("page %d\n", k-1)) {
			t.Fatalf("page %d was asked before page %d was printed (stdout then %q)", k, k-1, ed.printedAt[k-1])
		}
	}

	ed = &slowPagesEd{pages: 8, block: 3, out: &syncBuf{}}
	out, _, err = runAll(t, ed)
	if err == nil || !strings.Contains(err.Error(), "page 3 of the review text was not answered") || out != "page 1\npage 2\n" {
		t.Fatalf("a page that never comes: err %v, printed %q", err, out)
	}

	ed = &slowPagesEd{pages: wire.MaxAllPages + 37, out: &syncBuf{}}
	t0 := time.Now()
	out, _, err = runAll(t, ed)
	if err == nil || out != "" || !strings.Contains(err.Error(), fmt.Sprintf("is %d pages", wire.MaxAllPages+37)) || !strings.Contains(err.Error(), "--page N --version") || len(ed.printedAt) != 1 {
		t.Fatalf("a text of %d pages: err %v, printed %q, %d pages asked, %v", wire.MaxAllPages+37, err, out, len(ed.printedAt), time.Since(t0))
	}
}
