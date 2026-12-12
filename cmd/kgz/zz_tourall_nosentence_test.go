//go:build darwin || cgo

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// A stop with no sentence just above it is dropped by ParseTourParts instead of
// remaining in Tour, so its 60-line limit, stop-count contribution, and per-stop
// failures (missing/outside/out-of-range/overlap) are never checked or reported.
func TestZZTourAllNoSentenceStopReportsLimitsAndPerStop(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-nosent"}

	write := func(name, content string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("no_sentence_missing_oversized_stop_with_good_stop", func(t *testing.T) {
		file := write("t1.txt", "# T\n\nmissing.go:1-500\n\ngood\n"+uiSample()+":1-2\n")
		code, out, errs := x.dt(t, env, x.root, "tour", file)
		if code == exitOK || out != "" {
			t.Fatalf("expected refusal, got exit=%d out=%q errs=%q", code, out, errs)
		}
		for _, want := range []string{
			"has no sentence",
			"names 500 lines (limit 60)",
			"missing.go:1-500: no such file",
		} {
			if !strings.Contains(errs, want) {
				t.Fatalf("missing %q in refusal:\n%s", want, errs)
			}
		}
	})

	t.Run("13th_stop_no_sentence_reports_stop_limit_and_missing", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("# T\n\n")
		for i := 1; i <= wire.TourMaxStops; i++ {
			fmt.Fprintf(&b, "why\n%s:%d-%d\n\n", uiSample(), i, i)
		}
		b.WriteString("missing.go:1-1\n")
		file := write("t2.txt", b.String())
		code, out, errs := x.dt(t, env, x.root, "tour", file)
		if code == exitOK || out != "" {
			t.Fatalf("expected refusal, got exit=%d out=%q errs=%q", code, out, errs)
		}
		for _, want := range []string{
			"has no sentence",
			"13 stops (limit 12)",
			"missing.go:1: no such file",
		} {
			if !strings.Contains(errs, want) {
				t.Fatalf("missing %q in refusal:\n%s", want, errs)
			}
		}
	})

	t.Run("only_stop_without_sentence_does_not_claim_no_stops", func(t *testing.T) {
		file := write("t3.txt", "# T\n\nmissing.go:1-2\n")
		code, out, errs := x.dt(t, env, x.root, "tour", file)
		if code == exitOK || out != "" {
			t.Fatalf("expected refusal, got exit=%d out=%q errs=%q", code, out, errs)
		}
		if strings.Contains(errs, "no stops:") {
			t.Fatalf("false 'no stops' on tour that has a stop without a sentence:\n%s", errs)
		}
		if !strings.Contains(errs, "missing.go:1-2: no such file") {
			t.Fatalf("missing per-stop error in refusal:\n%s", errs)
		}
	})
}
