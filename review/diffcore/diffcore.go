// Package diffcore computes byte-exact, verified line diffs for code review.
//
// The contract is "coarse is allowed; wrong is not". Every Result that Diff
// returns has been checked, byte for byte, against invariants I1-I4 of the
// design (notes/design/02-diff-review.md, section A9):
//
//	I1  Apply(base, hunks) == target
//	I2  Apply(target, Invert(hunks)) == base
//	I3  hunks are sorted and non-overlapping on both sides, and the
//	    unchanged gaps between them are byte-equal with equal line counts
//	I4  inner edits lie inside their hunk, and applying them to the hunk's
//	    old bytes yields its new bytes
//
// These hold under every budget (I11): when the time or work budget runs
// out, the regions not yet refined are reported as whole replacements and
// the Result is marked Coarse.
//
// The pipeline for one file is:
//
//  1. Align lines on interned keys that ignore indentation, trailing
//     whitespace and the terminator (bytetext.AlignKey), using histogram
//     diff with a Myers fallback for regions made only of frequent lines.
//  2. Restore exactness: an aligned pair whose raw bytes differ becomes a
//     change. This is what makes whitespace-insensitive alignment safe.
//  3. Slide insertions and deletions to readable positions (an indentation
//     heuristic), and absorb tiny trivial gaps between hunks.
//  4. Compute word-level inner edits for each modified hunk.
//  5. Verify. A failure is a bug; Diff then falls back to a plainer diff,
//     verifies that, and records the failure in Result.Fallback.
package diffcore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// Hunk replaces a run of whole lines of the base with a run of whole lines
// of the target. A hunk is self-contained: it carries its old and new bytes,
// so it can be applied, inverted and checked without either file.
type Hunk struct {
	Base, Target bytetext.LineRange
	// BaseOff and TargetOff are the byte offsets of the first line of Base
	// and Target.
	BaseOff, TargetOff int
	// Old and New are the bytes of the Base and Target lines, terminators
	// included. Diff returns slices of the input texts.
	Old, New []byte
	// Inner holds word-level edits that turn Old into New. They are display
	// hints, but verified ones (I4). Inner is nil for insertions and
	// deletions, and for modifications too large to refine.
	Inner []InnerEdit
}

// Kind classifies a hunk by which of its sides are empty.
type Kind uint8

const (
	Insert Kind = iota + 1 // Base is empty
	Delete                 // Target is empty
	Modify                 // neither side is empty
)

func (k Kind) String() string {
	switch k {
	case Insert:
		return "insert"
	case Delete:
		return "delete"
	case Modify:
		return "modify"
	}
	return "Kind(?)"
}

// Kind reports whether h inserts, deletes or modifies lines.
func (h Hunk) Kind() Kind {
	switch {
	case len(h.Old) == 0:
		return Insert
	case len(h.New) == 0:
		return Delete
	}
	return Modify
}

// TargetBytes returns the byte range of h.New in the target.
func (h Hunk) TargetBytes() bytetext.ByteRange {
	return bytetext.ByteRange{Start: h.TargetOff, End: h.TargetOff + len(h.New)}
}

// InnerEdit replaces the bytes Base of a hunk's Old with the bytes Target of
// its New. Both ranges are relative to the hunk, not to the file.
type InnerEdit struct{ Base, Target bytetext.ByteRange }

// Precision says whether every region of a diff was fully refined.
type Precision uint8

const (
	// Exact means every region was aligned line by line.
	Exact Precision = iota
	// Coarse means the budget ran out: some region may be reported as a
	// whole replacement, and presentation passes (sliders, gap merging,
	// inner edits) may have been cut short. A Coarse result is still
	// exact and verified.
	Coarse
)

func (p Precision) String() string {
	if p == Coarse {
		return "coarse"
	}
	return "exact"
}

// Result is a verified diff.
type Result struct {
	Hunks     []Hunk
	Precision Precision
	// Fallback is non-nil if the refined diff failed verification. That is
	// always a bug in this package; Hunks then hold a plainer diff that did
	// pass verification, and Precision is Coarse.
	Fallback error
}

// Algorithm selects the line alignment algorithm.
type Algorithm uint8

const (
	// Histogram is patience diff generalised to low-occurrence lines, with
	// Myers for regions where every common line is frequent. It gives the
	// most readable diffs of code and is the default.
	Histogram Algorithm = iota
	// Myers finds a minimal edit script, except that where a region's edit
	// distance exceeds about the square root of its size (at least 256), it
	// accepts a near-optimal split, as git does, to stay fast.
	Myers
)

// DefaultInnerMaxBytes is the default for Options.InnerMaxBytes.
const DefaultInnerMaxBytes = 64 << 10

// Options configure Diff. The zero value is a good default for background
// work: histogram alignment, inner edits, and no budget.
type Options struct {
	Algorithm Algorithm
	// Deadline bounds the wall-clock time spent refining. Zero means no
	// deadline. A deadline makes results depend on timing; MaxCost does not.
	Deadline time.Duration
	// MaxCost bounds the work spent refining, in abstract steps (roughly,
	// line or token comparisons). Zero means no bound. Equal inputs and
	// equal MaxCost always give equal results.
	MaxCost int64
	// InnerMaxBytes skips inner edits for hunks whose old and new bytes
	// together exceed it. Zero means DefaultInnerMaxBytes; a negative value
	// disables inner edits.
	InnerMaxBytes int
}

// Diff computes the diff from base to target. It returns an error only if
// ctx is done before Diff finishes, or if the texts together have 2^32 lines
// or more; running out of Options.Deadline or Options.MaxCost gives a Coarse
// result instead.
func Diff(ctx context.Context, base, target *bytetext.Text, o Options) (Result, error) {
	if uint64(base.Lines())+uint64(target.Lines()) > math.MaxUint32 {
		return Result{}, errors.New("diffcore: texts have 2^32 lines or more")
	}
	r := refine(base, target, o, newBudget(ctx, o))
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	corrupt("refined", &r)
	err := Verify(base, target, r)
	if err == nil {
		return r, nil
	}
	// Unreachable unless this package has a bug. Fall back to plainer
	// diffs, each verified in turn: no heuristics, then no alignment.
	fallbacks := []struct {
		name string
		diff func() Result
	}{
		{"plain", func() Result { return plain(base, target, newBudget(ctx, o)) }},
		{"replace", func() Result { return replaceAll(base, target) }},
	}
	for _, f := range fallbacks {
		event("fallback." + f.name)
		fr := f.diff()
		corrupt(f.name, &fr)
		if Verify(base, target, fr) == nil {
			fr.Precision = Coarse
			fr.Fallback = fmt.Errorf("diffcore: refined diff failed verification: %w", err)
			return fr, nil
		}
	}
	return Result{}, errors.Join(errors.New("diffcore: no diff passed verification"), err)
}

// Test hooks. testHookCorrupt damages a result before it is verified, to
// exercise the fallbacks; stage is "refined", "plain" or "replace".
// testHookEvent observes which internal paths run. testHookWork receives the
// steps refine took (budget.work), so tests count work instead of timing it.
var (
	testHookCorrupt func(stage string, r *Result)
	testHookEvent   func(name string)
	testHookWork    func(steps int64)
)

func corrupt(stage string, r *Result) {
	if testHookCorrupt != nil {
		testHookCorrupt(stage, r)
	}
}

func event(name string) {
	if testHookEvent != nil {
		testHookEvent(name)
	}
}

// refine runs the full pipeline: alignment, exactness, sliders, gap merging,
// canonical trimming and inner edits. Exactness and trimming are linear and
// always run; the presentation passes spend from bud and stop when it runs
// out, which leaves a correct but less polished, Coarse result.
func refine(base, target *bytetext.Text, o Options, bud *budget) Result {
	es, coarse := alignLines(base, target, o.Algorithm, bud)
	es = restoreExact(base, target, es, bud)
	es = slide(base, target, es, bud)
	es = mergeTrivialGaps(base, es, bud)
	es = trimEdges(base, target, es, bud)
	r := Result{Hunks: makeHunks(base, target, es)}
	if o.InnerMaxBytes >= 0 {
		limit := o.InnerMaxBytes
		if limit == 0 {
			limit = DefaultInnerMaxBytes
		}
		var id innerDiffer
		for i := range r.Hunks {
			h := &r.Hunks[i]
			if h.Kind() == Modify && len(h.Old)+len(h.New) <= limit {
				h.Inner = id.diff(h.Old, h.New, bud)
			}
		}
	}
	if coarse || bud.done {
		r.Precision = Coarse
	}
	if testHookWork != nil {
		testHookWork(bud.work())
	}
	return r
}

// plain is the first fallback: Myers alignment and exactness, without the
// heuristics or inner edits. It gets a fresh budget with the same limits.
func plain(base, target *bytetext.Text, bud *budget) Result {
	es, coarse := alignLines(base, target, Myers, bud)
	es = trimEdges(base, target, restoreExact(base, target, es, bud), bud)
	r := Result{Hunks: makeHunks(base, target, es)}
	if coarse {
		r.Precision = Coarse
	}
	return r
}

// replaceAll is the last fallback: one hunk replacing everything between the
// common leading and trailing lines.
func replaceAll(base, target *bytetext.Text) Result {
	e := trimEqualLines(base, target, edit{0, base.Lines(), 0, target.Lines()})
	if e.empty() {
		return Result{}
	}
	return Result{Hunks: makeHunks(base, target, []edit{e}), Precision: Coarse}
}

// makeHunks turns line edits into hunks over the texts' bytes.
func makeHunks(base, target *bytetext.Text, es []edit) []Hunk {
	if len(es) == 0 {
		return nil
	}
	hs := make([]Hunk, len(es))
	for i, e := range es {
		br := bytetext.LineRange{Start: e.a0, End: e.a1}
		tr := bytetext.LineRange{Start: e.b0, End: e.b1}
		hs[i] = Hunk{
			Base:      br,
			Target:    tr,
			BaseOff:   base.LineStart(e.a0),
			TargetOff: target.LineStart(e.b0),
			Old:       base.Slice(br),
			New:       target.Slice(tr),
		}
	}
	return hs
}
