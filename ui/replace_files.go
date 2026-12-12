package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// ---------------------------------------------------------------- replace across files
//
// DECISIONS, "Replace across files". CmdReplaceInFiles (cmd-shift-H in VS Code
// & standalone, cmd-shift-R in JetBrains) opens inputSearch with a second line
// for the replacement (in.repl = true). Nothing is modified until the user has
// previewed matches for the current search query (Enter) and explicitly applied
// (cmd-alt-enter or clicking "replace all"). Open files are edited in-memory as
// one undo group per file; unopened files are read and atomically replaced via
// w.cfg.Store (working identically in local and remote workspaces).

var errOutsideWorkspace = errors.New("outside workspace")

// openTabStamp identifies the exact document instance and buffer revision of
// an open tab at preview time (a bare buffer.Rev resets to 1 if closed and reopened).
type openTabStamp struct {
	doc *view.Document
	rev buffer.Rev
}

// replacePreview holds the validated preview state for one search query.
type replacePreview struct {
	query          string
	replaceable    int                       // total replaceable matches across open + disk files
	files          int                       // total files with replaceable matches
	openPaths      []string                  // open tab paths with matches (including read-only so apply reports them)
	openStamps     map[string]openTabStamp   // document identity + buffer rev at preview time for each open tab
	openDiskHashes map[string]filestore.Hash // clean disk hash at preview time for open tabs
	diskCandidates []string                  // unopened paths returned by search (including skipped/outside so apply reports them)
	diskHashes     map[string]filestore.Hash // sha256 at preview time for each readable unopened file with matches
}

type openTabPreview struct {
	matches  int
	doc      *view.Document
	rev      buffer.Rev
	readOnly string
	conflict bool
	modified bool
	diskHash filestore.Hash
	hasHash  bool
}

type fileNote struct {
	path   string
	reason string
}

// findDoc is the document of the find/search line of the input slot.
func (in *input) findDoc() *view.Document {
	if in.onRepl {
		return in.otherDoc
	}
	return in.doc
}

// syncSearchQuery invalidates any stale preview (or cancels an in-flight
// preview for an older query) whenever the search line's text or revision
// changes.
func (in *input) syncSearchQuery() {
	if in == nil || in.kind != inputSearch || !in.repl || in.search == nil {
		return
	}
	s := in.search
	if s.applying {
		return
	}
	q := in.query()
	rev := in.findDoc().Buf.Snapshot().Rev()
	if s.previewReady && (q != s.previewQuery || rev != s.previewRev) {
		s.previewReady = false
		s.preview = nil
		s.say = ""
		s.needs = false
	}
	if s.previewing && (q != s.previewQuery || rev != s.previewRev) {
		if s.cancel != nil {
			s.cancel()
			s.cancel = nil
		}
		s.previewing = false
		s.seq++
		s.say = ""
		s.needs = false
	}
}

// openReplaceFiles is CmdReplaceInFiles: opens inputSearch with the replace
// line (or adds it to an open inputSearch), seeded from a one-line selection
// else w.lastSearch, and w.lastRepl in the replace line.
func (w *Workspace) openReplaceFiles(h port.Host) {
	if w.inp == nil || w.inp.kind != inputSearch {
		w.openSearch(h)
	}
	in := w.inp
	if !in.repl {
		// If a plain search was in flight, cancel it so it does not open a
		// multibuffer and close the box while the user is typing a replacement.
		if s := in.search; s != nil && s.cancel != nil {
			s.cancel()
			s.cancel = nil
			s.seq++
			s.say, s.needs = "", false
		}
		in.otherDoc, in.other = w.boxEditor(w.lastRepl)
		in.repl = true
	}
	if want := in.query() != ""; want != in.onRepl {
		w.replaceSwap(h)
	}
	in.ed.SelectRange(paneHost{h}, 0, len(in.ed.Text()))
	w.syncFocus(h)
}

// replaceFilesEnter handles plain Enter in the replace line of inputSearch:
// never applies destructively; if no fresh preview is ready for the current
// query, triggers preview.
func (w *Workspace) replaceFilesEnter(h port.Host) {
	in := w.inp
	if in == nil || in.kind != inputSearch || !in.repl || in.search == nil {
		return
	}
	in.syncSearchQuery()
	s := in.search
	if s.applying {
		return
	}
	if s.previewReady && s.preview != nil && s.preview.replaceable > 0 {
		return
	}
	w.replaceFilesPreview(h)
}

// replaceFilesPreview runs an async preview search across the workspace
// (w.searchSvc for disk files + live in-memory scan of all open w.tabs).
func (w *Workspace) replaceFilesPreview(h port.Host) {
	in := w.inp
	if in == nil || in.kind != inputSearch || !in.repl || in.search == nil {
		return
	}
	s := in.search
	if s.applying {
		return
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.previewing = false
	s.previewReady = false
	s.preview = nil
	s.seq++

	q, r := in.query(), in.replText()
	w.lastSearch, w.lastRepl = q, r
	s.needs = true
	if q == "" {
		s.say = "type the text to search for"
		return
	}
	if why := w.replaceWhy(q, r); why != "" {
		s.say = why
		return
	}
	svc := w.searchSvc.Load()
	if svc == nil {
		s.say = "Search unavailable: no lookup service"
		return
	}

	// Scan all currently open tabs on the UI goroutine so dirty buffers are
	// counted accurately and stale disk hits for open tabs are deduplicated.
	openTabs := make(map[string]openTabPreview, len(w.tabs))
	for relPath, t := range w.tabs {
		if w.isLib(relPath) {
			continue // an outside file is never searched
		}
		snap := t.doc.Buf.Snapshot()
		seenHash, _, hasHash := t.doc.SeenAs()
		openTabs[relPath] = openTabPreview{
			matches:  countMatches(snap.Text().String(), q),
			doc:      t.doc,
			rev:      snap.Rev(),
			readOnly: t.doc.ReadOnlyReason(),
			conflict: t.doc.DiskConflict(),
			modified: t.doc.Modified(),
			diskHash: seenHash,
			hasHash:  hasHash,
		}
	}

	ctx, cancel := context.WithCancel(w.life)
	seq := s.seq
	rev := in.findDoc().Buf.Snapshot().Rev()
	s.cancel = cancel
	s.previewing = true
	s.previewQuery = q
	s.previewRev = rev
	s.say = "searching…"
	s.needs = false

	req := wire.SearchRequest{Pattern: q, IgnoreCase: strings.IndexFunc(q, unicode.IsUpper) < 0}
	w.mu.Lock()
	w.checks++
	w.mu.Unlock()

	w.loader("replace-preview", func() {
		var v wire.LookupResult
		var diskCandidates []string
		diskHashes := make(map[string]filestore.Hash)
		var diskMatches, diskFiles, diskSkipped int
		var err error
		crashed := true
		defer w.postDone(w.checkDone, func(h port.Host) {
			defer h.Invalidate()
			if crashed {
				err = errSearchCrashed
			}
			w.replaceFilesPreviewLanded(h, in, seq, q, rev, openTabs, v, diskCandidates, diskHashes, diskMatches, diskFiles, diskSkipped, err)
		})

		v, err = svc.ask(ctx, req)
		if err != nil || v.Layer == "" {
			crashed = false
			return
		}
		seen := make(map[string]bool, len(openTabs))
		for p := range openTabs {
			seen[p] = true
		}
		for _, g := range v.Groups {
			for _, hit := range g.Hits {
				if ctx.Err() != nil {
					err = ctx.Err()
					crashed = false
					return
				}
				if hit.External {
					if !seen[hit.Path] {
						seen[hit.Path] = true
						diskCandidates = append(diskCandidates, hit.Path)
						diskSkipped++
					}
					continue
				}
				rel, abs, cerr := w.confineReplacePath(hit.Path)
				if cerr != nil {
					if !seen[hit.Path] {
						seen[hit.Path] = true
						diskCandidates = append(diskCandidates, hit.Path)
						diskSkipped++
					}
					continue
				}
				if seen[rel] {
					continue
				}
				seen[rel] = true
				diskCandidates = append(diskCandidates, rel)

				data, id, rerr := w.cfg.Store.Read(ctx, abs)
				if rerr != nil || !id.Exists || !id.Hashed || isBinaryOrInvalidUTF8(data) {
					diskSkipped++
					continue
				}
				if n := countMatches(string(data), q); n > 0 {
					diskMatches += n
					diskFiles++
					diskHashes[rel] = id.Hash
				}
			}
		}
		slices.Sort(diskCandidates)
		crashed = false
	})
}

func (w *Workspace) replaceFilesPreviewLanded(
	h port.Host,
	in *input,
	seq int,
	q string,
	rev buffer.Rev,
	openTabs map[string]openTabPreview,
	v wire.LookupResult,
	diskCandidates []string,
	diskHashes map[string]filestore.Hash,
	diskMatches, diskFiles, diskSkipped int,
	err error,
) {
	live := !w.closed && w.inp == in && in.search != nil && in.search.seq == seq
	if !live {
		return
	}
	s := in.search
	s.previewing = false
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	// Verify query has not changed since preview started.
	if in.query() != q || in.findDoc().Buf.Snapshot().Rev() != rev {
		s.previewReady = false
		s.preview = nil
		s.say = ""
		s.needs = false
		return
	}
	if err != nil {
		first, _, _ := strings.Cut(err.Error(), "\n")
		s.say, s.needs = "search failed: "+display.SafeLine(first), true
		return
	}
	if v.Layer == "" {
		s.say, s.needs = "search unavailable: "+display.SafeLine(v.Fallback), true
		return
	}

	var openPaths []string
	openStamps := make(map[string]openTabStamp, len(openTabs))
	openDiskHashes := make(map[string]filestore.Hash, len(openTabs))
	openMatches, openFiles, readOnlyFiles, conflictFiles := 0, 0, 0, 0
	for p, info := range openTabs {
		matches := info.matches
		tabDoc := info.doc
		tabRev := info.rev
		readOnly := info.readOnly
		conflict := info.conflict
		modified := info.modified
		diskHash := info.diskHash
		hasHash := info.hasHash
		if t := w.tabs[p]; t != nil && t.doc != nil {
			snap := t.doc.Buf.Snapshot()
			if t.doc != tabDoc || snap.Rev() != tabRev {
				matches = countMatches(snap.Text().String(), q)
				tabDoc = t.doc
				tabRev = snap.Rev()
			}
			readOnly = t.doc.ReadOnlyReason()
			conflict = t.doc.DiskConflict()
			modified = t.doc.Modified()
			diskHash, _, hasHash = t.doc.SeenAs()
		}
		if matches == 0 {
			continue
		}
		openPaths = append(openPaths, p)
		openStamps[p] = openTabStamp{doc: tabDoc, rev: tabRev}
		if !modified && hasHash {
			openDiskHashes[p] = diskHash
		}
		switch {
		case readOnly != "":
			readOnlyFiles++
		case conflict:
			conflictFiles++
		default:
			openMatches += matches
			openFiles++
		}
	}
	slices.Sort(openPaths)

	totalMatches := openMatches + diskMatches
	totalFiles := openFiles + diskFiles

	var tail []string
	tail = append(tail, wire.Coverage(v)...)
	if len(v.Notes) > 0 {
		tail = append(tail, display.SafeLine(v.Notes[0]))
	}
	if readOnlyFiles > 0 {
		tail = append(tail, fmt.Sprintf("%d read-only", readOnlyFiles))
	}
	if conflictFiles > 0 {
		tail = append(tail, fmt.Sprintf("%d conflicted", conflictFiles))
	}
	if diskSkipped > 0 {
		tail = append(tail, fmt.Sprintf("%d skipped", diskSkipped))
	}

	quoted := quoteSearchQuery(q)
	if totalMatches == 0 {
		s.previewReady = false
		s.preview = nil
		line := "no matches for " + quoted
		if readOnlyFiles > 0 || conflictFiles > 0 || diskSkipped > 0 {
			line = "no replaceable matches for " + quoted
		}
		if len(tail) > 0 {
			line += " · " + strings.Join(tail, " · ")
		}
		s.say, s.needs = line, true
		return
	}

	s.previewReady = true
	s.preview = &replacePreview{
		query:          q,
		replaceable:    totalMatches,
		files:          totalFiles,
		openPaths:      openPaths,
		openStamps:     openStamps,
		openDiskHashes: openDiskHashes,
		diskCandidates: diskCandidates,
		diskHashes:     diskHashes,
	}
	line := fmt.Sprintf("%s in %s — cmd-alt-enter to replace all", matchPlural(totalMatches), plural(totalFiles, "file"))
	if len(tail) > 0 {
		line += " · " + strings.Join(tail, " · ")
	}
	s.say, s.needs = line, false
}

// replaceFilesApply applies the previewed replacement: open tabs in-memory on
// the UI goroutine (one undo group per file), unopened files off the UI
// goroutine via w.cfg.Store.
func (w *Workspace) replaceFilesApply(h port.Host) {
	in := w.inp
	if in == nil || in.kind != inputSearch || !in.repl || in.search == nil {
		return
	}
	s := in.search
	if s.applying {
		return
	}
	in.syncSearchQuery()

	q, r := in.query(), in.replText()
	w.lastSearch, w.lastRepl = q, r
	if q == "" {
		s.say, s.needs = "type the text to search for", true
		return
	}
	if why := w.replaceWhy(q, r); why != "" {
		s.say, s.needs = why, true
		w.say("%s", why)
		return
	}
	if s.previewing {
		s.say, s.needs = "searching… wait for preview first", true
		return
	}
	if !s.previewReady || s.preview == nil || s.preview.query != q {
		s.say, s.needs = "preview matches first (enter)", true
		return
	}
	if s.preview.replaceable == 0 {
		s.say, s.needs = "no matches for "+quoteSearchQuery(q), true
		return
	}

	prev := s.preview
	// Build unified open vs disk sets using the live w.tabs right now so any
	// file opened between preview and apply is routed through the open-file
	// in-memory path instead of clobbering it on disk.
	openSet := map[string]bool{}
	var openPaths []string
	var diskPaths []string
	diskSeen := map[string]bool{}

	for _, p := range prev.openPaths {
		if _, ok := w.tabs[p]; ok {
			if !openSet[p] {
				openSet[p] = true
				openPaths = append(openPaths, p)
			}
		} else if !diskSeen[p] {
			diskSeen[p] = true
			diskPaths = append(diskPaths, p)
		}
	}
	for _, p := range prev.diskCandidates {
		if _, ok := w.tabs[p]; ok {
			if !openSet[p] {
				openSet[p] = true
				openPaths = append(openPaths, p)
			}
		} else if !diskSeen[p] {
			diskSeen[p] = true
			diskPaths = append(diskPaths, p)
		}
	}
	// Also include any open tab that was opened/edited since preview if it's in
	// w.tabs and not yet in openSet? Only files in prev are applied, so we
	// don't surprise the user with unpreviewed files.
	slices.Sort(openPaths)
	slices.Sort(diskPaths)

	var skipped, failed []fileNote
	openReplaced, openFiles := 0, 0

	// 1. Apply to open files synchronously on the UI goroutine.
	for _, p := range openPaths {
		t := w.tabs[p]
		if t == nil {
			continue
		}
		if ro := t.doc.ReadOnlyReason(); ro != "" {
			if countMatches(t.doc.Buf.Snapshot().Text().String(), q) > 0 {
				failed = append(failed, fileNote{path: p, reason: ro})
			}
			continue
		}
		if t.doc.DiskConflict() {
			if countMatches(t.doc.Buf.Snapshot().Text().String(), q) > 0 {
				skipped = append(skipped, fileNote{path: p, reason: "disk conflict"})
			}
			continue
		}
		snap := t.doc.Buf.Snapshot()
		var expectedRev buffer.Rev
		if stamp, wasOpen := prev.openStamps[p]; wasOpen {
			if t.doc == stamp.doc {
				if snap.Rev() != stamp.rev {
					skipped = append(skipped, fileNote{path: p, reason: "changed since preview"})
					continue
				}
				expectedRev = stamp.rev
			} else {
				// Tab was closed and re-opened as a new Document between preview
				// and apply: only apply if clean and matching the previewed disk hash.
				expectHash, hadHash := prev.openDiskHashes[p]
				seenHash, _, hasHash := t.doc.SeenAs()
				if !hadHash || t.doc.Modified() || !hasHash || seenHash != expectHash {
					skipped = append(skipped, fileNote{path: p, reason: "changed since preview"})
					continue
				}
				expectedRev = snap.Rev()
			}
		} else {
			// File was unopened at preview time and opened before apply: only
			// apply if it is still unmodified and matches the previewed disk hash.
			expectHash, hadHash := prev.diskHashes[p]
			seenHash, _, hasHash := t.doc.SeenAs()
			if !hadHash || t.doc.Modified() || !hasHash || seenHash != expectHash {
				if hadHash || countMatches(snap.Text().String(), q) > 0 {
					skipped = append(skipped, fileNote{path: p, reason: "changed since preview"})
				}
				continue
			}
			expectedRev = snap.Rev()
		}
		n, why := w.replaceOpenTab(h, t, expectedRev, q, r)
		if n > 0 {
			openReplaced += n
			openFiles++
		}
		if why != "" {
			failed = append(failed, fileNote{path: p, reason: why})
		}
	}

	expectHashes := make(map[string]filestore.Hash, len(diskPaths))
	for _, p := range diskPaths {
		if hash, ok := prev.diskHashes[p]; ok {
			expectHashes[p] = hash
		} else if hash, ok := prev.openDiskHashes[p]; ok {
			expectHashes[p] = hash
		}
	}

	// Consume the preview so a second cmd-alt-enter cannot re-apply blindly.
	s.previewReady = false
	s.preview = nil

	// 2. If no unopened disk files remain, finish immediately.
	if len(diskPaths) == 0 {
		summary := formatReplaceSummary(openReplaced, openFiles, skipped, failed)
		s.say = summary
		s.needs = len(failed) > 0 || len(skipped) > 0
		w.say("%s", summary)
		return
	}

	// 3. Process unopened disk files off the UI goroutine via w.cfg.Store,
	// under a hold of the close gate (R98), as rename's: a close's check
	// waits for the whole apply.
	release, held := w.gate.Hold("replacing across files")
	if !held {
		return // a close has decided: no file is touched
	}
	ctx, cancel := context.WithCancel(w.life)
	s.seq++
	seq := s.seq
	s.applying = true
	s.cancel = cancel
	s.say = "replacing…"
	s.needs = false

	w.mu.Lock()
	w.checks++
	w.mu.Unlock()

	w.loader("replace-apply", func() {
		defer release() // after the result is posted
		diskReplaced, diskFiles := 0, 0
		remaining := 0
		cancelled := false
		crashed := true
		defer w.postDone(w.checkDone, func(h port.Host) {
			defer h.Invalidate()
			w.replaceFilesApplyLanded(h, in, seq, openReplaced+diskReplaced, openFiles+diskFiles, remaining, cancelled, skipped, failed, crashed)
		})

		for i, raw := range diskPaths {
			if ctx.Err() != nil {
				cancelled = true
				remaining = len(diskPaths) - i
				crashed = false
				return
			}
			rel, abs, cerr := w.confineReplacePath(raw)
			if cerr != nil {
				switch {
				case errors.Is(cerr, errOutsideWorkspace):
					skipped = append(skipped, fileNote{path: raw, reason: "outside workspace"})
				case errors.Is(cerr, os.ErrNotExist):
					skipped = append(skipped, fileNote{path: raw, reason: "missing"})
				default:
					failed = append(failed, fileNote{path: raw, reason: shortFSErr(cerr)})
				}
				continue
			}
			if w.isOpenTab(rel) {
				skipped = append(skipped, fileNote{path: rel, reason: "opened during replace"})
				continue
			}
			data, id, rerr := w.cfg.Store.Read(ctx, abs)
			if rerr != nil {
				if ctx.Err() != nil {
					cancelled = true
					remaining = len(diskPaths) - i
					crashed = false
					return
				}
				switch {
				case errors.Is(rerr, wire.ErrOutside):
					skipped = append(skipped, fileNote{path: rel, reason: "outside workspace"})
				case errors.Is(rerr, filestore.ErrNotRegular):
					skipped = append(skipped, fileNote{path: rel, reason: "not a regular file"})
				default:
					failed = append(failed, fileNote{path: rel, reason: shortFSErr(rerr)})
				}
				continue
			}
			if _, absNow, cerr := w.confineReplacePath(raw); cerr != nil || absNow != abs {
				skipped = append(skipped, fileNote{path: rel, reason: "outside workspace"})
				continue
			}
			if !id.Exists {
				skipped = append(skipped, fileNote{path: rel, reason: "missing"})
				continue
			}
			if !id.Hashed {
				failed = append(failed, fileNote{path: rel, reason: "unhashed file"})
				continue
			}
			if changeset.IsBinary(data) {
				skipped = append(skipped, fileNote{path: rel, reason: "binary"})
				continue
			}
			if !utf8.Valid(data) {
				skipped = append(skipped, fileNote{path: rel, reason: "not UTF-8"})
				continue
			}
			expectHash, hadHash := expectHashes[rel]
			if hadHash && id.Hash != expectHash {
				skipped = append(skipped, fileNote{path: rel, reason: "changed since preview"})
				continue
			}
			out, n := replaceLiteralBytes(data, q, r)
			if n == 0 {
				continue
			}
			if !hadHash {
				skipped = append(skipped, fileNote{path: rel, reason: "changed since preview"})
				continue
			}
			if w.isOpenTab(rel) {
				skipped = append(skipped, fileNote{path: rel, reason: "opened during replace"})
				continue
			}
			_, werr := w.cfg.Store.Replace(ctx, abs, filestore.Expect{Hash: expectHash}, sha256.Sum256(out), out, filestore.Options{})
			if werr != nil {
				if ctx.Err() != nil && errors.Is(werr, context.Canceled) {
					cancelled = true
					remaining = len(diskPaths) - i
					crashed = false
					return
				}
				switch {
				case errors.Is(werr, filestore.ErrChanged):
					failed = append(failed, fileNote{path: rel, reason: "changed on disk"})
				case errors.Is(werr, filestore.ErrUnknownOutcome):
					failed = append(failed, fileNote{path: rel, reason: "outcome unknown"})
				case errors.Is(werr, filestore.ErrReadOnly):
					failed = append(failed, fileNote{path: rel, reason: "read-only"})
				case errors.Is(werr, wire.ErrOutside):
					skipped = append(skipped, fileNote{path: rel, reason: "outside workspace"})
				case errors.Is(werr, filestore.ErrNotRegular):
					skipped = append(skipped, fileNote{path: rel, reason: "not a regular file"})
				case errors.Is(werr, filestore.ErrNeedsOverwrite):
					failed = append(failed, fileNote{path: rel, reason: "no atomic replace"})
				default:
					failed = append(failed, fileNote{path: rel, reason: shortFSErr(werr)})
				}
				continue
			}
			diskReplaced += n
			diskFiles++
		}
		crashed = false
	})
}

func (w *Workspace) replaceFilesApplyLanded(
	h port.Host,
	in *input,
	seq int,
	replaced, files, remaining int,
	cancelled bool,
	skipped, failed []fileNote,
	crashed bool,
) {
	live := !w.closed && w.inp == in && in.search != nil && in.search.seq == seq
	if live {
		in.search.applying = false
		if in.search.cancel != nil {
			in.search.cancel()
			in.search.cancel = nil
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
				w.say("Replace failed after replacing %d in %s (see log)", replaced, plural(files, "file"))
			} else {
				w.say("Replace failed (see log)")
			}
		case cancelled || remaining > 0:
			w.say("%s", formatCancelledReplaceSummary(replaced, files, remaining, skipped, failed))
		case files > 0 || len(skipped) > 0 || len(failed) > 0:
			w.say("%s", formatReplaceSummary(replaced, files, skipped, failed))
		}
		return
	}
	if crashed {
		in.search.say, in.search.needs = "replace failed: crashed (logged)", true
		return
	}
	summary := formatReplaceSummary(replaced, files, skipped, failed)
	if cancelled || remaining > 0 {
		summary = formatCancelledReplaceSummary(replaced, files, remaining, skipped, failed)
	}
	in.search.say = summary
	in.search.needs = len(failed) > 0 || len(skipped) > 0 || cancelled || remaining > 0
	w.say("%s", summary)
}

// replaceOpenTab replaces all literal smart-case matches of q with r in open
// tab t as a single undo group (view.Human), refusing if the buffer changed
// from expectedRev since preview.
func (w *Workspace) replaceOpenTab(h port.Host, t *tab, expectedRev buffer.Rev, q, r string) (int, string) {
	snap := t.doc.Buf.Snapshot()
	if snap.Rev() != expectedRev {
		return 0, "changed since preview"
	}
	ms := matchesIn(nil, 0, snap.Text().String(), 0, q)
	if len(ms) == 0 {
		return 0, ""
	}
	edits := make([]change.Replace, len(ms))
	for i, m := range ms {
		edits[i] = change.Replace{Start: m.a, End: m.b, Text: r}
	}
	res := t.ed.Replace(paneHost{h}, expectedRev, edits, view.ReplaceOpts{})
	if res.Stale {
		return 0, "changed since preview"
	}
	if res.Why != "" {
		return 0, res.Why
	}
	return len(edits), ""
}

// confineReplacePath resolves raw strictly inside the workspace root, returning
// the workspace-relative slash path and the store path. Rejects paths outside
// the workspace or escaping via symlinks. Safe to call off the UI goroutine.
func (w *Workspace) confineReplacePath(raw string) (rel, abs string, err error) {
	if raw == "" {
		return "", "", errOutsideWorkspace
	}
	if w.ids == nil {
		r, ok := posixpath.Rel(w.cfg.Root, raw, false)
		if !ok {
			return "", "", errOutsideWorkspace
		}
		return r, w.storePath(r), nil
	}

	root := w.cfg.Root
	realRoot := fileid.Real(root)
	p := filepath.FromSlash(raw)
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	real, err := diskguard.EvalSymlinks(p)
	if err != nil {
		if os.IsNotExist(err) {
			// Follow any dangling symlink chain at p so a dangling symlink
			// pointing outside realRoot is rejected as outside the workspace.
			cur := p
			for range 40 {
				fi, lerr := diskguard.Lstat(cur)
				if lerr != nil || fi.Mode()&os.ModeSymlink == 0 {
					break
				}
				target, rerr := diskguard.Readlink(cur)
				if rerr != nil {
					return "", "", errOutsideWorkspace
				}
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(cur), target)
				}
				cur = filepath.Clean(target)
			}
			rp := fileid.Real(cur)
			if rp == realRoot || !within(realRoot, rp) {
				return "", "", errOutsideWorkspace
			}
			r, rerr := w.rel(p)
			if rerr != nil {
				return "", "", errOutsideWorkspace
			}
			return r, filepath.Join(root, filepath.FromSlash(r)), nil
		}
		return "", "", err
	}
	if real == realRoot || !within(realRoot, real) {
		return "", "", errOutsideWorkspace
	}
	r, rerr := w.rel(p)
	if rerr != nil {
		rp, perr := filepath.Rel(realRoot, real)
		if perr != nil || rp == "." || strings.HasPrefix(rp, "..") {
			return "", "", errOutsideWorkspace
		}
		r = filepath.ToSlash(rp)
	}
	return r, filepath.Join(root, filepath.FromSlash(r)), nil
}

// isOpenTab reports whether rel is currently open in w.tabs (safe off the UI goroutine).
func (w *Workspace) isOpenTab(rel string) bool {
	w.mu.Lock()
	_, ok := w.names[rel]
	w.mu.Unlock()
	return ok
}

func isBinaryOrInvalidUTF8(data []byte) bool {
	return changeset.IsBinary(data) || !utf8.Valid(data)
}

func countMatches(s, q string) int {
	return len(matchesIn(nil, 0, s, 0, q))
}

// replaceLiteralBytes replaces all non-overlapping literal smart-case matches
// of q in data with repl (using the exact same matcher as ui/find.go).
func replaceLiteralBytes(data []byte, q, repl string) ([]byte, int) {
	s := string(data)
	ms := matchesIn(nil, 0, s, 0, q)
	if len(ms) == 0 {
		return data, 0
	}
	var b strings.Builder
	b.Grow(len(data) + len(ms)*max(0, len(repl)-len(q)))
	pos := 0
	for _, m := range ms {
		b.WriteString(s[pos:m.a])
		b.WriteString(repl)
		pos = m.b
	}
	b.WriteString(s[pos:])
	return []byte(b.String()), len(ms)
}

func matchPlural(n int) string {
	if n == 1 {
		return "1 match"
	}
	return fmt.Sprintf("%d matches", n)
}

func quoteSearchQuery(q string) string {
	typed := q
	if len(typed) > 40 {
		typed = typed[:cutAt(typed, 40)] + "…"
	}
	return "“" + display.SafeLine(typed) + "”"
}

func formatReplaceSummary(replaced, files int, skipped, failed []fileNote) string {
	head := fmt.Sprintf("replaced %d in %s", replaced, plural(files, "file"))
	var notes []string
	if len(skipped) > 0 {
		notes = append(notes, fmt.Sprintf("%d skipped: %s", len(skipped), formatFileNotes(skipped)))
	}
	if len(failed) > 0 {
		notes = append(notes, fmt.Sprintf("%d failed: %s", len(failed), formatFileNotes(failed)))
	}
	if len(notes) == 0 {
		return head
	}
	return head + " · " + strings.Join(notes, "; ")
}

func formatCancelledReplaceSummary(replaced, files, remaining int, skipped, failed []fileNote) string {
	head := fmt.Sprintf("Replace cancelled: replaced %d in %s", replaced, plural(files, "file"))
	var notes []string
	if remaining > 0 {
		notes = append(notes, fmt.Sprintf("%s not updated", plural(remaining, "file")))
	}
	if len(skipped) > 0 {
		notes = append(notes, fmt.Sprintf("%d skipped: %s", len(skipped), formatFileNotes(skipped)))
	}
	if len(failed) > 0 {
		notes = append(notes, fmt.Sprintf("%d failed: %s", len(failed), formatFileNotes(failed)))
	}
	if len(notes) == 0 {
		return head
	}
	return head + " · " + strings.Join(notes, "; ")
}

func formatFileNotes(notes []fileNote) string {
	parts := make([]string, len(notes))
	for i, n := range notes {
		parts[i] = fmt.Sprintf("%s (%s)", display.SafeLine(n.path), display.SafeLine(n.reason))
	}
	return strings.Join(parts, ", ")
}

func shortFSErr(err error) string {
	if err == nil {
		return ""
	}
	first, _, _ := strings.Cut(err.Error(), "\n")
	return display.SafeLine(first)
}
