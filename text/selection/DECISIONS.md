# selection: decisions

Where this package departs from, or fills a gap in, `notes/design/01-buffer-and-anchors.md` §4.11.

1. **`Map` is only for other actors' edits.** The design's `Map(cs, foreign bool)` would need a rule
   for one's own edits too, but a view always knows where its own edit leaves the cursor (after the
   typed text, at the start of a deletion, around a paste) and sets it; a generic own-edit mapping
   would be wrong as often as right. So `Map` implements only the foreign-edit bias rule: a caret
   maps with `Left` bias (an agent's insertion at the caret appears after it); a non-empty range
   maps its start `Right` and its end `Left` (it never grows from someone else's insertion), and
   collapses before the new text when its text is replaced (`change.MapRange`).

2. **Always normalised.** `New` normalises and `Map` re-normalises; there is no exported
   `Normalize` and no way to hold an unnormalised `Set`. The merge rule is CodeMirror's (below);
   the zero `Set` is one caret at 0.

3. **No `Goal`, no range `ID`.** Both belong to the layout layer, which does not exist yet; the
   engine would only carry them. They can be added as fields without changing anything here.

4. **Positions are not checked against a text.** `New` rejects negative offsets; offsets past the
   end are the caller's to avoid, and `Map` panics on them as `change.Set.MapPos` does.

## Provenance

`normalize` ports the merge rule of CodeMirror's `EditorSelection.normalized`
(`@codemirror/state`, `selection.ts`, MIT, read from `refs/codemirror_state`): a non-empty range
merges with the previous one if it starts before the previous one ends, an empty range also if it
sits at its end; the merged range takes the later range's direction. The attribution is in the
code. The foreign-edit bias rule is the design doc's own.

5. **`Main`, not `Primary`.** The range commands act on is the *main* range (`Main`, `MainIndex`), CodeMirror's term. A first version called it `Primary`; it was renamed to follow CodeMirror, whose model the package is built on.

6. **`First`, beside `Main` (be-esc, 2026-11-23).** The first range is the cursor the person started
   from before adding others (VS Code's and Sublime's primary); esc keeps it. It is a second index,
   tracked through sorting, merging and `Map` exactly as the main one is (it is the range it merged
   into). `New` makes it the main range; `NewFirst` sets it. The main range stays the newest (it
   scrolls into view, cmd-D searches from it); only esc reads `First`.
