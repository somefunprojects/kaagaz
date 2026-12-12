# How an agent writes a tour

A tour shows the person a piece of existing code: your words above live excerpts, in one tab.
1. Write a plain text file outside the worktree and run `kgz tour FILE` (or `-` for stdin).
2. The first line is `# Title`.
3. The next paragraph is the answer, in at most 60 words (any paragraph: 60).
4. A stop is a line holding only `path/file.go:FIRST-LAST` (path relative to the worktree root, whatever directory `kgz` is run from; at most 60 lines).
5. The lines just above a stop, with no blank line between, are its sentence: at most 80 words.
   A sentence says what THIS code does and why it matters, naming the functions, fields and values in the excerpt.
   A sentence that would fit any codebase is the failure: "handles errors gracefully" tells the reader nothing.
6. At most 12 stops. Anything bad refuses the whole tour, and every reason is printed.
7. Plain text, not Markdown: no fences, no mermaid (it shows as raw lines, and a long diagram paragraph refuses the tour). Show structure with a stop at the code, or one short line like `A -> B -> C`.
The tour lives until its tab closes; nothing is saved. When the code under a stop changes after you hand it over, its sentence shows "code changed since this was written". The item keys do not step stops yet.

An example, without the indent (its line ranges are of the day it was written; `wire/zz_tour_words_test.go` checks it parses):

    # How a tour marks a stop whose code changed

    A stop's row says "code changed since this was written" when the lines under it no longer hash to what they were at hand-over. tourMarks checks before each frame that paints the tab; nothing listens to edits, so the mark is never a frame late.

    tourMarks walks p.stops and asks the multibuffer for the Sum of each stop's code entry. A stop with no hash yet takes the first one its excerpt shows; after that a different sum marks the row through SetHead, which changes a row only when its mark flips.
    ui/tour.go:76-85

    tourStop.row adds one CellDim cell holding tourCodeChanged after the stop's own cells, clipping the slice first so the cells kept in p.stops never change. The row stays a HeadItem with Wrap set, so the mark wraps under a long sentence instead of being cut.
    ui/tour.go:59-65
