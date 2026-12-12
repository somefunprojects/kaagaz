package embed

import (
	"fmt"
	"slices"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// Preset is the base keymap of the embedded editor (Keymap.Preset). Both
// leave out the keys harnesses keep (Cmd-K, Cmd-1..9, Cmd-Option-1..9;
// Ctrl for Cmd off macOS) and every key the text itself binds.
type Preset = ui.Preset

const (
	PresetVSCode    = ui.PresetVSCode
	PresetJetBrains = ui.PresetJetBrains
)

// The editor's commands (Editor.Commands lists them with their keys):
// every one a host may Run or Bind.
const (
	CmdComment         = ui.CmdComment         // comment on the selection (or the caret's line)
	CmdCommentBox      = ui.CmdCommentBox      // open or close the comment at the caret
	CmdCommentEdit     = ui.CmdCommentEdit     // edit the comment at the caret
	CmdCommentNext     = ui.CmdCommentNext     // next comment
	CmdCommentPrevious = ui.CmdCommentPrevious // previous comment
	CmdCommentDelete   = ui.CmdCommentDelete   // delete the comment selected in the tray
	CmdSend            = ui.CmdSend            // send the comments (Send)
	CmdRetry           = ui.CmdRetry           // send the uncertain batch again
	CmdAbandon         = ui.CmdAbandon         // give the uncertain batch up
	CmdFilePane        = ui.CmdFilePane        // the keys to the file side (no key of its own)
	CmdReviewPane      = ui.CmdReviewPane      // the review's tab, with the keys
	CmdOtherSide       = ui.CmdOtherSide       // the keys to the other side
	CmdTabNext         = ui.CmdTabNext         // the next tab of the focused side
	CmdTabPrevious     = ui.CmdTabPrevious     // the previous one
	CmdReviewReload    = ui.CmdReviewReload    // load the change set again
	CmdMarkReviewed    = ui.CmdMarkReviewed    // mark the review item reviewed (code view)
	// Deprecated: retired with review "seen" (R115). It does nothing: Run
	// takes it and returns nil, a Keymap.Bind naming it loads and binds
	// nothing, and Editor.Retired lists such a binding. Kept so host code
	// that names it still compiles.
	CmdShowUnread      = "review.showUnread"
	CmdFoldItem        = ui.CmdFoldItem        // fold what the caret is in, or open it (no key in a preset)
	CmdFoldReviewed    = ui.CmdFoldReviewed    // fold everything, or open it all (no key in a preset)
	CmdFoldClose       = ui.CmdFoldClose       // fold what the caret is in (never opens)
	CmdFoldOpen        = ui.CmdFoldOpen        // open it (never folds)
	CmdFoldCloseAll    = ui.CmdFoldCloseAll    // fold everything
	CmdFoldOpenAll     = ui.CmdFoldOpenAll     // open everything
	CmdFoldFile        = ui.CmdFoldFile        // fold every item of the caret's file (R114)
	CmdUnfoldFile      = ui.CmdUnfoldFile      // open every item of the caret's file
	CmdShowGenerated   = ui.CmdShowGenerated   // the review's generated files as rows (hidden at first)
	CmdHideGenerated   = ui.CmdHideGenerated   // the review's generated section as its row alone
	CmdShowTests       = ui.CmdShowTests       // the review's test files as rows
	CmdHideTests       = ui.CmdHideTests       // the review's tests section as its row alone
	CmdShowBinary      = ui.CmdShowBinary      // the review's binary files as rows
	CmdHideBinary      = ui.CmdHideBinary      // the review's binary section as its row alone
	CmdOrderByCalls    = ui.CmdOrderByCalls    // each section of the review in call order, its changed types first, then a file's items together
	CmdOrderDefault    = ui.CmdOrderDefault    // the review in rank order (Order Review by Rank; a review opens in call order)
	CmdItemToFile      = ui.CmdItemToFile      // the place at the caret, in the file pane
	CmdItemNext        = ui.CmdItemNext        // next review item
	CmdItemPrevious    = ui.CmdItemPrevious    // previous review item
	CmdCallNext        = ui.CmdCallNext        // next review item in call order
	CmdCallPrevious    = ui.CmdCallPrevious    // previous review item in call order
	CmdShowBackground  = ui.CmdShowBackground  // show the file an Open left in the background
	CmdFollow          = ui.CmdFollow          // go to the PATH:LINE reference under the caret (its key is the definition's too)
	CmdDefinition      = ui.CmdDefinition      // go to the definition of the name at the caret (also cmd-click)
	CmdReferences      = ui.CmdReferences      // every reference to the name at the caret
	CmdImplementations = ui.CmdImplementations // its implementations, or the interfaces it implements
	CmdFollowElsewhere = ui.CmdFollowElsewhere // the same, through OpenElsewhere
	CmdAllow           = ui.CmdAllow           // allow the agent's oldest request once
	CmdDeny            = ui.CmdDeny            // deny it
	CmdSave            = ui.CmdSave            // save the file with the keys
	CmdTabClose        = ui.CmdTabClose        // close the tab in the file pane (R82)
	CmdTabReopen       = ui.CmdTabReopen       // the most recently closed file tab again, at its caret
	CmdNavBack         = ui.CmdNavBack         // back to the place the caret jumped from (was mb.back)
	CmdNavForward      = ui.CmdNavForward      // forward again
	CmdFind            = ui.CmdFind            // find in the file (or the multibuffer) with the keys
	CmdFindNext        = ui.CmdFindNext        // the next match of the last query
	CmdFindPrevious    = ui.CmdFindPrevious    // the previous one
	CmdSearch          = ui.CmdSearch          // search across files
	CmdReplaceInFiles  = ui.CmdReplaceInFiles  // replace across files
	CmdGoToLine        = ui.CmdGoToLine        // go to a line (or line:column) of the file
	CmdQuickOpen       = ui.CmdQuickOpen       // open a file by name from the index
	CmdSymbolFile      = ui.CmdSymbolFile      // go to a Go declaration in the current file
	CmdSymbolWorkspace = ui.CmdSymbolWorkspace // go to a Go declaration across the workspace
	CmdRename          = ui.CmdRename          // rename Go symbol via gopls
	CmdKeysList        = ui.CmdKeysList        // the Keys tab: every key live now, filtered as typed
	CmdExcerptAbove    = ui.CmdExcerptAbove    // more lines above the excerpt with the caret
	CmdExcerptBelow    = ui.CmdExcerptBelow    // more lines below it
	CmdExcerptShrink   = ui.CmdExcerptShrink   // fewer lines on each side
	CmdExcerptZoom     = ui.CmdExcerptZoom     // its whole file in place, or back
	CmdMbEnter         = ui.CmdMbEnter         // a multibuffer's excerpt's file whole, in place
	CmdMbBack          = ui.CmdMbBack          // back to the multibuffer
	CmdMarkdownRaw     = ui.CmdMarkdownRaw     // toggle Markdown Prose / Raw Source mode on the active tab
	CmdChangeNext      = ui.CmdChangeNext      // the caret to the next changed place in the file
	CmdChangePrevious  = ui.CmdChangePrevious  // the previous one
)

// The text's commands a host may Bind (ui.TextCommands), beside the
// editor's: the keys of the rest of the text's editing are not the host's.
const (
	TextAddNextOccurrence = "select.addNextOccurrence" // add a cursor at the next occurrence of the selection
	TextAddCursorAbove    = "select.addCursorAbove"
	TextAddCursorBelow    = "select.addCursorBelow"
	TextIndent            = "edit.indent"
	TextToggleComment     = "edit.toggleComment"
	TextDeleteToLineStart = "delete.lineStartHard"
	TextDeleteToLineEnd   = "delete.lineEnd"
	TextSaveOverwrite     = "file.saveOverwrite"    // save over a change on disk
	TextReload            = "file.reload"           // take the file on disk
	TextOverwriteInPlace  = "file.overwriteInPlace" // write into a file that cannot be replaced (not crash-safe)
)

// Keymap is the host's keymap for the editor (Options.Keymap).
//
// Keys are spelled as the key strip shows them: modifiers "cmd", "ctrl",
// "alt" (Option), "shift" and a key joined by "-": "ctrl-alt-C",
// "ctrl-alt-shift-enter", "F2". "cmd" is the platform's shortcut key: Cmd on
// macOS, Ctrl elsewhere (and "ctrl" is then the logo key), as the
// editor's own keys are. Keys: a character ("C", "2", "/"), space, minus
// (or "-": "cmd--"), enter, esc, tab, backspace, delete, left, right, up,
// down, home, end, pageup, pagedown, F1..F12.
//
// The preset sets the text's own keys too (R86: JetBrains' ctrl-G adds the
// next occurrence, its cmd-D does nothing). Its essential editing keys are
// not the host's to bind (New refuses them; there is no override): typing
// (a character, with Shift, Option or neither), enter, tab, backspace,
// delete, the arrows and page keys, esc, undo and redo, cut, copy, paste,
// select all. The rest are bindable by their ids (ui.TextCommands:
// "select.addNextOccurrence", "edit.indent", ...). A key the host
// wants for itself goes in Options.Shortcuts; Editor.Lost then lists the
// editing it takes from the text.
type Keymap struct {
	// Preset is the base (zero: VS Code).
	Preset Preset
	// Bind gives commands their keys instead of the preset's: command ID
	// to keys, the first the one the key strip shows. An empty list
	// unbinds the command. IDs are the commands (Commands) and the text's
	// bindable ones (ui.TextCommands). A key given here is taken from any
	// command of the same kind the preset gave it to. A command the editor
	// no longer has binds nothing and is listed by Editor.Retired. New fails
	// for an unknown command or key, a key listed in Options.Shortcuts, one key
	// for two commands, a key the other kind holds (a command on the text's
	// cmd-D), or an essential key of the text's own (above).
	Bind map[string][]string
}

// Command is one of the editor's commands and its keys.
type Command struct {
	ID    string
	Title string
	// Keys is the command's keys live now (Capturing says which keymap),
	// spelled as Keymap's; empty when it has none.
	Keys []string
}

// resolveKeys is the host's keymap: the preset, the host's Bind, the
// Shortcuts left out.
func resolveKeys(o Options) (ui.Keymap, error) {
	bind := map[string][]port.Stroke{}
	for id, specs := range o.Keymap.Bind {
		ks := []port.Stroke{}
		for _, s := range specs {
			st, ok := ui.ParseKey(s)
			if !ok {
				return ui.Keymap{}, fmt.Errorf("embed: keymap: %s: cannot read the key %q", id, s)
			}
			ks = append(ks, st)
		}
		bind[id] = ks
	}
	km, err := ui.HostKeymap(o.Keymap.Preset, bind, hostKeys(o.Shortcuts))
	if err != nil {
		return ui.Keymap{}, fmt.Errorf("embed: %w", err)
	}
	return km, nil
}

// Commands lists the editor's commands with their keys live now: the
// host's keymap, or the standalone one while capture is on.
func (e *Editor) Commands() []Command {
	defer safego.Catch("embed: Editor.Commands", e.caught(nil))
	km := &e.keys
	if e.capture.Load() {
		km = &e.standalone
	}
	var out []Command
	for _, c := range ui.Commands() {
		cmd := Command{ID: c.ID, Title: c.Title}
		for _, s := range km.Keys(c.ID) {
			cmd.Keys = append(cmd.Keys, ui.KeyString(s))
		}
		out = append(out, cmd)
	}
	return out
}

// Unbound lists the commands the host's keymap leaves without a key: their
// preset key is one the host keeps (Options.Shortcuts), or Keymap.Bind
// unbound them. They still run through Run.
func (e *Editor) Unbound() []string {
	defer safego.Catch("embed: Editor.Unbound", e.caught(nil))
	return slices.Clone(e.unbound)
}

// Retired lists the commands Keymap.Bind names that the editor no longer
// has (review.showUnread, removed with review "seen"): New does not fail
// on them, each binding does nothing, and they are listed here once so the
// host can drop them. Nil: none. An id that was never a command still
// fails New.
func (e *Editor) Retired() []string {
	defer safego.Catch("embed: Editor.Retired", e.caught(nil))
	return slices.Clone(e.retired)
}

// Lost lists the text's own editing keys the host keeps (Options.Shortcuts
// naming Cmd-Z, Cmd-C, Cmd-V, Cmd-X, Cmd-A, enter, a character...): while
// capture is off those edits never reach the text. Each is the key and
// what it does there: "cmd-Z (edit.undo)", "A (typing)". Nil: none.
func (e *Editor) Lost() []string {
	defer safego.Catch("embed: Editor.Lost", e.caught(nil))
	return e.keys.Lost()
}

// Run runs a command as its key would, whether it has a key or not (the
// host's own button or palette). It returns at once; the command runs at
// the view's next frame, after the calls made before it. It does not move
// the keyboard: a host that runs CmdComment gives the view the keyboard
// too (Focus) so that the person can type. A command with nothing to act
// on does nothing, and with a comment box open only CmdSend (which adds
// the comment first), CmdAllow and CmdDeny run. An unknown ID is an error.
func (e *Editor) Run(id string) (err error) {
	defer safego.Catch("embed: Editor.Run", e.caught(&err))
	defer diskguard.UI("Editor.Run")() // the host's UI thread: no file system call (R102)
	id = ui.CommandName(id)            // an old ID (mb.back) runs the command it became
	if ui.IsRetired(id) {
		return nil // a command we removed: does nothing (Editor.Retired)
	}
	if !slices.ContainsFunc(ui.Commands(), func(c ui.CommandInfo) bool { return c.ID == id }) {
		return fmt.Errorf("embed: no command %q", id)
	}
	if err := e.refuse(); err != nil {
		return err
	}
	e.cl.do(func(h port.Host, ws *ui.Workspace) {
		if blank(ws) {
			e.cl.lost.Store(1) // refused: said as a dropped key is
		}
		ws.Run(h, id)
	})
	return nil
}

// SetCapture turns capture on or off for this view. While on, the keys
// listed in Options.Shortcuts are not the host's (KeyPress.Capturing tells
// HostKey; embed/fyne then leaves them to the editor) and the editor's
// standalone keymap is live, the one dt has (VS Code's keys, with Cmd-K
// comments); off, the host's Keymap is. What the host takes
// before the view sees a key (a menu's key equivalent) stays the host's.
// The key strip shows the live keys and says when capture is on.
func (e *Editor) SetCapture(on bool) {
	defer safego.Catch("embed: Editor.SetCapture", e.caught(nil))
	e.cl.mu.Lock()
	if on {
		if ws := e.cl.ws.Load(); ws != nil {
			ws.SetCapture(true)
		}
		e.capture.Store(true)
	} else {
		e.capture.Store(false)
		if ws := e.cl.ws.Load(); ws != nil {
			ws.SetCapture(false)
		}
	}
	e.cl.mu.Unlock()
	if e.isClosed() {
		return
	}
	e.cl.do(func(h port.Host, _ *ui.Workspace) {
		h.Invalidate()
	})
}

// Capturing reports whether capture is on (SetCapture).
func (e *Editor) Capturing() bool {
	defer safego.Catch("embed: Editor.Capturing", e.caught(nil))
	return e.capture.Load()
}

// hostKey is the view's HostKey: the host's, told whether capture is on.
func (e *Editor) hostKey(k KeyPress) (taken bool) {
	if e.opts.HostKey == nil || e.closing.Load() { // R73: no host call once Close began
		return false
	}
	k.Capturing = e.capture.Load()
	// A panic: not taken, reported, the editor goes on (the host's, R100).
	// Called here, not in a closure, so that R101's scan reads the call.
	defer safego.CatchHost("HostKey", func(what string, r any, stack []byte) {
		taken = false
		e.hostPanicked(what, r, stack)
	})
	defer e.enterHostCB()()
	return e.opts.HostKey(k)
}
