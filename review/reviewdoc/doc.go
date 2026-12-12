// Package reviewdoc is the review document: a change set from the ledger as
// an ordered list of items, most important first, each markable as
// reviewed, each change of the change set in exactly one item.
//
// It is a model only: no UI toolkit, no drawing. Subpackage docview gives a
// document as one flat text, which `dt review text` prints.
//
// # What a document is
//
// Build projects a *ledger.Ledger into a Doc. One Item per ledger unit (a
// unit is one atom today, or all atoms of one grouped file change). An item
// carries its excerpts (the old and new bytes of each of its atoms, aliased
// from the change set, never rewritten), a lane and the reasons for it, and
// its mark state. Doc.Rows is what a view shows: notices, section headers,
// items, placeholders for collapsed items, the excluded entries and the
// lapsed marks that are on no item. RowLines gives every row as text.
// Nothing is demoted, folded or labelled mechanical (rulings R37, R81), and
// the one grouping is the sections of R114 (code, tests, generated): every
// item is shown in full where it ranks. The only fold is the
// reader's (R69a, in the pane): an item marked reviewed collapses to "N
// lines" and opens by key or click.
//
// # Promises
//
// There are two kinds, and they are never one (ruling R36; the words are
// review/claim's, and the base row states both). "Every change is shown in
// full, in exactly one item" is what the document is built to do; content
// the change set does not hold (over its size bound) is named by its
// SHA-256 and never marked. It covers the worktree's files: repository
// internals (a .git unit, changeset.KindNested) are not reviewed content
// (ruling B-a); such an item is named by its digests and says
// claim.Internals in one line, is never marked, is not counted in
// Progress.Total (Progress.Internals), and never keeps a review from done.
// An untracked nested repository, or a .git git does not take for a
// repository, is the same: shown, never read, claim.NotExamined, counted
// in Progress.NotExamined; while any is shown the review is not done.
// "Ordered important-first" is hints (the suspicions and the order of P6
// and P9): they are cheap, coarse by class, and may miss; a hint that
// misses moves an item and hides nothing.
//
// P1 (the one run-time test, ruling R81). Build checks that every change of
// every file of the change set is in exactly one item that a row holds,
// with the change's own bytes, and that no item holds anything else
// (coverage.go). That is the only run-time test (ruling R81): a file that
// cannot be read is its own item that cannot be marked, not a failure.
// Everything else (how text is escaped, what a mark binds to, how the pane
// draws an item) is held by tests, not checked at run time.
//
// P2 (a failure blocks nothing). If the test fails, the document's first
// row is a *BannerRow whose first line is claim.NotCovered, Complete
// reports false, Progress has Complete false and Progress.Done is false.
// Nothing is refused (ruling R55), and marks read as they were made (a
// tick is a tick, R115).
//
// P3 (marks bind to content). An item is Reviewed only if a stored mark has
// the item's ContentID and the item's Old and New digests, and the item can
// be marked. ContentID is a SHA-256 over the scope (the base tree) and the
// item's content: both paths of its file, and for each excerpt its kind,
// paths, modes, content kind, detail, rule, blob ids and, per part, base
// offset, base line and the old and new bytes. Old and New are SHA-256
// digests of the old and the new bytes alone. Nothing else decides a mark:
// not the item's position, lane, header, or target line numbers. So a mark
// carries across reordering, collapsing and changes to other items, and
// stops applying when any byte or identity fact of its item changes.
// Annotations (status, labels, note, similarity, tags, lane, reasons) are
// shown but not hashed; they are derived and may change without lapsing a
// mark.
//
// P4 (every mark accounted for). Each stored mark of the scope is in
// exactly one state. It applies: one item has its content id and digests
// and can be marked; that item is Reviewed. Or it is lapsed, and then
// either flagging: it is in Item.Lapsed of every item at its place that is
// not Reviewed (same old or new path, same kind, base ranges of line hunks
// overlapping or touching), each of which is in state Lapsed unless it
// cannot be marked; or listed: no such item exists, and it is in the
// *LapsedRow. A lapsed mark never makes anything reviewed and is never on
// a Reviewed item. It leaves the store only by the reader's act:
// Session.Mark of an item at its place, once no other item there is left
// unreviewed, or Session.Dismiss. If the exact content comes back, the
// mark applies again. Progress counts items and marks apart, and both
// add up: Total = Reviewed + Unreviewed + LapsedItems + Unmarkable, and
// the items are Total + Internals + NotExamined;
// stored marks = Reviewed + Lapsed; Lapsed = LapsedOnItems + LapsedListed.
// A placeholder says how many of its items show a lapsed mark.
//
// P3a (rulings R55, R115). A mark is the person's statement, a tick: it
// is never refused for what the screen did or did not show, and the editor
// does not check what was read. A tick folds its item (R69a) and lapses when
// the item's text changes (P3).
//
// P5 (marks only for what was shown). Session.Mark takes the ContentID the
// reader saw, not an index or path. It fails unless the current document
// shows a markable item with exactly that id expanded, in an item row,
// every byte of it: an item collapsed into a placeholder cannot be marked,
// and no item is ever marked by another item's text.
// It cannot know that the row was scrolled into view, and does not ask.
//
// P6 (order, rulings R14, R37, R81, R114). The review is in sections, in
// this order whatever the scores: code, tests, generated (Item.Section:
// generated by name or by Go's generated header on either side, tests by
// path, docs are code). Each section starts with its header row; an empty
// section has none. Within a section, lanes are Decisions and Logic. An
// item is in Decisions if any rule is suspicious of it, otherwise in
// Logic. No rule can lower an item within its section: a path, a file
// name, a kind, binary or unknown content only add a suspicion or points,
// and the rules that read text read the added side on its own, so nothing
// removed can cancel them. Content whose bytes were not all read (over the
// size limit, unreadable, out of budget, unexamined) is a suspicion
// labelled "not read". What makes a file generated (the header, a lock
// file's name) is a label, not a suspicion. Documentation and binary
// content are tags (Item.Tags), for filters, not lanes. Within a lane
// items are ordered by the weight of their strongest suspicion, then by
// what that suspicion is about (the change, the file, the task:
// Reason.About), then what exists before new paths, then file group score,
// path and ledger order (rank). The order is a hint, and is not checked.
// Options.Lens may reorder items within a section, never across sections.
//
// P7 (text is unambiguous). In the text of an item (Item.Lines), bytes are
// shown in the display encoding of escape.go: anything that is not a
// visible character is an escape that names it, the backslash that starts
// escapes is itself escaped, and line terminators other than "\n" are
// spelled out. Two different byte strings never have the same text. A
// letter of a look-alike script inside a word mostly of another is escaped
// too, and is a suspicion. Held by tests that read the text back with their
// own decoder (zz_r81n_bytes_test.go). Not covered: whole words of one
// script that look like words of another, and composed and decomposed
// forms of one letter, are shown as they are.
//
// P8 (the claim is stated, ruling R23). The first row after any banner is
// a *BaseRow naming the base, its source (the change set's Rev.Source, not
// inferred) and the target, and any name resolved through refs. A base
// from the repository holds "only as far as the repository is honest".
//
// P9 (careless agents, rulings R25 and R36). With Options.Facts, Task or
// Summary, and for every Go file, items carry the careless-agent and Go
// declaration signals (careless.go, review/gounits): files never added to
// git, ignored and generated files that changed, changes outside the
// stated task, API, control-flow, concurrency and test changes per
// declaration, and "error handling changed". All are hints and only
// promote. A change of line endings or of the byte order mark is a plain
// change with a reason that names it. Workspace facts (uncommitted work,
// unpushed commits, work only this clone holds) are a WorkspaceRow, not per
// item.
//
// Not promised: that a text rule is right (they are substring searches);
// that a reader looked at an item before marking it; protection against a
// process that can write the mark store.
package reviewdoc
