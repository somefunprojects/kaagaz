package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// ---------------------------------------------------------------- rename symbol (Go via gopls)
//
// DECISIONS, "Rename symbol". CmdRename (F2 in VS Code & standalone, shift-F6
// in JetBrains) opens inputRename over the file pane seeded with the Go
// identifier under the caret. Pressing Enter validates the new identifier,
// queries gopls off the UI goroutine, validates every target file against the
// snapshot taken at the question (R64/R74/R95), and applies edits to open files
// in-memory (one undo group per file) and unopened files atomically via
// w.cfg.Store.

const inputRename inputKind = 7

// RenameRequest asks gopls to rename the Go symbol at (Path, Line, Col) to NewName.
// Line and Col are 1-based; Col is in UTF-8 bytes of the text gopls reads (buffer
// when unsaved, else disk).
type RenameRequest struct {
	Path    string
	Line    int
	Col     int
	NewName string
}

// RenameTextEdit is one UTF-8 byte-offset edit in a file.
type RenameTextEdit struct {
	Start   int
	End     int
	NewText string
}

// RenameFileEdit is the edits for one file returned by a RenameFunc.
type RenameFileEdit struct {
	Path     string   // slash path relative to workspace root
	FromOpen bool     // true if offsets were computed from the unsaved open buffer
	DiskHash [32]byte // sha256 of disk bytes used when !FromOpen
	FedRev   int64    // buffer rev fed when FromOpen; 0 (unknown) is refused
	Edits    []RenameTextEdit
}

// RenameResult is the workspace edits returned by a RenameFunc.
type RenameResult struct {
	Files []RenameFileEdit
}

// RenameFunc performs a Go symbol rename off the UI goroutine.
type RenameFunc func(ctx context.Context, r RenameRequest) (RenameResult, error)

// SetRename gives the window the rename service (lookup/serve or remote.Client);
// nil: none. Any goroutine.
func (w *Workspace) SetRename(fn RenameFunc) { w.renameFn.Store(&fn) }

// SetRename is Workspace.SetRename.
func (c *Control) SetRename(fn RenameFunc) { c.w.SetRename(fn) }

func (w *Workspace) rename() RenameFunc {
	if p := w.renameFn.Load(); p != nil {
		return *p
	}
	return nil
}

type renaming struct {
	oldName string
	path    string
	off     int
	rev     buffer.Rev
	cancel  func()
	seq     int
	running bool
	say     string
	needs   bool
}

var errRenameCrashed = errors.New("rename failed: crashed (logged)")

// isValidGoIdent reports whether s is a valid Go identifier and not a Go keyword.
func isValidGoIdent(s string) bool {
	return token.IsIdentifier(s)
}

// openRename is CmdRename: opens inputRename over the file pane seeded with the
// Go identifier under the caret (all selected). Refuses cleanly with one plain
// sentence when not in a Go file, not in code, no identifier at caret, or in
// review/Keys/results pane.
func (w *Workspace) openRename(h port.Host) bool {
	if w.inp != nil && w.inp.kind == inputRename {
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return true
	}
	t, ed, off := (*tab)(nil), (*view.Editor)(nil), 0 // the focused file's, at its caret; nil: none (renameWhy)
	if w.keysUnder() == nil && w.focusIs(kindFile) && w.cur != nil && w.cur.ed != nil {
		t, ed, off = w.cur, w.cur.ed, w.cur.ed.Selections().Main().Head
	}
	if t != nil && t.doc.ReadOnlyReason() == "" && w.inp != nil {
		if s := w.sideOf(w.inp.from); s == nil || s.cur == nil || s.cur.kind != kindFile {
			w.say("Rename symbol: focus a Go file")
			return false
		}
	}
	name, start, why := w.renameWhy(t, ed, off)
	if why != "" {
		w.say("%s", why)
		return false
	}
	tv := ed.TextView()
	in := w.openInput(h, inputRename, paneLeft, name)
	in.rename = &renaming{
		oldName: name,
		path:    t.path,
		off:     start,
		rev:     tv.Rev,
	}
	w.syncFocus(h)
	return true
}

// renameWhy is what openRename says where it refuses at off in t's file
// tab's editor ed (nil: no file tab), "" where it opens the box for name
// at start; the right-click menu's row asks it at the pressed place too
// (menuRows).
func (w *Workspace) renameWhy(t *tab, ed *view.Editor, off int) (name string, start int, why string) {
	if t == nil || ed == nil {
		return "", 0, "Rename symbol: focus a Go file"
	}
	if ro := t.doc.ReadOnlyReason(); ro != "" {
		return "", 0, "Rename symbol: file is " + ro
	}
	if !strings.HasSuffix(t.path, ".go") {
		return "", 0, "Rename symbol: Go files only"
	}
	tv := ed.TextView()
	name, start, ok := nameAt(tv.Text, off)
	if !ok {
		return "", 0, "No Go identifier at cursor to rename"
	}
	if !isValidGoIdent(name) {
		return "", 0, fmt.Sprintf("Rename symbol: %q is a Go keyword", name)
	}
	if !w.inHoverCode(t.path, t.doc.Buf, tv.Rev, tv.Text, start, start+len(name)) {
		return "", 0, "Rename symbol: not in a comment or string"
	}
	return name, start, ""
}

func (w *Workspace) renameSay() (string, port.Color) {
	rn := w.inp.rename
	if rn == nil {
		return "", 0
	}
	if rn.say != "" {
		if rn.needs {
			return rn.say, w.th.NeedsYou
		}
		return rn.say, w.th.Secondary
	}
	return fmt.Sprintf("rename %s · enter", display.SafeLine(rn.oldName)), w.th.Tertiary
}

// renameBeforeAsked is a test seam: nil in production, called in renameRun
// after the rev check and before askedNow.
var renameBeforeAsked func(t *tab)

// renameRun handles Enter in inputRename: validates the new identifier and
// queries gopls off the UI goroutine.
func (w *Workspace) renameRun(h port.Host) {
	in := w.inp
	if in == nil || in.kind != inputRename || in.rename == nil {
		return
	}
	rn := in.rename
	if rn.running {
		return
	}
	newName := in.ed.Text()
	rn.needs = true
	switch {
	case newName == "":
		rn.say = "type a new Go identifier"
		return
	case newName == rn.oldName:
		rn.say = fmt.Sprintf("new name is the same as %s", display.SafeLine(rn.oldName))
		return
	case token.IsKeyword(newName):
		rn.say = fmt.Sprintf("%q is a Go keyword", display.SafeLine(newName))
		return
	case !isValidGoIdent(newName):
		rn.say = fmt.Sprintf("%q is not a valid Go identifier", display.SafeLine(newName))
		return
	}
	fn := w.rename()
	if fn == nil {
		rn.say = "Rename needs gopls — no lookup service here"
		w.say("%s", rn.say)
		return
	}
	t := in.tab
	if t == nil || w.tabs[t.path] != t {
		w.closeInput(h, false)
		return
	}
	snap := t.doc.Buf.Snapshot()
	if snap.Rev() != rn.rev {
		rn.say = "file changed since rename started — Esc and retry"
		w.say("%s", rn.say)
		return
	}
	pt := snap.Text().OffsetToPoint(rn.off)
	req := RenameRequest{
		Path:    t.path,
		Line:    pt.Line + 1,
		Col:     pt.Col + 1,
		NewName: newName,
	}
	if renameBeforeAsked != nil {
		renameBeforeAsked(t)
	}
	asked := w.askedNow()
	q := asked[t.path]
	if q.doc != t.doc || q.rev != snap.Rev() { // one text: the position's and the question's
		rn.say = "file changed since rename started — Esc and retry"
		w.say("%s", rn.say)
		return
	}
	if !q.unsaved {
		mark, known := diskCol(q.format, snap, req.Line, req.Col)
		if !known {
			rn.say = "Rename refused: file not UTF-8"
			w.say("%s", rn.say)
			return
		}
		req.Col += mark
	}

	ctx, cancel := context.WithCancel(w.life)
	rn.seq++
	seq := rn.seq
	rn.cancel = cancel
	rn.running = true
	rn.say = "renaming…"
	rn.needs = false

	w.mu.Lock()
	w.checks++
	w.mu.Unlock()

	w.loader("rename", func() {
		var res RenameResult
		var conf map[string]confined
		err := errRenameCrashed
		defer w.postDone(w.checkDone, func(h port.Host) {
			defer h.Invalidate()
			w.renameLanded(h, in, seq, newName, asked, res, conf, err)
		})
		res, err = fn(ctx, req)
		if err == nil {
			conf = w.confineAll(res) // here: it asks the file system (R102)
		}
	})
}

// confined is a path's confinement (confineReplacePath), decided off the
// UI goroutine.
type confined struct {
	rel, abs string
	err      error
}

// confineAll confines every file of res that has edits: off the UI
// goroutine, before the result lands (validateRenameResult).
func (w *Workspace) confineAll(res RenameResult) map[string]confined {
	conf := make(map[string]confined, len(res.Files))
	for _, fe := range res.Files {
		if _, ok := conf[fe.Path]; !ok && len(fe.Edits) > 0 {
			rel, abs, err := w.confineReplacePath(fe.Path)
			conf[fe.Path] = confined{rel: rel, abs: abs, err: err}
		}
	}
	return conf
}

// seenAsAsked: t's document still says it last saw the bytes, and format,
// it said at the question (a save, merge or reload since moves them).
func seenAsAsked(t *tab, q askedText) bool {
	seen, format, _ := t.doc.SeenAs()
	return seen == q.seen && format == q.format
}

type validatedOpenRename struct {
	rel   string
	tab   *tab
	rev   buffer.Rev
	edits []change.Replace
}

type validatedDiskRename struct {
	rel      string
	abs      string
	diskHash [32]byte
	edits    []RenameTextEdit
}

func (w *Workspace) renameLanded(
	h port.Host,
	in *input,
	seq int,
	newName string,
	asked map[string]askedText,
	res RenameResult,
	conf map[string]confined,
	err error,
) {
	live := !w.closed && w.inp == in && in.rename != nil && in.rename.seq == seq
	if !live {
		return
	}
	rn := in.rename
	rn.running = false
	if rn.cancel != nil {
		rn.cancel()
		rn.cancel = nil
	}
	if err != nil {
		first, _, _ := strings.Cut(err.Error(), "\n")
		rn.say, rn.needs = display.SafeLine(first), true
		w.say("%s", rn.say)
		return
	}
	if len(res.Files) == 0 {
		rn.say, rn.needs = fmt.Sprintf("gopls returned no edits for %s", display.SafeLine(rn.oldName)), true
		w.say("%s", rn.say)
		return
	}
	if in.ed.Text() != newName { // the box was typed in while gopls answered: not what it shows
		rn.say, rn.needs = fmt.Sprintf("name changed while renaming: enter renames to %s", display.SafeLine(in.ed.Text())), true
		w.say("%s", rn.say)
		return
	}
	// the asked file is the text the question's position was in (as
	// definition's askedIn): changed, gopls answered another question
	// (its column was mapped in the format and bytes seen then: diskCol)
	if t, q := w.tabs[rn.path], asked[rn.path]; t == nil || t.doc != q.doc || t.doc.Buf.Snapshot().Rev() != q.rev || !seenAsAsked(t, q) {
		rn.say, rn.needs = fmt.Sprintf("Rename refused: %s changed during rename", display.SafeLine(rn.path)), true
		w.say("%s", rn.say)
		return
	}

	openWork, diskWork, why := w.validateRenameResult(asked, res, conf)
	if why != "" {
		rn.say, rn.needs = why, true
		w.say("%s", why)
		return
	}
	if len(openWork) == 0 && len(diskWork) == 0 {
		rn.say, rn.needs = fmt.Sprintf("gopls returned no edits for %s", display.SafeLine(rn.oldName)), true
		w.say("%s", rn.say)
		return
	}

	// Unopened disk files are written under a hold of the close gate (R98):
	// no close's check passes until every file is written or refused, so
	// the rename is never half on disk at a close. This runs in a job the
	// gate admitted: the hold is taken before any close can decide, and
	// before any edit, so a refused hold touches no file.
	release := func() {}
	if len(diskWork) > 0 {
		var ok bool
		if release, ok = w.gate.Hold(fmt.Sprintf("renaming %s to %s", display.SafeLine(rn.oldName), display.SafeLine(newName))); !ok {
			rn.say, rn.needs = "Rename refused: closing", true
			return // a close has decided: no file is touched
		}
	}

	// 1. Apply open files synchronously on the UI goroutine (one undo group per file).
	var failed []fileNote
	openEdits, openFiles := 0, 0
	for _, ow := range openWork {
		// at the proven revision only, never carried over a change since
		r := ow.tab.ed.Replace(paneHost{h}, ow.rev, ow.edits, view.ReplaceOpts{HeadOnly: true})
		if r.Stale { // refuse the rest; say what already landed (the partial-apply limit)
			release()
			rn.say, rn.needs = fmt.Sprintf("%s changed, try again", display.SafeLine(ow.rel)), true
			if openFiles > 0 {
				w.reviewDirty.Store(true)
				rn.say += " · already " + formatRenameSummary(rn.oldName, newName, openEdits, openFiles, failed)
			}
			w.say("%s", rn.say)
			return
		}
		if r.Why != "" {
			failed = append(failed, fileNote{path: ow.rel, reason: r.Why})
			continue
		}
		openEdits += len(ow.edits)
		openFiles++
		w.keepShown(ow.tab) // edited text is never in no open tab (a closed review's hold, R85b)
	}

	// 2. If no unopened disk files remain, finish immediately.
	if len(diskWork) == 0 {
		if openFiles > 0 {
			w.reviewDirty.Store(true)
		}
		summary := formatRenameSummary(rn.oldName, newName, openEdits, openFiles, failed)
		w.say("%s", summary)
		w.closeInput(h, true)
		return
	}

	// 3. Apply unopened disk files off the UI goroutine via w.cfg.Store,
	// under the hold taken above.
	ctx, cancel := context.WithCancel(w.life)
	rn.seq++
	applySeq := rn.seq
	rn.cancel = cancel
	rn.running = true
	rn.say = "applying…"
	rn.needs = false
	oldName := rn.oldName

	w.mu.Lock()
	w.checks++
	w.mu.Unlock()

	w.loader("rename-apply", func() {
		defer release() // after the result is posted
		diskEdits, diskFiles := 0, 0
		remaining := 0
		cancelled := false
		crashed := true
		defer w.postDone(w.checkDone, func(h port.Host) {
			defer h.Invalidate()
			w.renameApplyLanded(h, in, applySeq, oldName, newName, openEdits+diskEdits, openFiles+diskFiles, remaining, cancelled, failed, crashed)
		})

		for i, dw := range diskWork {
			if ctx.Err() != nil {
				cancelled = true
				remaining = len(diskWork) - i
				crashed = false
				return
			}
			if _, absNow, cerr := w.confineReplacePath(dw.rel); cerr != nil || absNow != dw.abs {
				failed = append(failed, fileNote{path: dw.rel, reason: "outside workspace"})
				continue
			}
			if w.isOpenTab(dw.rel) {
				failed = append(failed, fileNote{path: dw.rel, reason: "opened during rename"})
				continue
			}
			data, id, rerr := w.cfg.Store.Read(ctx, dw.abs)
			if rerr != nil {
				if ctx.Err() != nil {
					cancelled = true
					remaining = len(diskWork) - i
					crashed = false
					return
				}
				failed = append(failed, fileNote{path: dw.rel, reason: renameFSErr(rerr)})
				continue
			}
			if _, absNow, cerr := w.confineReplacePath(dw.rel); cerr != nil || absNow != dw.abs {
				failed = append(failed, fileNote{path: dw.rel, reason: "outside workspace"})
				continue
			}
			if !id.Exists || !id.Hashed || id.Hash != dw.diskHash {
				failed = append(failed, fileNote{path: dw.rel, reason: "changed on disk"})
				continue
			}
			out, aerr := applyByteEdits(data, dw.edits)
			if aerr != nil {
				failed = append(failed, fileNote{path: dw.rel, reason: aerr.Error()})
				continue
			}
			if w.isOpenTab(dw.rel) {
				failed = append(failed, fileNote{path: dw.rel, reason: "opened during rename"})
				continue
			}
			_, werr := w.cfg.Store.Replace(ctx, dw.abs, filestore.Expect{Hash: dw.diskHash}, sha256.Sum256(out), out, filestore.Options{})
			if werr != nil {
				if ctx.Err() != nil && errors.Is(werr, context.Canceled) {
					cancelled = true
					remaining = len(diskWork) - i
					crashed = false
					return
				}
				failed = append(failed, fileNote{path: dw.rel, reason: renameFSErr(werr)})
				continue
			}
			diskEdits += len(dw.edits)
			diskFiles++
		}
		crashed = false
	})
}

func (w *Workspace) renameApplyLanded(
	h port.Host,
	in *input,
	seq int,
	oldName, newName string,
	edits, files, remaining int,
	cancelled bool,
	failed []fileNote,
	crashed bool,
) {
	live := !w.closed && w.inp == in && in.rename != nil && in.rename.seq == seq
	if live {
		in.rename.running = false
		if in.rename.cancel != nil {
			in.rename.cancel()
			in.rename.cancel = nil
		}
	}
	if files > 0 && !w.closed {
		w.reviewDirty.Store(true)
	}
	if !live {
		if w.closed {
			return
		}
		switch {
		case crashed:
			if files > 0 {
				w.say("Rename failed after renaming %s to %s (%s in %s); see log",
					display.SafeLine(oldName), display.SafeLine(newName), plural(edits, "edit"), plural(files, "file"))
			} else {
				w.say("%s", errRenameCrashed.Error())
			}
		case cancelled || remaining > 0:
			w.say("%s", formatCancelledRenameSummary(oldName, newName, edits, files, remaining, failed))
		case files > 0 || len(failed) > 0:
			w.say("%s", formatRenameSummary(oldName, newName, edits, files, failed))
		}
		return
	}
	if crashed {
		in.rename.say, in.rename.needs = errRenameCrashed.Error(), true
		w.say("%s", errRenameCrashed.Error())
		return
	}
	summary := formatRenameSummary(oldName, newName, edits, files, failed)
	if cancelled || remaining > 0 {
		summary = formatCancelledRenameSummary(oldName, newName, edits, files, remaining, failed)
	}
	w.say("%s", summary)
	w.closeInput(h, true)
}

// validateRenameResult checks every returned file against confinement, open
// buffer state (R64/R74/R95), read-only/conflict state, and edit bounds before
// any edit is applied.
// The confinement of each file is conf's, decided when the result came
// (confineAll), off the UI goroutine (R102).
func (w *Workspace) validateRenameResult(asked map[string]askedText, res RenameResult, conf map[string]confined) ([]validatedOpenRename, []validatedDiskRename, string) {
	seenPaths := make(map[string]bool, len(res.Files))
	var openWork []validatedOpenRename
	var diskWork []validatedDiskRename

	for _, fe := range res.Files {
		if len(fe.Edits) == 0 {
			continue
		}
		c, ok := conf[fe.Path]
		rel, abs, cerr := c.rel, c.abs, c.err
		if !ok || cerr != nil {
			return nil, nil, fmt.Sprintf("Rename refused: %s outside the workspace", display.SafeLine(fe.Path))
		}
		if seenPaths[rel] {
			return nil, nil, fmt.Sprintf("Rename refused: duplicate edits for %s", display.SafeLine(rel))
		}
		seenPaths[rel] = true

		edits := slices.Clone(fe.Edits)
		slices.SortFunc(edits, func(a, b RenameTextEdit) int {
			if a.Start != b.Start {
				return a.Start - b.Start
			}
			return a.End - b.End
		})
		for i, e := range edits {
			if e.Start < 0 || e.Start > e.End {
				return nil, nil, fmt.Sprintf("Rename refused: invalid edit range in %s", display.SafeLine(rel))
			}
			if i > 0 && edits[i-1].End > e.Start {
				return nil, nil, fmt.Sprintf("Rename refused: overlapping edits in %s", display.SafeLine(rel))
			}
		}

		t := w.tabs[rel]
		q, wasOpen := asked[rel]
		if t != nil {
			if !wasOpen {
				return nil, nil, fmt.Sprintf("Rename refused: %s opened during rename", display.SafeLine(rel))
			}
			if ro := t.doc.ReadOnlyReason(); ro != "" {
				return nil, nil, fmt.Sprintf("Rename refused: %s is %s", display.SafeLine(rel), ro)
			}
			if t.doc.DiskConflict() {
				return nil, nil, fmt.Sprintf("Rename refused: %s has a disk conflict", display.SafeLine(rel))
			}
			curSnap := t.doc.Buf.Snapshot()
			curUnsaved := t.doc.Modified()
			if t.doc != q.doc || curSnap.Rev() != q.rev || curUnsaved != q.unsaved {
				return nil, nil, fmt.Sprintf("Rename refused: %s changed during rename", display.SafeLine(rel))
			}
			if fe.FromOpen != curUnsaved {
				return nil, nil, fmt.Sprintf("Rename refused: %s saved state differs from gopls", display.SafeLine(rel))
			}
			if fe.FromOpen && fe.FedRev == 0 { // offsets on text nobody can name
				return nil, nil, fmt.Sprintf("Rename refused: gopls did not say which text of %s it read", display.SafeLine(rel))
			}
			if fe.FromOpen && fe.FedRev != int64(curSnap.Rev()) {
				return nil, nil, fmt.Sprintf("Rename refused: %s changed before gopls read it", display.SafeLine(rel))
			}
			bomShift := 0
			if !fe.FromOpen {
				// proven now, trusting no remembered hash: the buffer, as a
				// save would write it, is the very bytes gopls read
				format, ok := t.doc.HoldsBytes(curSnap, fe.DiskHash)
				if !ok {
					return nil, nil, fmt.Sprintf("%s changed, try again", display.SafeLine(rel))
				}
				if format.Encoding != buffer.UTF8 {
					return nil, nil, fmt.Sprintf("Rename refused: %s is not UTF-8", display.SafeLine(rel))
				}
				if format.BOM {
					bomShift = len("\ufeff")
				}
			}
			text := curSnap.Text()
			textLen := text.Len()
			chEdits := make([]change.Replace, len(edits))
			for i, e := range edits {
				start := e.Start - bomShift
				end := e.End - bomShift
				if start < 0 || end > textLen || start > end {
					return nil, nil, fmt.Sprintf("Rename refused: edit out of bounds in %s", display.SafeLine(rel))
				}
				if text.ClipOffset(start, rope.Left) != start || text.ClipOffset(end, rope.Left) != end {
					return nil, nil, fmt.Sprintf("Rename refused: edit splits UTF-8 in %s", display.SafeLine(rel))
				}
				chEdits[i] = change.Replace{Start: start, End: end, Text: e.NewText}
			}
			openWork = append(openWork, validatedOpenRename{
				rel:   rel,
				tab:   t,
				rev:   curSnap.Rev(),
				edits: chEdits,
			})
		} else {
			if wasOpen {
				return nil, nil, fmt.Sprintf("Rename refused: %s closed during rename", display.SafeLine(rel))
			}
			if fe.FromOpen {
				return nil, nil, fmt.Sprintf("Rename refused: %s is no longer open", display.SafeLine(rel))
			}
			if fe.DiskHash == [32]byte{} {
				return nil, nil, fmt.Sprintf("Rename refused: no content hash for %s", display.SafeLine(rel))
			}
			diskWork = append(diskWork, validatedDiskRename{
				rel:      rel,
				abs:      abs,
				diskHash: fe.DiskHash,
				edits:    edits,
			})
		}
	}

	slices.SortFunc(openWork, func(a, b validatedOpenRename) int { return strings.Compare(a.rel, b.rel) })
	slices.SortFunc(diskWork, func(a, b validatedDiskRename) int { return strings.Compare(a.rel, b.rel) })
	return openWork, diskWork, ""
}

func applyByteEdits(data []byte, edits []RenameTextEdit) ([]byte, error) {
	if len(edits) == 0 {
		return data, nil
	}
	delta := 0
	for i, e := range edits {
		if e.Start < 0 || e.Start > e.End || e.End > len(data) {
			return nil, errors.New("edit out of bounds")
		}
		if i > 0 && edits[i-1].End > e.Start {
			return nil, errors.New("overlapping edits")
		}
		if e.Start < len(data) && !utf8.RuneStart(data[e.Start]) {
			return nil, errors.New("edit splits UTF-8 character")
		}
		if e.End < len(data) && !utf8.RuneStart(data[e.End]) {
			return nil, errors.New("edit splits UTF-8 character")
		}
		delta += len(e.NewText) - (e.End - e.Start)
	}
	out := make([]byte, 0, max(0, len(data)+delta))
	pos := 0
	for _, e := range edits {
		out = append(out, data[pos:e.Start]...)
		out = append(out, e.NewText...)
		pos = e.End
	}
	out = append(out, data[pos:]...)
	return out, nil
}

func renameFSErr(err error) string {
	switch {
	case errors.Is(err, filestore.ErrChanged):
		return "changed on disk"
	case errors.Is(err, filestore.ErrUnknownOutcome):
		return "outcome unknown"
	case errors.Is(err, filestore.ErrReadOnly):
		return "read-only"
	case errors.Is(err, wire.ErrOutside):
		return "outside workspace"
	case errors.Is(err, filestore.ErrNotRegular):
		return "not a regular file"
	case errors.Is(err, filestore.ErrNeedsOverwrite):
		return "no atomic replace"
	default:
		return shortFSErr(err)
	}
}

func formatRenameSummary(oldName, newName string, edits, files int, failed []fileNote) string {
	head := fmt.Sprintf("renamed %s to %s (%s in %s)",
		display.SafeLine(oldName),
		display.SafeLine(newName),
		plural(edits, "edit"),
		plural(files, "file"),
	)
	if len(failed) == 0 {
		return head
	}
	return fmt.Sprintf("%s · %d failed: %s", head, len(failed), formatFileNotes(failed))
}

func formatCancelledRenameSummary(oldName, newName string, edits, files, remaining int, failed []fileNote) string {
	head := fmt.Sprintf("Rename cancelled: renamed %s to %s (%s in %s)",
		display.SafeLine(oldName),
		display.SafeLine(newName),
		plural(edits, "edit"),
		plural(files, "file"),
	)
	var notes []string
	if remaining > 0 {
		notes = append(notes, fmt.Sprintf("%s not updated", plural(remaining, "file")))
	}
	if len(failed) > 0 {
		notes = append(notes, fmt.Sprintf("%d failed: %s", len(failed), formatFileNotes(failed)))
	}
	if len(notes) == 0 {
		return head
	}
	return head + " · " + strings.Join(notes, "; ")
}
