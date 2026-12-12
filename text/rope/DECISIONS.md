# rope: decisions

Where this package departs from, or fills a gap in, `notes/design/01-buffer-and-anchors.md` §4.4-4.5
and §5-6.

1. **Chunks hold 256..512 bytes, not the design's 128..256.** The memory target (1.15 bytes of heap
   per byte of text) cannot be met with 256-byte chunks: each chunk costs a 16-byte string header and
   a 16-byte packed summary in its leaf, plus its share of the leaf and of the parent's per-child
   summary, about 41 bytes in all, which is 16% of 253 bytes before allocator rounding. At 509 bytes
   it is 8%. The price is longer scans inside a chunk (conversions, `newChunk` on every edit), which
   the measurements below show is small next to the tree walk. R2 and R5 scale with the constants:
   every chunk but the last is 256..512 bytes, and the chunk count stays at most len/256 + 1.
   As before, the exemption for the last chunk is necessary: some texts just over `maxChunk` long have
   no legal cut point leaving both halves at `minChunk` or more. Cutting picks
   `k = ceil(len/(maxChunk-3))` even cuts and moves each forward to the next boundary, at most 3 bytes
   away (the proof is in `appendChunks`). Edits widen the rewritten region rightwards until it
   re-chunks legally; the left end never needs it.

2. **Chunks own their bytes.** `appendChunks` copies every chunk it cuts from a larger string or
   buffer, so no chunk pins a FromReader block, a pasted string or an edit buffer. Before this, a
   text with 15/16 of it deleted in scattered pieces still held 16.7 bytes of heap per live byte
   (`TestRetainedMemory`; now about 1.2). `FromString` therefore no longer retains its argument.

3. **TextSummary fields.** Bytes, runes, UTF-16 units and newlines; the open last line (its length in
   bytes and UTF-16 units, which is the column at the end of the run); and the widest line with its
   row and the width of the first line (needed to join lines across a seam). Dropped from the design:
   `LastLineRunes` (no conversion needs a rune column), `NonASCII` (it is `Runes != Bytes`, used per
   chunk), `HasCR` (every CR check reads one byte of an already-located chunk; step 4's line-ending
   detection needs a full classification anyway). Widths are in bytes and exclude the line
   terminator; display width belongs to layout.

4. **Seeks use measures, not whole summaries.** Each query seeks with a small monoid holding just the
   quantities it compares and reads back (`measure.go`): bytes; newlines and bytes; newlines, column
   and bytes; bytes and UTF-16 units or runes. With the sumtree's contiguous per-child summaries this
   made line and offset queries 3-4× faster (table below).

5. **Error policy.** Byte offsets come from the engine: out of range panics, like slice indexing.
   Points, UTF-16 offsets and rune indexes come from outside (users, LSP) and are clipped. `Replace`
   and `Slice` panic on offsets inside a UTF-8 sequence and on invalid UTF-8. The `OffsetTo*`
   conversions treat an offset inside a rune as the rune's start. `FromString` panics on invalid
   UTF-8; `FromReader` returns `ErrInvalidUTF8`. **Open for step 4:** the design opens invalid files
   read-only, but this rope cannot hold them; the buffer needs another representation for that case.

6. **Flat UTF-16 and rune conversions are exact, not CRLF-clipped.** `UTF16ToOffset` may return an
   offset between `\r` and `\n` so that it inverts `OffsetToUTF16` at every rune boundary. The Point
   conversions and `ClipOffset` never return such an offset.

7. **API.** `Bias` lives here (`Left` is the zero value). `Cursor(off) *ByteCursor` instead of
   `Bytes(start)`: in Go a method named `Bytes` returns `[]byte`. `Line(line)` excludes the
   terminator, like `LineLen`. `Editor` (new) is the rope-level face of `sumtree.Mutable`; its zero
   value is an editor of the empty text. `change.Set.Apply` uses it.

8. **Graphemes are a seam, not code.** `ByteCursor.NextRune/PrevRune` cross chunk boundaries; a
   future `text/grapheme` package runs a UAX #29 segmenter over them (§4.5).

9. **Generic vs specialised (§4.3 gate): stay generic.** A mechanical non-generic copy (sumtree
   pasted into this package with `T=chunk`, `S=TextSummary`; script kept out of the repo) ran the same
   benchmarks back to back on the same machine (Apple M4 Pro, Go 1.26.5):

   | Benchmark | generic | specialised | ratio |
   |---|---|---|---|
   | InsertRandom 100 MB | 2794 ns | 2770 ns | 1.01 |
   | LineStart 100 MB | 236 ns | 228 ns | 1.03 |
   | OffsetToPoint 100 MB | 223 ns | 217 ns | 1.02 |
   | PointUTF16ToOffset 100 MB | 309 ns | 293 ns | 1.06 |
   | OffsetToUTF16 1 MB | 224 ns | 214 ns | 1.05 |

   At most 1.06× against a threshold of 1.5× (before the layout change it was 1.15×).

## Provenance

Consulted while designing (via `notes/design/01-buffer-and-anchors.md` and its sources): xi-editor's
rope and "rope science" notes (Apache-2.0) for the idea of a B-tree of string chunks with a monoid
summary and per-dimension seeks; Zed's rope (GPL-3.0) is described in the design doc but no Zed code
was read for or copied into this package. The same author's rope from an earlier prototype
contributed test cases, ported in `rope_test.go`. Everything else is written here from
the requirements: the summary's fields are the quantities LSP (UTF-16 columns), tree-sitter (byte
offsets, rows) and the view (line count, widest line) need, and the widest-line bookkeeping in
`TextSummary.Add` is the standard segment monoid in which separators split a run into a head, closed
middle lines and a tail. Field names, layout and code are this package's own.

## -short (2026-11-20, stream B, R30)

No test of the package leaves under -short. `TestRetainedMemory` (30 ms)
runs always; `TestEOF` drops the 60000-byte texts and
`TestNoFragmentationMultibyte` does 100,000 inserts instead of a million.
