package rope

// TextSummary describes a run of text. It is the monoid cached in the
// rope's tree: the summary of a concatenation is the Add of the parts'
// summaries, so any prefix of the text can be described in O(log n).
//
// The fields answer the questions an editor asks of a prefix: how long it
// is in each unit that clients count in (UTF-8 bytes for storage and
// tree-sitter, UTF-16 units for LSP, runes), how many lines it spans, and
// how far its last line reaches (the column at its end). Lines are
// separated by '\n' only; a lone '\r' is ordinary content.
type TextSummary struct {
	Bytes    int // UTF-8 bytes
	Runes    int // Unicode code points
	UTF16    int // UTF-16 code units (runes above U+FFFF count twice)
	Newlines int // number of '\n'; the text spans Newlines+1 lines

	// The open line at the end: everything after the last '\n' (or the
	// whole run, if it has none), which the next run continues.
	TailBytes int
	TailUTF16 int

	// The widest line, for the horizontal scroll extent. Widths are in bytes
	// and exclude the line's "\n" or "\r\n" terminator; the row is the line
	// index within the run, ties going to the first. HeadBytes is the width
	// of the first line, which a preceding run may extend.
	HeadBytes  int
	WidestLine int
	WidestRow  int
}

// Add returns the summary of the text a describes followed by the text b
// describes.
//
// The line fields form a segment monoid: newlines cut the run into lines,
// and only the line that straddles the seam (a's tail joined to b's head)
// is new; every other line of the result is a line of a or of b. A width
// that excludes "\r\n" is only right if the seam does not fall between the
// '\r' and the '\n'; the rope never cuts a chunk there.
func (a TextSummary) Add(b TextSummary) TextSummary {
	s := TextSummary{
		Bytes:    a.Bytes + b.Bytes,
		Runes:    a.Runes + b.Runes,
		UTF16:    a.UTF16 + b.UTF16,
		Newlines: a.Newlines + b.Newlines,
	}
	seam := a.TailBytes + b.HeadBytes // width of the line across the seam

	s.HeadBytes = a.HeadBytes
	if a.Newlines == 0 { // a lies entirely inside the seam line
		s.HeadBytes = seam
	}
	s.TailBytes, s.TailUTF16 = b.TailBytes, b.TailUTF16
	if b.Newlines == 0 { // b lies entirely inside the seam line
		s.TailBytes, s.TailUTF16 = a.TailBytes+b.TailBytes, a.TailUTF16+b.TailUTF16
	}

	// Candidates in row order: a's lines (whose last is a prefix of the seam
	// line), the seam line, then b's lines after its first (whose first is
	// a suffix of the seam line). Strict comparison keeps the first row.
	s.WidestLine, s.WidestRow = a.WidestLine, a.WidestRow
	if seam > s.WidestLine {
		s.WidestLine, s.WidestRow = seam, a.Newlines
	}
	if b.WidestRow > 0 && b.WidestLine > s.WidestLine {
		s.WidestLine, s.WidestRow = b.WidestLine, a.Newlines+b.WidestRow
	}
	return s
}
