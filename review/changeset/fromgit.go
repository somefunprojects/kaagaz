package changeset

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/likeness"
	"golang.org/x/text/unicode/norm"
)

// The working side from git's list (R117 B piece 3). With Options.Git set,
// Load asks git which paths of the working tree differ from the base and
// reads only those; every other path is the base's. git's view decides
// what is a change (filters, line ends, core.fileMode, index flags,
// submodules); this package still reads every listed file itself, as the
// walk did (R22.5), so what is shown is the bytes on disk. This package
// starts no program (R9): the caller passes git's list in.

// GitList is git's view of a working tree, for Options.Git. Paths are
// relative to dir, slash-separated.
type GitList interface {
	// List lists what the working tree of dir changes from base (a
	// commit or tree id), and with ignored the paths ignore rules leave
	// out (a re-list compares rows only).
	List(ctx context.Context, dir, base string, ignored bool) (*WorkList, error)
	// Hash returns git's blob id of each file at paths, as `git add`
	// would store it (filters and line ends applied); "" where git cannot
	// say.
	Hash(ctx context.Context, dir string, paths []string) ([]string, error)
	// Converts says, of each file at paths, whether git changes its
	// bytes on their way in (an attribute or core.autocrlf; no filter is
	// run to say so).
	Converts(ctx context.Context, dir string, paths []string) ([]bool, error)
	// Submodules says what git status says of each submodule at paths
	// whose checkout differs from its commit ("modified content").
	Submodules(ctx context.Context, dir string, paths []string) (map[string]string, error)
	// Repos says which of the folders at paths below dir hold a .git that
	// is no row: git takes the folder for a repository of its own, or its
	// ignore rules leave the folder out (git decides: R117 B hiding #5).
	Repos(ctx context.Context, dir string, paths []string) (map[string]bool, error)
}

// WorkStatus is how git lists a path.
type WorkStatus uint8

const (
	// WorkChanged: tracked and changed (modified, added to the index,
	// type changed, unmerged, or renamed by git: OldPath).
	WorkChanged WorkStatus = iota + 1
	WorkDeleted
	// WorkUntracked: an untracked file (BaseID set: the base has it, the
	// index does not: no longer tracked).
	WorkUntracked
	// WorkFolder: an untracked folder; Files are its files.
	WorkFolder
	// WorkNested: an untracked folder holding its own repository.
	WorkNested
	// WorkSubmodule: a submodule whose recorded commit or content differs.
	WorkSubmodule
	// WorkUnreadable: a folder git could not open (Detail: why); a path
	// with its slash.
	WorkUnreadable
)

// WorkRow is one path git lists.
type WorkRow struct {
	Path    string
	OldPath string // the old path of git's own rename (staged), else ""
	Status  WorkStatus
	Score   int // git's similarity of a rename
	// BaseID is the base's blob id ("" for none); WorkID the working
	// side's when git knows it without reading the file.
	BaseID, WorkID string
	// Mode is git's mode of the working side (core.fileMode honoured), 0
	// when git does not say.
	Mode uint32
	// Converts: git may convert this file between disk and its blob;
	// LineEnds: only its line ends (git's clean is CRLF to LF).
	Converts, LineEnds bool
	// Files of a WorkFolder row; a nested repository's folder ends in "/".
	Files []string
	// Detail says what git says of a WorkSubmodule or WorkUnreadable row.
	Detail string
}

// WorkList is one git list of a working tree.
type WorkList struct {
	Rows []WorkRow
	// More rows git listed were not kept.
	More int
	// Ignored are the paths ignore rules leave out (an ignored folder
	// once, with its slash); IgnoredCut when the listing was cut.
	Ignored    []string
	IgnoredCut bool
	// IgnoredFailed: git's listing of ignored paths failed; the rest
	// loads, and a warning says the ignored are not known.
	IgnoredFailed bool
	// IgnoredGroups: of an Ignored path below a folder ignore rules leave
	// out (git lists it path by path), that topmost folder, with its slash.
	IgnoredGroups map[string]string
	// Notes are git's warnings, raw.
	Notes []string
	// Unconfirmed are short labels of git's could-not-open warnings that
	// name no folder the disk has unreadable: the load fails closed on
	// them (UnconfirmedPath).
	Unconfirmed []string
	// CaseOnly are untracked names git took for a tracked file of another
	// case (core.ignorecase): one that is the same file as a base file is
	// that file renamed.
	CaseOnly []string
	// Hollow are the untracked folders that hold no untracked file
	// (empty, only ignored files, or only a folder named .git), with a
	// slash: looked through for a .git that is not a repository.
	Hollow []string
	// Filters is the sentence about filter drivers listed files use ("":
	// none); FilterDrivers: some are configured.
	Filters       string
	FilterDrivers bool
	// HooksPath is core.hooksPath as configured ("": git's own folder).
	HooksPath string
	// Settings are the values of the settings git's list watches
	// (core.hooksPath, core.excludesFile, filter.*), as one string.
	Settings string
}

// key is how Moved compares rows of two lists: path first.
func (r *WorkRow) key() string {
	return r.Path + "\x00" + fmt.Sprint(r.Status) + "\x00" + r.OldPath + "\x00" + strings.Join(r.Files, "\x00")
}

// listed is what a load from git's list keeps for Moved and Refresh.
type listed struct {
	git  GitList
	dir  string // the root given to List
	base string // the base commit id
	keys []string
	// ids are git's blob ids of working files (WorkID, or hashed for
	// pairing); baseIDs the base blob ids of deleted rows.
	ids, baseIDs map[string]string
	renames      []pair   // git's own (staged) renames
	noLonger     []string // untracked files the base holds
	// rawSums are the SHA-256 of the bytes on disk of files shown on
	// git's cleaned side (CRLF to LF): TargetSum's, for tabs and disk
	// checks, which hold the bytes on disk.
	rawSums map[string]Sum
	// filters: a filter driver is configured (Refresh cannot clean).
	filters bool
	// unconfirmed: git could not open a folder the load does not name as
	// one unreadable row (UnconfirmedPath); unsure, the last list's
	// unconfirmed labels, sorted (Moved compares them).
	unconfirmed bool
	// cut says what git's list or MaxNewFiles left out ("": nothing):
	// one row at CutPath, so the review is never done (R117 B hiding #4)
	cut string
	// unlisted: torn at the bound before git's first list came (no
	// settings were listed to record)
	unlisted bool
	unsure   []string
	// subs are the submodules added (false) or removed (true) since the
	// base, with their slash: one added or deleted row each.
	subs map[string]bool
	// converts says, of each file git listed, whether an attribute or
	// core.autocrlf has git change its bytes on the way in (git's
	// check-attr); a file not listed is not known.
	converts map[string]bool
}

// goID is the blob id git gives data, computed here, when git's clean
// leaves data as it is: git said nothing converts p, or, not known, no
// filter driver is configured and data is UTF-8 text with no CR (line
// ends) and no "$Id" (ident); else "" and git is asked.
func (lt *listed) goID(p string, data []byte) string {
	conv, known := lt.converts[p]
	switch {
	case data == nil || conv:
		return ""
	case !known && (lt.filters || !utf8.Valid(data) || bytes.ContainsAny(data, "\r\x00") || bytes.Contains(data, []byte("$Id"))):
		return ""
	}
	return blobID(data, len(lt.base))
}

func keysOf(rows []WorkRow) []string {
	keys := make([]string, len(rows))
	for i := range rows {
		keys[i] = rows[i].key()
	}
	slices.Sort(keys)
	return keys
}

// warnedAgain carries a later list's could-not-open warnings into the
// load, as the first list's are taken (fail closed): its unconfirmed
// labels, and an unreadable row the load does not have yet (an atom, or,
// over a listed path, a label and UnconfirmedPath).
func (lt *listed) warnedAgain(w *walker, first, again *WorkList, warnings *[]string) {
	for _, u := range again.Unconfirmed {
		if !slices.Contains(*warnings, u) {
			*warnings = append(*warnings, u)
		}
		lt.unconfirmed = true
	}
	lt.unsure = slices.Sorted(slices.Values(again.Unconfirmed))
	for _, r := range again.Rows {
		d := dirPath(r.Path)
		if r.Status != WorkUnreadable {
			continue
		}
		if _, ok := w.m.Entries[d]; ok {
			continue // the load has it
		}
		if listedBelow(first.Rows, d) || listedBelow(again.Rows, d) {
			if label := quote(d) + ": unreadable, listed files shown"; !slices.Contains(*warnings, label) {
				*warnings = append(*warnings, label)
			}
			lt.unconfirmed = true
			continue
		}
		w.m.Entries[d] = unreadableDir(w.top, r)
	}
}

// listedBelow reports whether a row other than an unreadable folder's
// names a path below dir (with its slash).
func listedBelow(rows []WorkRow, dir string) bool {
	for i := range rows {
		r := &rows[i]
		if r.Status == WorkUnreadable {
			continue
		}
		if strings.HasPrefix(r.Path, dir) || r.OldPath != "" && strings.HasPrefix(r.OldPath, dir) {
			return true
		}
		for _, f := range r.Files {
			if strings.HasPrefix(f, dir) {
				return true
			}
		}
	}
	return false
}

// ErrTreeChanged is matched (errors.Is) by a GitList.List error that says
// a file of the working tree changed under git as it listed: the load
// lists again, within its passes, and is torn if it never stops.
var ErrTreeChanged = errors.New("a file changed under git's list")

// unreadableDir is the entry of a folder git could not open: changed
// during scan when it is gone now (removed while git listed: ENOENT or
// ENOTDIR at its lstat), else unreadable (any other error, EACCES among them).
func unreadableDir(top string, r WorkRow) MEntry {
	if _, err := diskguard.Lstat(filepath.Join(top, r.Path)); errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return scanChanged("removed while it was scanned")
	}
	return unreadable("directory: " + r.Detail)
}

// dirPath is p as the manifest names a folder: with one trailing slash.
func dirPath(p string) string { return strings.TrimSuffix(p, "/") + "/" }

// gitTree makes the working tree's manifest from git's list: the base's
// entries, with every listed path read from disk (or removed).
func gitTree(ctx context.Context, top string, base *Manifest, baseID string, bsrc *repoBlobs, o Options, bud *gitobj.Budget) (*walker, *listed, []string, *WorkList, error) {
	w := &walker{top: top, b: bud, base: base, retainMax: int64(o.hugeBytes()), loadBytes: o.loadBytes(),
		over: map[string]bool{}, data: map[string][]byte{}, first: map[string]fileStat{}, maxScans: o.MaxScans}
	w.m = NewManifest()
	maps.Copy(w.m.Entries, base.Entries)
	listed0 := time.Now().UnixNano()
	wl, err := o.Git.List(ctx, top, baseID, true)
	// a tracked file gone or rewritten under git's list (an agent's git
	// mv, rm or checkout; ErrTreeChanged, the source decides) fails the
	// whole list: git lists again after the read passes' pauses, within
	// their bound (R16); still failing so at the bound, the tree is torn.
	// Any other failure ends the load as before, at once.
	for pass := 2; errors.Is(err, ErrTreeChanged); pass++ {
		if pass <= w.passes() {
			w.pause(ctx, scanPauseBefore(pass))
		}
		if ctx.Err() != nil {
			return nil, nil, nil, nil, ctx.Err()
		}
		if pass > w.passes() || w.b.Exhausted() {
			wl, err = &WorkList{}, nil
			w.m.Entries[TopPath] = scanChanged("removed while it was scanned")
			break
		}
		listed0 = time.Now().UnixNano()
		wl, err = o.Git.List(ctx, top, baseID, true)
	}
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("git's list of the working tree: %w", err)
	}
	lt := &listed{git: o.Git, dir: top, base: baseID, keys: keysOf(wl.Rows), ids: map[string]string{}, baseIDs: map[string]string{},
		rawSums: map[string]Sum{}, filters: wl.FilterDrivers, converts: map[string]bool{}, subs: map[string]bool{},
		unlisted: w.m.Entries[TopPath].Type == TypeScanChanged}
	var lineEnds []string
	limitFiles, limitBytes := o.ExamineFiles, o.ExamineBytes
	if limitFiles == 0 {
		limitFiles = DefaultExamineFiles
	}
	if limitBytes == 0 {
		limitBytes = DefaultExamineBytes
	}
	var warnings, read, newFiles []string
	modes := map[string]Mode{}
	// a submodule is one row, never read inside (ruling 3): what git says
	// of its commit and its checkout
	subs := map[string][]string{}
	var linked []string
	for d := range bsrc.gitlinks {
		if underAny(bsrc.gitlinks, d+"/") == "" {
			linked = append(linked, d)
		}
	}
	for _, r := range wl.Rows { // a submodule the base does not hold: added
		if r.Status == WorkSubmodule && !bsrc.gitlinks[r.Path] {
			linked = append(linked, r.Path)
		}
	}
	if len(linked) > 0 && w.m.Entries[TopPath].Type != TypeScanChanged { // torn at the bound: no list to ask of
		slices.Sort(linked)
		dirty, err := o.Git.Submodules(ctx, top, linked)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("git's status of the submodules: %w", err)
		}
		for p, said := range dirty {
			subs[p] = append(subs[p], said)
		}
	}
	for _, r := range wl.Rows {
		switch r.Status {
		case WorkDeleted:
			delete(w.m.Entries, r.Path)
			lt.baseIDs[r.Path] = r.BaseID
			// a submodule removed: one deleted row, unless git lists paths
			// below it (its files now tracked by the outer index): those
			// rows are shown, never covered
			if bsrc.gitlinks[r.Path] && !listedBelow(wl.Rows, dirPath(r.Path)) {
				w.m.Entries[dirPath(r.Path)] = describe(TypeUnexamined, "submodule, removed: not shown")
				lt.subs[dirPath(r.Path)] = true
				delete(subs, r.Path)
			}
		case WorkNested:
			w.m.Entries[dirPath(r.Path)] = describe(TypeUnexamined, NestedRepoDetail)
		case WorkUnreadable:
			// one atom never hides a path git listed below it (a tracked
			// change, a new file): those rows stay, and git's word is a
			// warning
			if listedBelow(wl.Rows, dirPath(r.Path)) {
				warnings = append(warnings, quote(dirPath(r.Path))+": unreadable, listed files shown")
				lt.unconfirmed = true // what else it holds is not known
				continue
			}
			w.m.Entries[dirPath(r.Path)] = unreadableDir(w.top, r)
		case WorkFolder:
			if n, size, over := w.countFiles(r.Files, limitFiles, limitBytes); over {
				at := dirPath(r.Path)
				if r.Path == "" { // the root itself untracked (Confine)
					at = TopPath
				}
				w.m.Entries[at] = describe(TypeUnexamined, fmt.Sprintf(
					"a directory tree absent from the base, with more than %d files or %d bytes (at least %d files, %d bytes)",
					limitFiles, limitBytes, n, size))
				continue
			}
			for _, f := range r.Files {
				if strings.HasSuffix(f, "/") {
					w.m.Entries[f] = describe(TypeUnexamined, NestedRepoDetail)
				} else if _, inBase := base.Entries[f]; inBase {
					read = append(read, f)
					lt.noLonger = append(lt.noLonger, f)
				} else {
					newFiles = append(newFiles, f)
				}
			}
		case WorkSubmodule:
			if !bsrc.gitlinks[r.Path] {
				subs[r.Path] = append([]string{"added"}, subs[r.Path]...)
				lt.subs[dirPath(r.Path)] = false
			} else {
				subs[r.Path] = append(subs[r.Path], "at another commit than the base's")
			}
		default:
			if r.OldPath != "" {
				delete(w.m.Entries, r.OldPath)
				lt.baseIDs[r.OldPath] = r.BaseID
				lt.renames = append(lt.renames, pair{r.OldPath, r.Path, r.Score})
			}
			if r.Mode != 0 {
				modes[r.Path] = Mode(r.Mode)
			}
			if r.LineEnds {
				lineEnds = append(lineEnds, r.Path)
			}
			if r.WorkID != "" && !r.Converts {
				lt.ids[r.Path] = r.WorkID
			}
			lt.converts[r.Path] = r.Converts
			_, inBase := base.Entries[r.Path]
			if r.Status == WorkUntracked && inBase {
				lt.noLonger = append(lt.noLonger, r.Path)
			}
			if r.Status == WorkUntracked && !inBase {
				newFiles = append(newFiles, r.Path)
			} else {
				read = append(read, r.Path)
			}
		}
	}
	for p, said := range subs {
		w.m.Entries[dirPath(p)] = describe(TypeUnexamined, "submodule, "+strings.Join(said, "; ")+": not shown")
	}
	repos := map[string]bool{} // a .git of these is a repository's
	for _, r := range wl.Rows {
		if r.Status == WorkNested || r.Status == WorkSubmodule {
			repos[strings.TrimSuffix(r.Path, "/")] = true
		}
		for _, f := range r.Files {
			if strings.HasSuffix(f, "/") { // a nested repository in the folder
				repos[strings.TrimSuffix(f, "/")] = true
			}
		}
	}
	asked := func(dirs []string) (map[string]bool, error) { return o.Git.Repos(ctx, top, dirs) }
	if lt.cut, err = w.strayGits(base, wl, func(d string) bool { return repos[d] || bsrc.gitlinks[d] }, asked); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("git's word on folders named .git: %w", err)
	}
	for _, c := range wl.CaseOnly { // a.go renamed A.GO, which git took for a.go
		if old, ok := w.caseTwin(base, c); ok && !slices.Contains(newFiles, c) {
			newFiles, read = append(newFiles, c), slices.DeleteFunc(read, func(p string) bool { return p == old })
		}
	}
	read = w.recased(base, read, newFiles)
	twin := w.formTwins(base, slices.Concat(newFiles, read), modes, lt)
	read, newFiles, lineEnds = slices.DeleteFunc(read, twin), slices.DeleteFunc(newFiles, twin), slices.DeleteFunc(lineEnds, twin)
	slices.Sort(newFiles)
	if max := o.maxNewFiles(); len(newFiles) > max {
		warnings = append(warnings, fmt.Sprintf("%d new files are listed: the first %d are shown, and %d more are not (Options.MaxNewFiles)",
			len(newFiles), max, len(newFiles)-max))
		lt.cut = strings.TrimPrefix(lt.cut+fmt.Sprintf("; %d more new files not shown", len(newFiles)-max), "; ")
		newFiles = newFiles[:max]
	}
	if wl.More > 0 {
		warnings = append(warnings, fmt.Sprintf("git's list was cut, and %d more paths are not shown", wl.More))
		lt.cut = strings.TrimPrefix(lt.cut+fmt.Sprintf("; %d more paths not shown", wl.More), "; ")
	}
	if wl.IgnoredCut {
		warnings = append(warnings, "git's listing of ignored paths was cut: more are ignored than are named")
	}
	if wl.IgnoredFailed {
		warnings = append(warnings, "ignored paths not known: git failed")
	}
	for _, n := range wl.Notes {
		warnings = append(warnings, "git: "+quote(n))
	}
	if len(wl.Unconfirmed) > 0 {
		warnings = append(warnings, wl.Unconfirmed...)
		lt.unconfirmed = true
	}
	lt.unsure = slices.Sorted(slices.Values(wl.Unconfirmed))
	if wl.Filters != "" {
		warnings = append(warnings, wl.Filters)
	}
	w.idLen, w.gitIDs = map[string]int{}, map[string]string{}
	for p, id := range lt.ids {
		w.idLen[p] = len(id)
	}
	if err := w.readListed(ctx, append(read, newFiles...), modes, w.passes()); err != nil {
		return nil, nil, nil, nil, err
	}
	// a file written after git's list began was read while files were
	// changing: git's row for it may be of other bytes. As the walk
	// walked again, git lists again after a pause and the file is read
	// again, within the load's passes: a row the same in both lists, and
	// bytes written before the later list began, are settled (a one-off
	// write); one written on through the last pass stays changed during
	// scan.
	late, moved := append(w.writtenSince(listed0, nil), w.gone...), []string(nil)
	firstRows := rowsOf(wl)
	for pass := 2; len(late) > 0 && pass <= w.passes(); pass++ {
		w.pause(ctx, scanPauseBefore(pass))
		if ctx.Err() != nil || w.b.Exhausted() {
			break
		}
		listedN := time.Now().UnixNano()
		again, err := o.Git.List(ctx, top, baseID, false)
		// failed, or cut where the first was not: what changed is not
		// known, which is not "nothing" (as relist's); a cancel ends the load
		if err != nil || wl.More == 0 && again.More > 0 {
			if ctx.Err() == nil {
				w.m.Entries[TopPath] = scanChanged("git's later list failed or was cut")
			}
			break
		}
		lt.warnedAgain(w, wl, again, &warnings)
		changed, hollow := relisted(wl, again)
		for _, h := range hollow { // new or gone: tears over a .git (not over an ignored file's folder)
			if w.holdsGit(h) || slices.ContainsFunc(slices.Collect(maps.Keys(w.m.Entries)), func(p string) bool { return strings.HasPrefix(p, h) }) {
				changed = append(changed, h)
			}
		}
		atoms := unknownDirs(w.m)
		for _, p := range changed { // the tree changed under the load
			if d := underAny(atoms, p); d != "" {
				p = d // shown as its folder, which hides it (not examined, unreadable)
			}
			w.m.Entries[p] = scanChanged("git's later list differs")
			w.drop(p)
		}
		if ctx.Err() != nil || w.b.Spend(int64(len(w.first))) != nil {
			break
		}
		// one whose stat (identity too) moved since its read is late, and
		// stays late a pass more: when it moved is not known (a folder
		// renamed keeps its files' times); an unchanged stat at a later
		// re-list settles it
		var stale []string
		for p, st := range w.first {
			if t := w.m.Entries[p].Type; (t == TypeFile || t == TypeSymlink) && lstatOf(w.abs(p)) != st {
				stale = append(stale, p)
			}
		}
		late = append(late, stale...)
		slices.Sort(late)
		late = slices.Compact(late)
		var reread []string
		nowRows := rowsOf(again)
		for _, p := range late {
			if sameRow(firstRows[p], nowRows[p]) {
				reread = append(reread, p)
			} else {
				moved = append(moved, p) // git's row moved: not settled
			}
		}
		was := map[string]fileStat{}
		for _, p := range reread {
			w.drop(p)
			was[p] = w.first[p]
		}
		if err := w.readListed(ctx, reread, modes, 1); err != nil {
			return nil, nil, nil, nil, err
		}
		late = append(w.writtenSince(listedN, reread), stale...)
		for _, p := range reread { // read again from another object (a folder swapped): when is not known
			if st := w.first[p]; st.dev != was[p].dev || st.ino != was[p].ino {
				late = append(late, p)
			}
		}
	}
	for _, p := range append(late, moved...) {
		if t := w.m.Entries[p].Type; t == TypeFile || t == TypeSymlink {
			w.m.Entries[p] = scanChanged("written after git listed the tree")
			w.drop(p)
		}
	}
	// the bytes read are the blob git listed, where git gave its id (a
	// file it holds unchanged since its index entry): else the file moved
	// between git's list and the read (Torn B, D), whether its bytes were
	// kept or not (base bytes, or past the load's bytes: R115)
	for p, id := range lt.ids {
		if got, ok := w.gitIDs[p]; ok && w.m.Entries[p].Type == TypeFile && got != id {
			w.m.Entries[p] = scanChanged("its bytes are not the ones git listed")
			w.drop(p)
		}
	}
	// git's cleaned side of a file it converts by line ends only: what
	// git compares with the blob, so the rows are its edits, not its line
	// ends (front's ruling, piece 3)
	var crlf []string
	var crlfBase []MEntry
	for _, p := range lineEnds {
		e, data := w.m.Entries[p], w.data[p]
		if b := base.Entries[p]; e.Type == TypeFile && data != nil && !isBinary(data) && bytes.Contains(data, []byte("\r\n")) {
			crlf = append(crlf, p)
			crlfBase = append(crlfBase, b) // the zero entry: no base
		}
	}
	// git leaves a file's CRs alone when its blob holds CRLF itself
	baseData := make([][]byte, len(crlf))
	var inBase []string
	var inBaseE []MEntry
	var at []int
	for i, p := range crlf {
		if crlfBase[i].Size > 0 {
			inBase, inBaseE, at = append(inBase, p), append(inBaseE, crlfBase[i]), append(at, i)
		}
	}
	if len(inBase) > 0 && o.BaseBlobs != nil {
		data, errs := bsrc.readAll(ctx, inBase, inBaseE, o.BaseBlobs)
		for k, i := range at {
			if errs[k] == nil {
				baseData[i] = data[k]
			}
		}
	}
	for i, p := range crlf {
		e, data := w.m.Entries[p], w.data[p]
		if crlfBase[i].Size > 0 && (baseData[i] == nil || bytes.Contains(baseData[i], []byte("\r\n"))) {
			continue
		}
		clean := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		lt.rawSums[p] = e.Sum
		e.Size, e.Sum = int64(len(clean)), SumOf(clean)
		w.m.Entries[p] = e
		w.loaded -= int64(len(data))
		w.keepLocked(p, e, clean)
	}
	return w, lt, warnings, wl, nil
}

// recased: on a disk that ignores case, a base file renamed to another
// case is still the name git tracks, and new under its new one; the walk
// saw it gone under the old name (its pair makes it a rename), and so does
// the load. read without the old names.
func (w *walker) recased(base *Manifest, read, newFiles []string) []string {
	if up := strings.ToUpper(w.top); len(newFiles) == 0 || up != w.top && !lstatOf(up).sameObject(lstatOf(w.top)) {
		return read // nothing new, or a disk that keeps case
	}
	fold := map[string]string{}
	for p, e := range base.Entries {
		if e.Type == TypeFile || e.Type == TypeSymlink {
			fold[strings.ToLower(p)] = p
		}
	}
	gone := map[string]bool{}
	for _, f := range newFiles {
		if old, ok := fold[strings.ToLower(f)]; ok && old != f && lstatOf(w.abs(old)).sameObject(lstatOf(w.abs(f))) {
			delete(w.m.Entries, old)
			gone[old] = true
		}
	}
	return slices.DeleteFunc(read, func(p string) bool { return gone[p] })
}

// formTwins: a new name only in another Unicode form (NFC or NFD) than one
// base file's (NFD from Linux, NFC on a Mac) and oneName with it, is that file.
func (w *walker) formTwins(base *Manifest, listed []string, modes map[string]Mode, lt *listed) func(string) bool {
	twins := map[string]bool{}
	for _, f := range listed {
		if _, in := base.Entries[f]; in || links == nil {
			continue
		}
		old := slices.DeleteFunc([]string{norm.NFC.String(f), norm.NFD.String(f)}, func(o string) bool { t := base.Entries[o].Type; return o == f || t != TypeFile && t != TypeSymlink })
		if len(old) == 1 && w.m.Entries[old[0]].Type != 0 && (modes[f] == 0 || modes[f] == base.Entries[old[0]].Mode) && lstatOf(w.abs(f)).oneName(lstatOf(w.abs(old[0])), links(w.abs(f))) {
			twins[f] = true // one base name, git's still, of f's mode
			delete(lt.ids, f)
			delete(lt.converts, f)
			delete(modes, f)
		}
	}
	return func(p string) bool { return twins[p] }
}

// caseTwin is the base's file that c names in another case on a disk
// that ignores case: the same object on disk.
func (w *walker) caseTwin(base *Manifest, c string) (string, bool) {
	for p, e := range base.Entries {
		if (e.Type == TypeFile || e.Type == TypeSymlink) && p != c && strings.EqualFold(p, c) {
			return p, lstatOf(w.abs(p)).sameObject(lstatOf(w.abs(c)))
		}
	}
	return "", false
}

// countFiles sums the files of an untracked folder by lstat, stopping as
// soon as either limit is passed (the walk's large-folder cut-off).
func (w *walker) countFiles(files []string, limitFiles int, limitBytes int64) (n int, size int64, over bool) {
	for _, f := range files {
		if strings.HasSuffix(f, "/") {
			continue
		}
		n++
		size += lstatOf(w.abs(f)).size
		if n > limitFiles || size > limitBytes {
			return n, size, true
		}
	}
	return n, size, false
}

// passes is the load's bound on passes (Options.MaxScans, at most maxScans).
func (w *walker) passes() int {
	if w.maxScans > 0 && w.maxScans < maxScans {
		return w.maxScans
	}
	return maxScans
}

// writtenSince lists the files read (of paths; nil: all) whose stat at the
// read says they were written (or changed) at or after t (Unix
// nanoseconds), or may have been, sorted.
func (w *walker) writtenSince(t int64, paths []string) []string {
	var late []string
	for p, st := range w.first {
		// racy (git's rule): a write in the same grain as t leaves the
		// stat as it was; a whole-second ctime (which no one sets) is a
		// coarse disk's (FAT: 2s). Known bug [rare]: a coarse kernel
		// clock (Linux ext4, ~4ms) can stamp a write in the list's tick
		// before t
		grain := int64(0)
		if st.ctime%int64(time.Second) == 0 {
			grain = int64(2 * time.Second)
		}
		if e := w.m.Entries[p].Type; (e == TypeFile || e == TypeSymlink) && max(st.mtime, st.ctime) >= t-grain && (paths == nil || slices.Contains(paths, p)) {
			late = append(late, p)
		}
	}
	slices.Sort(late)
	return late
}

// rowsOf maps each path wl names to the first row that names it (a file of
// an untracked folder: the folder's row).
func rowsOf(wl *WorkList) map[string]*WorkRow {
	m := map[string]*WorkRow{}
	for i := range wl.Rows {
		r := &wl.Rows[i]
		for _, p := range append([]string{r.Path}, r.Files...) { // Files: a folder row's only
			if _, ok := m[p]; !ok {
				m[p] = r
			}
		}
	}
	return m
}

// relisted names the paths one list names and the other does not, or names
// in another record: every field of git's rows (an untracked folder's row
// is its files, one by one) and its case-only names; and, apart, the
// folders new or gone from Hollow. Not compared: unreadable rows and
// Unconfirmed (warnedAgain's),
// the ignored paths (a re-list does not ask), More (the cut says so),
// git's raw Notes, and the settings (Filters, FilterDrivers, HooksPath,
// Settings: Moved's).
func relisted(a, b *WorkList) (changed, hollow []string) {
	seen := map[string]int{} // 2: in both (no list names a record twice)
	for _, wl := range []*WorkList{a, b} {
		for _, r := range wl.Rows {
			for _, f := range r.Files {
				seen[f+"\x00"+r.Path]++
			}
			if r.Status != WorkUnreadable && r.Status != WorkFolder {
				seen[fmt.Sprintf("%s\x00%#v", r.Path, r)]++
			}
		}
		for _, c := range wl.CaseOnly {
			seen[c+"\x00case only"]++
		}
		for _, h := range wl.Hollow {
			seen[h+"\x00hollow"]++
		}
	}
	for _, k := range slices.Sorted(maps.Keys(seen)) {
		if p, kind, _ := strings.Cut(k, "\x00"); seen[k] == 1 && kind == "hollow" {
			hollow = append(hollow, p)
		} else if seen[k] == 1 {
			changed = append(changed, p)
		}
	}
	return changed, hollow
}

// holdsGit: a .git in dir or a folder below it, looked through as
// strayGits does; past maxHollowDirs folders, unsure (true).
func (w *walker) holdsGit(dir string) bool {
	queue := []string{strings.TrimSuffix(dir, "/")}
	for n := 0; len(queue) > 0; n++ {
		if n == maxHollowDirs || lstatOf(w.abs(queue[0]+"/.git")).present {
			return true
		}
		for _, s := range w.subdirs(queue[0]) {
			queue = append(queue, queue[0]+"/"+s)
		}
		queue = queue[1:]
	}
	return false
}

// sameRow: both lists say the same of the path.
func sameRow(a, b *WorkRow) bool {
	return a != nil && b != nil && a.Path == b.Path && a.OldPath == b.OldPath && a.Status == b.Status &&
		a.Score == b.Score && a.BaseID == b.BaseID && a.WorkID == b.WorkID && a.Mode == b.Mode &&
		a.Converts == b.Converts && a.LineEnds == b.LineEnds && a.Detail == b.Detail && slices.Equal(a.Files, b.Files)
}

// readListed reads every listed path as the walk reads a file (R22.5),
// again while one changes under the read, at most limit passes; one gone
// by a later pass is gone (a settled delete).
func (w *walker) readListed(ctx context.Context, paths []string, modes map[string]Mode, limit int) error {
	var mu sync.Mutex
	for pass := 1; len(paths) > 0; pass++ {
		if pass > 1 {
			w.pause(ctx, scanPauseBefore(pass))
		}
		var again []string
		err := parallel(ctx, len(paths), func(i int) error {
			p := paths[i]
			before := lstatOf(w.abs(p))
			e, data, st, id := w.readEntryID(p, w.idLen[p])
			if e.Type == TypeFile && (before.size != st.size || before.mtime != st.mtime || before.ino != st.ino) {
				// written between its stat and its read (Torn B)
				e, data = scanChanged("written as it was opened"), nil
			}
			if m, ok := modes[p]; ok && e.Type == TypeFile && m.IsRegular() {
				e.Mode = m
			}
			if e.Type != TypeFile {
				id = "" // written as it was opened, or not a file
			}
			mu.Lock()
			defer mu.Unlock()
			if id != "" {
				w.gitIDs[p] = id
			} else {
				delete(w.gitIDs, p)
			}
			switch {
			case e.Type == TypeScanChanged && pass > 1 && !lstatOf(w.abs(p)).present:
				delete(w.m.Entries, p)
				w.gone = append(w.gone, p) // deleted after git's list: it lists again
				return nil
			case e.Type == TypeScanChanged && pass < limit:
				again = append(again, p)
			}
			w.m.Entries[p] = e
			if st.present {
				w.first[p] = st
			}
			if e.Type == TypeFile || e.Type == TypeSymlink {
				w.keepLocked(p, e, data)
			}
			return nil
		})
		if err != nil {
			return err
		}
		slices.Sort(again)
		paths = again
	}
	return ctx.Err()
}

// keepLocked is keep with w.mu held.
func (w *walker) keepLocked(rel string, e MEntry, data []byte) {
	if b, ok := w.base.Entries[rel]; (ok && b.Same(e)) || data == nil {
		delete(w.data, rel)
		return
	}
	if w.loaded+int64(len(data)) > w.loadBytes {
		w.over[rel] = true
		return
	}
	w.loaded += int64(len(data))
	w.data[rel] = data
}

// hashNew asks git for the blob ids of the new files that could pair with
// a deleted one: only when both kinds are there.
func (lt *listed) hashNew(ctx context.Context, w *walker, base *Manifest) {
	var srcs, dsts []string
	for p, id := range lt.baseIDs {
		if b, ok := base.Entries[p]; ok && b.Type == TypeFile && b.Size > 0 && id != "" {
			if _, gone := w.m.Entries[p]; !gone {
				srcs = append(srcs, p)
			}
		}
	}
	for p, e := range w.m.Entries {
		if _, inBase := base.Entries[p]; !inBase && e.Type == TypeFile && e.Size > 0 && lt.ids[p] == "" {
			dsts = append(dsts, p)
		}
	}
	if len(srcs) == 0 || len(dsts) == 0 {
		return
	}
	slices.Sort(dsts)
	// whether git converts each file it did not list alone (a file in an
	// untracked folder): its answer (check-attr and config, no filter
	// run), not a guess, so an attribute such as working-tree-encoding
	// has git hash the file
	var unknown []string
	for _, p := range dsts {
		if _, known := lt.converts[p]; !known {
			unknown = append(unknown, p)
		}
	}
	if len(unknown) > 0 {
		conv, err := lt.git.Converts(ctx, lt.dir, unknown)
		for i, p := range unknown {
			lt.converts[p] = err != nil || conv[i] // not known: git hashes it
		}
	}
	var ask []string
	for _, p := range dsts {
		if id := lt.goID(p, w.data[p]); id != "" {
			lt.ids[p] = id
		} else {
			ask = append(ask, p)
		}
	}
	if len(ask) == 0 {
		return
	}
	ids, err := lt.git.Hash(ctx, lt.dir, ask)
	if err != nil {
		return // these pair by likeness alone
	}
	for i, p := range ask {
		if ids[i] != "" {
			lt.ids[p] = ids[i]
		}
	}
}

// pair finds the renames among the deleted and added files of a load from
// git's list: git's own (staged), then exact by git's blob id (exactPairs),
// and starts the likeness pass over the rest (likeJob). No copies (ruling
// 1: a copy is added).
func (lt *listed) pair(deleted, added []candidate, huge int) ([]pair, *likeJob) {
	isDel, isAdd := map[string]bool{}, map[string]bool{}
	for _, c := range deleted {
		isDel[c.path] = true
	}
	for _, c := range added {
		isAdd[c.path] = true
	}
	var out []pair
	used := map[string]bool{}
	for _, r := range lt.renames {
		if isDel[r.from] && isAdd[r.to] && !used[r.from] && !used[r.to] {
			out = append(out, r)
			used[r.from], used[r.to] = true, true
		}
	}
	var srcs, dsts []candidate
	for _, c := range deleted {
		if !used[c.path] && eligible(c) {
			c.oid = lt.baseIDs[c.path]
			srcs = append(srcs, c)
		}
	}
	for _, c := range added {
		if !used[c.path] && eligible(c) {
			c.oid = lt.ids[c.path]
			dsts = append(dsts, c)
		}
	}
	exact, unsure := exactPairs(srcs, dsts)
	for _, p := range exact {
		used[p.from], used[p.to] = true, true
	}
	out = append(out, exact...)
	keep := func(cs []candidate) []candidate {
		return slices.DeleteFunc(cs, func(c candidate) bool { return used[c.path] || unsure[c.path] })
	}
	return out, startLike(keep(srcs), keep(dsts), huge)
}

// syncLikePairs: a likeness pass over at most this many deleted × new
// pairs (some 70 ms) runs inside the load, before its rows; a larger one
// runs beside the rest of the load (likeJob.apply).
const syncLikePairs = 1 << 16

// likeJob is the likeness pass of one load (pairing ruling): its pairs
// are in the load's rows when it ends while the rest of the load runs;
// when it ends after, they are kept by their files' paths and bytes
// (likeCache) and the next load with the same files takes them, so rows
// never change shape under the person.
type likeJob struct {
	done    chan struct{}
	pairs   []pair
	warning string
	files   map[string]bool // the deleted and new files it pairs
}

// likeCache holds the last passes' outcomes by their input (likeKey),
// and the one pass that runs beside a load: a load with the same input
// takes it, a load with another stops it (a newer load supersedes it).
var likeCache struct {
	sync.Mutex
	m       map[[32]byte]likeDone
	keys    [][32]byte
	running *likeJob
	runKey  [32]byte
	stop    context.CancelFunc
}

// likeDone is a pass's outcome: its pairs, or tooMany when it ran past
// likeWait (not tried again for the same input).
type likeDone struct {
	pairs   []pair
	tooMany bool
}

const likeCacheSize = 8

// The warnings of a load whose likeness pass is not in its rows.
const (
	likeStill   = "renames: still pairing"
	likeTooMany = "renames not paired (too many)"
)

func likeKey(srcs, dsts []candidate) [32]byte {
	h := sha256.New()
	for _, cs := range [][]candidate{srcs, dsts} {
		for _, c := range cs {
			sum := c.e.sum()
			h.Write([]byte(c.path))
			h.Write([]byte{0})
			h.Write(sum[:])
		}
		h.Write([]byte{1})
	}
	return [32]byte(h.Sum(nil))
}

// likeKeep records key's outcome; likeCache held.
func likeKeep(key [32]byte, d likeDone) {
	if likeCache.m == nil {
		likeCache.m = map[[32]byte]likeDone{}
	}
	if _, had := likeCache.m[key]; !had {
		likeCache.keys = append(likeCache.keys, key)
	}
	likeCache.m[key] = d
	if len(likeCache.keys) > likeCacheSize {
		delete(likeCache.m, likeCache.keys[0])
		likeCache.keys = likeCache.keys[1:]
	}
}

// likeWait bounds a pass that outlives its load.
const likeWait = time.Minute

func startLike(srcs, dsts []candidate, huge int) *likeJob {
	j := &likeJob{done: make(chan struct{}), files: map[string]bool{}}
	for _, c := range slices.Concat(srcs, dsts) {
		j.files[c.path] = true
	}
	if len(srcs) == 0 || len(dsts) == 0 {
		close(j.done)
		return j
	}
	if len(srcs)*len(dsts) > likeness.MaxPairs {
		j.warning = fmt.Sprintf("rename detection limited to exact matches: %d deleted × %d added files", len(srcs), len(dsts))
		close(j.done)
		return j
	}
	key := likeKey(srcs, dsts)
	beside := len(srcs)*len(dsts) > syncLikePairs
	likeCache.Lock()
	if got, ok := likeCache.m[key]; ok {
		likeCache.Unlock()
		j.pairs = got.pairs
		if got.tooMany {
			j.warning = likeTooMany
		}
		close(j.done)
		return j
	}
	if beside && likeCache.running != nil {
		if likeCache.runKey == key {
			r := likeCache.running
			likeCache.Unlock()
			return r
		}
		likeCache.stop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), likeWait)
	if beside {
		likeCache.running, likeCache.runKey, likeCache.stop = j, key, cancel
	}
	likeCache.Unlock()
	run := func() {
		defer close(j.done)
		defer cancel()
		ps, _, err := likeness.Pairs(ctx, likeFiles(srcs), likeFiles(dsts), huge, true)
		for _, p := range ps {
			j.pairs = append(j.pairs, pair{p.From, p.To, p.Score})
		}
		likeCache.Lock()
		defer likeCache.Unlock()
		if likeCache.running == j {
			likeCache.running, likeCache.stop = nil, nil
		}
		switch {
		case err == nil:
			likeKeep(key, likeDone{pairs: j.pairs})
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			j.pairs, j.warning = nil, likeTooMany
			likeKeep(key, likeDone{tooMany: true})
		default:
			j.pairs = nil // stopped by a newer load
		}
	}
	if !beside {
		run()
		return j
	}
	safego.Go("changeset: likeness pairing", safego.Unowned, run)
	return j
}

// apply fills files' changes. While the pass runs, the files it does not
// pair are filled first; then its pairs, if it has ended, become renamed
// files, and the rest are filled. A pass still running is not waited for:
// its files are deleted and added in this load (said in a warning).
func (j *likeJob) apply(ctx context.Context, cs *ChangeSet, files []*FileChange, base, target map[string]side, huge int, deadline time.Duration) ([]*FileChange, error) {
	filled := map[*FileChange]bool{}
	fill := func(fs []*FileChange) error {
		fs = slices.DeleteFunc(slices.Clone(fs), func(f *FileChange) bool { return filled[f] })
		for _, f := range fs {
			filled[f] = true
		}
		return parallel(ctx, len(fs), func(i int) error { return fillChanges(ctx, fs[i], huge, deadline) })
	}
	mine := func(f *FileChange) bool {
		return f.Status == Deleted && j.files[f.OldPath] || f.Status == Added && j.files[f.NewPath]
	}
	select {
	case <-j.done:
	default:
		if err := fill(slices.DeleteFunc(slices.Clone(files), mine)); err != nil {
			return nil, err
		}
	}
	select {
	case <-j.done:
		if j.warning != "" {
			cs.Warnings = append(cs.Warnings, j.warning)
		}
		gone := map[string]bool{}
		for _, p := range j.pairs {
			gone[p.from], gone[p.to] = true, true
		}
		files = slices.DeleteFunc(files, func(f *FileChange) bool { return mine(f) && gone[f.Path()] })
		for _, p := range j.pairs {
			files = append(files, &FileChange{Status: Renamed, OldPath: p.from, NewPath: p.to,
				Old: base[p.from].entry(), New: target[p.to].entry(), Similarity: p.score})
		}
		slices.SortFunc(files, func(a, b *FileChange) int {
			return cmp.Or(strings.Compare(a.Path(), b.Path()), strings.Compare(a.OldPath, b.OldPath))
		})
	default:
		cs.Warnings = append(cs.Warnings, likeStill)
	}
	return files, fill(files)
}

// exactPairs pairs deleted and new files whose git blob ids are equal
// (front's ruling): a pair when each has exactly one partner; where an id
// has more, a deleted file and a new one that are each other's only
// partner with the same base name; the rest of such an id are left
// unpaired (unsure), for likeness too. Deterministic.
func exactPairs(srcs, dsts []candidate) (out []pair, unsure map[string]bool) {
	unsure = map[string]bool{}
	bySrc, byDst := map[string][]candidate{}, map[string][]candidate{}
	for _, c := range srcs {
		if c.oid != "" {
			bySrc[c.oid] = append(bySrc[c.oid], c)
		}
	}
	for _, c := range dsts {
		if c.oid != "" {
			byDst[c.oid] = append(byDst[c.oid], c)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(bySrc)) {
		s, d := bySrc[id], byDst[id]
		switch {
		case len(d) == 0:
			continue
		case len(s) == 1 && len(d) == 1:
			out = append(out, pair{s[0].path, d[0].path, 100})
			continue
		}
		paired := map[string]bool{}
		named := func(cs []candidate, p string) []candidate {
			return slices.DeleteFunc(slices.Clone(cs), func(c candidate) bool { return path.Base(c.path) != path.Base(p) })
		}
		for _, a := range s {
			if m := named(d, a.path); len(m) == 1 && len(named(s, m[0].path)) == 1 {
				out = append(out, pair{a.path, m[0].path, 100})
				paired[a.path], paired[m[0].path] = true, true
			}
		}
		for _, c := range slices.Concat(s, d) {
			if !paired[c.path] {
				unsure[c.path] = true
			}
		}
	}
	slices.SortFunc(out, func(a, b pair) int { return cmp.Compare(a.to, b.to) })
	return out, unsure
}

// NoLongerTracked labels a file the base holds and the index does not (an
// untracked file on disk): a commit leaves it out.
const NoLongerTracked = "no longer tracked"

// finishListed adds what git's list says beyond the comparison: a file no
// longer tracked is labelled so, and is a row even where its bytes are the
// base's; the ignored paths.
func (lt *listed) finishListed(cs *ChangeSet, wl *WorkList) {
	at := map[string]*FileChange{}
	for _, f := range cs.Files {
		at[f.Path()] = f
	}
	for _, p := range lt.noLonger {
		if f := at[p]; f != nil {
			f.Labels = append(f.Labels, NoLongerTracked)
			continue
		}
		e, ok := cs.baseM.Entries[p]
		if !ok || cs.targetM.Entries[p] != e {
			continue
		}
		cs.Files = append(cs.Files, &FileChange{Status: WorktreeOnly, OldPath: p, NewPath: p, Labels: []string{NoLongerTracked},
			Changes: []Change{{Kind: KindSpecial, Path: p, Detail: "no longer tracked: not in the index, so a commit leaves it out; bytes as the base's"}}})
	}
	for p, removed := range lt.subs {
		if f := at[p]; f != nil && f.Status == WorktreeOnly {
			if removed { // the base's side is the submodule, whatever the base expanded
				f.Status, f.OldPath, f.NewPath, f.Old.Mode = Deleted, p, "", ModeGitlink
			} else {
				f.Status, f.OldPath = Added, ""
			}
		}
	}
	slices.SortStableFunc(cs.Files, func(a, b *FileChange) int {
		return cmp.Or(strings.Compare(a.Path(), b.Path()), strings.Compare(a.OldPath, b.OldPath))
	})
	if wl == nil {
		return
	}
	rows := map[string]bool{}
	for _, r := range wl.Rows {
		rows[r.Path] = true
	}
	cs.Ignored, cs.IgnoredAsOf = nil, time.Now()
	for _, p := range wl.Ignored {
		if rows[p] {
			continue
		}
		g := wl.IgnoredGroups[p] // the topmost ignored folder above it
		if g == "" && strings.HasSuffix(p, "/") {
			g = p
		}
		cs.Ignored = append(cs.Ignored, IgnoredPath{Path: p, Group: g})
	}
	slices.SortFunc(cs.Ignored, func(a, b IgnoredPath) int { return strings.Compare(a.Path, b.Path) })
}

// relist lists the tree again and names the first row not as loaded, ""
// when every row is (R61: "changed since loaded").
func (lt *listed) relist(ctx context.Context) (string, error) {
	wl, err := lt.git.List(ctx, lt.dir, lt.base, false)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return TopPath, nil
	}
	now := keysOf(wl.Rows)
	for i := 0; i < max(len(now), len(lt.keys)); i++ {
		switch {
		case i >= len(now):
			return keyPath(lt.keys[i]), nil
		case i >= len(lt.keys) || now[i] != lt.keys[i]:
			return keyPath(now[i]), nil
		}
	}
	if !slices.Equal(slices.Sorted(slices.Values(wl.Unconfirmed)), lt.unsure) {
		return UnconfirmedPath, nil // git now could not open another folder, or no longer that one
	}
	return "", nil
}

func keyPath(k string) string { p, _, _ := strings.Cut(k, "\x00"); return p }

// loadFromGit is Load's working side from git's list (Options.Git).
func loadFromGit(ctx context.Context, cs *ChangeSet, top, spec string, b resolved, bm *Manifest, bsrc *repoBlobs, store *gitobj.Store, repo IgnoreRepo, bud *gitobj.Budget, o Options) (*ChangeSet, error) {
	w, lt, warnings, wl, err := gitTree(ctx, top, bm, b.rev.ID, bsrc, o, bud)
	if err != nil {
		return nil, err
	}
	cs.Warnings = append(cs.Warnings, warnings...)
	lt.hashNew(ctx, w, bm)
	src := loadIgnoreSources(bud, repo, getenv)
	if err := ctx.Err(); err != nil { // cancelled (finish says so too): settings read under it are not recorded
		return nil, err
	}
	if !lt.unlisted { // torn at the bound: no settings listed to record
		cs.LocalRulesChanged = settingsChanged(repo, wl.Settings, settingsPaths(src, repo, wl.HooksPath))
	}
	if b.commit != nil {
		cs.LocalRulesChanged = cs.LocalRulesChanged || src.localRulesChangedSince(time.Unix(b.commit.Time, 0))
	}
	o.list = lt
	cs.again = newRefreshState(cs, spec, bsrc, store, b.algo, o)
	out, err := finish(ctx, cs, bm, bsrc, w.m, w, nil, bud, o)
	if err != nil {
		return nil, err
	}
	if lt.unconfirmed { // fail closed: what git could not open is not known
		out.Files = append(out.Files, &FileChange{Status: Unreadable, NewPath: UnconfirmedPath,
			Changes: []Change{{Kind: KindUnreadable, Path: UnconfirmedPath, Detail: "unreadable folder (unconfirmed)"}}})
	}
	if lt.cut != "" { // a cut list is never all of the change
		out.Files = append(out.Files, &FileChange{Status: Unreadable, NewPath: CutPath,
			Changes: []Change{{Kind: KindUnreadable, Path: CutPath, Detail: lt.cut}}})
	}
	out.listed = lt
	lt.finishListed(out, wl)
	out.rawSums = lt.rawSums
	return out, nil
}

// refreshed is lt after Refresh read paths anew: git says through Hash
// whether each still differs from its base blob (a file git calls clean
// takes the base's entry, as a load leaves it), and the rows Moved
// compares follow. A path the base has no blob for is refused (a new
// file may pair; a load decides).
func (lt *listed) refreshed(ctx context.Context, w *walker, base *Manifest, oid map[string]string, paths []string) (*listed, error) {
	var unknown, tracked []string
	for _, p := range paths {
		if _, clean := lt.rawSums[p]; clean || bytes.Contains(w.data[p], []byte("\r\n")) {
			return nil, ErrNoRefresh // git may clean the bytes: a load decides
		}
		if _, ok := base.Entries[p]; !ok && len(lt.baseIDs) == 0 {
			continue // a new file, and none deleted it could pair with: still added
		}
		tracked = append(tracked, p)
		if _, ok := base.Entries[p]; !ok || oid[p] == "" {
			return nil, ErrNoRefresh // a load decides: a new file may pair
		}
		if _, known := lt.converts[p]; !known && lt.goID(p, w.data[p]) == "" {
			unknown = append(unknown, p)
		}
	}
	n := *lt
	if len(unknown) > 0 {
		// whether git converts them: attributes and config, no filter run,
		// kept for the next save of the same files
		conv, err := lt.git.Converts(ctx, lt.dir, unknown)
		if err != nil {
			return nil, ErrNoRefresh
		}
		n.converts = maps.Clone(lt.converts)
		for i, p := range unknown {
			n.converts[p] = conv[i]
		}
	}
	ids := make([]string, len(tracked))
	for i, p := range tracked {
		if ids[i] = n.goID(p, w.data[p]); ids[i] == "" {
			return nil, ErrNoRefresh // git converts it: a load decides
		}
	}
	n.keys = slices.DeleteFunc(slices.Clone(lt.keys), func(k string) bool { return slices.Contains(tracked, keyPath(k)) })
	for i, p := range tracked {
		switch e := w.m.Entries[p]; {
		case ids[i] == oid[p] && e.Mode == base.Entries[p].Mode:
			w.m.Entries[p] = base.Entries[p]
			delete(w.data, p)
		default:
			n.keys = append(n.keys, (&WorkRow{Path: p, Status: WorkChanged}).key())
		}
	}
	slices.Sort(n.keys)
	return &n, nil
}

// blobID is git's id of a blob holding data: SHA-1, or SHA-256 for a
// 64-digit id.
func blobID(data []byte, digits int) string {
	head := fmt.Sprintf("blob %d\x00", len(data))
	if digits == 64 {
		h := sha256.New()
		h.Write([]byte(head))
		h.Write(data)
		return hex.EncodeToString(h.Sum(nil))
	}
	h := sha1.New()
	h.Write([]byte(head))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// sameBytes reports whether the file at p holds the bytes the load read
// (R61 case C: a stat moved, the bytes may not have): one read, no more.
func (cs *ChangeSet) sameBytes(p string, mode os.FileMode) bool {
	want, ok := cs.TargetSum(p)
	if !ok {
		if e, inT := cs.targetM.Entries[p]; inT && (e.Type == TypeFile || e.Type == TypeSymlink) {
			want, ok = e.Sum, true
		}
	}
	if !ok {
		return false
	}
	if mode&os.ModeSymlink != 0 { // a link's bytes are its target
		t, err := diskguard.Readlink(filepath.Join(cs.loaded.top, filepath.FromSlash(p)))
		return err == nil && SumOf([]byte(filepath.ToSlash(t))) == want
	}
	f, _, err := gitobj.OpenRegular(filepath.Join(cs.loaded.top, filepath.FromSlash(p)), false)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return Sum(h.Sum(nil)) == want
}
