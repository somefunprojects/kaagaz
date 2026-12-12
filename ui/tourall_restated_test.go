package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Restated by the manager (Claude Opus 5.5) from TestZZTourAllParseProblemsBoundedAndValidated
// (zz_tourall_parseproblems_test.go, removed): its first two subtests attacked
// ShowRequest.ParseProblems, a field round 2 dropped, so they have nothing left to
// attack. The third is kept unchanged: a newline in a stop path cannot forge a
// separate problem line.
func TestTourAllRestatedNewlineInPathDoesNotForgeLine(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)

	t.Run("newline_in_ref_path_does_not_forge_problem_line", func(t *testing.T) {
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
				t.Fatalf("raw newline in Ref.Path forged a separate problem line:\n%s", err)
			}
		}
	})
}
