// Command gitlistbench times git's review list (review/gitlist) on working
// trees: how long from opening the repository to having the rows, which
// is what the review can show before any diff of its own (R103 stage 1).
// It prints only its own measurements, one line per run and a summary per
// tree; it compares with nothing earlier. scripts/gitlist-bench runs it on
// the four fixtures.
//
//	gitlistbench [-runs N] [-base REV] DIR ...
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
)

func main() {
	runs := flag.Int("runs", 3, "runs per tree (each opens a fresh Lister)")
	base := flag.String("base", "", "base revision (\"\" is HEAD)")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: gitlistbench [-runs N] [-base REV] DIR ...")
		os.Exit(2)
	}
	fail := false
	for _, dir := range flag.Args() {
		if err := bench(dir, *base, *runs); err != nil {
			fmt.Printf("%s: %v\n", dir, err)
			fail = true
		}
	}
	if fail {
		os.Exit(1)
	}
}

func bench(dir, base string, runs int) error {
	var times []time.Duration
	for i := 1; i <= runs; i++ {
		ctx := context.Background()
		t0 := time.Now()
		l, err := gitlist.New(ctx, dir, gitlist.Options{})
		if err != nil {
			return err
		}
		opened := time.Since(t0)
		res, err := l.List(ctx, base)
		rows := time.Since(t0)
		if err != nil {
			l.Close()
			return err
		}
		var pend time.Duration
		if res.CountsPending > 0 {
			t1 := time.Now()
			_, _ = l.CountPending(ctx, res)
			pend = time.Since(t1)
		}
		l.Close()
		times = append(times, rows)
		nested, dirs := 0, 0
		for _, r := range res.Rows {
			if r.Nested {
				nested++
			} else if r.IsDir() {
				dirs++
			}
		}
		var calls []string
		for _, c := range res.Calls {
			calls = append(calls, fmt.Sprintf("%s=%d", strings.ReplaceAll(c.Name, " ", "_"), c.Took.Milliseconds()))
		}
		fmt.Printf("%s run %d: rows_ms=%d open_ms=%d rows=%d more=%d folders=%d nested=%d uncounted=%d counts_pending=%d pending_ms=%d calls_ms: %s\n",
			dir, i, rows.Milliseconds(), opened.Milliseconds(), len(res.Rows), res.More, dirs, nested,
			res.Uncounted, res.CountsPending, pend.Milliseconds(), strings.Join(calls, " "))
	}
	slices.Sort(times)
	fmt.Printf("%s summary: runs=%d rows_ms median=%d worst=%d\n", dir, len(times),
		times[len(times)/2].Milliseconds(), times[len(times)-1].Milliseconds())
	return nil
}
