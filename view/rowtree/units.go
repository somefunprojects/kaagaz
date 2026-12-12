package rowtree

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
)

// Units is a height or a y in 1/64 of a logical pixel. Everything inside
// the tree is in Units: integer sums are the same in whatever order they
// are added, so an answer cannot depend on how the tree happens to be
// shaped, and the y that LineTop reports for a line is exactly the y at
// which At finds it.
//
// No tree holds more than MaxTotalHeight, which is 2^53 Units. Every y and
// height of a tree is therefore also exact as a float64 of pixels, and the
// methods that speak float64 pixels lose nothing against Exact, which
// speaks Units.
type Units int64

// units is the name the package's own code uses.
type units = Units

// UnitsPerPixel is the number of Units in one logical pixel.
const UnitsPerPixel = 64

// Px converts to logical pixels, exactly for anything a tree reports.
func (u Units) Px() float64 { return float64(u) / UnitsPerPixel }

const (
	perPixel = UnitsPerPixel
	// maxUnits is where the sums of a tree that is still being made stop.
	// It is far above maxTotal, and no sum of non-negative heights is
	// smaller than a part of it, so a tree in which any sum stopped here
	// has a total above maxTotal and is refused (Tree.settle): this
	// value is never seen outside an edit.
	maxUnits = units(math.MaxInt64)
	maxTotal = units(MaxTotalHeight * perPixel)
)

// The limits. An edit that would exceed MaxLines, MaxTotalHeight or
// MaxFoldDepth is refused: it returns the tree it was given, with Err set.
// A height above MaxHeight is taken as MaxHeight; a row count above
// MaxInt32 is an argument out of range and panics.
const (
	// MaxLines is the largest number of lines a tree can hold. With at
	// most MaxInt32 wrap rows per line, it keeps every row count within an
	// int64. A New or Splice that would hold more is refused with
	// ErrTooManyLines: a text can have that many lines, so it is a state to
	// answer, not a bug in the caller.
	MaxLines = math.MaxInt32

	// MaxHeight is the largest height, in pixels, that one row or one
	// block can be given. Larger finite heights are taken as MaxHeight;
	// Line and Block report what was stored.
	MaxHeight = 1 << 30

	// MaxTotalHeight is the largest TotalHeight, in pixels: 2^53 units,
	// about 1.4e14 px, or eight million million rows of 17 px.
	MaxTotalHeight = 1 << 47

	// MaxFoldDepth is the largest number of folds that can cover one
	// line.
	MaxFoldDepth = math.MaxUint16
)

// Why an edit was refused. Err wraps one of these in an *EditError.
var (
	// ErrTooTall: the window would be taller than MaxTotalHeight.
	ErrTooTall = errors.New("window taller than MaxTotalHeight")
	// ErrTooManyLines: the tree would hold more than MaxLines lines.
	ErrTooManyLines = errors.New("more than MaxLines lines")
	// ErrFoldDepth: a line would be under more than MaxFoldDepth folds.
	ErrFoldDepth = errors.New("more than MaxFoldDepth folds over a line")
	// ErrHeaderRows: hidden lines would follow a visible line that has no
	// rows, so the fold would have no header row to show its placeholder
	// on and nothing to open it by.
	ErrHeaderRows = errors.New("hidden lines under a line without rows")
)

// EditError says which edit was refused and why.
type EditError struct {
	Op  string // the method, e.g. "SetWraps"
	Err error  // ErrTooTall, ErrTooManyLines, ErrFoldDepth or ErrHeaderRows
	// OutOfStep is set when it was New or Splice that was refused. The
	// tree then does not have the lines of the caller's text, line numbers
	// given to it mean nothing, and it refuses every further edit.
	OutOfStep bool
	// Earlier is the refusal the tree already carried when a New or Splice
	// was refused on it, or nil. Only an out-of-step refusal takes the
	// place of an earlier one, and it keeps it here, so the chain has at
	// most two links and no refusal is ever dropped.
	Earlier *EditError
}

func (e *EditError) Error() string {
	s := "rowtree: " + e.Op + ": " + e.Err.Error()
	if e.Earlier != nil {
		s += " (after " + e.Earlier.Op + ": " + e.Earlier.Err.Error() + ")"
	}
	return s
}

// Unwrap gives the reason, and the earlier refusal if there is one, so
// that errors.Is finds either.
func (e *EditError) Unwrap() []error {
	if e.Earlier == nil {
		return []error{e.Err}
	}
	return []error{e.Err, e.Earlier}
}

func (a units) plus(b units) units {
	if a > maxUnits-b {
		return maxUnits
	}
	return a + b
}

// times returns a taken n times, n >= 0.
func (a units) times(n int) units {
	hi, lo := bits.Mul64(uint64(a), uint64(n))
	if hi != 0 || lo > uint64(maxUnits) {
		return maxUnits
	}
	return units(lo)
}

func (a units) pixels() float64 { return float64(a) / perPixel }

// toUnits converts a height given by a caller. It panics if the height is
// negative, infinite or not a number: those are bugs in the caller, and no
// layout can be made of them. A finite height is rounded to the nearest
// unit, except that a positive height never rounds to zero, and is capped
// at MaxHeight.
func toUnits(height float64) units {
	if !(height >= 0) || math.IsInf(height, 0) {
		panic(fmt.Sprintf("rowtree: invalid height %v", height))
	}
	if height >= MaxHeight {
		return MaxHeight * perPixel
	}
	u := units(math.Round(height * perPixel))
	if u == 0 && height > 0 {
		u = 1
	}
	return u
}

// yUnits converts a y given by a caller, rounding down so that a y inside
// a row stays inside it. Any float64 is accepted: NaN counts as 0 and ys
// beyond the representable range as the nearest end of it.
func yUnits(y float64) units {
	y = math.Floor(y * perPixel)
	switch {
	case math.IsNaN(y):
		return 0
	case y >= math.MaxInt64: // float64(MaxInt64) is 2^63, which does not fit
		return maxUnits
	case y <= math.MinInt64:
		return math.MinInt64
	}
	return units(y)
}

func checkSide(side Side) {
	if side != Above && side != Below {
		panic(fmt.Sprintf("rowtree: invalid side %d", side))
	}
}
