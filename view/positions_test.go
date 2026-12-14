package view

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"sort"
	"strings"
	"testing"
)

// Ruling R6: one position model, enforced.
//
// Every place in the text that the editor remembers is in the struct
// positions, at one revision, moved by one function (state.go). This test
// type-checks package view and fails if any other struct of the package
// can hold such a place. It goes by types, not by names:
//
//   - A field whose type holds a position-carrying type of the engine (a
//     selection, a revision, a snapshot, a rope, a change, a point, ...)
//     is a place in the text.
//   - A field that holds a number may be one: an offset, a line number
//     and a selection index are plain integers, and they are as easily kept
//     in a float (one goal x per selection index), in an integer type of
//     another package (an atomic.Int64, a time.Duration) or inside another
//     package's struct (a rowtree.Anchor has a byte offset, a line and a
//     row). So every field, in every struct of the package, whose type
//     holds a number of any kind anywhere inside it has to be listed below
//     with what it is. The walk goes into the types of other packages,
//     unexported fields included, and stops only at an interface, a
//     function, or a type listed in notPlaces with the reason why no
//     value of it can be a place. A new numeric field fails the test until
//     someone has said what it holds.
//
// A struct listed in transient is made and dropped within one call (a line
// reference, a row reference, a scanner): it may hold what it likes, and
// the test checks instead that no struct keeps one in a field.

// positional are the engine's types that are, or carry, places in a text
// or the revision they belong to.
var positional = map[string]bool{
	"github.com/somefunprojects/kaagaz/text/selection.Range": true,
	"github.com/somefunprojects/kaagaz/text/selection.Set":   true,
	"github.com/somefunprojects/kaagaz/text/buffer.Rev":      true,
	"github.com/somefunprojects/kaagaz/text/buffer.Snapshot": true,
	"github.com/somefunprojects/kaagaz/text/buffer.Stamped":  true,
	"github.com/somefunprojects/kaagaz/text/buffer.Entry":    true,
	"github.com/somefunprojects/kaagaz/text/rope.Rope":       true,
	"github.com/somefunprojects/kaagaz/text/rope.Point":      true,
	"github.com/somefunprojects/kaagaz/text/rope.PointUTF16": true,
	"github.com/somefunprojects/kaagaz/text/change.Set":      true,
	"github.com/somefunprojects/kaagaz/text/change.Replace":  true,
	"github.com/somefunprojects/kaagaz/text/marker.Mark":     true,
	"github.com/somefunprojects/kaagaz/text/marker.Set":      true,
}

// transient structs live within one call. Nothing may keep one.
var transient = map[string]string{
	"lineRef":      "one line of the current text, for the duration of a geometry question",
	"rowRef":       "one row of a wrapped line, likewise",
	"rowBox":       "a line's rows in view coordinates, within one frame",
	"pid":          "the name of a piece of a long line, within one question",
	"cutScan":      "a scan of a stretch of text for cuts",
	"cutMark":      "a cut found by a scan, and counts of scanned text",
	"longEdit":     "an edit to a long line, between patchLines and applyLong inside advance",
	"longPatch":    "the edits of one change to one long line, likewise",
	"ownEdit":      "the editor's own entry, handed from commit to advance",
	"MotionCtx":    "what a motion may ask, built for one command",
	"TextView":     "a copy handed to an input layer for one call: revision, text, selections",
	"OutlineEntry": "an answer of Outline, of the revision it returns with; the caller checks that revision before using Off",
	"Ctx":          "a command's context for one run",
	"DocPos":       "a place in a display source, as an answer; nothing stores one yet",
	"Item":         "one entry of a source snapshot, read and dropped by sync",
	"singleSnap":   "a source snapshot, read and dropped by sync",
	"lineText":     "the current text as caret stops see it, made by Editor.lt for one question",
	"treeHeights":  "the row tree read as Heights, made by Editor.heights for one question",
	"whenParser":   "the parser of a binding's condition, while it parses",
	"frameTok":     "the token colours of one frame and the edits since their scan, made and dropped by Frame",
	"lineBlock":    "the lines one press of a line command acts on, for that press",
}

// partOf are structs that are fields of positions and of nothing else:
// they are part of it, and advance is what moves what they hold.
var partOf = map[string]string{
	"dragState":    "positions.gesture: the selection gesture in progress and the index of the range it extends",
	"knownCluster": "positions.big: a cluster of thousands of bytes whose ends were found, moved by advance (bigFollow)",
	"imeSlot":      "positions.slots: what the platform's last edit put in at a cursor, and what a cursor holds while a composition is open, moved by advance (slotsFollow)",
	"autoLine":     "positions.auto: a line of enter's blanks, moved by advance (autoFollow); in selRecord.auto stamped with the record's revision",
	"btnPlaces":    "positions.btnAt: the line starts the comment button's gestures keep, moved by advance (btnFollowEdits)",
}

// notPlaces are types of other packages that have numbers inside and of
// which no value is a place in the text, whoever holds it. A type that can
// hold an offset or a line number if someone puts one in (an atomic
// integer, a duration, the row tree's Pos and Anchor) is NOT to be listed
// here: its fields are listed one by one in allowed.
var notPlaces = map[string]string{
	"time.Time":        "a moment",
	"sync.Mutex":       "a lock",
	"sync/atomic.Bool": "a flag",

	"github.com/somefunprojects/kaagaz/port.Color":    "a colour",
	"github.com/somefunprojects/kaagaz/port.Point":    "a point of the window, in px",
	"github.com/somefunprojects/kaagaz/port.FontSpec": "a font and its size",
	"github.com/somefunprojects/kaagaz/port.Metrics":  "a font's metrics, in px",
	"github.com/somefunprojects/kaagaz/port.Key":      "a key",
	"github.com/somefunprojects/kaagaz/port.Mods":     "modifier keys",
	"github.com/somefunprojects/kaagaz/port.KeyCode":  "a physical key",
	// A shaped text and its clusters hold columns and px of the text that
	// was shaped, which the value itself carries (ShapedLine.Text): they
	// are of that string, never of the buffer.
	"github.com/somefunprojects/kaagaz/port.ShapedLine": "a shaped string: glyphs and clusters by column of that string",
	"github.com/somefunprojects/kaagaz/port.Cluster":    "a cluster of a shaped string: columns and px of that string",

	"github.com/somefunprojects/kaagaz/text/buffer.ActorID":  "who made an entry",
	"github.com/somefunprojects/kaagaz/text/buffer.TurnID":   "the name of an agent's turn",
	"github.com/somefunprojects/kaagaz/text/buffer.Buffer":   "the text itself, with its own lock: places in it are stamped",
	"github.com/somefunprojects/kaagaz/text/buffer.Options":  "settings of a buffer",
	"github.com/somefunprojects/kaagaz/text/history.History": "the undo history: keeps its own stamped records",
	"github.com/somefunprojects/kaagaz/text/marker.Layer":    "the name of a marker layer",
	"github.com/somefunprojects/kaagaz/text/marker.ID":       "the name of a marker; the marker's place is the buffer's to keep",

	// the save path: what a file on disk is (size, times, owner, hash)
	"github.com/somefunprojects/kaagaz/view/filestore.Identity": "a file's identity on disk",
}

// allowed lists every other field that holds a number or a positional
// type outside positions, with what it is. "struct.field" → why it is not
// a place in the text that could go stale.
var allowed = map[string]string{
	// --- package variables ("var name"): they live across every frame
	"var asciiKind":  "a table of character classes by ASCII byte",
	"var boxOf":      "controls: the checkbox state of each mark state",
	"var rewound":    "a marker value for an item lane's window made unknown by Rewindow (listlane.go): compared by identity, never a number used",
	"var shapeNames": "controls: the name of each mark shape in a text frame",
	"var glue0Known": "a bit per character of the basic plane: whether glue0 has been asked of it",
	"var glue0Val":   "a bit per character of the basic plane: what glue0 answered",
	"var glue0Hi":    "glue0's answers for characters past the basic plane, keyed by character",
	"var settleRead": "a duration: how long a disk content must have stood before it is merged",
	"var settleCut":  "a duration: how long a content that looks cut short must have stood",
	// --- the input method's picture (imegate.go): runes of the platform's own
	// text, which it alone changes; read against that text, never against a buffer
	"imePicture.text":   "the text the platform's input method believes, not the buffer's",
	"imePicture.selA":   "a rune of the platform's own text: the anchor of the selection it believes",
	"imePicture.selH":   "a rune of the platform's own text: the head of the selection it believes",
	"imePicture.cs":     "a rune of the platform's own text: the start of its composing range",
	"imePicture.ce":     "a rune of the platform's own text: the end of its composing range",
	"imePicture.ls":     "a rune of the platform's own text: the start of what its last edit put in",
	"imePicture.le":     "a rune of the platform's own text: the end of what its last edit put in",
	"imePicture.rev":    "the revision of the told editor whose text the picture is, compared, never resolved",
	"imePicture.comp":   "the name of the composition the platform's composing range is (an editor's markID), compared, never a place",
	"imePicture.endSel": "runes of the selection last told the platform while it composed what no text holds, compared, never a place",
	"var imeComps":      "a counter naming compositions as they begin, never a place",
	// --- external changes (a content hash is bytes, not a place in the text)
	"extState.baseHash":  "SHA-256 of the file content the buffer was loaded from or last saved as",
	"extState.stable":    "SHA-256 of a disk content read twice without change",
	"extState.odd":       "SHA-256 of a disk content that looks cut short or is not text",
	"Document.format":    "the file's encoding and byte order mark (enums and flags)",
	"Document.at":        "the save identity (R109): a held folder's descriptor and a name, not a place in the text",
	"Document.away":      "where the path leads against the save identity (R109), an enum, not a place",
	"Document.awayArmed": "R109+R39: the question a refused save armed (a question identity), never a place",
	"Document.lookSeq":   "rule S: monotonic counter of document commits, flights, questions, look panics and Close; a stale look writes nothing, never a place",
	"Under.Kind":         "what a point is over (an enum), for the pointer's shape; answered from one frame, never kept",
	"Under.Key":          "the Key of a block (a note or removed rows) under the pointer, not a place in the text; never kept",
	// --- the editor
	"Editor.TabWidth":     "setting: columns per tab stop",
	"paneOpts.MaxLen":     "setting: a byte count, the longest text the person's edits may make (a comment box's limit)",
	"Editor.session":      "count of open edit sessions",
	"Editor.scanned":      "a counter of bytes read",
	"Editor.sessionEdits": "count of entries made in the outermost session",
	"Editor.lines":        "cache of line texts keyed by line number of positions.rev; patchLines (called only by advance) renumbers or drops every entry a change touches",
	"Editor.long":         "cache of long-line layouts keyed likewise, kept by patchLines and applyLong inside advance",
	"Editor.scrollX":      "px: content x at the left edge of the text area",
	"Editor.maxLineW":     "px: the widest line laid out so far",
	"Editor.maxBlockW":    "px: the widest open block line laid out so far",
	"chgHit.key":          "packed base-line range identity of a painted change mark, not a place in the text (decor.go)",
	"Editor.revealMargin": "px: the margin the next reveal keeps around the caret",
	"Editor.scale":        "device pixels per px",
	"Editor.lineH":        "px: the height of a text row",
	"Editor.charW":        "px: the advance of one cell",
	"Editor.spans":        "px: scratch for one range's extents on one row, refilled before each use within a frame",
	"scrollAnchor.dy":     "px the view is scrolled below the top of the anchor row; the row itself is positions.anchorOff",
	"Stats.builds":        "times: the build time of recent frames",
	"Stats.build":         "time: the last frame's build",
	"Stats.submit":        "time: the previous frame's submit",
	"estTab.asc":          "px: the advance of each ASCII character",
	"estTab.wide":         "px: the advance taken for a wide character",
	"estTab.mark":         "px: the advance taken for a combining mark",
	"estTab.other":        "px: the advance taken for any other character",
	"estTab.charW":        "px: the advance of one cell",
	"Editor.selAt":        "undo's selections, each stored with its own revision and mapped from it when used (selRecord)",
	"selRecord.rev":       "the revision the record's selection belongs to: a stamped position, never read without it",
	"Document.reloads":    "a count of reloads asked for, not a place: editors let go of enter's blanks when it moves (autoindent.go)",
	"Document.reloadRevs": "the revisions reloads made, a set of names, not a place: R84 seen takes them for the disk's (FromDisk)",
	"Editor.autoReloads":  "the Document.reloads count the auto markers were last checked at: a count, not a place",
	"autoSaved.group":     "an undo group's id, not a place (autoRestore forgets it)",
	"autoSaved.at":        "selRecord.auto: a line of enter's blanks at the record's revision, mapped from it when an undo restores it (autoRestore)",
	"selRecord.sel":       "the selection of that revision",
	"growState.rev":       "the revision the expand stack belongs to: a stack of another revision is never used (growLive)",
	"growState.at":        "the selection the latest expand or shrink left, of growState.rev: compared, never moved",
	"growState.stack":     "the selections before each expand, of growState.rev: never used in another revision",
	"brScan.t":            "the text one command scans, dropped when it returns",
	"brScan.lo":           "byte bounds of one command's scan (Editor.bounds), dropped when it returns",
	"brScan.hi":           "byte bounds of one command's scan (Editor.bounds), dropped when it returns",
	"lexedText.brs":       "bracket offsets of one command's scan, dropped when it returns",
	"lineMarks.rev":       "the revision a long line's lexer marks belong to: marks of another revision are dropped, never used (newBrScan)",
	"lineMarks.text":      "by line, a long line's text in lineMarks.rev (a cache, dropped with the revision)",
	"lineMarks.held":      "bytes of lineMarks.text",
	"lineMarks.at":        "by line, offsets in lineMarks.rev where the lexer is outside strings, stamped by lineMarks.rev",
	"lexedText.chs":       "the bracket bytes at lexedText.brs",
	"lineInfo.start":      "a line's start in one command's block scan, dropped when it returns",
	"lineInfo.end":        "a line's end in one command's block scan, dropped when it returns",
	"lineInfo.cols":       "a line's indentation in columns",
	"region.o":            "a string's or comment's offset in one command's scan, dropped when it returns",
	"region.c":            "a string's or comment's end in one command's scan, dropped when it returns",
	"region.open":         "the length of a string's or comment's opening delimiter",
	"indentCache.rev":     "the revision the indentation unit was worked out at: a cache key, compared with Editor.rev, never moved",
	"agentSim.seen":       "the revision the stand-in agent last saw: its own base, as any writer has one",
	"agentSim.n":          "a counter for the text it types",

	// --- soft wrap and the row tree
	"wrapState.WrapIndent": "setting: cells of hanging indent",
	"wrapState.wrapInd":    "the WrapIndent rows were made with",
	"wrapState.gen":        "a counter of row-count changes",
	"wrapState.rebuilds":   "a counter",
	"wrapState.unsettled":  "a counter",
	"wrapState.wrapW":      "px: the width rows break at",
	"wrapState.tree":       "the vertical layout: rows per line, by line number of positions.rev. It is a place-keyed structure outside positions, kept in step by spliceTree, which only advance calls; a miscount is seen (rebuilds) and a refusal shown (treeErr)",

	// --- the layout of long lines: columns of the cached line, not offsets
	// of the buffer; made from the line's text and followed edit by edit by
	// spliceLong, which only advance calls (through applyLong)
	"longLayout.off":     "column at which each span of the line starts",
	"longLayout.row":     "row of the line at which each span starts",
	"longLayout.n":       "bytes of the line the layout was made for (checked against the line when used)",
	"longLayout.rtl":     "a count of the line's right-to-left characters, kept by spliceLong",
	"longLayout.ind":     "the WrapIndent the rows were counted for",
	"longLayout.exactTo": "column up to which widths are exact; lowered by spliceLong",
	"lspan.n":            "bytes of the span",
	"longLayout.used":    "a frame number of the shape cache",
	"lspan.cols":         "count of printable ASCII characters",
	"lspan.odd":          "count of other characters",
	"lspan.radj":         "rows: correction to an estimate",
	"lspan.big":          "columns of the span where a cluster longer than a piece starts and ends; a new span has none (spliceLong), and the first span of a rewritten stretch drops its own",
	"lsub.m":             "which piece of its span",
	"lsub.a":             "column of the span at which the piece starts; dropped by spliceLong when an edit can reach it",
	"lsub.b":             "column of the span at which it ends; likewise",
	"lsub.rows":          "count of rows",
	"lsub.tab":           "a flag: whether the piece has a tab",
	"lsub.llAt":          "a frame number of the shape cache",
	"lsub.w":             "px: the piece's width as laid out",
	"lsub.ph":            "px: how far past a tab stop of the line the piece started when laid out",
	"lsub.end":           "px: x at which the text of the piece's last row ends",
	"pieceIn.first":      "px: x the row carried in from the piece before had reached",
	"lspan.est":          "px: estimated advance of the span",
	"lspan.adj":          "px: correction to that estimate",
	"longLayout.x":       "px: content x at which each span starts",
	"longLayout.wrapW":   "px: the width its rows were counted for",
	"longLayout.hang":    "px: the hanging indent its rows were counted for",

	"lsub.last":        "the last character of the piece's text (a rune, not a place)",
	"lsub.okAt":        "the longLayout.epoch at which the piece's wrapping was last checked",
	"longLayout.epoch": "a counter of edits, width changes and wrapped pieces",
	"pieceIn.prev":     "the last character of the piece before (a rune, not a place)",
	"glueTab.known":    "bit set over characters",
	"glueTab.val":      "bit set over characters",
	"glueTab.noStart":  "bit set over characters",
	"glueTab.noEnd":    "bit set over characters",
	"glueTab.hi":       "set of characters",

	// --- layouts are keyed by text, not by place: columns of that text
	"LineLayout.Len":    "bytes of the text laid out",
	"rowAt.line":        "a line of the snapshot a frame painted (aimSnap), never of the current text",
	"rowAt.row":         "a row of that line as painted",
	"rowAt.base":        "the column of that line as painted where the row's layout begins",
	"rowAt.from":        "a column of the row's layout as painted, where the row begins",
	"rowAt.to":          "a column of the row's layout as painted, where the row ends",
	"paintedBand.line":  "a line of the snapshot the frame painted the sticky header of (paintedBand.snap), never of the current text",
	"paintedBand.off":   "a byte of that snapshot (paintedBand.snap), mapped to the current text only by a click on the band (bandJump)",
	"rowAt.px":          "the content x of that row's column 0 as painted",
	"rowAt.out":         "px: the line's ATX heading outdent as painted",
	"LineLayout.hang":   "markdown: the column of the laid-out text its wrapped rows hang under",
	"mdLine.hang":       "markdown: a column of one line's text, kept with that text's runs",
	"mdLine.spans":      "markdown: runs over one line's text, columns of that text",
	"mdLine.kind":       "markdown: block kind enum of one line at mdRev",
	"mdLine.level":      "markdown: heading level (1-6) of one line at mdRev",
	"mdLine.pre":        "markdown: byte length of leading block markers on one line at mdRev",
	"mdLine.quoteDepth": "markdown: blockquote nesting depth count on one line at mdRev",
	"mdLine.slot":       "markdown: prose typography metric slot enum of one line at mdRev",
	"Editor.mdRev":      "the revision mdMemo was made at; it is dropped at any other",
	"Editor.mdMemo":     "markdown runs by line number, at mdRev only (dropped when the revision moves)",
	"gridState.rev":     "markdown grid: the revision heads were found at; found again at any other",
	"gridState.shaped":  "markdown grid: a count of cells laid out this frame",
	"gridState.frame":   "markdown grid: the shape cache's frame counter",
	"gridBox.boxX":      "markdown grid: px, column box edges",
	"gridTab.first":     "markdown grid: a table's header line number, at grid.rev only",
	"gridTab.last":      "markdown grid: a table's last line number, at grid.rev only",
	"gridCell.w":        "markdown grid: px, the room a cell's text has",
	"gridState.heads":   "markdown grid: header line numbers at grid.rev only",
	"gridBox.rowN":      "markdown grid: counts of text rows per grid row",
	"gridBox.h":         "markdown grid: px, the box's height",
	"gridCell.x":        "markdown grid: px, the content x of a cell's text",
	"cellCut.end":       "markdown grid: a column of a cell's own text where a cut row's text ends",
	"cellCut.x":         "markdown grid: px, where a cut row's ellipsis goes",
	"Document.md":       "the buffer's markdown structure, at the revision it records itself and brings up to date from the buffer's changes",
	"Document.decls":    "the top-level Go declarations of one revision it records itself, parsed again at any other (sticky.go)",
	"LineLayout.Tabs":   "columns of the tabs within the text laid out (a cached layout of one string), not places in the buffer",
	"Run.From":          "bytes of the shaped segment",
	"Run.To":            "bytes of the shaped segment",
	"Run.Base":          "column of the laid-out text at which the segment starts",
	"wrapInfo.ind":      "the WrapIndent it was made for",
	"wrapInfo.starts":   "columns of the laid-out text at which rows start",
	"wrapInfo.n":        "bytes of the text",
	"wrapInfo.width":    "px: the width it was broken at",
	"wrapInfo.end":      "px: content x at which the last row's text ends",
	"wrapInfo.tailX":    "px: x of the laid-out text at the place its last row may end early",
	"wrapInfo.tailW":    "px: width of the last row's text after that place",
	"wrapInfo.first":    "px: content x at which the first row starts",
	"wrapInfo.cont":     "px: content x at which the other rows start",
	"wrapInfo.x0":       "px: x of the laid-out text at which each row starts",
	"LineLayout.Width":  "px: the width of the text laid out",
	"Run.X":             "px: x of the laid-out text at which the segment starts",
	"layoutKey.tabAdv":  "px between tab stops: part of a layout's cache key",
	"layoutKey.x0":      "px: the phase of the tab stops a layout was made for, part of its cache key",

	"wrapInfo.tailCol":  "column of the laid-out text at which its last row may end early, or -1",
	"ShapeCache.Hits":   "a counter",
	"ShapeCache.Misses": "a counter",
	"ShapeCache.frame":  "a counter of frames",
	"Span.From":         "bytes of the line a highlighter was given",
	"Span.To":           "bytes of that line",

	"ShapeCache.gridShaped": "markdown grid: a count of cells laid out this frame, every editor of the cache together",
	"listEd.boxFrame":       "the List's frame counter its editor's boxes were synced at",
	"listEd.boxRev":         "the revision its editor's boxes were synced at; synced again at any other",

	"segment.from": "column of a line's text, while and between builds of layouts (scratch of the shape cache)",
	"segment.to":   "likewise",

	// --- commands and input
	"Motion.Collapse": "-1, 0 or 1: which end a plain move collapses a selection to",
	"Motion.Page":     "-1, 0 or 1: a page motion's direction",
	"Problem.Index":   "index of a binding in its keymap source",
	"compiled.source": "index of a keymap source",
	"compiled.index":  "index of a binding in it",
	"Stroke.Rune":     "a character",
	"stroke.r":        "a character",
	"whenExpr.op":     "an operator",
	"Uniform.N":       "test double: number of lines",
	"Stats.misses":    "a counter",

	// --- the document and its save path. Under redesign (ruling R8, note
	// 10); not judged here and not to be extended: the disk-change flag the
	// second review found lives here.
	"Document.modRev":     "save path, R8: the revision Modified's cached answer is for",
	"Document.savedRev":   "save path, R8: the revision that was written",
	"Document.flight":     "the close state (h13): what runs on the document, an enum",
	"Document.gate":       "the editor's close gate (R98): counts of deliveries and the gate's state, not a place",
	"Document.nextTicket": "the last save ticket given (R106): a count, not a place",
	"Document.recs":       "the saves by ticket (R106): tickets are counts, not places",
	"Document.told":       "outcomes of the newest saves by ticket (R106): counts, not places",
	"Document.toldWhy":    "why those saves were refused, by ticket (R106): counts, not places",
	"Document.askRev":     "save path: the revision bufferIsAskedLocked's cached answer is for",
	"Document.askFor":     "the content hash bufferIsAskedLocked's cached answer is for: not a place",
	"Document.ghostSaid":  "the content hash of a ghost the document took in (R106 path 4): not a place",
	"Document.entry":      "the file's directory entry (a folder's device and inode, a name): not a place",
	"saveRec.entry":       "the directory entry a save writes (a folder's device and inode, a name): not a place",
	"wbase.entry":         "rule W's base: the directory entry the text was read from or written to (a folder's device and inode, a name): not a place",
	"overQ.q":             "the question number a clash Overwrite record belongs to (saveidentity.go): not a place",
	"overQ.rev":           "save path: the buffer revision at which a reopen clash was last judged (cleared with overQ; compared for equality only)",
	"rebound.q":           "the away question a save answers (a count, rule W): not a place",
	"saveRec.ticket":      "a save's ticket (R106): a count, not a place",
	"saveRec.hash":        "the content hash of a save's bytes (R106): not a place",
	"saveRec.snap":        "the snapshot a save writes, whole: what it writes, never a place in the text",
	"saveRec.format":      "the file format a save writes (enums and flags)",
	"saveRec.outcome":     "what became of a save (an enum), not a place",
	"CloseState.Kept":     "the close state (h13): whether the text is kept on disk, an enum",
	"CloseState.Flight":   "the close state (h13): what runs on the document, an enum",
	"discard.rev":         "the close state (h13): the revision a discard was asked at; any entry since ends it, compared, never moved",
	"discard.tries":       "the close state (h13): a count of the discard's reload attempts, not a place",
	"Args.Count":          "a command argument: a repeat count",

	// --- the list of a composite source: it holds no place in any text
	// (those are in its items' editors); what it has are names and px
	"List.Syntax":       "the token service, handed to the item editors",
	"List.TabWidth":     "a setting: columns per tab stop",
	"List.frameNo":      "a counter of frames, for evicting editors",
	"List.made":         "a counter of item editors made, for the work-counting budget tests",
	"List.index":        "index of each item in the source snapshot, by item ID",
	"List.lineH":        "px: the height of a text row, for estimates",
	"List.scale":        "device px per logical px",
	"listEd.used":       "the frame an item's editor was last used in",
	"listHold.at":       "the start of the line to keep in place over one change of the List's source, stamped with its revision: the next frame resolves it through the buffer (Snapshot.Resolve) and drops it; it is the List's, and outlives the item editor it was read from",
	"listHold.y":        "px: where the row to keep was painted; the row itself is a stamped place (listHold.at)",
	"drawnMark.x":       "px: the centre of a gutter mark as the last frame drew it",
	"visItem.idx":       "index of an item in the source snapshot of the last frame",
	"listPin.from":      "index into List.hits: the pinned header's targets, of the last frame",
	"pinning.hi":        "index of the pinned header's item in the snapshot the frame paints",
	"pinning.hh":        "px: the pinned header's height",
	"pinning.bot":       "px: where the pin ends in the frame being painted (pushed up by the next group)",
	"pinning.ci":        "index of the pinned card head's item in the snapshot the frame paints",
	"pinning.ch":        "px: the pinned card head's height",
	"pinning.cbot":      "px: where the card's pin ends in the frame being painted",
	"pinning.maxH":      "px: the most the pins may take of the view",
	"pinning.card":      "the card pin's state while a frame paints (not asked, open, closed, none)",
	"listPin.to":        "index into List.hits: the end of a pinned header's targets, of the last frame",
	"listPin.y":         "px: the pinned header's top as the last frame painted it (a press on its cell holds it there)",
	"stickyState.cover": "px: how much of the view's top a List's pinned header covers at the next frame",
	"visItem.top":       "px: where the item was painted",
	"visItem.h":         "px: its height",
	"visItem.vt":        "px: top of the part its editor painted",
	"visItem.vh":        "px: height of that part",

	"HeadRow.Done":   "a count: items of a lane reviewed",
	"HeadRow.Lapsed": "a count: items of a lane whose mark lapsed",
	"HeadRow.Total":  "a count: items of a lane",

	// --- windowed editors, gutter marks, token colours
	"windowState.blk":   "the row tree's block ids by block key: names, not places",
	"markOpts.Syntax":   "the token service: it holds revisions of its scans, never the editor's",
	"markOpts.lanes":    "the bar lane (0 or 1) of each mark of the frame being painted, by the mark's index in that frame; never a place",
	"RowBlock.Key":      "the name of a row block across snapshots",
	"RowBlock.Line":     "positions.win: the line a block is attached to in snap, asked anew by advance",
	"RowBlock.BaseLine": "a line number of another text (the base), printed in the gutter",
	"RowBlock.Blanks":   "byte ranges within a row's own string (not the buffer), whose blanks are drawn visibly",
	"Window.First":      "positions.win: first line shown of snap, asked anew by advance",
	"Window.Last":       "positions.win: last line shown of snap, likewise",
	"Window.Above":      "positions.win: a count of lines above First (the clip), asked anew by advance",
	"Window.Below":      "positions.win: a count of lines below Last (the clip), asked anew by advance",

	// --- boxes under lines (box.go)
	"boxOpts.boxID": "the row tree's block ids by box key: names, not places",
	"Box.At":        "a byte of the snapshot the boxes were asked for in this frame (Editor.Boxes); read once, in that frame's syncBoxes, never after an edit",
	"Box.Height":    "pixels",
	"Flow.w":        "pixels: the width the height was counted for",
	"Flow.scale":    "the display scale the height was counted for",
	"Flow.h":        "pixels",
	// --- the look (theme.go)
	"FontIssue.Role":       "which face role (code, interface) a refused font file was for",
	"keepCaret.y":          "px: the caret row's top on screen when the face changed, put back at the next frame",
	"keepCaret.frac":       "a share of a row's height: where the pointer was in the caret's row",
	"keepCaret.h":          "px: the row height when the face changed",
	"ContrastIssue.Ratio":  "a WCAG contrast ratio",
	"ContrastIssue.Need":   "the contrast ratio a pair needs",
	"Space.Leading":        "theme, a ratio: a code row's height over the code face's size",
	"Space.PaneHeader":     "theme, px: the height of a pane's header",
	"Space.KeyCap":         "theme, px: a key cap's height",
	"Space.HeaderGap":      "theme, px: between two counters of a header",
	"HeaderSpec.Reserve":   "px: room kept after a header's title",
	"HeaderLayout.Reserve": "px: where that room starts",
	"HeaderSpec.Back":      "crumbs stepped left of the file's name (R71): an index into its directories",
	"HeaderLayout.Seps":    "px: the centres of the chevrons between the crumbs",
	"Piece.X":              "px: where a piece of a header starts",
	"Piece.W":              "px: its width",
	"Placed.DotX":          "px: a counter's dot's centre",
	"Placed.Of":            "an index into a header's counters, or its crumbs",
	"TabPlaced.Of":         "an index into the tab strip's tabs (R82)",
	"TabsLayout.First":     "an index into the tab strip's tabs: its scroll (R82)",
	"Space.KeyStrip":       "theme, px: the height of the key strip",
	"Space.StatusStrip":    "theme, px: the height of a text view's status strip",
	"Space.TrayHeader":     "theme, px: the height of the tray's heading",
	"Space.TrayRow":        "theme, px: the height of a tray row",
	"Space.Divider":        "theme, px: the width of the line between panes",
	"Space.Bar":            "theme, px: the width of a state's bar",
	"Space.Pad":            "theme, px: from a strip's edge to its words",
	"Space.BoxInset":       "theme, px: from the text area's edges to a comment box",
	"Space.BoxPad":         "theme, px: inside a box, left and right",
	"Space.BoxHeader":      "theme, px: the height of a box part's heading",
	"Space.BoxGap":         "theme, px: between two parts of a box",
	"Space.ComposeHead":    "theme, px: the heading of the box a comment is written in",
	"Space.ComposePad":     "theme, px: inside that box",
	"Space.MarkerCol":      "theme, px: the width of the gutter's marker column",
	"Space.Side":           "theme, px: a list pane's side padding",
	"Space.Unit":           "theme, px: the smallest gap; the divider's grip",
	"Space.Gap":            "theme, px: between two cells of a row",
	"Space.LaneHead":       "theme, px: the height of a lane's heading",
	"Space.LaneGap":        "theme, px: above a lane",
	"Space.ItemHead":       "theme, px: the height of a review item's header",
	"Space.ItemGap":        "theme, px: between two review items",
	"Space.TabStrip":       "theme, px: the height of a side's file tab strip",
	"Space.NoticeRow":      "theme, px: the height of a list's notice row",
	"Space.Banner":         "theme, px: the height of a banner row",
	"Space.ReasonRow":      "theme, px: the height of a reason",
	"Space.LaneStrip":      "theme, px: the review's lane strip",
	"Space.Progress":       "theme, px: a lane's progress bar",
	"Space.Fact":           "theme, px: a plain fact's dot",
	"Space.Phone":          "theme, px: the width under which the lane strip is one lane",
	"Space.Check":          "theme, px: the size of a checkbox",
	"Space.Mark":           "theme, px: the size of a mark and a chevron",
	"Space.Lane":           "theme, px: the width of the scrollbar's lane",
	"Space.Fade":           "theme, px: how much of a cut line fades at the text area's edge",
	"ScrollLayout.From":    "px: the thumb's top in the lane",
	"ScrollLayout.To":      "px: the thumb's bottom in the lane",
	"Tick.Y":               "px: a tick's top in the lane",
	"TickAt.Y":             "px: a ticked place's top in the laid-out text, asked anew each frame",
	"grid.k":               "controls: px per note-14 px of a drawn control, for one call",
	"Space.Button":         "theme, px: the height of a button",
	"Space.ButtonPad":      "theme, px: a button's side padding",
	"Space.Radius":         "theme, px: a button's corners",
	"spaceAt.size":         "theme: the code size the default lengths were scaled to (Resolve)",
	// --- the post-undo change highlight (viewundo.go, R110): painted only at
	// its own revision (syncMark advances it across foreign edits).
	"undoMark.rev":   "the revision undoMark.rs belongs to",
	"markRange.from": "start offset of one post-undo highlight range at undoMark.rev",
	"markRange.to":   "end offset of one post-undo highlight range at undoMark.rev",
	"UndoSlot.gen":   "monotonic generation bumped when a post-undo highlight is installed, not a place",
	// --- a selection a List installs in an item at its next settle
	// (Restore, Carry; viewundo.go), mapped from its own revision.
	"pendSel.rev":           "the revision the pending selection belongs to: a stamped position, never read without it",
	"pendSel.main":          "index of the main range in pendSel.rs",
	"pendSel.first":         "index of the first range (the cursor esc keeps) in pendSel.rs",
	"selectionRange.anchor": "an end of a pending selection, at pendSel.rev",
	"selectionRange.head":   "the other end, at pendSel.rev",
	// --- a row of a row block as the last frame painted it (window.go):
	// what a press on a removed row was aimed at. Dropped at the next frame.
	"drawnBlockRow.key": "the name of a row block (RowBlock.Key), not a place",
	"drawnBlockRow.row": "index of a row inside that block's own lines (text of the base, not of the buffer)",
	"drawnBlockRow.top": "px: top of the row in view coordinates, as painted",
	"drawnBlockRow.bot": "px: its bottom",
	// what a frame painted (painted.go): a record of that frame, read before
	// the next one, each line number beside the snapshot it is a line of
	"paintedState.paintedSnap": "the snapshot the last frame painted: what PaintedLine.Line is a line of; never advanced",
	"paintedState.aimSnap":     "the same snapshot, kept through a size change for a press and a comment key aimed at it (Aim); never advanced",
	"paintedBand.snap":         "the snapshot a frame painted the sticky header of, for a click on it (bandJump); never advanced",
	"Editor.sideReveal":        "a kind of reveal (0 none, 1 the caret, 2 a jump's), not a place",
	"paintedState.paintX":      "content x: the view's sides as painted (SeenRange)",
	"paintedState.aimX":        "content x: the view's sides that frame painted (SeenRange)",
	"PaintedLine.Y":            "px: top of the line's first row in view coordinates, as painted",
	"PaintedLine.RowH":         "px: row height of the line, as painted",
	"PaintedLine.TextTop":      "px: offset from row top to glyph ascent top, as painted",
	"PaintedLine.TextBot":      "px: offset from row top to glyph descent bottom, as painted",
	"lineMetric.rowH":          "px: row height of one prose metric slot",
	"lineMetric.ascent":        "px: font ascent of one prose metric slot",
	"lineMetric.descent":       "px: font descent of one prose metric slot",
	"lineMetric.baseOff":       "px: baseline offset from row top of one prose metric slot",
	"lineMetric.textTop":       "px: glyph top offset from row top of one prose metric slot",
	"lineMetric.textBot":       "px: glyph bottom offset from row top of one prose metric slot",
	"caretPin.y":               "px: screen y of the main caret row at the last frame, for pinning scroll across layout-height shifts above it",
	"PaintedItem.Rows":         "count of rows a header was laid out on",
	"PaintedItem.R0":           "index of a header's first row painted whole",
	"PaintedItem.R1":           "index of its last one",
	"PaintedMark.Line":         "the line a mark was painted on in the last frame, handed out to tests and panes, never kept",
	"longPress.t":              "time: when a press on text began (the event's Time), to tell a long press",
	"btnShow.line":             "a line of the text the last frame painted (or the next will): compared with the other only, to ask for a frame when they differ; never a place",
	"btnShow.a":                "likewise: the first line a drag from the button covers, for painting",
	"btnShow.b":                "likewise: the last",
	"PaintedLine.Line":         "a line of the snapshot the frame painted (PaintedItem.Snap, Editor.PaintedRows), read with that snapshot only",
	"PaintedLine.Rows":         "count of rows the line takes at the width painted",
	"PaintedLine.R0":           "index of the line's first row painted whole",
	"PaintedLine.R1":           "index of its last one",
	"PaintedLine.SeenFrom":     "byte of the line (from its start) where what the frame showed whole inside the sides begins, in the snapshot painted; read with it only",
	"PaintedLine.SeenTo":       "byte of the line where it ends",
	"PaintedLine.SeenMore":     "more such spans of bytes of the line, in the snapshot painted; read with it only",
	"headPiece.off":            "byte of the cell's own text where the piece starts",
	"headLay.W":                "px: the width a header row was laid out at",
	"headLay.sig":              "hash of the header's cells (HeadSig)",
	"headLay.rows":             "count of rows the header takes at that width",
	"headLay.codeSpans":        "byte spans inside HeadCell.Text from goscan.ScanDecl for syntax-coloured item headings, not buffer offsets",
	"headPiece.cell":           "index of a cell of the header row",
	"headPiece.row":            "index of a row of the header",
	"headPiece.x":              "px: left of the piece in the view",
	"headPiece.w":              "px: its width",
	"Editor.revealOff":         "a byte whose row the next frame scrolls into view (RevealOffset, find's current match); only a scroll, asked again by find for the text of each change, so an edit before that frame moves nothing that matters",
	"List.revealOff":           "a byte of item revealID's text whose row the next frame scrolls into view (RevealOffset), as Editor.revealOff",
	"ScrollLayout.Len":         "px: the thumb's length before rounding",
	"listLane.to":              "px: the list's top the scrollbar's grip asked for, applied at the next frame",
	"scrollGrip.y":             "px: the pointer's y in the lane during a drag of the thumb",
	"scrollGrip.aim":           "px: the text's height the drag's last scroll was worked out by",
	"scrollGrip.reaims":        "count of consecutive reaim frames during a scrollbar drag, capped at 2",
	"spanTickCache.rev":        "the revision the cached lane ticks were worked out at: compared, never used as a place",
	"spanTickCache.total":      "px: the text's height the cached lane ticks were worked out by",
	"spanTickCache.laneH":      "px: the lane's height the cached lane ticks were worked out by",
	"listLane.budget":          "a duration: tests' switch, not 0 asks one item a frame for lane ticks",
	"itemLane.rev":             "the revision an item's lane ticks were asked at: compared with the document's now, never used as a place",
	"itemLane.win":             "an item's window lines and bytes as last worked out for the lane, kept with the revision and snapshot they are of and used only at those, or moved to a later revision through the edits since (keepTicks)",
	"itemLane.decor":           "a count of an item lane's ticks that are its spans', before its marks', not a place in the text (listlane.go)",
	"laneEdits.r":              "the edits from an item's revision to its document's snapshot, made and cleared within one frame (keepTicks), never a place kept",
	"editsKey.snap":            "the document's snapshot a frame's edits run to: a key of listLane.edits, cleared each frame",
	"editsKey.from":            "the revision a frame's edits run from: a key of listLane.edits, cleared each frame",
	"listLane.next":            "an item's index in the source's snapshot: where the budgeted asking for lane ticks goes on (taken modulo the items there are)",
	"heightIndex.w":            "px: the list's width the item heights were measured at (heights.go)",
	"blockH.next":              "an item's index in its block of the source's snapshot: the items below it are measured, the rest are at the estimate (heights.go)",
	"blockH.start":             "an item's index in the source's snapshot: the block's first item (heights.go)",
	"blockH.key":               "a block's key in a Blocked snapshot (its order among the blocks), not a place in the text (heights.go)",
	"heightIndex.todo":         "blocks' indexes among a snapshot's blocks: those with items still at the estimate (heights.go)",
	"heightIndex.ver":          "a count of the changes of any item height, not a place in the text (heights.go)",
	"heightIndex.fresh":        "blocks' indexes among a snapshot's blocks: those the last rebuild did not carry over (heights.go)",
	"listLane.editNext":        "where the round-robin look for edited documents goes on: an index of the list's items, never a place in a text (listlane.go)",
	"listLane.cur":             "which of the lane's two tick lists is painted (0 or 1), not a place in the text (listlane.go)",
	"listLane.pass":            "the tick-placing pass's flags and its places in the order of marked items, not a place in the text (listlane.go)",
	"listLane.gens":            "a count of tick lists made, not a place in the text (listlane.go)",
	"listLane.inBlock":         "counts of marked items by block, not a place in the text (listlane.go)",
	"listLane.shown":           "px down the list below which placed ticks are held back, not a place in the text (listlane.go)",
	"itemLane.kept":            "the tick list (its gen) whose pass last kept the item's order entry, not a place in the text (listlane.go)",
	"wrapKey.w":                "the wrap width a walk laid out at, px, not a place in the text (listwrap.go)",
	"wrapKey.lineH":            "the row height a walk laid out at, px, not a place in the text (listwrap.go)",
	"wrapKey.ind":              "the wrap indent a walk laid out with, in characters, not a place in the text (listwrap.go)",
	"wrapWalk.rev":             "the revision a walk's places are of: compared with the editor's, and the places carried from it by follow (listwrap.go)",
	"wrapWalk.got":             "the lines a walk laid out, at its rev only: follow carries them to a new one before use (listwrap.go)",
	"wrapWalk.gotOff":          "got's offsets at the walk's rev, resolved through the edits since by follow (listwrap.go)",
	"wrapWalk.anchor":          "the line a walk goes outwards from, this frame only: set by measureWraps before follow and keep use it (listwrap.go)",
	"tickList.gen":             "a tick list's generation, not a place in the text (listlane.go)",
	"tickList.dead":            "a count of ticks taken down, not a place in the text (listlane.go)",
	"tickList.low":             "px down the list where heights moved under placed ticks, not a place in the text (listlane.go)",
	"tickList.drift":           "px: how far placed ticks may be off, not a place in the text (listlane.go)",
	"tickRun.off":              "an index into a tick list, not a place in the text (listlane.go)",
	"tickRun.n":                "a count of ticks, not a place in the text (listlane.go)",
	"tickRun.gen":              "the tick list (its gen) a run is in, not a place in the text (listlane.go)",
	"span.start":               "an item's index in a list's snapshot: the first of a block taken out (heights.go)",
	"span.n":                   "a count of items, not a place in the text (heights.go)",
	"Document.fileEntry":       "where the document's file is (fileid.Entry: the real path, the parent directory's device and inode, the final name), not a place in the text",
	"listLane.fresh":           "a count of items the tick scan found fresh in a row, not a place in the text",
	"blockIndex.wrapW":         "px: the wrap width a row block's rows were measured at (blockrows.go)",
	"blockIndex.charW":         "px: the character width a row block's rows were measured at (blockrows.go)",
	"blockIndex.tab":           "the tab width (columns) a row block's rows were measured at (blockrows.go)",
	"blockIndex.before":        "row counts: the wrapped rows before each line of a row block, not places in the text (blockrows.go)",
	"blockIndex.done":          "a count of a row block's lines measured so far, not a place in the text (blockrows.go)",
	"windowState.blkRows":      "each row block's measured rows by its key (blockrows.go), not places in the text",
	"heightIndex.lineH":        "px: the text row height the item heights were measured at (heights.go)",
	"scrollGrip.grab":          "px: where the pointer holds the scrollbar's thumb, below its top",
	"scrollGrip.laneH":         "px: the height of the lane as last painted",
	"scrollGrip.from":          "px: the thumb's top in the lane as last painted",
	"scrollGrip.n":             "px: the thumb's length as last painted",
	"scrollGrip.view":          "px: the view's height when the lane was last painted",
	"scrollGrip.total":         "px: the text's height when the lane was last painted",
	"Editor.revealBelow":       "count of lines under the main caret's line that the next frame brings into view with it (RevealBelow)",
	"headPiece.end":            "px: where its room on the row ends",
	"visItem.rows":             "count of rows a header was painted on",
	"Document.writtenRev":      "the highest revision written to disk by a real save (never Reload/Discard/Merge): compared with a save's rev, never a place",
	"Document.writeSeq":        "monotonic count of completed real saves: compared across a save, never a place",
	"Document.question":        "R39: identity of the disk question shown, a counter, never a place",
	"Document.answered":        "R39: the question the last save answered (a question identity), never a place",
	"askedSave.question":       "R39: the question a queued cmd-S answers (a question identity), never a place",
	"List.blockShow":           "pending jump target inside a read-only RowBlock (item ID, block key, 0-based block row), not a place in the buffer text (list.go)",
	"RowBlock.Highlight":       "0-based row range [from, to) highlighted inside a read-only RowBlock, not a place in the buffer text (window.go)",
}

// namedInts are the package's own numeric types, with what they count. A
// field of such a type needs no entry of its own.
var namedInts = map[string]string{
	"Units":       "a vertical distance in 1/64 px",
	"Style":       "a text style",
	"Result":      "a command's result",
	"Claim":       "an input layer's answer",
	"charClass":   "a class of character",
	"SaveState":   "a state of the save path",
	"ItemID":      "the name of an item of a display source",
	"ItemKind":    "a kind of item",
	"HeadKind":    "a kind of header row",
	"CellRole":    "what a header cell is",
	"MarkState":   "the state a mark control shows",
	"Px":          "a length in logical px: a style token",
	"ParamKind":   "a kind of command parameter",
	"ProblemKind": "a kind of keymap problem",
	"CmdFlags":    "a command's flags",
	"MotionKind":  "a kind of motion",
	"Density":     "how much room the window gives its rows (theme.go)",
}

func TestOnlyPositionsHoldsPlaces(t *testing.T) {
	// Runs under -short too (about a second): on 2026-11-20 two merges added
	// fields it refuses and the fast tier, which skipped it, stayed green.
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, f := range pkgs["view"].Files {
		files = append(files, f)
	}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	pkg, err := conf.Check("github.com/somefunprojects/kaagaz/view", fset, files, nil)
	if err != nil {
		t.Fatal(err)
	}
	problems, used, structs := checkPlaces(pkg)
	for _, p := range problems {
		t.Error(p)
	}
	for k := range allowed {
		if !used[k] {
			t.Errorf("the allow-list names %s, which is not a field that needs an entry (any more): remove it", k)
		}
	}
	for k := range notPlaces {
		if !usedNotPlaces[k] {
			t.Errorf("notPlaces names %s, which no field of the package holds (any more): remove it", k)
		}
	}
	for k := range transient {
		if !structs[k] {
			t.Errorf("transient names %s, which is not a struct of the package", k)
		}
	}
	for k := range partOf {
		if !structs[k] {
			t.Errorf("partOf names %s, which is not a struct of the package", k)
		}
	}
	for k := range namedInts {
		if o := pkg.Scope().Lookup(k); o == nil {
			t.Errorf("namedInts names %s, which is not a type of the package", k)
		}
	}
}

// usedNotPlaces collects the entries of notPlaces a check came across.
var usedNotPlaces = map[string]bool{}

// checkPlaces judges every struct of pkg (see the top of the file).
func checkPlaces(pkg *types.Package) (problems []string, used, structs map[string]bool) {
	used, structs = map[string]bool{}, map[string]bool{}
	usedTypes := usedNotPlaces
	scope := pkg.Scope()
	names := scope.Names()
	sort.Strings(names)
	// what a type holds
	const (
		hasInt = 1 << iota // a number of any kind
		hasPlace
		hasTransient
		hasPositions
		hasPart
	)
	var holds func(t types.Type, seen map[types.Type]bool) int
	holds = func(t types.Type, seen map[types.Type]bool) int {
		if seen[t] {
			return 0
		}
		seen[t] = true
		switch t := t.(type) {
		case *types.Alias:
			return holds(types.Unalias(t), seen)
		case *types.Basic:
			if t.Info()&types.IsNumeric != 0 {
				return hasInt
			}
		case *types.Pointer:
			return holds(t.Elem(), seen)
		case *types.Slice:
			return holds(t.Elem(), seen)
		case *types.Array:
			return holds(t.Elem(), seen)
		case *types.Chan:
			return holds(t.Elem(), seen)
		case *types.Map:
			return holds(t.Key(), seen) | holds(t.Elem(), seen)
		case *types.Struct: // an unnamed struct, or another package's: by its fields
			h := 0
			for i := 0; i < t.NumFields(); i++ {
				h |= holds(t.Field(i).Type(), seen)
			}
			return h
		case *types.Named:
			obj := t.Obj()
			if obj.Pkg() == nil {
				return 0
			}
			full := obj.Pkg().Path() + "." + obj.Name()
			if positional[full] {
				return hasPlace
			}
			h := 0
			if targs := t.TypeArgs(); targs != nil { // atomic.Pointer[T] and the like hold T
				for i := 0; i < targs.Len(); i++ {
					h |= holds(targs.At(i), seen)
				}
			}
			if obj.Pkg() != pkg {
				// A type of another package is judged by everything inside
				// it, unexported fields too, unless it is listed as a type
				// no value of which is a place.
				if notPlaces[full] != "" {
					usedTypes[full] = true
					return h
				}
				return h | holds(t.Underlying(), seen)
			}
			switch u := t.Underlying().(type) {
			case *types.Struct:
				switch {
				case obj.Name() == "positions":
					return h | hasPositions
				case partOf[obj.Name()] != "":
					return h | hasPart
				case transient[obj.Name()] != "":
					return h | hasTransient
				}
				return h // judged as a struct of its own
			case *types.Basic:
				if u.Info()&types.IsNumeric != 0 && namedInts[obj.Name()] == "" {
					return h | hasInt
				}
				return h
			case *types.Interface, *types.Signature:
				return h
			default:
				return h | holds(u, seen)
			}
		}
		return 0
	}
	for _, name := range names {
		tn, ok := scope.Lookup(name).(*types.TypeName)
		if !ok {
			continue
		}
		st, ok := tn.Type().Underlying().(*types.Struct)
		if !ok {
			continue
		}
		structs[name] = true
		if name == "positions" || partOf[name] != "" {
			continue
		}
		_, isTransient := transient[name]
		for i := 0; i < st.NumFields(); i++ {
			f := st.Field(i)
			key := name + "." + f.Name()
			h := holds(f.Type(), map[types.Type]bool{})
			if h&hasPositions != 0 && name != "Editor" {
				problems = append(problems, fmt.Sprintf("%s holds the editor's positions: only Editor does", key))
			}
			if h&hasPart != 0 {
				problems = append(problems, fmt.Sprintf("%s holds a struct that is part of positions (%s): only positions does", key, f.Type()))
			}
			if isTransient {
				continue
			}
			if h&hasTransient != 0 {
				problems = append(problems, fmt.Sprintf("%s keeps a struct that is listed as living within one call (%s)", key, f.Type()))
			}
			if h&(hasInt|hasPlace) == 0 {
				continue
			}
			if allowed[key] != "" {
				used[key] = true
				continue
			}
			what := "a number (" + f.Type().String() + "), which may be a buffer offset, a line number or a selection index"
			if h&hasPlace != 0 {
				what = "a place in the text or a revision (" + f.Type().String() + ")"
			}
			problems = append(problems, fmt.Sprintf("%s holds %s outside positions. If it is a place in the text, it belongs in positions (state.go), moved by advance. If it is not, say what it is in the allow-list of positions_test.go.", key, what))
		}
	}
	// and no variable of the package holds a place, nor a number that is
	// not listed (a package variable lives across every frame)
	for _, name := range names {
		v, ok := scope.Lookup(name).(*types.Var)
		if !ok {
			continue
		}
		h := holds(v.Type(), map[types.Type]bool{})
		switch {
		case h&(hasPlace|hasPositions|hasPart|hasTransient) != 0:
			problems = append(problems, fmt.Sprintf("the package variable %s holds a place in the text (%s)", name, v.Type()))
		case h&hasInt != 0 && allowed["var "+name] != "":
			used["var "+name] = true
		case h&hasInt != 0:
			problems = append(problems, fmt.Sprintf("the package variable %s holds a number (%s), which may be a buffer offset, a line number or a selection index kept across frames. If it is a place, it belongs in positions; if not, say what it is in the allow-list as \"var %s\".", name, v.Type(), name))
		}
	}
	return problems, used, structs
}
