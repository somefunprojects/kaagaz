package workspace_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// Reviewer: walk time on a real tree (KZ_REV_BENCH_ROOT); skipped otherwise.
// Prints the wall time of one Open+Refresh and a second Refresh.
func TestZZRevWalkTime(t *testing.T) {
	root := os.Getenv("KZ_REV_BENCH_ROOT")
	if root == "" {
		t.Skip("KZ_REV_BENCH_ROOT unset")
	}
	start := time.Now()
	w, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first := time.Since(start)
	start = time.Now()
	if _, err := w.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("WALK first=%v second=%v files=%d short=%q\n", first.Round(time.Millisecond), time.Since(start).Round(time.Millisecond), len(s.Files), s.Skipped.Short())
}
