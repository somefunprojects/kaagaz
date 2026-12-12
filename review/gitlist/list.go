package gitlist

import (
	"context"
	"errors"
	"io"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/pathkind"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// List asks git what the working tree changes from base ("" is HEAD).
// Phase 1 runs the diff, the untracked listings, the unmerged listing and
// the configuration in parallel; phase 2 (only when phase 1 found such
// paths) asks which deleted paths are on disk but ignored and which
// hidden folders stand where the index has a file; phase 3 reads the
// attributes of the listed files and counts lines of files no longer
// tracked. Each call has the time limit. A Close while List runs stops
// its calls and List returns Closed.
func (l *Lister) List(ctx context.Context, base string) (*Result, error) {
	start := time.Now()
	if l.blobs.isClosed() {
		return nil, &Error{Kind: Closed}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(l.closed, cancel)()
	// Every call reads this List's own copy of the index, never the
	// person's (index.go): git's refresh writes the copy, not .git/index.
	ctx, removeIndex, err := l.withPrivateIndex(ctx)
	if err != nil {
		if l.closed.Err() != nil { // Close's cancel can cut the copy first
			return nil, &Error{Kind: Closed, err: err}
		}
		return nil, err
	}
	defer removeIndex()
	copied := time.Since(start)
	res, err := l.list(ctx, base)
	if l.closed.Err() != nil {
		return nil, &Error{Kind: Closed, err: err}
	}
	if err != nil {
		return nil, err
	}
	res.Took = time.Since(start)
	res.Calls = append([]CallTime{{"index copy", copied}}, res.Calls...)
	return res, nil
}

// group runs functions in parallel, each under safego, timing each.
type group struct {
	wg  sync.WaitGroup
	mu  sync.Mutex
	res *Result
}

func (g *group) timed(name string, f func() error) error {
	t0 := time.Now()
	err := f()
	g.mu.Lock()
	g.res.Calls = append(g.res.Calls, CallTime{name, time.Since(t0)})
	g.mu.Unlock()
	return err
}

func (g *group) run(name string, err *error, f func() error) {
	g.wg.Add(1)
	safego.Go("gitlist "+name, func(_ string, r any, _ []byte) {
		*err = &Error{Kind: Failed, Call: name, Exit: -1, Stderr: "internal error: " + display.SafeLine(anyString(r))}
		g.wg.Done()
	}, func() {
		*err = g.timed(name, f)
		g.wg.Done()
	})
}

func (l *Lister) list(ctx context.Context, base string) (*Result, error) {
	if base == "" {
		base = "HEAD"
	}
	res := &Result{Base: base, Filters: Filters{Used: -1}}
	g := &group{res: res}
	var id string
	var unborn bool
	if err := g.timed("rev-parse base", func() (err error) { id, unborn, err = l.resolveBase(ctx, base); return err }); err != nil {
		return nil, err
	}
	res.BaseID, res.Unborn = id, unborn

	// Phase 1.
	var (
		diff                                    diffOut
		dirs, files, unm                        lsOut
		cfg                                     gitConfig
		diffErr, dirsErr, filesErr, unmErr, cfE error
	)
	g.run("diff", &diffErr, func() error { return l.diff(ctx, id, &diff) })
	// folders git calls empty are kept here and taken out below (Hollow)
	g.run("ls-files folders", &dirsErr, func() error { return l.lsFiles(ctx, &dirs, "--directory") })
	g.run("ls-files untracked", &filesErr, func() error { return l.lsFiles(ctx, &files) })
	g.run("ls-files unmerged", &unmErr, func() error { return l.unmerged(ctx, &unm) })
	// On a disk that ignores case git (core.ignorecase) takes A.GO for the
	// tracked a.go: listed again with case kept, the names it adds are
	// CaseOnly's candidates.
	var cased lsOut
	var casedErr error
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		g.run("ls-files untracked, case kept", &casedErr, func() error {
			return l.lsFilesWith(ctx, &cased, [][2]string{{"core.ignorecase", "false"}})
		})
	}
	g.run("config", &cfE, func() (err error) {
		if cfg, err = l.config(ctx); err == nil {
			l.precompose.once.Do(func() { l.precompose.on = cfg.precompose && runtime.GOOS == "darwin" })
		}
		return err
	})
	g.wg.Wait()
	retried, filterFailure := false, false
	if e, ok := diffErr.(*Error); ok && e.Kind == Failed && len(cfg.drivers) > 0 && cfE == nil {
		// A required filter whose command fails makes git refuse the
		// whole diff. Once more with every driver optional; whether a
		// filter was to blame is decided below, from git's words and the
		// listed files' attributes.
		first := e.Stderr
		diff = diffOut{}
		diffErr = g.timed("diff, filters optional", func() error { return l.diff(ctx, id, &diff, cfg.drivers...) })
		if diffErr == nil {
			retried = true
			filterFailure = strings.Contains(first, "filter")
			if !filterFailure {
				diff.notes = append(diff.notes, "the first git diff failed ("+first+"); it was run again and answered")
			}
		}
	}
	for _, err := range []error{diffErr, dirsErr, filesErr, unmErr, cfE, casedErr} {
		if err != nil {
			return nil, err
		}
	}

	// Phase 2: base paths out of the index, not listed as untracked
	// (deleted rows, rename sources): one Lstat each, then git's ignore
	// rules for those on disk (ruling S). And the index entries that hide
	// folders.
	res.Hollow, dirs.paths = hollow(dirs.paths, files.paths)
	var inside []string
	var insideErr error
	g.run("folders inside untracked ones", &insideErr, func() (err error) { inside, err = l.hollowInside(ctx, dirs.paths, files.paths); return err })
	pre := l.prepass(&diff, &dirs, &files, &unm)
	pre.deletedPaths = notNameTwins(pre.deletedPaths, diff.rows, files.paths, nameKey(cfg))
	var disk, ignored, indexed map[string]bool
	var diskErr, idxErr error
	if len(pre.deletedPaths) > 0 {
		g.run("lstat and check-ignore", &diskErr, func() (err error) {
			if disk, err = l.onDiskNames(ctx, pre.deletedPaths, nfcDisk(cfg)); err != nil || len(disk) == 0 {
				return err
			}
			there := make([]string, 0, len(disk))
			for _, p := range pre.deletedPaths {
				if disk[p] {
					there = append(there, p)
				}
			}
			ignored, err = l.ignoredAmong(ctx, there)
			return err
		})
	}
	if len(pre.ancestors) > 0 {
		g.run("index entries", &idxErr, func() (err error) { indexed, err = l.indexEntries(ctx, pre.ancestors); return err })
	}
	g.wg.Wait()
	for _, err := range []error{diskErr, idxErr, insideErr} {
		if err != nil {
			return nil, err
		}
	}
	res.Hollow = append(res.Hollow, inside...)

	rows := l.assemble(&diff, &dirs, &files, &unm, pre, disk, ignored, indexed)
	slices.SortFunc(rows, func(a, b Row) int { return strings.Compare(a.Path, b.Path) })
	// Every source was read whole (up to the output cap) and merged
	// before this cut, so More is exact unless a cap cut a source.
	if len(rows) > l.opt.MaxRows {
		res.More = len(rows) - l.opt.MaxRows
		rows = rows[:l.opt.MaxRows]
	}
	if diff.over && !diff.numstat || dirs.over || unm.over || files.over {
		// Cut while listing: at least the entry cut is missing.
		res.More, res.MoreAtLeast = res.More+1, true
	}

	// Phase 3.
	var attrs map[string]attrSet
	var attrsCut bool
	var attrErr, cntErr error
	if len(rows) > 0 {
		g.run("check-attr", &attrErr, func() (err error) { attrs, attrsCut, err = l.attributes(ctx, rows); return err })
	}
	// Counts the diff did not give: files no longer tracked (against
	// their base blobs) and deleted files. A few are counted here; many
	// are left to CountPending, so the rows go out first.
	var counts, delCounts map[string]LineCounts
	var delErr error
	gone, deleted := noLongerTracked(rows), deletedRows(rows)
	var todo []*Row // a partial clone's modified and added rows, counted path by path
	if diff.blobsMissing {
		res.BlobsMissing = true
		for i := range rows {
			switch r := &rows[i]; {
			case r.Counted:
			case r.Status == Modified, r.Status == Added, r.Status == TypeChanged, r.Status == Renamed, r.Status == Copied:
				todo = append(todo, r)
			}
		}
		// Count only paths whose base blobs this clone has: one question
		// to git for all, so one missing blob costs no other file its
		// counts (and no call is made that would die of it).
		var err error
		if gone, deleted, todo, err = l.localOnly(ctx, gone, deleted, todo); err != nil {
			diff.notes = append(diff.notes, "the clone's blobs were not checked: "+err.Error())
			gone, deleted, todo = nil, nil, nil
		}
	}
	switch {
	case len(gone)+len(deleted) > maxCountedInList: // all files to count together decide
		res.CountsPending = len(gone) + len(deleted)
	default:
		if len(gone) > 0 {
			g.run("counts against base", &cntErr, func() (err error) { counts, err = l.countAgainstBase(ctx, gone); return err })
		}
		if len(deleted) > 0 {
			g.run("deletion counts", &delErr, func() (err error) { delCounts, err = l.countDeleted(ctx, id, deleted); return err })
		}
	}
	g.wg.Wait()
	if cntErr != nil {
		diff.notes = append(diff.notes, "lines of files no longer tracked were not counted: "+cntErr.Error())
	}
	if delErr != nil {
		diff.notes = append(diff.notes, "lines of deleted files were not counted: "+delErr.Error())
	}
	res.pendingBase = id
	applyCounts(gone, counts, true)
	applyCounts(deleted, delCounts, false)
	if len(todo) > 0 {
		// The counted call ran without counts (a partial clone): the rows
		// whose base blobs are local, path by path, in as few calls as
		// the argument limit allows.
		// A rename or copy is counted against its old path: both paths
		// go in one call, with -M, so git pairs them again.
		var paths []string
		for _, r := range todo {
			paths = append(paths, r.Path)
			if r.OldPath != "" {
				paths = append(paths, r.OldPath)
			}
		}
		got := map[string]LineCounts{}
		for _, chunk := range argChunks(paths) {
			args := append([]string{"diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff",
				"--no-textconv", "--no-relative", "--ignore-submodules=dirty", id, "--"}, chunk...)
			if err := l.numstatInto(ctx, args, got); err != nil {
				diff.notes = append(diff.notes, "lines of changed files were not counted: "+err.Error())
				break
			}
		}
		applyCounts(todo, got, false)
	}
	res.Filters.Drivers = cfg.drivers
	if attrErr != nil {
		res.Filters.CheckErr = attrErr
	}
	res.AttrsCut = attrsCut || attrErr != nil
	used := 0
	for i := range rows {
		r := &rows[i]
		if r.IsDir() {
			continue
		}
		a := attrs[r.Path]
		mode := r.NewMode
		if mode == 0 {
			mode = r.OldMode
		}
		r.Converts = a.converts(mode, cfg)
		r.LineEnds = r.Converts && a.lineEndsOnly(cfg)
		if r.Status == Untracked || r.Submodule() {
			continue // git ran no filter on it (an untracked file is not read by the diff)
		}
		if cfg.isDriver(a.filter) || r.OldPath != "" && cfg.isDriver(attrs[r.OldPath].filter) {
			used++
		}
	}
	if res.AttrsCut {
		used = -1
	}
	res.Filters.Used = used
	res.FiltersOptional = retried && filterFailure && used != 0
	if retried && filterFailure && used == 0 {
		diff.notes = append(diff.notes, "a filter failed, but no listed file uses one")
	}
	for i := range rows {
		r := &rows[i]
		if !r.Counted && (r.Status != Untracked && r.Status != Unmerged && !r.Submodule() || r.BaseID != "" && !r.IsDir()) {
			res.Uncounted++
		}
	}
	res.Rows = rows
	res.Untracked, res.Unreadable, res.Unconfirmed = files.paths, files.unreadable, files.unsure
	if cfg.ignorecase {
		listed := make(map[string]bool, len(files.paths))
		for _, p := range files.paths {
			listed[p] = true
		}
		for _, p := range cased.paths {
			if !listed[p] {
				res.CaseOnly = append(res.CaseOnly, p)
			}
		}
	}
	res.HooksPath, res.Settings = cfg.hooksPath, strings.Join(cfg.watched, "\x00")
	res.Notes = diff.notes
	return res, nil
}

func anyString(r any) string {
	if e, ok := r.(error); ok {
		return e.Error()
	}
	if s, ok := r.(string); ok {
		return s
	}
	return "panic"
}

// resolveBase is base's commit id, a tree's id when base is a tree's full id,
// or the empty tree's id with unborn
// set when base is HEAD on a branch with no commit yet. The name is
// passed after --end-of-options, so a base like "--output=x" is a name
// that matches no commit, never an option.
func (l *Lister) resolveBase(ctx context.Context, base string) (id string, unborn bool, err error) {
	id, err = l.oneLine(ctx, call{name: "git rev-parse", okExit: []int{1, 128},
		args: []string{"rev-parse", "--verify", "--quiet", "--end-of-options", base + "^{commit}"}})
	if err != nil {
		return "", false, err
	}
	if id != "" {
		if !isOID(id) {
			return "", false, &Error{Kind: BadOutput, Call: "git rev-parse", Detail: "not an object id"}
		}
		return id, false, nil
	}
	// A tree given by its full id (the empty tree a review of a new
	// repository starts from; a name stays a commit's): git diff compares
	// the working tree with it as with a commit's.
	if !isOID(base) {
		id = ""
	} else if id, err = l.oneLine(ctx, call{name: "git rev-parse", okExit: []int{1, 128},
		args: []string{"rev-parse", "--verify", "--quiet", "--end-of-options", base + "^{tree}"}}); err != nil {
		return "", false, err
	}
	if id != "" {
		if !isOID(id) {
			return "", false, &Error{Kind: BadOutput, Call: "git rev-parse", Detail: "not an object id"}
		}
		return id, false, nil
	}
	if base == "HEAD" {
		// HEAD names a branch with no commit (a new repository, an
		// orphan branch)?
		ref, err := l.oneLine(ctx, call{name: "git symbolic-ref", okExit: []int{1, 128},
			args: []string{"symbolic-ref", "--quiet", "HEAD"}})
		if err == nil && ref != "" {
			if got, _ := l.oneLine(ctx, call{name: "git rev-parse", okExit: []int{1, 128},
				args: []string{"rev-parse", "--verify", "--quiet", "--end-of-options", ref}}); got == "" {
				empty, err := l.oneLine(ctx, call{name: "git hash-object",
					args: []string{"hash-object", "-t", "tree", "--stdin"}, stdin: []byte{}})
				if err != nil {
					return "", false, err
				}
				if !isOID(empty) {
					return "", false, &Error{Kind: BadOutput, Call: "git hash-object", Detail: "not an object id"}
				}
				return empty, true, nil
			}
		}
	}
	return "", false, &Error{Kind: BadBase, Detail: base}
}

// oneLine runs c and returns its output's first line ("" if none).
func (l *Lister) oneLine(ctx context.Context, c call) (string, error) {
	var out []byte
	_, err := l.r.run(ctx, c, func(t *tokens) error {
		b, err := readAllCapped(t, 64<<10)
		out = b
		return err
	})
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return line, nil
}

func readAllCapped(t *tokens, max int) ([]byte, error) {
	var b []byte
	buf := make([]byte, 4096)
	for len(b) < max {
		n, err := t.br.Read(buf)
		b = append(b, buf[:n]...)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return b, nil
			}
			return b, err
		}
	}
	return b, errors.New("output longer than expected")
}

func isOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// inRoot reports whether p (a top-relative path) is inside the root.
func (l *Lister) inRoot(p string) bool { return p != "" && strings.HasPrefix(p, l.prefix) }

func (l *Lister) rel(p string) string {
	if p == "" || !l.inRoot(p) {
		return ""
	}
	if r := p[len(l.prefix):]; r != "" {
		return r
	}
	return "./"
}

// nameKey is how the disk tells names apart: NFC when it ignores Unicode
// normalization (core.precomposeunicode, or a Mac's disk, whose APFS and
// HFS+ look names up either way), case-folded when it ignores case
// (core.ignorecase, which git sets from the disk when it makes the
// repository). nil when it tells every byte apart.
func nameKey(c gitConfig) func(string) string {
	nfc := nfcDisk(c)
	if !nfc && !c.ignorecase {
		return nil
	}
	return func(p string) string {
		if c.ignorecase {
			// Full Unicode case folding, then NFC: İ (U+0130) folds to
			// i + U+0307 as the Mac's disk does; strings.ToLower gives
			// a bare i, which the disk does not match.
			p = cases.Fold().String(p)
		}
		if nfc {
			p = norm.NFC.String(p)
		}
		return p
	}
}

// nfcDisk: names are compared in NFC (core.precomposeunicode, or a Mac's
// disk, which finds a name in either form).
func nfcDisk(c gitConfig) bool { return c.precompose || runtime.GOOS == "darwin" }

// hollow splits git's untracked folders (--directory, empty ones kept)
// into those holding no untracked file (empty, only ignored files, or only
// a folder named .git, which git never enters) and the rest, as
// --no-empty-directory lists them.
func hollow(dirs, files []string) (empty, rest []string) {
	files = slices.Sorted(slices.Values(files))
	for _, d := range dirs {
		i, _ := slices.BinarySearch(files, d)
		if strings.HasSuffix(d, "/") && (i == len(files) || !strings.HasPrefix(files[i], d)) {
			empty = append(empty, d)
		} else {
			rest = append(rest, d)
		}
	}
	return empty, rest
}

// hollowInside is hollow's folders below the untracked folders git lists
// whole (dirs): git lists their files, never a folder in them that holds
// none. One listing of each folder above a listed file; the folders git's
// ignore rules leave out are not hollow.
func (l *Lister) hollowInside(ctx context.Context, dirs, files []string) ([]string, error) {
	// untracked folders git lists whole; nested repositories; folders above a listed file
	whole, nested, known := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, d := range dirs {
		whole[d] = strings.HasSuffix(d, "/")
	}
	for _, f := range files {
		if strings.HasSuffix(f, "/") {
			known[f], whole[f], nested[f] = true, false, true
		}
		for i := strings.LastIndexByte(strings.TrimSuffix(f, "/"), '/'); i >= 0 && !known[f[:i+1]]; i = strings.LastIndexByte(f[:i], '/') {
			known[f[:i+1]] = true
		}
	}
	var found []string
	for _, k := range slices.Sorted(maps.Keys(known)) {
		in := false
		for i := len(k) - 1; i >= 0 && !in; i = strings.LastIndexByte(k[:i], '/') {
			in = whole[k[:i+1]]
		}
		if !in || nested[k] {
			continue // not inside an untracked folder, or a nested repository
		}
		ents, err := diskguard.ReadDir(l.top + "/" + k)
		if err != nil {
			continue // gone, or unreadable: git's listing said so
		}
		for _, e := range ents {
			if c := k + e.Name() + "/"; e.IsDir() && e.Name() != ".git" && !known[c] {
				found = append(found, c)
			}
		}
	}
	ignored, err := l.ignoredAmong(ctx, found)
	return slices.DeleteFunc(found, func(c string) bool { return ignored[c] }), err
}

// notNameTwins drops the paths the disk cannot tell from another listed
// path on the working side (a case-only rename Ast.zig → ast.zig, an
// NFD → NFC rename, `git rm Dir/a.txt` with an untracked dir/a.txt): the
// file found at that name is the other path's, so the base's file is
// gone, not still there. key is nameKey's; nil keeps every path.
func notNameTwins(paths []string, rows []Row, untracked []string, key func(string) string) []string {
	if key == nil || len(paths) == 0 {
		return paths
	}
	working := map[string]string{}
	for i := range rows {
		switch rows[i].Status {
		case Added, Renamed, Copied, Modified, TypeChanged, Unmerged:
			working[key(rows[i].Path)] = rows[i].Path
		}
	}
	for _, u := range untracked {
		working[key(u)] = u
	}
	out := paths[:0:0]
	for _, p := range paths {
		if q, ok := working[key(p)]; ok && q != p {
			continue
		}
		out = append(out, p)
	}
	return out
}

// localOnly keeps the rows whose base blobs this clone holds, asked of git
// in one `cat-file --batch-check` (never a fetch).
func (l *Lister) localOnly(ctx context.Context, lists ...[]*Row) (gone, deleted, todo []*Row, err error) {
	var ids []string
	for _, rs := range lists {
		for _, r := range rs {
			if r.BaseID != "" {
				ids = append(ids, r.BaseID)
			}
		}
	}
	have, err := l.objectsPresent(ctx, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	keep := func(rs []*Row) []*Row {
		var out []*Row
		for _, r := range rs {
			if r.BaseID == "" || have[r.BaseID] { // an added file has no base blob to miss
				out = append(out, r)
			}
		}
		return out
	}
	return keep(lists[0]), keep(lists[1]), keep(lists[2]), nil
}

// prepassOut is what phase 2 must ask.
type prepassOut struct {
	untracked map[string]bool // every untracked file git listed (not ignored)
	// deletedPaths: base paths not in the index (deleted rows, rename
	// sources) that git did not list as untracked: on disk (an ignored
	// file, or made since git listed), perhaps. Each is looked at.
	deletedPaths []string
	// ancestors of untracked files that no listing covers: the folders
	// git's folder listing hides when the index has a file of that name.
	ancestors []string
}

const maxAncestors = 10000

func (l *Lister) prepass(d *diffOut, dirs, files, unm *lsOut) prepassOut {
	var pre prepassOut
	pre.untracked = make(map[string]bool, len(files.paths))
	for _, f := range files.paths {
		pre.untracked[f] = true
	}
	for i := range d.rows {
		r := &d.rows[i]
		switch {
		case r.Status == Deleted && !pre.untracked[r.Path]:
			pre.deletedPaths = append(pre.deletedPaths, r.Path)
		case r.Status == Renamed && l.inRoot(r.OldPath) && !pre.untracked[r.OldPath]:
			pre.deletedPaths = append(pre.deletedPaths, r.OldPath)
		}
	}
	dirAt := map[string]int{}
	listed := map[string]bool{}
	for _, p := range dirs.paths {
		if strings.HasSuffix(p, "/") {
			dirAt[p] = 0
		}
		listed[p] = true
	}
	for i := range d.rows {
		listed[d.rows[i].Path] = true
	}
	for _, u := range unm.unmerged {
		listed[u.path] = true
	}
	seen := map[string]bool{}
	for _, f := range files.paths {
		if _, ok := under(f, dirAt); ok || listed[f] {
			continue
		}
		for i := 0; i < len(f); i++ {
			if f[i] != '/' {
				continue
			}
			a := f[:i]
			if seen[a] || strings.ContainsAny(a, "\n\r") {
				continue
			}
			seen[a] = true
			if len(pre.ancestors) < maxAncestors {
				pre.ancestors = append(pre.ancestors, a)
			}
		}
	}
	return pre
}

// assemble joins the calls' outputs into rows (unsorted).
func (l *Lister) assemble(d *diffOut, dirs, files, unm *lsOut, pre prepassOut, disk, ignored, indexed map[string]bool) []Row {
	rows := d.rows
	at := make(map[string]int, len(rows)+len(dirs.paths))
	for i := range rows {
		at[rows[i].Path] = i
	}
	// Unmerged paths: git's diff against a commit shows the working file
	// (with its conflict markers) as modified; the index says unmerged.
	for _, u := range unm.unmerged {
		if !l.inRoot(u.path) {
			continue
		}
		if i, ok := at[u.path]; ok {
			rows[i].Status = Unmerged
			rows[i].Stages = u.stages
			continue
		}
		// Not in the diff: the working file equals the base's.
		at[u.path] = len(rows)
		rows = append(rows, Row{Path: u.path, Status: Unmerged, Stages: u.stages, OldMode: u.mode, NewMode: u.mode})
	}
	// Nested repositories: the full untracked listing names a folder (with
	// its slash) only when git found its own repository there (git's own
	// test: a .git that holds HEAD, or a gitdir: file pointing at one), and
	// git never walks it. That listing is the only source for the flag: no
	// file is read here.
	nested := map[string]bool{}
	for _, f := range files.paths {
		if strings.HasSuffix(f, "/") {
			nested[f] = true
		}
	}
	// Untracked: files and folders as git lists them without -uall.
	dirAt := map[string]int{}
	for _, p := range dirs.paths {
		if i, dup := at[p]; dup {
			if rows[i].Status == Deleted {
				noLonger(&rows[i], false) // the base's file, on disk, out of the index
			}
			continue
		}
		at[p] = len(rows)
		if nested[p] {
			// One row, never counted inside (its files are its own
			// repository's business).
			rows = append(rows, Row{Path: p, Status: Untracked, Nested: true})
		} else if strings.HasSuffix(p, "/") {
			dirAt[p] = len(rows)
			rows = append(rows, Row{Path: p, Status: Untracked})
		} else {
			rows = append(rows, Row{Path: p, Status: Untracked, Files: 1})
		}
	}
	// A deleted row whose file is on disk is not deleted: untracked (or
	// ignored), the base's file no longer tracked. Inside an untracked
	// folder row it is one of that folder's files.
	drop := map[int]bool{}
	for i := range rows {
		r := &rows[i]
		if r.Status != Deleted || !(pre.untracked[r.Path] || disk[r.Path]) {
			continue
		}
		if j, in := under(r.Path, dirAt); in {
			drop[i] = true
			rows[j].BaseFiles++
			continue
		}
		noLonger(r, ignored[r.Path])
	}
	// Count each folder's files from git's full untracked list. A file
	// under no listed folder and not listed itself is under a folder git
	// hides because the index has a file of that folder's name (a file
	// that became a folder); it is listed under that folder.
	for _, f := range files.paths {
		if _, ok := at[f]; ok && nested[f] {
			continue // a nested repository git listed as a folder row
		}
		if i, ok := under(f, dirAt); ok {
			if nested[f] {
				rows[i].NestedRepos++
			} else {
				rows[i].Files++
			}
			continue
		}
		if _, ok := at[f]; ok {
			continue // a file git listed itself
		}
		if a, ok := hiddenFolder(f, indexed); ok {
			if strings.HasPrefix(l.prefix, a) {
				a = l.prefix // the root itself is inside the hidden folder
			}
			i, ok := dirAt[a]
			if !ok {
				i = len(rows)
				dirAt[a] = i
				at[a] = i
				rows = append(rows, Row{Path: a, Status: Untracked})
			}
			if nested[f] {
				rows[i].NestedRepos++
			} else {
				rows[i].Files++
			}
			continue
		}
		// Listed by the full walk only (the tree changed between the
		// two calls): a row of its own.
		at[f] = len(rows)
		if nested[f] {
			rows = append(rows, Row{Path: f, Status: Untracked, Nested: true})
		} else {
			rows = append(rows, Row{Path: f, Status: Untracked, Files: 1})
		}
	}
	// Rename sources on disk: the base's file at the old path is out of
	// the index (git mv) and back on disk. It is the untracked file there,
	// no longer tracked, or one of a folder's files.
	for i, n := 0, len(rows); i < n; i++ {
		src := rows[i]
		if src.Status != Renamed || !l.inRoot(src.OldPath) || !(pre.untracked[src.OldPath] || disk[src.OldPath]) {
			continue
		}
		o := src.OldPath
		if j, ok := at[o]; ok && !rows[j].IsDir() {
			rows[j].BaseID, rows[j].OldMode = src.BaseID, src.OldMode
			continue
		}
		if j, ok := under(o, dirAt); ok {
			rows[j].BaseFiles++
			continue
		}
		at[o] = len(rows)
		rows = append(rows, Row{Path: o, Status: Untracked, Files: 1, BaseID: src.BaseID, OldMode: src.OldMode, Ignored: ignored[o]})
	}
	if files.over {
		for _, i := range dirAt {
			rows[i].FilesAtLeast = true
		}
	}
	if len(drop) > 0 {
		kept := rows[:0]
		for i := range rows {
			if !drop[i] {
				kept = append(kept, rows[i])
			}
		}
		rows = kept
	}
	for i := range rows {
		r := &rows[i]
		r.Rel, r.OldRel = l.rel(r.Path), l.rel(r.OldPath)
		r.Group = pathkind.GroupOf(r.Path)
		r.Generated = pathkind.IsGenerated(r.Path)
	}
	return rows
}

// noLonger turns a deleted row into the untracked file it is on disk.
func noLonger(r *Row, ignored bool) {
	r.Status = Untracked
	r.NewMode, r.WorkID = 0, ""
	r.Added, r.Deleted, r.Counted, r.Binary = 0, 0, false, false
	r.Files = 1
	r.Ignored = ignored
}

// maxCountedInList is the most files no longer tracked whose lines List
// counts itself (git hashes each file: about 150 µs a file). Past it the
// list goes out uncounted, CountsPending says how many, and
// CountNoLongerTracked counts them (manager's ruling: rows first).
const maxCountedInList = 1000

// CountPending counts the lines List left uncounted (res.CountsPending
// > 0): files no longer tracked against their base blobs, and deleted
// files. It returns them by path and does not change res: the caller
// applies them where it owns the rows.
func (l *Lister) CountPending(ctx context.Context, res *Result) (map[string]LineCounts, error) {
	if l.blobs.isClosed() {
		return nil, &Error{Kind: Closed}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(l.closed, cancel)()
	out := map[string]LineCounts{}
	var gone, deleted []*Row
	for _, r := range noLongerTracked(res.Rows) {
		if !r.Counted {
			gone = append(gone, r)
		}
	}
	for _, r := range deletedRows(res.Rows) {
		if !r.Counted {
			deleted = append(deleted, r)
		}
	}
	var err error
	if res.BlobsMissing {
		if gone, deleted, _, err = l.localOnly(ctx, gone, deleted, nil); err != nil {
			return nil, err
		}
	}
	if len(gone) > 0 {
		var counts map[string]LineCounts
		if counts, err = l.countAgainstBase(ctx, gone); err == nil {
			for _, r := range gone {
				out[r.Path] = counts[r.Path] // absent: the same bytes as the base
			}
		}
	}
	if err == nil && len(deleted) > 0 {
		var counts map[string]LineCounts
		if counts, err = l.countDeleted(ctx, res.pendingBase, deleted); err == nil {
			for _, r := range deleted {
				if c, ok := counts[r.Path]; ok {
					out[r.Path] = c
				}
			}
		}
	}
	if l.closed.Err() != nil {
		return nil, &Error{Kind: Closed, err: err}
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// applyCounts sets rows' counts from git's answer; for files no longer
// tracked a path git did not name has the base's bytes (0 and 0).
func applyCounts(rows []*Row, counts map[string]LineCounts, absentIsSame bool) {
	if counts == nil {
		return
	}
	for _, r := range rows {
		c, ok := counts[r.Path]
		if !ok && !absentIsSame {
			continue
		}
		r.Added, r.Deleted, r.Binary, r.Counted = c.Added, c.Deleted, c.Binary, true
	}
}

func deletedRows(rows []Row) []*Row {
	var out []*Row
	for i := range rows {
		if r := &rows[i]; r.Status == Deleted && !r.Counted && !r.Submodule() {
			out = append(out, r)
		}
	}
	return out
}

func noLongerTracked(rows []Row) []*Row {
	var out []*Row
	for i := range rows {
		if r := &rows[i]; r.Status == Untracked && r.BaseID != "" && !r.IsDir() && r.OldMode != 0o160000 {
			out = append(out, r)
		}
	}
	return out
}

// under finds the listed folder (in dirAt, with its slash) that holds f.
// A nested repository is never in dirAt (it is not walked).
func under(f string, dirAt map[string]int) (int, bool) {
	if len(dirAt) == 0 {
		return 0, false
	}
	for i := 0; i < len(f); i++ {
		if f[i] == '/' {
			if j, ok := dirAt[f[:i+1]]; ok {
				return j, true
			}
		}
	}
	return 0, false
}

// hiddenFolder is the shortest leading path of f that the index holds as
// a file, as a folder name "p/".
func hiddenFolder(f string, indexed map[string]bool) (string, bool) {
	if len(indexed) == 0 {
		return "", false
	}
	for i := 0; i < len(f); i++ {
		if f[i] == '/' && indexed[f[:i]] {
			return f[:i+1], true
		}
	}
	return "", false
}
