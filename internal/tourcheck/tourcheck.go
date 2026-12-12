// Package tourcheck validates resolved tour and multibuffer stops on both
// the editor (ui) and CLI client (cmd/kgz) sides so both enforce identical
// cut limits, past-EOF line checks, and overlap/repeat wording.
package tourcheck

import (
	"fmt"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/wire"
)

// CutStops caps stops at wire.MaxRefs, returning the stops to check and
// wire.MaxRefs if any were cut (0 otherwise).
func CutStops(stops []wire.Ref) ([]wire.Ref, int) {
	if len(stops) > wire.MaxRefs {
		return stops[:wire.MaxRefs], wire.MaxRefs
	}
	return stops, 0
}

// FormatRefusal formats ps using wire.TourProblems.Error, appending the cut
// footer when stops past cutAt were not checked.
func FormatRefusal(ps wire.TourProblems, cutAt int) string {
	msg := ps.Error()
	if cutAt > 0 {
		msg += fmt.Sprintf("\n  (stops after %d not checked)", cutAt)
	}
	return msg
}

// CheckedRef is one resolved reference that passed existence, range, and
// non-overlap checks.
type CheckedRef struct {
	Spec  string
	Path  string
	First int
	Last  int
}

// CheckResolvedRefs checks every resolved reference for non-found states and
// overlapping or repeated ranges, returning the valid spans, one unindented
// problem line per failed reference, and the wire error code of the first
// failure ("" if none).
func CheckResolvedRefs(resolved []wire.Resolved, short func(wire.Ref) string) (ok []CheckedRef, problems wire.TourProblems, firstCode wire.Code) {
	if short == nil {
		short = func(r wire.Ref) string { return r.String() }
	}
	fail := func(cd wire.Code, what, ref, detail string) {
		if firstCode == "" {
			firstCode = cd
		}
		problems = append(problems, fmt.Sprintf("%-12s %s: %s", what, display.SafeLine(ref), detail))
	}
	ok = make([]CheckedRef, 0, len(resolved))
	type span struct {
		at          int
		first, last int
	}
	byFile := map[string][]span{}
	for i, r := range resolved {
		if r.State != wire.Found {
			cd := wire.CodeNotFound
			switch r.State {
			case wire.Outside:
				cd = wire.CodeOutside
			case wire.Unsupported:
				cd = wire.CodeUnsupported
			case wire.Refused:
				cd = wire.CodeBadRequest
			}
			fail(cd, string(r.State), short(r.Ref), display.SafeLine(r.Detail))
			continue
		}
		first, last := 1, r.Total
		if r.Lines != nil {
			first, last = r.Lines.From, r.Lines.To
		}
		name := wire.Ref{Path: r.Path, Lines: &wire.LineRange{From: first, To: last}}.String()
		clash := ""
		for _, s := range byFile[r.Path] {
			if first <= s.last && s.first <= last {
				what := "overlaps"
				if first == s.first && last == s.last {
					what = "repeats"
				}
				clash = fmt.Sprintf("%s reference %d (%s)", what, s.at+1, display.SafeLine(wire.Ref{Path: r.Path, Lines: &wire.LineRange{From: s.first, To: s.last}}.String()))
				break
			}
		}
		if clash != "" {
			fail(wire.CodeBadRequest, "overlap", name, clash+": give each line once")
			continue
		}
		byFile[r.Path] = append(byFile[r.Path], span{at: i, first: first, last: last})
		ok = append(ok, CheckedRef{Spec: name, Path: r.Path, First: first, Last: last})
	}
	return ok, problems, firstCode
}

// CheckStops checks resolved tour stops against stops: any found stop whose
// resolved range was cut short of x.Lines.To fails as wire.OutOfRange ("the
// file has N line(s)"), then CheckResolvedRefs checks failures and
// overlaps/repeats.
func CheckStops(stops []wire.Ref, resolved []wire.Resolved, short func(wire.Ref) string) (ok []CheckedRef, problems wire.TourProblems, firstCode wire.Code) {
	n := min(len(stops), len(resolved))
	norm := make([]wire.Resolved, n)
	for i := range n {
		x := stops[i]
		r := resolved[i]
		if r.State == wire.Found && x.Lines != nil {
			if r.Lines == nil || r.Lines.To != x.Lines.To {
				r.State = wire.OutOfRange
				r.Detail = fmt.Sprintf("the file has %d line(s)", r.Total)
			} else {
				if r.Path == "" {
					r.Path = x.Path
				}
				r.Lines = x.Lines
			}
		}
		norm[i] = r
	}
	return CheckResolvedRefs(norm, short)
}
