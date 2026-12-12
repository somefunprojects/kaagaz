package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestTourRefusalAllReasons(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)

	stop := func(text, path string, from, to int) wire.TourPart {
		return wire.TourPart{
			Text: text,
			Stop: &wire.Ref{Path: filepath.Join(x.root, path), Lines: &wire.LineRange{From: from, To: to}},
		}
	}

	t.Run("500_line_stop_and_missing_file", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour: []wire.TourPart{
				stop("too long", "pkg/c.go", 1, 500),
				stop("missing", "pkg/missing.go", 1, 2),
			},
		}
		_, err := x.show(t, req)
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		msg := err.Error()
		for _, want := range []string{
			"names 500 lines (limit 60)",
			"out-of-range",
			"pkg/c.go:1-500: the file has",
			"missing",
			"pkg/missing.go:1-2: no such file",
		} {
			if !strings.Contains(msg, want) {
				t.Fatalf("missing %q in:\n%s", want, msg)
			}
		}
		if x.l.W.Multibuffer() != nil {
			t.Fatal("refused tour opened a multibuffer")
		}
	})

	t.Run("13_stops_and_one_missing", func(t *testing.T) {
		var parts []wire.TourPart
		for i := 1; i <= wire.TourMaxStops; i++ {
			f := "pkg/c.go"
			line := i
			if i > 8 {
				f = "pkg/d.go"
				line = i - 8
			}
			parts = append(parts, stop("ok", f, line, line))
		}
		parts = append(parts, stop("missing at 13", "pkg/nope.go", 1, 1))
		_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: parts})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		msg := err.Error()
		for _, want := range []string{
			"13 stops (limit 12)",
			"missing",
			"pkg/nope.go:1: no such file",
		} {
			if !strings.Contains(msg, want) {
				t.Fatalf("missing %q in:\n%s", want, msg)
			}
		}
	})

	t.Run("stop_both_too_long_and_missing", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour: []wire.TourPart{
				stop("both", "pkg/missing.go", 1, 500),
			},
		}
		_, err := x.show(t, req)
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		msg := err.Error()
		limitIdx := strings.Index(msg, "names 500 lines (limit 60)")
		missIdx := strings.Index(msg, "missing      pkg/missing.go:1-500: no such file")
		if limitIdx < 0 || missIdx < 0 || limitIdx >= missIdx {
			t.Fatalf("expected limit reason before missing reason, got:\n%s", msg)
		}
		if strings.Count(msg, "names 500 lines (limit 60)") != 1 || strings.Count(msg, "no such file") != 1 {
			t.Fatalf("expected each reason once, got:\n%s", msg)
		}
	})

	t.Run("untrusted_bad_shape_not_duplicated_and_nil_lines_checks_missing", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour: []wire.TourPart{
				stop("backwards", "pkg/c.go", 5, 3),
				{Text: "no lines missing", Stop: &wire.Ref{Path: filepath.Join(x.root, "pkg/missing.go")}},
				stop("good", "pkg/c.go", 1, 2),
			},
		}
		_, err := x.show(t, req)
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		msg := err.Error()
		if strings.Count(msg, "must not run backwards") != 1 {
			t.Fatalf("expected backwards range once, got:\n%s", msg)
		}
		if !strings.Contains(msg, "a stop names a file and its lines") || !strings.Contains(msg, "pkg/missing.go: no such file") {
			t.Fatalf("expected both missing-lines and missing-file reasons:\n%s", msg)
		}
		if strings.Contains(msg, "overlap") {
			t.Fatalf("unexpected false overlap:\n%s", msg)
		}
	})

	t.Run("mixed_cap_counts_all_reasons", func(t *testing.T) {
		// 5 limit problems (4 oversized stops + 22 stops > 12) + 18 missing stops = 23 problems.
		var parts []wire.TourPart
		for i := range 22 {
			to := 1
			if i < 4 {
				to = 100 // > 60 lines limit
			}
			if i < 18 {
				parts = append(parts, stop("miss", fmt.Sprintf("pkg/missing_%02d.go", i), 1, to))
			} else {
				parts = append(parts, stop("ok", "pkg/c.go", i-17, i-17))
			}
		}
		_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: parts})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "(23 problem(s)):") || !strings.Contains(msg, "\n  (and 3 more)") {
			t.Fatalf("expected 23 problems capped at 20 with (and 3 more), got:\n%s", msg)
		}
	})

	t.Run("fallback_over_500_stops", func(t *testing.T) {
		var parts []wire.TourPart
		for i := range wire.MaxRefs + 2 {
			if i == 9 || i == wire.MaxRefs+1 {
				parts = append(parts, stop("miss", fmt.Sprintf("pkg/m_%d.go", i), 1, 1))
			} else {
				parts = append(parts, stop("ok", "pkg/c.go", 1, 1))
			}
		}
		_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: parts})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		msg := err.Error()
		for _, want := range []string{
			"502 stops (limit 12)",
			"pkg/m_9.go:1: no such file",
			"(stops after 500 not checked)",
		} {
			if !strings.Contains(msg, want) {
				t.Fatalf("missing %q in:\n%s", want, msg)
			}
		}
		if strings.Contains(msg, "m_501.go") {
			t.Fatalf("stop past %d should not be resolved:\n%s", wire.MaxRefs, msg)
		}
	})

	t.Run("newline_in_ref_path_does_not_split_reason", func(t *testing.T) {
		req := wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: "T",
			Tour: []wire.TourPart{{
				Text: "bad",
				Stop: &wire.Ref{Path: "pkg/c.go\n  forged problem line", Lines: &wire.LineRange{From: 1, To: 500}},
			}},
		}
		_, err := x.show(t, req)
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("expected ErrBadRequest, got %v", err)
		}
		for _, line := range strings.Split(err.Error(), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "forged problem line") {
				t.Fatalf("newline in Ref.Path split a reason:\n%s", err)
			}
		}
	})

	t.Run("good_tour_still_shows", func(t *testing.T) {
		v, err := x.show(t, tourOf(t, x, tourText))
		if err != nil {
			t.Fatalf("good tour refused: %v", err)
		}
		if v.Kind != wire.ShowTour || len(v.Refs) != 3 {
			t.Fatalf("unexpected good tour view: %+v", v)
		}
		x.waitMB(t, "c line 2", "d line 4")
	})
}
