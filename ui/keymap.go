package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The workspace's commands: every action a host may want to bind, show or
// run itself (Workspace.Run). Keys the editor's text view binds (motions,
// clipboard, undo) are not here: they are the view's keymap, one table per
// preset (Keymap.Text).
const (
	CmdComment         = "comment.add"       // comment on the selection, or the caret's line
	CmdCommentBox      = "comment.toggleBox" // open or close the comment at the caret
	CmdCommentEdit     = "comment.edit"      // edit the comment at the caret
	CmdCommentNext     = "comment.next"
	CmdCommentPrevious = "comment.previous"
	CmdCommentDelete   = "comment.delete" // the comment selected in the tray
	CmdSend            = "batch.send"
	CmdRetry           = "batch.retry"      // send the uncertain batch again
	CmdAbandon         = "batch.abandon"    // give the uncertain batch up
	CmdFilePane        = "pane.file"        // the keys to the file side (hosts; no key: cmd-alt-\ and the tabs cover it)
	CmdReviewPane      = "pane.review"      // the review's tab, shown with the keys
	CmdOtherSide       = "side.other"       // the keys to the other side, at its shown tab
	CmdTabNext         = "tab.next"         // the next tab of the focused side, round from the end
	CmdTabPrevious     = "tab.previous"     // the previous one
	CmdTabToSecond     = "tab.toSecondSide" // the shown tab to the second side, made if none (sides.go)
	CmdTabToFirst      = "tab.toFirstSide"  // the shown tab to the first side
	CmdTabSplit        = "tab.split"        // a file in the other side too (a second view); one of a kind moves
	CmdSplitTurn       = "split.turn"       // the second side to the right, or below
	CmdReviewReload    = "review.reload"
	CmdMarkReviewed    = "review.markReviewed" // the code view of the review
	CmdFoldItem        = "review.foldItem"     // fold what the caret is in (a review item, a results file or group), or open it (R69, job B)
	CmdFoldReviewed    = "review.foldReviewed" // fold everything, or open it all (the id is older than its meaning)
	// the presets' fold keys, one way each (R86: what VS Code and JetBrains
	// users know, or nothing)
	CmdFoldClose       = "fold.close"
	CmdFoldOpen        = "fold.open"
	CmdFoldCloseAll    = "fold.closeAll"
	CmdFoldOpenAll     = "fold.openAll"
	CmdFoldFile        = "review.foldFile"   // fold every item of the caret's file (R114)
	CmdUnfoldFile      = "review.unfoldFile" // open every item of the caret's file
	CmdItemToFile      = "review.toFile"     // the place at the caret, in the file pane
	CmdItemNext        = "review.nextItem"
	CmdItemPrevious    = "review.previousItem"
	CmdCallNext        = "review.nextInCallOrder" // the review's items in the order their code is called (callorder.go)
	CmdCallPrevious    = "review.previousInCallOrder"
	CmdReviewOrder     = "review.order"         // open the agent order list in a results tab (orderlist.go)
	CmdOldFollow       = "review.oldFollow"     // on or off: the old version beside the review follows the item the keys are on (oldversion.go)
	CmdOpenOld         = "review.openOld"       // the item's file as it was at the base, read-only, beside the review (oldversion.go)
	CmdShowGenerated   = "review.showGenerated" // the review's generated files as rows (hidden at first)
	CmdHideGenerated   = "review.hideGenerated" // the generated section as its row alone
	CmdShowTests       = "review.showTests"
	CmdHideTests       = "review.hideTests"
	CmdShowBinary      = "review.showBinary"
	CmdHideBinary      = "review.hideBinary"
	CmdOrderByCalls    = "review.orderByCalls" // each section of the review in call order, its changed types first, then a file's items together (layout.go)
	CmdOrderDefault    = "review.orderDefault" // the review in rank order (the default is call order: layout.go)
	CmdShowBackground  = "open.showBackground" // show the file an Open put in the background
	CmdFollow          = "reference.follow"    // go to the PATH:LINE (definition) under the caret
	CmdFollowElsewhere = "reference.followElsewhere"
	CmdDefinition      = "definition.go"        // go to the definition of the name at the caret (also cmd-click)
	CmdReferences      = "references.find"      // every reference to the name at the caret (definition.go)
	CmdImplementations = "implementations.find" // its implementations, or the interfaces it implements (gopls)
	CmdAllow           = "agent.allow"          // answer the agent's oldest question: allow once
	CmdDeny            = "agent.deny"
	CmdSave            = "file.save"
	CmdTabClose        = "tab.close"        // close the focused side's shown tab (R82)
	CmdFind            = "find.open"        // find in the file, or in the multibuffer (find.go)
	CmdFindNext        = "find.next"        // the next match of the last query
	CmdGoToLine        = "goto.line"        // go to a line, or line:column, of the file (gotoline.go)
	CmdFindPrevious    = "find.previous"    // the previous one
	CmdSearch          = "search.open"      // search across files (search.go)
	CmdQuickOpen       = "quickopen.open"   // open a file by name (quickopen.go)
	CmdNewFile         = "file.new"         // a new file at a path asked for (newfile.go)
	CmdOutline         = "outline.show"     // the file's top-level declarations, at the header's last crumb (outline.go)
	CmdSymbolFile      = "symbol.file"      // go to a Go declaration in the current file (symbol.go)
	CmdSymbolWorkspace = "symbol.workspace" // go to a Go declaration across the workspace (symbol.go)
	CmdRename          = "symbol.rename"    // rename Go symbol via gopls (rename.go)
	CmdKeysList        = "keys.list"        // the Keys tab: every key of the live keymap (keystab.go)
	CmdReplace         = "find.replace"     // find with a replace line (replace.go)
	CmdReplaceInFiles  = "search.replace"   // replace across files (replace_files.go)
	// an excerpt of a multibuffer (or of the review's code view) with the
	// caret: the head cells' actions, by key (note 06 plan, step 6)
	CmdExcerptAbove  = "excerpt.expandAbove" // more lines above
	CmdExcerptBelow  = "excerpt.expandBelow" // more lines below
	CmdExcerptShrink = "excerpt.shrink"      // fewer lines on each side
	CmdExcerptZoom   = "excerpt.zoom"        // the whole file in place, or back
	// a multibuffer: its excerpt's file whole in its place, and back to the
	// exact place (R51(4))
	CmdMbEnter = "mb.enterFile"
	// CmdMbBack is back: its row is the multibuffer's back's, which
	// became nav.back (one command, one history); "mb.back", its old id,
	// a host's Bind or Run still names (aliases)
	CmdMbBack = CmdNavBack
	// back and forward through the places jumped from and to (nav.go)
	CmdNavBack     = "nav.back"
	CmdNavForward  = "nav.forward"
	CmdTabReopen   = "tab.reopen"         // the most recently closed file tab again (nav.go)
	CmdMarkdownRaw = "markdown.toggleRaw" // toggle Markdown Prose Mode <-> Raw Source Mode on the active tab
	// the caret to the next or previous place the review shows as changed
	// in the file (changemarks.go), round from the end
	CmdChangeNext     = "file.nextChange"
	CmdChangePrevious = "file.prevChange"
	CmdToggleRemoved  = "file.toggleRemoved" // toggle removed lines at the caret (removedlines.go)
	CmdToggleBlame    = "git.toggleBlame"    // toggle inline git blame on the caret's line (blame.go)

	CmdToggleTabMarks = "view.toggleTabMarks" // every code view's tab marks on or off (Config.TabMarks)
)

// Preset is a base keymap a host picks for the embedded editor (R47: VS
// Code and JetBrains are the first-class ones). Every preset leaves out the
// keys harnesses keep for themselves (cmd-K, cmd-1..9, cmd-alt-1..9; "cmd"
// is Ctrl off macOS), and every key the text view binds.
type Preset uint8

const (
	PresetVSCode Preset = iota
	PresetJetBrains
)

func (p Preset) String() string {
	switch p {
	case PresetVSCode:
		return "vscode"
	case PresetJetBrains:
		return "jetbrains"
	}
	return fmt.Sprintf("Preset(%d)", uint8(p))
}

// cmdDef is one command: its title and its keys in each keymap (R86, the
// key table of 2026-11-24). The standalone keymap is the VS Code one
// (vscode), except where standalone is set: cmd-K comments, and the fold
// rows (the tabs manager's: dt's toggles). Every keymap matches exactly.
type cmdDef struct {
	id, title  string
	jetbrains  []string
	vscode     []string
	standalone []string // nil: the VS Code keys
}

// none is a preset's list for a command it gives no key (R86).
var none = []string{}

// commandTable is the commands in the order they are listed. A key is one
// command's in a keymap, except reference.follow's, which is
// definition.go's too (sharedKey): the one press goes to the PATH:LINE
// under the caret, else to the definition of the name there.
var commandTable = []cmdDef{
	{CmdComment, "Comment on selection", []string{"ctrl-alt-C", "alt-F8"}, []string{"ctrl-alt-C", "alt-F8"}, []string{"cmd-K", "ctrl-alt-C"}},
	{CmdCommentBox, "Toggle comment at cursor", []string{"ctrl-alt-K"}, []string{"ctrl-alt-K"}, nil},
	{CmdCommentEdit, "Edit comment at cursor", []string{"ctrl-alt-shift-K"}, []string{"ctrl-alt-shift-K"}, nil},
	{CmdCommentNext, "Next comment", []string{"ctrl-alt-J"}, []string{"ctrl-alt-J"}, nil},
	{CmdCommentPrevious, "Previous comment", []string{"ctrl-alt-shift-J"}, []string{"ctrl-alt-shift-J"}, nil},
	{CmdCommentDelete, "Delete selected comment", []string{"cmd-alt-shift-backspace"}, []string{"cmd-alt-shift-backspace"}, nil},
	{CmdSend, "Send comments to agent", []string{"ctrl-alt-enter"}, []string{"ctrl-alt-enter"}, nil},
	{CmdRetry, "Resend uncertain batch", []string{"ctrl-alt-shift-enter"}, []string{"ctrl-alt-shift-enter"}, nil},
	{CmdAbandon, "Abandon uncertain batch", []string{"cmd-alt-backspace"}, []string{"ctrl-alt-shift-backspace"}, nil},
	{CmdFilePane, "Focus file pane", none, none, none}, // no key on purpose: cmd-alt-\ and the tabs (tabs-a)
	{CmdReviewPane, "Focus review pane", []string{"cmd-alt-R"}, []string{"cmd-alt-R"}, nil},
	{CmdOtherSide, "Switch pane", []string{"alt-tab"}, []string{"cmd-alt-\\"}, nil},
	{CmdTabNext, "Next tab", []string{"cmd-shift-]"}, []string{"cmd-shift-]"}, nil},
	{CmdTabPrevious, "Previous tab", []string{"cmd-shift-["}, []string{"cmd-shift-["}, nil},
	{CmdTabToSecond, "Move tab to second pane", []string{"ctrl-cmd-right"}, []string{"ctrl-cmd-right"}, nil}, // the tabs manager's rows (job D), as they set them
	{CmdTabToFirst, "Move tab to first pane", []string{"ctrl-cmd-left"}, []string{"ctrl-cmd-left"}, nil},
	{CmdTabSplit, "Split tab to other pane", []string{"cmd-\\"}, []string{"cmd-\\"}, nil},
	{CmdSplitTurn, "Toggle split orientation", none, none, []string{"cmd-alt-shift-\\"}}, // VS Code's is chorded on cmd-K (reserved)
	{CmdReviewReload, "Reload review", []string{"ctrl-alt-L"}, []string{"ctrl-alt-L"}, nil},
	{CmdMarkReviewed, "Mark reviewed", []string{"ctrl-alt-E"}, []string{"ctrl-alt-E"}, nil},
	// one fold command, and all/none, standalone; the presets fold and open
	// one way per key instead (R86; ui/DECISIONS.md, "Results lists: groups
	// and folds"). The tabs manager's rows, exactly (keys-fix keeps them)
	{CmdFoldItem, "Toggle fold on item", none, none, none},       // no key: cmd-alt-F is replace (keys-replace, tabs manager's yes)
	{CmdFoldReviewed, "Toggle fold all items", none, none, none}, // no key: standalone folds as VS Code does
	{CmdFoldClose, "Fold", []string{"cmd-minus"}, []string{"cmd-alt-["}, nil},
	{CmdFoldOpen, "Unfold", []string{"cmd-="}, []string{"cmd-alt-]"}, nil},
	{CmdFoldCloseAll, "Fold All", []string{"cmd-shift-minus"}, []string{"cmd-alt-shift-["}, nil},
	{CmdFoldOpenAll, "Unfold All", []string{"cmd-shift-="}, []string{"cmd-alt-shift-]"}, nil},
	// every item of a file folds or opens (R114): JetBrains' collapse and
	// expand recursively; VS Code's are chorded on cmd-K (reserved): none
	{CmdFoldFile, "Fold file", []string{"cmd-alt-minus"}, none, none},
	{CmdUnfoldFile, "Unfold file", []string{"cmd-alt-="}, none, none},
	// a section of the review as its row alone, or its rows (hidesections.go):
	// no key in any preset
	{CmdShowGenerated, "Show Generated Files", none, none, none},
	{CmdHideGenerated, "Hide Generated Files", none, none, none},
	{CmdShowTests, "Show Test Files", none, none, none},
	{CmdHideTests, "Hide Test Files", none, none, none},
	{CmdShowBinary, "Show Binary Files", none, none, none},
	{CmdHideBinary, "Hide Binary Files", none, none, none},
	{CmdOrderByCalls, "Order Review by Calls", none, none, none}, // no key in any preset
	{CmdOrderDefault, "Order Review by Rank", none, none, none},
	{CmdItemToFile, "Open location in file", []string{"cmd-alt-G"}, []string{"cmd-alt-G"}, nil},
	{CmdItemNext, "Next review item", []string{"ctrl-alt-shift-down"}, []string{"alt-F5"}, nil},
	{CmdItemPrevious, "Previous review item", []string{"ctrl-alt-shift-up"}, []string{"alt-shift-F5"}, nil},
	// alt-F6: free in both IDEs (neither has a call-order step; JetBrains'
	// ctrl-shift-down is Next Method, within a file); beside VS Code's
	// alt-F5 item step
	{CmdCallNext, "Next in Call Order", []string{"alt-F6"}, []string{"alt-F6"}, nil},
	{CmdCallPrevious, "Previous in Call Order", []string{"alt-shift-F6"}, []string{"alt-shift-F6"}, nil},
	{CmdReviewOrder, "Review Order", none, none, none},
	{CmdOpenOld, "Open Old Version", none, none, none},
	{CmdOldFollow, "Old Version Follows Review", none, none, none},
	{CmdShowBackground, "Show background-opened file", []string{"ctrl-alt-shift-O"}, []string{"ctrl-alt-shift-O"}, nil},
	{CmdFollow, "Go to reference under cursor", []string{"cmd-B"}, []string{"F12", "alt-enter"}, nil},
	{CmdFollowElsewhere, "Open reference in other pane", []string{"alt-shift-enter"}, []string{"alt-shift-enter"}, nil},
	{CmdDefinition, "Go to definition", []string{"cmd-B"}, []string{"F12"}, nil},
	{CmdReferences, "Find references", []string{"alt-F7"}, []string{"shift-F12"}, nil}, // the nav managers' rows, as they set them (R86: each IDE's own)
	{CmdImplementations, "Find implementations", []string{"cmd-alt-B"}, []string{"cmd-F12"}, []string{"cmd-alt-B"}},
	{CmdAllow, "Allow agent request once", []string{"ctrl-alt-Y"}, []string{"ctrl-alt-Y"}, nil},
	{CmdDeny, "Deny agent request", []string{"ctrl-alt-shift-N"}, []string{"ctrl-alt-shift-N"}, nil},
	{CmdSave, "Save", []string{"cmd-S"}, []string{"cmd-S"}, nil}, // the shown file, in every keymap (JetBrains' Save All: the front's fallback, 2026-11-24)
	{CmdTabClose, "Close tab", []string{"cmd-W"}, []string{"cmd-W"}, nil},
	{CmdFind, "Find in file", []string{"cmd-F"}, []string{"cmd-F"}, nil},
	{CmdFindNext, "Next match", []string{"cmd-G"}, []string{"cmd-G"}, nil},
	{CmdSearch, "Search across files", []string{"cmd-shift-F"}, []string{"cmd-shift-F"}, nil},
	{CmdGoToLine, "Go to line", []string{"cmd-L"}, []string{"ctrl-G"}, nil},
	{CmdFindPrevious, "Previous match", []string{"cmd-shift-G"}, []string{"cmd-shift-G", "shift-F3"}, nil},
	{CmdQuickOpen, "Quick open file", []string{"cmd-shift-O", "cmd-E"}, []string{"cmd-P"}, nil},      // jetbrains' cmd-E (recent files): quick open lists the recent ones first
	{CmdNewFile, "New File", []string{"cmd-N"}, []string{"cmd-N"}, nil},                              // written by its first save, never before
	{CmdOutline, "Go to symbol in file", nil, nil, nil},                                              // the tabs manager's rows: header crumb dropdown
	{CmdSymbolFile, "Go to symbol in file", []string{"cmd-F12"}, []string{"cmd-shift-O"}, nil},       // R86: JetBrains cmd-F12, VS Code & standalone cmd-shift-O
	{CmdSymbolWorkspace, "Go to symbol in workspace", []string{"cmd-alt-O"}, []string{"cmd-T"}, nil}, // R86: JetBrains cmd-alt-O, VS Code & standalone cmd-T
	{CmdRename, "Rename symbol", []string{"shift-F6"}, []string{"F2"}, nil},                          // R86: JetBrains shift-F6, VS Code & standalone F2
	{CmdKeysList, "Show keybindings", []string{"cmd-alt-shift-/"}, []string{"cmd-shift-/"}, nil},     // jetbrains' cmd-shift-/ is block comment (R86)
	{CmdExcerptAbove, "Show more lines above excerpt", []string{"ctrl-alt-up"}, []string{"ctrl-alt-up"}, nil},
	{CmdExcerptBelow, "Show more lines below excerpt", []string{"ctrl-alt-down"}, []string{"ctrl-alt-down"}, nil},
	{CmdExcerptShrink, "Show fewer lines around excerpt", []string{"ctrl-alt-shift-minus"}, []string{"cmd-alt-minus"}, nil},
	{CmdExcerptZoom, "Toggle full file in place", []string{"ctrl-alt-shift-="}, []string{"cmd-alt-="}, nil},
	{CmdMbEnter, "Open full file in place", []string{"F4"}, []string{"cmd-alt-shift-enter"}, nil},
	{CmdNavBack, "Navigate back", []string{"cmd-[", "cmd-alt-left"}, []string{"ctrl-minus"}, nil}, // was mb.back (keys-nav)
	{CmdNavForward, "Navigate forward", []string{"cmd-]", "cmd-alt-right"}, []string{"ctrl-shift-minus"}, nil},
	{CmdTabReopen, "Reopen closed tab", none, []string{"cmd-shift-T"}, nil},                            // JetBrains has no key for it (cmd-shift-T is Go to Test)
	{CmdReplace, "Replace in file", []string{"cmd-R"}, []string{"cmd-alt-F"}, nil},                     // R86: each IDE's own; standalone is VS Code's
	{CmdReplaceInFiles, "Replace across files", []string{"cmd-shift-R"}, []string{"cmd-shift-H"}, nil}, // R86: JetBrains cmd-shift-R, VS Code & standalone cmd-shift-H
	{CmdMarkdownRaw, "Toggle Markdown raw source", []string{"ctrl-alt-M"}, []string{"ctrl-alt-M"}, nil},
	{CmdChangeNext, "Next Change", []string{"alt-F3"}, []string{"alt-F3"}, nil}, // VS Code's own (dirty diff); JetBrains' ctrl-alt-shift-down is review.nextItem here
	{CmdChangePrevious, "Previous Change", []string{"alt-shift-F3"}, []string{"alt-shift-F3"}, nil},
	{CmdToggleRemoved, "Toggle removed lines", none, none, none},
	{CmdToggleBlame, "Toggle Git Blame", []string{"ctrl-alt-B"}, []string{"ctrl-alt-B"}, nil},
	{CmdToggleTabMarks, "Toggle Tab Marks", none, none, none},
}

// sharedKey is the one pair of commands that share keys: a key of
// reference.follow that definition.go has too goes to the definition when
// no PATH:LINE is under the caret (Workspace.key). JetBrains' cmd-B opens
// a path under the caret and goes to a declaration otherwise; VS Code's
// F12 the same with its links.
var sharedKey = [2]string{CmdFollow, CmdDefinition}

// CommandInfo names a command.
type CommandInfo struct{ ID, Title string }

// Commands lists the workspace's commands.
func Commands() []CommandInfo {
	out := make([]CommandInfo, len(commandTable))
	for i, c := range commandTable {
		out[i] = CommandInfo{c.id, c.title}
	}
	return out
}

// commandTitle is command id's title in the command table, "" for none.
func commandTitle(id string) string {
	for _, c := range commandTable {
		if c.id == id {
			return c.title
		}
	}
	return ""
}

// aliases are commands' old names, still taken by Bind and Run.
var aliases = map[string]string{"mb.back": CmdNavBack}

// retired are commands that were ours and are gone. A host's Bind that
// names one still loads: the binding does nothing and Keymap.Retired lists
// it, so a host keymap written for an older editor keeps working after an
// update. An id that was never ours stays an error.
var retired = []string{
	"review.showUnread", // jump to unread rows; review "seen" removed by R115
}

// CommandName is command id's name now: an old name (mb.back) gives the
// command it became (nav.back), any other id itself.
func CommandName(id string) string { return canonical(id) }

// canonical is id's name now.
func canonical(id string) string {
	if c, ok := aliases[id]; ok {
		return c
	}
	return id
}

func knownCommand(id string) bool {
	id = canonical(id)
	return slices.ContainsFunc(commandTable, func(c cmdDef) bool { return c.id == id })
}

// Keymap is the keys of the workspace's commands: each command's keys, the
// first the one the key strip shows. The zero value binds nothing.
type Keymap struct {
	keys map[string][]port.Stroke
	lost []string // the text view's keys the host keeps (Lost)
	// text is the text view's table that goes with these keys (Text):
	// every editor's key layer is built from the live keymap's (keys.go)
	text view.Source
	// zoom is the window's size keys: larger, smaller, the start; nil in a
	// host (the size is the host's)
	zoom []port.Stroke
	// retired is the host's Bind entries naming a retired command, sorted
	retired []string
}

// Keys is the keys of command id (nil: none).
func (k Keymap) Keys(id string) []port.Stroke { return k.keys[id] }

// Command is the command s runs, or "": the first in the table with s
// among its keys (reference.follow before definition.go: sharedKey).
func (k Keymap) Command(s port.Stroke) string {
	for _, c := range commandTable {
		if k.Has(c.id, s) {
			return c.id
		}
	}
	return ""
}

// Has reports whether s is one of command id's keys.
func (k Keymap) Has(id string, s port.Stroke) bool {
	return slices.ContainsFunc(k.keys[id], func(b port.Stroke) bool { return SameKey(b, s) })
}

// IsRetired reports whether id is a command that was ours and is gone
// (retired): Bind and Run take it and it does nothing.
func IsRetired(id string) bool { return slices.Contains(retired, id) }

// Retired lists the host's bindings of commands the editor no longer has
// (retired): each binds nothing. Nil: none.
func (k Keymap) Retired() []string { return slices.Clone(k.retired) }

// Unbound lists the commands without a key, in table order; one that no
// keymap gives a key (run from the palette only, as outline.show in v1)
// is not listed.
func (k Keymap) Unbound() []string {
	var out []string
	for _, c := range commandTable {
		if len(k.keys[c.id]) == 0 && (c.standalone != nil || c.vscode != nil || c.jetbrains != nil) {
			out = append(out, c.id)
		}
	}
	return out
}

// Lost lists the text view's own keys the host keeps (its reserved keys
// that are editing essentials: TextKey), each as "cmd-Z (edit.undo)" or
// "A (typing)": with the host's keymap live those edits do not reach the
// text. Nil when the host keeps none.
func (k Keymap) Lost() []string { return slices.Clone(k.lost) }

func mustKeys(specs []string) []port.Stroke {
	var out []port.Stroke
	for _, s := range specs {
		st, ok := ParseKey(s)
		if !ok {
			panic("ui: bad key in the command table: " + s)
		}
		out = append(out, st)
	}
	return out
}

// StandaloneKeymap is the keys of the editor in a window of its own (dt
// without -keys), and of an embedded editor whose host turned capture on:
// the VS Code preset's, commands and text view (R86, the front's ruling B
// of 2026-11-24), with the window's own: cmd-K comments (first, the
// strip's), the fold toggles cmd-alt-F / cmd-alt-shift-F (the tabs
// manager's rows), cmd-= / cmd-- / cmd-0 the size.
// Its keys match exactly, as the presets' do.
func StandaloneKeymap() Keymap {
	k := Keymap{keys: map[string][]port.Stroke{}}
	for _, c := range commandTable {
		specs := c.standalone
		if specs == nil {
			specs = c.vscode
		}
		k.keys[c.id] = mustKeys(specs)
	}
	k.text = withSave(view.VSCodeKeymap, k.keys[CmdSave])
	k.zoom = mustKeys([]string{"cmd-=", "cmd-minus", "cmd-0"})
	return k
}

// PresetKeymap is preset p's keys, and its text view's (Text), before the
// host's changes.
func PresetKeymap(p Preset) Keymap {
	k := Keymap{keys: map[string][]port.Stroke{}}
	for _, c := range commandTable {
		specs := c.vscode
		if p == PresetJetBrains {
			specs = c.jetbrains
		}
		k.keys[c.id] = mustKeys(specs)
	}
	k.text = withSave(textSource(p), k.keys[CmdSave])
	return k
}

// HostKeymap is the keymap of an embedded editor: preset p, with bind
// giving commands their keys instead of the preset's (an empty list
// unbinds the command), and no key in reserved (the host keeps those; a
// preset key there is dropped). bind names workspace commands (Commands)
// and the text view's bindable commands (TextCommands: "edit.indent",
// "select.addNextOccurrence"...), which change the text view's table of
// the preset. A key bind gives a command is taken from any command of the
// same kind the preset gave it to. It is an error to name an unknown
// command or one of the text view's essential ones, a key the host keeps,
// one key for two commands, one of the text view's essential keys
// (TextKey of this preset: undo, the clipboard, enter, a character...):
// commands run before the view, so the edit would be gone; or a key one
// kind of command holds for the other kind (a workspace command onto the
// text view's cmd-D, a text command onto a workspace command's key): one
// press would have two meanings. There is no override; a host that wants
// such a key for itself reserves it, and Keymap.Lost lists it.
func HostKeymap(p Preset, bind map[string][]port.Stroke, reserved []port.Stroke) (Keymap, error) {
	if p != PresetVSCode && p != PresetJetBrains {
		return Keymap{}, fmt.Errorf("keymap: unknown preset %v", p)
	}
	k := PresetKeymap(p)
	if len(bind) > 0 { // an old name binds the command it is now
		named := make(map[string][]port.Stroke, len(bind))
		for id, ks := range bind {
			if slices.Contains(retired, id) {
				k.retired = append(k.retired, id)
				continue
			}
			c := canonical(id)
			if _, twice := named[c]; twice {
				return Keymap{}, fmt.Errorf("keymap: %s and %s are one command (%s): bind one", id, c, c)
			}
			named[c] = ks
		}
		bind = named
		sort.Strings(k.retired)
	}
	ids := make([]string, 0, len(bind))
	for id := range bind {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	isReserved := func(s port.Stroke) bool {
		return slices.ContainsFunc(reserved, func(r port.Stroke) bool { return SameKey(r, s) })
	}
	var taken []port.Stroke // the keys bind gives
	owner := func(s port.Stroke) int {
		return slices.IndexFunc(taken, func(t port.Stroke) bool { return SameKey(t, s) })
	}
	var owners []string
	// ownerKind is whether a Bind of the same kind (workspace or text) as
	// ws gives s: only those take a key from a preset's command
	ownerKind := func(s port.Stroke, ws bool) bool {
		i := owner(s)
		return i >= 0 && knownCommand(owners[i]) == ws
	}
	for _, id := range ids {
		if !knownCommand(id) && !slices.Contains(textBindable, id) {
			if textCommand(k.text, id) {
				return Keymap{}, fmt.Errorf("keymap: %s is the text view's own editing; its keys are not the host's to bind", id)
			}
			return Keymap{}, fmt.Errorf("keymap: no command %q", id)
		}
		for _, s := range bind[id] {
			if isReserved(s) {
				return Keymap{}, fmt.Errorf("keymap: %s on %s, which the host keeps", id, KeyString(s))
			}
			if what, ok := k.TextKey(s); ok {
				return Keymap{}, fmt.Errorf("keymap: %s on %s, the text view's own key (%s)", id, KeyString(s), what)
			}
			if i := owner(s); i >= 0 && owners[i] != id {
				return Keymap{}, fmt.Errorf("keymap: %s on both %s and %s", KeyString(s), owners[i], id)
			}
			if !knownCommand(id) && !viewSpellable(s) {
				return Keymap{}, fmt.Errorf("keymap: %s on %s: the text view cannot bind that key", id, KeyString(s))
			}
			taken, owners = append(taken, s), append(owners, id)
		}
	}
	// the workspace's commands
	for _, c := range commandTable {
		if b, ok := bind[c.id]; ok {
			k.keys[c.id] = slices.Clone(b)
			continue
		}
		k.keys[c.id] = slices.DeleteFunc(k.keys[c.id], func(s port.Stroke) bool { return ownerKind(s, true) || isReserved(s) })
	}
	// the text view's: a key bind gives, or the host keeps, leaves the
	// bindable commands; the essential ones keep theirs (Lost)
	text := view.Source{Name: k.text.Name}
	for _, b := range k.text.Bindings {
		if slices.Contains(textBindable, b.Command) {
			if _, ok := bind[b.Command]; ok {
				continue
			}
			if f := strings.Fields(b.Keys); len(f) == 1 {
				if s, ok := ParseKey(viewToKey(f[0])); ok && (ownerKind(s, false) || isReserved(s)) {
					continue
				}
			}
		}
		text.Bindings = append(text.Bindings, b)
	}
	for _, id := range ids {
		if knownCommand(id) {
			continue
		}
		for _, s := range bind[id] {
			text.Bindings = append(text.Bindings, view.Binding{Keys: keyToView(s), Command: id})
		}
	}
	k.text = withSave(text, k.keys[CmdSave])
	// one press, one meaning: a key bind gives one kind of command that the
	// other kind holds
	for i, s := range taken {
		if knownCommand(owners[i]) {
			if what, ok := textBound(k.text, s); ok && what != "file.save" {
				return Keymap{}, fmt.Errorf("keymap: %s on %s, the text view's %s", owners[i], KeyString(s), what)
			}
		} else if id := k.Command(s); id != "" {
			return Keymap{}, fmt.Errorf("keymap: %s on %s, the key of %s", owners[i], KeyString(s), id)
		}
	}
	if _, err := view.NewKeymapLayer(k.text); err != nil {
		return Keymap{}, fmt.Errorf("keymap: the text view's keys: %w", err)
	}
	for _, r := range reserved {
		if what, ok := k.TextKey(r); ok {
			k.lost = append(k.lost, fmt.Sprintf("%s (%s)", KeyString(r), what))
		}
	}
	return k, nil
}

// WindowKeymap is the keys of a window of its own under preset p (dt
// -keys): the preset's commands and text view, plus the window's extras
// that do not clash with them: cmd-K comments (first, the strip's), and
// the size keys (cmd-= / cmd-- / cmd-0; under JetBrains, where cmd-= and
// cmd-minus are its fold keys, ctrl-alt-= / minus / 0: its own IDE zoom
// keys, which mean what they mean here; ctrl-alt-shift-= and minus are its
// excerpts' zoom and shrink).
func WindowKeymap(p Preset) (Keymap, error) {
	if p != PresetVSCode && p != PresetJetBrains {
		return Keymap{}, fmt.Errorf("keymap: unknown preset %v", p)
	}
	k := PresetKeymap(p)
	k.keys[CmdComment] = append(mustKeys([]string{"cmd-K"}), k.keys[CmdComment]...)
	k.zoom = mustKeys([]string{"cmd-=", "cmd-minus", "cmd-0"})
	if p == PresetJetBrains {
		k.zoom = mustKeys([]string{"ctrl-alt-=", "ctrl-alt-minus", "ctrl-alt-0"})
	}
	return k, nil
}

// KeyString spells s as ParseKey reads it and the key strip shows it:
// "cmd-shift-K", "alt-enter", "F2", "cmd-minus", "pageup".
func KeyString(s port.Stroke) string {
	var b strings.Builder
	for _, m := range [...]struct {
		m port.Mods
		n string
	}{{port.ModCtrl, "ctrl-"}, {port.ModCmd, "cmd-"}, {port.ModAlt, "alt-"}, {port.ModShift, "shift-"}} {
		if s.Mods&m.m != 0 {
			b.WriteString(m.n)
		}
	}
	switch {
	case s.Key == port.KeyRune && s.Rune == ' ':
		b.WriteString("space")
	case s.Key == port.KeyRune && s.Rune == '-':
		b.WriteString("minus")
	case s.Key == port.KeyRune:
		b.WriteRune(unicode.ToUpper(s.Rune))
	default:
		b.WriteString(keyString[s.Key])
		if keyString[s.Key] == "" {
			b.WriteString("?")
		}
	}
	return b.String()
}

var keyString = map[port.Key]string{
	port.KeyEnter: "enter", port.KeyEscape: "esc", port.KeyTab: "tab", port.KeyBackspace: "backspace",
	port.KeyDelete: "delete", port.KeyLeft: "left", port.KeyRight: "right", port.KeyUp: "up",
	port.KeyDown: "down", port.KeyHome: "home", port.KeyEnd: "end", port.KeyPageUp: "pageup",
	port.KeyPageDown: "pagedown", port.KeyF1: "F1", port.KeyF2: "F2", port.KeyF3: "F3", port.KeyF4: "F4",
	port.KeyF5: "F5", port.KeyF6: "F6", port.KeyF7: "F7", port.KeyF8: "F8", port.KeyF9: "F9",
	port.KeyF10: "F10", port.KeyF11: "F11", port.KeyF12: "F12",
}

// ---------------------------------------------------------------- the text view's keys

// Each keymap carries the text view's table it goes with (Keymap.text):
// view.VSCodeKeymap standalone and in the VS Code preset,
// view.JetBrainsKeymap in JetBrains' (R86), with the host's Bind applied. Its essential keys are
// no command's (HostKeymap refuses a Bind onto one; there is no override:
// a host wanting one of them for itself lists it in its Shortcuts and
// Keymap.Lost reports what the text lost).

// textFamilies is the text view's command families whose keys are the
// essentials of editing text: moving and selecting (arrows, home, end,
// page keys, select all), deleting (backspace, delete), newline, tab and
// indent, undo and redo, the clipboard. The commands in textBindable are
// not essential.
var textFamilies = []string{"cursor.", "select.", "delete.", "edit.", "clipboard."}

// textBindable is the text view's commands a host may give other keys or
// none (Keymap.Bind, by these ids): the ones a preset may leave without a
// key (R86), and the file's. Every other text command is essential: its
// keys are the text's (TextKey). file.save is not here: it is the
// workspace's save command (CmdSave), whose keys the text view's follows.
var textBindable = []string{
	"select.addNextOccurrence", "select.addCursorAbove", "select.addCursorBelow",
	"select.expand", "select.shrink", "select.allOccurrences", "cursor.matchingBracket",
	"edit.indent", "edit.toggleComment", "delete.lineStartHard", "delete.lineEnd",
	"file.saveOverwrite", "file.reload", "file.overwriteInPlace",
	// the line commands (view.LineCommands)
	"edit.moveLineUp", "edit.moveLineDown", "edit.duplicate", "edit.copyLineUp", "edit.copyLineDown",
	"edit.deleteLine", "edit.insertLineBelow", "edit.insertLineAbove",
}

// TextCommands lists the text view's commands a host may bind (Bind).
func TextCommands() []string { return slices.Clone(textBindable) }

// fileExtras is the file pane's keys above the text view's where the demo
// is (Config.Poke: the stand-in agent): the wrap toggle. Elsewhere (a
// host, dt -agent host) there is none, and a Bind onto cmd-alt-Z acts.
var fileExtrasKey, _ = ParseKey("cmd-alt-Z")

var fileExtras = view.Source{Name: "ui", Bindings: []view.Binding{
	{Keys: "cmd-alt-z", Command: "view.toggleWrap"},
}}

// textSource is the text view's table of preset p, before the host's
// changes: its file.save follows the workspace's save key.
func textSource(p Preset) view.Source {
	if p == PresetJetBrains {
		return view.JetBrainsKeymap
	}
	return view.VSCodeKeymap
}

// withSave is src with file.save on keys (the workspace's save command's)
// and nowhere else.
func withSave(src view.Source, keys []port.Stroke) view.Source {
	out := view.Source{Name: src.Name}
	for _, b := range src.Bindings {
		if b.Command != "file.save" {
			out.Bindings = append(out.Bindings, b)
		}
	}
	for _, s := range keys {
		if viewSpellable(s) {
			out.Bindings = append(out.Bindings, view.Binding{Keys: keyToView(s), Command: "file.save"})
		}
	}
	return out
}

// keyToView spells s as the view's keymap reads it.
func keyToView(s port.Stroke) string {
	k := KeyString(s)
	switch {
	case strings.HasSuffix(k, "esc"):
		k += "ape"
	case strings.HasSuffix(k, "minus"):
		k = strings.TrimSuffix(k, "minus") + "-"
	}
	return strings.ToLower(k)
}

// viewToKey spells a stroke of the view's keymap as ParseKey reads it.
func viewToKey(v string) string {
	if strings.HasSuffix(v, "escape") {
		return strings.TrimSuffix(v, "ape")
	}
	return v
}

// viewSpellable reports whether the view's keymap can name s (it splits a
// sequence at blanks: no space key).
func viewSpellable(s port.Stroke) bool {
	return !(s.Key == port.KeyRune && unicode.IsSpace(s.Rune))
}

func textFamily(cmd string) bool {
	return slices.ContainsFunc(textFamilies, func(p string) bool { return strings.HasPrefix(cmd, p) })
}

// textCommand reports whether src binds command id anywhere.
func textCommand(src view.Source, id string) bool {
	return slices.ContainsFunc(src.Bindings, func(b view.Binding) bool { return b.Command == id })
}

// textBound is the command src runs on the single stroke s, any command.
func textBound(src view.Source, s port.Stroke) (string, bool) {
	for _, b := range src.Bindings {
		f := strings.Fields(b.Keys)
		if len(f) != 1 {
			continue
		}
		if t, ok := ParseKey(viewToKey(f[0])); ok && SameKey(t, s) {
			return b.Command, true
		}
	}
	return "", false
}

// textKeyIn reports what src does with s when s is one of its essential
// keys: typing (a character key, with Shift or Option or neither: Option
// types characters on macOS) or the command it runs ("edit.undo",
// "clipboard.paste", "edit.newline", "cursor.charLeft").
func textKeyIn(src view.Source, s port.Stroke) (string, bool) {
	if s.Key == port.KeyRune && s.Mods&(port.ModCmd|port.ModCtrl) == 0 {
		return "typing", true
	}
	if s.Key == port.KeyEnter && s.Mods == port.ModShift {
		return "edit.newline", true // the comment box's new line in every table (keys.go, commentSource)
	}
	for _, b := range src.Bindings {
		f := strings.Fields(b.Keys)
		if len(f) != 1 || !textFamily(b.Command) || slices.Contains(textBindable, b.Command) {
			continue
		}
		t, ok := ParseKey(viewToKey(f[0]))
		if !ok {
			panic("ui: cannot read the text view's key " + b.Keys)
		}
		if SameKey(t, s) {
			return b.Command, true
		}
	}
	return "", false
}

// TextKey reports what the standalone text view (VS Code's table) does
// with s when s is one of its essential keys (textKeyIn); Keymap.TextKey is
// a keymap's own.
func TextKey(s port.Stroke) (string, bool) { return textKeyIn(view.VSCodeKeymap, s) }

// TextKey reports what k's text view does with s when s is one of its
// essential keys (textKeyIn).
func (k Keymap) TextKey(s port.Stroke) (string, bool) { return textKeyIn(k.Text(), s) }

// Text is the text view's table that goes with k.
func (k Keymap) Text() view.Source {
	if k.text.Name == "" {
		return view.VSCodeKeymap
	}
	return k.text
}

// startsSequence reports whether s is the first stroke of one of k's text
// view's key sequences ("cmd-K" of "cmd-K cmd-S").
func (k Keymap) startsSequence(s port.Stroke) bool {
	for _, b := range k.Text().Bindings {
		if f := strings.Fields(b.Keys); len(f) > 1 {
			if t, ok := ParseKey(viewToKey(f[0])); ok && SameKey(t, s) {
				return true
			}
		}
	}
	return false
}

// zoomStep is what the window's size key s asks (view.ZoomKey's key for
// it: '=', '-' or '0'); ok is false for any other key or none.
func (k Keymap) zoomStep(s port.Stroke) (port.Stroke, bool) {
	for i, z := range k.zoom {
		if SameKey(z, s) {
			return port.Stroke{Key: port.KeyRune, Rune: rune("=-0"[i]), Mods: port.ModCmd}, true
		}
	}
	return port.Stroke{}, false
}

// ---------------------------------------------------------------- the workspace's side

// syncCapture snapshots keysCaptured on the UI goroutine and bumps keysGen
// whenever capture flipped since the last snapshot, so every editor's
// liveKeys layer switches text tables at its next use (keys.go).
func (w *Workspace) syncCapture() bool {
	on := w.keysCaptured.Load()
	if on != w.captureSnap {
		w.captureSnap = on
		w.keysGen++
	}
	return on
}

// captured is the live capture state on the UI goroutine: pinned for one
// Event or Frame, or synced directly for direct UI-goroutine calls.
func (w *Workspace) captured() bool {
	if w.capturePinned {
		return w.captureSnap
	}
	return w.syncCapture()
}

func (w *Workspace) keymapFor(captured bool) Keymap {
	if w.cfg.Keys == nil || captured {
		return w.standalone
	}
	return *w.cfg.Keys
}

// keymap is the keys live now: the standalone keymap in a window of its
// own or while the host captures the keys, else the host's (Config.Keys).
func (w *Workspace) keymap() Keymap { return w.keymapFor(w.captured()) }

// reserved is the keys the host keeps now: none while it captures.
func (w *Workspace) reserved() []port.Stroke {
	if w.captured() {
		return nil
	}
	return w.cfg.HostKeys
}

// SetCapture turns the host's capture of the keys on or off (safe from any
// goroutine): while on, the host keeps none of Config.HostKeys and the
// standalone keymap is live; off, Config.Keys is.
func (w *Workspace) SetCapture(on bool) {
	w.keysCaptured.Store(on)
}

// Capturing reports whether capture is on (safe from any goroutine).
func (w *Workspace) Capturing() bool { return w.keysCaptured.Load() }

// keyHint is the key the strip shows for command id: its first live key
// that runs id now, "" for none.
func (w *Workspace) keyHint(id string) string {
	k := w.keymap()
	for _, s := range k.Keys(id) {
		if w.sharedCommand(k, s) == id { // what the key does now: one meaning per key (the definition key on a PATH:LINE follows it)
			return KeyString(s)
		}
	}
	return ""
}

// Run runs command id as its key would (UI goroutine). It reports whether
// it did anything: false for an unknown command or one with nothing to act
// on now. With a comment box open only the agent's answers and send run
// (send adds the comment first, as Send does).
func (w *Workspace) Run(h port.Host, id string) bool {
	if w.closed || !w.gate.Enter() {
		return false
	}
	defer w.gate.Leave()
	w.hoverEnd() // a command (a host's menu, a mode change) ends a rest
	if w.onEmpty() && w.modal == nil && !w.emptyUp() {
		// no file yet (NewEmpty): every command acts on a document or a
		// pane, or opens a box over them; none acts on the placeholder (as
		// Event passes it no key), so it never splits, shows the review
		// or reaches the session. It is the person's all the same: the
		// session's layout and keys, put back later, yield to it (touch)
		w.touch()
		return false
	}
	id = canonical(id)
	defer h.Invalidate()
	if w.modal != nil {
		return true // the close modal takes every command: only its answers act (modal.go)
	}
	if w.inp != nil && !w.slotKeeps(id) && !(id == CmdComment && w.inp.kind == inputTourComment) { // the tour box is where to type
		w.closeInput(h, w.inp.kind != inputOpen && w.inp.kind != inputSymbolFile && w.inp.kind != inputSymbolWorkspace) // as esc, then the command
	}
	if w.comp != nil && !slices.Contains(compKeeps, id) {
		switch id {
		case CmdSend:
			if w.confirmComment(h) {
				w.send()
			}
			w.syncFocus(h)
			return true
		case CmdComment:
			w.revealComposer() // already commenting: the box is where to type
			return true
		default:
			// any other command leaves the box, what is typed kept as a
			// draft, and runs
			w.parkComposer(h)
			w.syncFocus(h)
			defer w.syncFocus(h)
			defer w.holdKeys() // not the person's key: the next words are not the code's
		}
	}
	return w.run(h, id)
}

var compKeeps = []string{CmdAllow, CmdDeny, CmdSave, CmdToggleTabMarks} // run with the comment box left open (Run and key ask this)

// offCode reports whether l is the list with the keys and its last press
// was on no code (a head, a removed row, R80.1): the comment key refuses
// there. The comment button does not: it names its own line.
func (w *Workspace) offCode(l *view.List) bool {
	return l != nil && l == w.focusedList() && l.OffText && w.target() == paneRight
}

// isNoUseCmd reports whether id should not advance w.used on its own:
// box-opening commands (protected while open against earlier in-flight opens
// by openedAt in toBackground, so cancelling with esc or submitting quick open
// does not turn pending opens away), tab-reopen (two quick presses must not
// background the first reopen), and follow/lookup commands (which open a newer
// request without rejecting an older ready open while stalled).
func isNoUseCmd(id string) bool {
	switch id {
	case CmdFind, CmdReplace, CmdSearch, CmdReplaceInFiles, CmdGoToLine, CmdQuickOpen, CmdNewFile, CmdSymbolFile, CmdSymbolWorkspace, CmdRename,
		CmdComment, CmdCommentEdit, CmdTabReopen,
		CmdFollow, CmdFollowElsewhere, CmdDefinition, CmdReferences, CmdImplementations:
		return true
	}
	return false
}

// run does command id; false: nothing to act on, the key goes on to the
// editor.
func (w *Workspace) run(h port.Host, id string) bool {
	if !w.HasFile() && !w.emptyCmd(id) {
		return false // the empty state: nothing acts on the placeholder (empty.go)
	}
	if !isNoUseCmd(id) {
		w.useScreen()
	}
	w.cancelUndo() // a command of the workspace's is an action: an undo waiting for its second press is off
	commentRetry := id == CmdComment || id == CmdCommentEdit
	if again := w.again; again || !commentRetry {
		w.again = false // one retry, of a comment key alone: anything else ends it
		if again && commentRetry {
			// "press again" (codeMoved) meant it: the key acts on the caret's
			// line as the hold found it, checked against the painted frame anew
			// (refused again until a frame shows it: never a loop, R60a)
			w.unholdKeys(h)
		}
	}
	if w.gitFocused() && gitRefuses(id) {
		w.say("%s", gitRefusal)
		return true
	}
	if w.keysUnder() != nil && !keysRuns(id) {
		w.keysRefuse(id) // no code in the Keys tab to act on
		return true
	}
	if id == CmdComment && w.tourCommentHere(h) {
		return true // a tour's: on no code, and on a folded head too
	}
	if (id == CmdComment || id == CmdCommentBox || id == CmdCommentEdit) && w.caretOnFoldedHead() {
		w.say("%s", w.foldedNoComment()) // never silent (R84): the code is hidden, and how to show it
		return true
	}
	if l := w.focusedList(); w.offCode(l) && (id == CmdComment || id == CmdCommentBox || id == CmdCommentEdit) {
		w.say("%s", strings.TrimSpace(w.keyHint(CmdComment)+" comments on code: "+pressCodeFirst))
		l.Refused = true
		return true
	}
	if l := w.focusedCode(); l != nil && l.OffText && w.target() == paneRight && (id == CmdCommentDelete || id == CmdItemToFile && w.aimed() == nil) {
		w.say("%s", pressCodeFirst)
		return true
	}
	switch id {
	case CmdComment:
		w.beginComment(h)
		w.syncFocus(h)
	case CmdCommentBox:
		w.toggleBoxAtCaret()
	case CmdCommentEdit:
		w.editAtCaret(h)
		w.syncFocus(h)
	case CmdCommentNext, CmdCommentPrevious:
		w.cycleComment(h, id == CmdCommentPrevious)
	case CmdCommentDelete:
		if w.traySel == "" {
			return false
		}
		w.deleteComment(w.traySel)
	case CmdSend:
		w.send()
	case CmdRetry:
		w.retryUncertain()
	case CmdAbandon:
		w.abandonUncertain()
	case CmdFilePane:
		w.setFocus(h, paneLeft)
	case CmdReviewPane:
		w.toReview(h)
	case CmdOtherSide:
		w.otherSide(h)
	case CmdTabNext, CmdTabPrevious:
		return w.stepTab(h, id == CmdTabNext)
	case CmdKeysList:
		w.openKeys(h)
	case CmdTabToSecond, CmdTabToFirst:
		to := paneRight
		if id == CmdTabToFirst {
			to = paneLeft
		}
		w.moveTab(h, to)
	case CmdTabSplit:
		w.splitTab(h)
	case CmdSplitTurn:
		w.turnSplit(h)
	case CmdReviewReload:
		w.rv.code.bufs.retry() // an explicit reload reads a failed file again (R59a)
		w.rv.foldLoad = true   // and folds what is reviewed (R69a): a read already under way is not this one
		w.freshLoad()          // with torn retries of its own
		w.rv.again = w.rv.again || w.rv.loading
		w.reviewDirty.Store(true)
		w.bookChanged()
		if w.reviewShown() {
			w.say("Reloading review…")
			if w.rv.off == "" { // a review that is off loads nothing: the note keeps its time
				w.rv.reloadNote = w.msgN
			}
		} else {
			w.say("The review reloads when shown") // nothing runs for a review off the screen
		}
	case CmdMarkReviewed:
		if w.keysRole() != paneRight || w.focusedCode() == nil {
			return false // a multibuffer in the review's place has no marks
		}
		w.markFocused()
	case CmdFoldItem, CmdFoldReviewed, CmdFoldClose, CmdFoldOpen, CmdFoldCloseAll, CmdFoldOpenAll:
		return w.foldKey(h, id)
	case CmdFoldFile, CmdUnfoldFile:
		return w.foldFileKey(h, id == CmdFoldFile)
	case CmdShowGenerated, CmdHideGenerated, CmdShowTests, CmdHideTests, CmdShowBinary, CmdHideBinary:
		w.hideCommand(id)
	case CmdOrderByCalls, CmdOrderDefault:
		w.setLayout(id == CmdOrderByCalls)
	case CmdReviewOrder:
		return w.openOrderList(h)
	case CmdOpenOld:
		if w.keysRole() != paneRight || w.focusedCode() == nil {
			return false
		}
		return w.openOld(h)
	case CmdOldFollow:
		w.oldFollowToggle()
	case CmdItemToFile, CmdItemNext, CmdItemPrevious, CmdCallNext, CmdCallPrevious:
		if (id == CmdCallNext || id == CmdCallPrevious) && w.rv.agent != nil && w.rv.agentWalk != nil &&
			(w.keysRole() == paneLeft && w.focusIs(kindFile) || w.focusedResults() != nil && w.focusedResults().by == byOrder) {
			w.callStep(h, id == CmdCallNext) // an agent's order walks on from a context stop's file or the Order list (agentorder.go)
			return true
		}
		if w.keysRole() != paneRight || w.focusedCode() == nil {
			return false
		}
		switch id {
		case CmdItemToFile:
			w.itemToFile(h)
		case CmdCallNext, CmdCallPrevious:
			w.callStep(h, id == CmdCallNext)
		default:
			w.itemStep(h, id == CmdItemNext)
		}
	case CmdShowBackground:
		return w.showBackground(h)
	case CmdFollow, CmdFollowElsewhere:
		if w.keysRole() != paneLeft || !w.focusIs(kindFile) {
			return false
		}
		w.follow(h, id == CmdFollowElsewhere)
	case CmdDefinition, CmdReferences, CmdImplementations:
		ed, t := w.defTarget()
		if ed == nil {
			return false
		}
		w.definition(h, ed, t, ed.Selections().Main().Head, lookCmd[id])
	case CmdAllow:
		return w.answerKey(true)
	case CmdDeny:
		return w.answerKey(false)
	case CmdSave:
		if p := w.focusedResults(); p != nil && p.old != nil {
			return true // an old version: no file, nothing to say
		}
		return w.save(h)
	case CmdFind:
		w.openFind(h, false)
	case CmdReplace:
		return w.openReplace(h)
	case CmdSearch:
		w.openSearch(h)
	case CmdReplaceInFiles:
		w.openReplaceFiles(h)
	case CmdGoToLine:
		return w.openGoto(h)
	case CmdFindNext, CmdFindPrevious:
		if !w.findKeyHere() {
			return false
		}
		w.findAgain(h, id == CmdFindPrevious)
	case CmdQuickOpen:
		w.openQuick(h)
	case CmdNewFile:
		w.openNewFile(h)
	case CmdOutline:
		return w.showOutline(h)
	case CmdSymbolFile:
		return w.openSymbolFile(h)
	case CmdSymbolWorkspace:
		w.openSymbolWorkspace(h)
	case CmdRename:
		return w.openRename(h)
	case CmdTabClose:
		s := w.sideOf(w.kside)
		if t := w.target(); t != paneLeft && t != paneRight || s.cur == nil {
			return false
		}
		w.closeView(h, w.kside, s.cur)
	case CmdExcerptAbove, CmdExcerptBelow, CmdExcerptShrink, CmdExcerptZoom:
		return w.excerptKey(id)
	case CmdMbEnter:
		if w.keysRole() != paneRight {
			return false
		}
		return w.mbEnter(h, w.focusedResults(), 0)
	case CmdTabReopen:
		w.reopenTab(h) // nav.go
		h.Invalidate()
	case CmdNavBack, CmdNavForward:
		w.navStep(h, id == CmdNavForward) // nav.go
		h.Invalidate()
	case CmdChangeNext, CmdChangePrevious:
		return w.stepChange(h, id == CmdChangePrevious)
	case CmdToggleRemoved:
		return w.toggleRemovedAtCaret(h)
	case CmdMarkdownRaw:
		return w.toggleMarkdownRaw(h)
	case CmdToggleBlame:
		return w.toggleBlame(h)
	case CmdToggleTabMarks:
		w.cfg.TabMarks = !w.cfg.TabMarks // the views read it at paint: nothing laid out changes
		w.say("Tab marks %s", map[bool]string{true: "on", false: "off"}[w.cfg.TabMarks])
		h.Invalidate()
	default:
		return false
	}
	return true
}

// save saves the file the keys are in: the file pane's, or the code view's
// excerpt with the caret (or a multibuffer's, in the review's place). The
// plain review has none.
func (w *Workspace) save(h port.Host) bool {
	ed, note := w.saveEditor()
	if note != "" {
		w.say("%s", note)
	}
	if ed == nil {
		return false
	}
	_, err := ed.Exec(paneHost{h}, "file.save", view.Args{})
	if err != nil {
		w.say("%v", err)
	}
	return true
}

// saveEditor is the editor the save key saves from: the file side's, or
// the code view's excerpt with the caret (or a multibuffer's, in the
// review's place), nil for none; note says why none where the person
// would wonder.
func (w *Workspace) saveEditor() (*view.Editor, string) {
	var ed *view.Editor
	if fs := w.fileSide(); fs != noSide && w.HasFile() {
		ed = w.sides[fs].cur.ed
	}
	if w.keysRole() == paneRight {
		l := w.focusedList()
		if l == nil {
			return nil, ""
		}
		if _, ed = l.Focused(); ed == nil && w.focusIs(kindReview) {
			var name string
			if it := w.targetItem(); it != nil {
				name, _ = w.reviewed(it.NewPath)
			}
			if w.tabs[name] != nil {
				return w.tabs[name].ed, "" // at a head: its item's file, as from the item
			}
			return nil, "Place cursor in an excerpt to save"
		}
	}
	return ed, ""
}
