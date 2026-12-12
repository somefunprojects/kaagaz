package changeset

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// DefaultHugeBytes is the default for Options.HugeBytes (design, A7).
const DefaultHugeBytes = 20 << 20

// bigBytes is the size above which a text file is diffed with Myers only and
// without inner edits (design, A7: "Text 1-20 MB").
const bigBytes = 1 << 20

// Options configure Load. The zero value is deterministic: no deadline.
type Options struct {
	// Deadline bounds the time spent refining each file's line diff, as
	// diffcore.Options.Deadline. A file whose diff runs out of time is
	// still exact, with Precision Coarse. Zero means no deadline.
	Deadline time.Duration
	// MaxScans bounds the passes of the read while the tree changes under
	// it (0: maxScans, 8, with 6.35 s of pauses). A caller that must show
	// something soon (an editor whose review is not shown yet while an
	// agent writes) asks for fewer: the load is then Torn sooner.
	MaxScans int
	// HugeBytes is the size above which a regular file is not shown as
	// lines but as one opaque change (size and SHA-256). Zero means
	// DefaultHugeBytes.
	HugeBytes int
	// ExamineFiles and ExamineBytes bound the size of a folder git lists
	// as untracked, absent from the base, that Load reads; a larger one is
	// a single KindUnexamined change. Zero means DefaultExamineFiles and
	// DefaultExamineBytes.
	ExamineFiles int
	ExamineBytes int64
	// Memo, when set, remembers the size and SHA-256 of the base's blobs
	// by object id across loads (gitobj.Memo: keyed by content, R16), so
	// that a reload reads only the blobs it has not read before. The
	// caller owns it: one per workspace.
	Memo *gitobj.Memo
	// BaseBlobs, when set, reads the base's blobs that a load holds for
	// showing (FileChange.Old.Data; R117 B): the review's callers pass
	// gitguard.Blobs, git's one cat-file pass, so the bytes shown are
	// git's. This package starts no program (R9, TestNoExec): it asks.
	// Unset, or for a blob it does not give as the bytes the load hashed
	// (an error, or other bytes), the object reader reads it.
	BaseBlobs BlobReader
	// MaxTime and MaxWork are the one deadline and the one work budget of a
	// load (gitobj.Budget): every loop over data from the directory or the
	// object store draws on them. When either is used up the change set
	// says so in a change that cannot be reviewed (path BudgetPath). Zero
	// means gitobj.DefaultMaxTime and DefaultMaxWork.
	MaxTime time.Duration
	MaxWork int64
	// MaxNewFiles bounds the entries on disk that the base does not hold.
	// Past it git's list is cut: the paths past the cut are not shown and
	// one change (CutPath) says so, so nothing may be taken as all
	// reviewed. Zero means DefaultMaxNewFiles.
	MaxNewFiles int
	// LoadBytes bounds the bytes of changed files held in memory, per
	// side. A changed file beyond it is a KindUnreadable change (real,
	// shown, its content not loaded). Zero means DefaultLoadBytes.
	LoadBytes int64
	// Git is git's list of the working tree: the working side is the base
	// with the paths git lists read from disk (fromgit.go, R117 B). A load
	// of the working tree (target "") needs it; a load of two commits does
	// not. The review's callers pass review/gitsource.Git.
	Git GitList
	// list is the load's git list, for its pairing (fromgit.go).
	list *listed
	// Confine, when true and dir is a subdirectory of the repository's
	// working tree, restricts Load strictly to dir: only entries under dir
	// are read from the base tree and listed on disk, paths in the returned
	// ChangeSet are relative to dir, ChangeSet.Dir is dir, and Moved
	// inspects only dir.
	Confine bool
}

// DefaultMaxNewFiles is the default for Options.MaxNewFiles.
const DefaultMaxNewFiles = 1000000

// DefaultLoadBytes is the default for Options.LoadBytes.
const DefaultLoadBytes = 2 << 30

func (o Options) budget(ctx context.Context) *gitobj.Budget {
	return gitobj.NewBudget(ctx, o.MaxTime, o.MaxWork)
}

func (o Options) loadBytes() int64 {
	if o.LoadBytes > 0 {
		return o.LoadBytes
	}
	return DefaultLoadBytes
}

func (o Options) hugeBytes() int {
	if o.HugeBytes > 0 {
		return o.HugeBytes
	}
	return DefaultHugeBytes
}

func (o Options) maxNewFiles() int {
	if o.MaxNewFiles > 0 {
		return o.MaxNewFiles
	}
	return DefaultMaxNewFiles
}

// side is a content path (file or symlink) of the base or the target.
type side struct {
	e    MEntry
	data []byte // the content; nil when too large to show or not loaded
	err  string // the content could not be loaded: the path is unreadable
}

func (s side) entry() Entry { return Entry{Mode: s.e.Mode, Data: s.data, Size: s.e.Size, Sum: s.e.Sum} }

// source reads the bytes of a manifest entry, verified against its SHA-256.
type source interface {
	read(p string, e MEntry) ([]byte, error)
}

// BlobReader reads the blobs ids, whose sizes are sizes, from the object
// store whose git directory is gitDir: data[i] or errs[i] for each.
type BlobReader func(ctx context.Context, gitDir string, ids []string, sizes []int64) (data [][]byte, errs []error, err error)

// ErrBaseMissing is returned (wrapped) by Load when the requested base commit
// object is not present in the repository's object store (for instance, pruned
// after a rebase or amend).
var ErrBaseMissing = errors.New("base commit missing")

// Load loads the change set from base to target in the repository holding
// dir, with a base from the repository (source B, ruling R22.2): complete
// as far as this repository's object store is honest, and not more.
//
// base and target name a commit or a tree. A full object id is used as it
// is, and its length fixes the id format (40 hexadecimal digits: SHA-1; 64:
// SHA-256); anything else (a branch, "HEAD") is resolved through the
// repository's refs, which whoever controls the repository can rewrite, and
// Rev.ByName says so. target "" is the working tree of dir, as git's list
// (Options.Git) names it and read from disk (fromgit.go); without
// Options.Git such a load is an error.
//
// Load returns an error if the repository is not found, a revision does not
// resolve, the base commit or its root tree is missing, damaged or
// malformed, or ctx is done. Anything smaller that cannot be read is a
// KindUnreadable change: visible, never reviewed, and Verify reports it.
func Load(ctx context.Context, dir, base, target string, o Options) (*ChangeSet, error) {
	bud := o.budget(ctx)
	r, err := openRepo(bud, dir)
	if err != nil {
		return nil, err
	}
	defer r.close()
	r.memo = o.Memo
	b, err := r.rev(base)
	if err != nil {
		if errors.Is(err, gitobj.ErrMissing) {
			return nil, fmt.Errorf("%w: %w", ErrBaseMissing, err)
		}
		return nil, err
	}
	store := r.store(b.algo)
	var sub string
	walkDir := r.top
	if o.Confine && r.top != "" {
		absDir, aerr := diskguard.Abs(dir)
		if aerr != nil {
			return nil, aerr
		}
		if realDir, serr := diskguard.EvalSymlinks(absDir); serr == nil {
			absDir = realDir
		}
		realTop := r.top
		if rt, serr := diskguard.EvalSymlinks(r.top); serr == nil {
			realTop = rt
		}
		rel, rerr := filepath.Rel(realTop, absDir)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil, fmt.Errorf("%s: not under repository top %s", dir, r.top)
		}
		if rel != "." {
			sub = filepath.ToSlash(rel) + "/"
			walkDir = absDir
		}
	}
	bm, bsrc, err := r.repoManifestSub(ctx, store, b.rev.Tree, sub)
	if err != nil {
		return nil, err
	}
	cs := &ChangeSet{Dir: walkDir, GitDir: r.gitDir, Base: b.rev}
	cs.Base.Source, cs.Base.Manifest = SourceRepository, bm.Hash().String()
	if target == "" {
		if walkDir == "" {
			return nil, errors.New("a bare repository has no working tree")
		}
		repo := IgnoreRepo{Top: r.top, GitDir: r.gitDir, CommonDir: r.gr.CommonDir, Prefix: strings.TrimSuffix(sub, "/")}
		if o.Git == nil {
			return nil, errors.New("a load of the working tree needs git's listing (Options.Git)")
		}
		return loadFromGit(ctx, cs, walkDir, base, b, bm, bsrc, store, repo, bud, o)
	}
	t, err := r.rev(target)
	if err != nil {
		return nil, err
	}
	if t.algo != b.algo {
		return nil, fmt.Errorf("base %s and target %s are ids of different formats", base, target)
	}
	tm, tsrc, err := r.repoManifestSub(ctx, store, t.rev.Tree, sub)
	if err != nil {
		return nil, err
	}
	cs.Target = t.rev
	cs.Target.Source, cs.Target.Manifest = SourceRepository, tm.Hash().String()
	return finish(ctx, cs, bm, bsrc, tm, nil, tsrc, bud, o)
}

// BudgetPath is the path of the change that reports a used-up budget. No
// file has it: a relative path does not start with a slash.
const BudgetPath = "/"

// UnconfirmedPath is the path of the change that says git could not open
// a folder the load does not name as an unreadable row: nothing may be
// taken as reviewed or applied (ErrUnverifiable). No file has it.
const UnconfirmedPath = "/unreadable"

// CutPath is the path of the change that says git's list was cut (its row
// cap, or Options.MaxNewFiles): the paths past the cut are not shown, so
// nothing may be taken as all reviewed. No file has it.
const CutPath = "/more"

// isContent reports whether t is a file or symlink: shown by its bytes.
func isContent(t EntryType) bool { return t == TypeFile || t == TypeSymlink }

// finish compares the base manifest bm with the target manifest tm and
// builds the change set: the one comparison every source goes through.
func finish(ctx context.Context, cs *ChangeSet, bm *Manifest, bsrc source, tm *Manifest, w *walker, tsrc source, bud *gitobj.Budget, o Options) (*ChangeSet, error) {
	cs.baseM, cs.targetM = bm, tm
	if w != nil {
		cs.loaded = recordLoaded(w)
	}
	repoBase := cs.Base.Source == SourceRepository

	// A directory whose content is unknown on either side (unreadable,
	// changed during the scan, not examined) is one atom; nothing below it
	// is compared.
	covered := unknownDirs(bm)
	for d := range unknownDirs(tm) {
		covered[d] = true
	}
	all := map[string]bool{}
	for p := range bm.Entries {
		all[p] = true
	}
	for p := range tm.Entries {
		all[p] = true
	}
	paths := make([]string, 0, len(all))
	for p := range all {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	base0, target0 := map[string]side{}, map[string]side{}
	var metaFiles []*FileChange
	for _, p := range paths {
		if underAny(covered, p) != "" {
			continue
		}
		b, hb := bm.Entries[p]
		t, ht := tm.Entries[p]
		var bp, tp *MEntry
		if hb {
			bp = &b
		}
		if ht {
			tp = &t
		}
		if repoBase && ht && t.Type == TypeRepoMeta && !hb {
			if rb, ok := bsrc.(*repoBlobs); ok && strings.HasSuffix(p, "/.git") && rb.gitlinks[strings.TrimSuffix(p, "/.git")] {
				// The checkout of a submodule the base records: a commit
				// cannot hold its .git, so there is nothing to compare it
				// with. Outside this base's claim, and said so.
				cs.Unclaimed = append(cs.Unclaimed, p)
				continue
			}
			// Anywhere else a .git unit is an addition to the tree, named
			// (never read inside, ruling B-d), though a commit
			// cannot hold one to compare it with. Repository internals are
			// not reviewed content (ruling B-a): named, never marked.
			f := metaChange(p, nil, &t)
			f.Changes[0].Detail = "repository metadata (.git) added, where the base records no submodule: never read; a base from the repository cannot hold one, so what it holds (hooks, configuration, objects) is not compared or shown, and git run here would use it"
			metaFiles = append(metaFiles, f)
			continue
		}
		if hb && ht && b.Same(t) {
			continue
		}
		if (hb && !b.Type.known()) || (ht && !t.Type.known()) {
			// One side is unknown: one atom that cannot be reviewed,
			// whatever the other side holds.
			metaFiles = append(metaFiles, metaChange(p, bp, tp))
			continue
		}
		bc, tc := hb && isContent(b.Type), ht && isContent(t.Type)
		if bc {
			base0[p] = side{e: b}
		}
		if tc {
			target0[p] = side{e: t}
		}
		if (hb && !bc) || (ht && !tc) {
			// The file or symlink side, if any, is a deletion or addition
			// of its own (above); this atom is about the other one.
			metaFiles = append(metaFiles, metaChange(p, bp, tp))
		}
	}

	// Bytes for showing: the base's from its source, the target's from the
	// working tree's read (read once, with the hash) or from its source.
	huge := int64(o.hugeBytes())
	loadSides(ctx, base0, bsrc, huge, o.loadBytes(), "the base's content here cannot be read", o)
	if w != nil {
		for p, s := range target0 {
			switch {
			case w.over[p]:
				s.err = "not loaded: the changed files of this change set exceed the memory budget (Options.LoadBytes); the change is real, its content is not shown"
			case s.e.Size <= huge && w.data[p] == nil && s.e.Size > 0:
				s.err = "the content read with the hash was not kept"
			default:
				s.data = w.data[p]
				if s.data == nil && s.e.Size == 0 {
					s.data = []byte{}
				}
			}
			target0[p] = s
		}
	} else {
		loadSides(ctx, target0, tsrc, huge, o.loadBytes(), "the target's content here cannot be read", Options{})
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// A base whose bytes cannot be read makes its path unreadable,
	// whatever the target holds there.
	for p, s := range base0 {
		if s.err != "" {
			t := target0[p]
			t.err = s.err
			target0[p] = t
		}
	}
	if err := build(ctx, cs, base0, target0, o); err != nil {
		return nil, err
	}
	cs.Files = append(cs.Files, metaFiles...)
	for _, e := range tm.Entries {
		if e.Type == TypeScanChanged {
			cs.Torn = true
			cs.Warnings = append(cs.Warnings, "some paths changed while they were scanned (shown as \"changed during scan\"): they cannot be reviewed or counted as covered. Load again when the agent pauses")
			break
		}
	}
	if bud.Exhausted() {
		cs.Files = append(cs.Files, &FileChange{Status: Unreadable, NewPath: BudgetPath,
			Changes: []Change{{Kind: KindUnreadable, Path: BudgetPath, Detail: "the time or work budget of this load was used up (Options.MaxTime, Options.MaxWork): part of the directory or of the base was not examined; nothing may be taken as reviewed"}}})
	}
	slices.SortStableFunc(cs.Files, func(a, b *FileChange) int {
		return cmp.Or(strings.Compare(a.Path(), b.Path()), strings.Compare(a.OldPath, b.OldPath))
	})
	return cs, nil
}

// loadSides reads the bytes of every side small enough to be shown, within
// a byte budget: a base from the repository's through o.BaseBlobs when
// set (readAll), any other side by side.
func loadSides(ctx context.Context, sides map[string]side, src source, huge, budget int64, why string, o Options) {
	paths := make([]string, 0, len(sides))
	for p := range sides {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var read []string // the paths to read, in order
	var es []MEntry
	for _, p := range paths {
		s := sides[p]
		switch {
		case s.e.Size > huge:
		case budget < s.e.Size:
			s.err = "not loaded: the changed files of this change set exceed the memory budget (Options.LoadBytes); the change is real, its content is not shown"
			sides[p] = s
		default:
			budget -= s.e.Size
			read, es = append(read, p), append(es, s.e)
		}
	}
	data, errs := make([][]byte, len(read)), make([]error, len(read))
	if rb, ok := src.(*repoBlobs); ok && o.BaseBlobs != nil {
		data, errs = rb.readAll(ctx, read, es, o.BaseBlobs)
	} else {
		parallel(ctx, len(read), func(i int) error {
			data[i], errs[i] = src.read(read[i], es[i])
			return nil
		})
	}
	for i, p := range read {
		s := sides[p]
		if errs[i] != nil {
			s.err = why + " (" + errs[i].Error() + ")"
		} else {
			s.data = data[i]
		}
		sides[p] = s
	}
}

// metaChange is the atom for a path where either side is not a file or
// symlink: a .git unit, a special object, an empty directory, a tree not
// examined, or a path that could not be read or changed during the scan.
func metaChange(p string, b, t *MEntry) *FileChange {
	sum := func(e *MEntry) string {
		if e == nil {
			return ""
		}
		return e.Sum.String()
	}
	what := func(e *MEntry) string {
		if e == nil {
			return "nothing"
		}
		switch e.Type {
		case TypeFile:
			return "a file"
		case TypeSymlink:
			return "a symlink"
		case TypeRepoMeta:
			return "repository metadata"
		}
		return e.Detail
	}
	f := &FileChange{Status: WorktreeOnly, NewPath: p}
	var c Change
	switch {
	case t != nil && !t.Type.known() && t.Type != TypeUnexamined:
		f.Status = Unreadable
		c = Change{Kind: KindUnreadable, Detail: t.Detail}
	case b != nil && !b.Type.known():
		f.Status = Unreadable
		c = Change{Kind: KindUnreadable, Detail: b.Detail}
		if b.Type == TypeUnexamined {
			c.Detail = "the base did not examine this tree: " + b.Detail
		}
	case t != nil && t.Type == TypeUnexamined && (t.Detail == NestedRepoDetail || t.Detail == StrayGitDetail):
		c = Change{Kind: KindUnexamined, Detail: t.Detail}
	case t != nil && t.Type == TypeUnexamined:
		c = Change{Kind: KindUnexamined, Detail: t.Detail + "; its content is unknown"}
	case (b != nil && b.Type == TypeRepoMeta) || (t != nil && t.Type == TypeRepoMeta):
		verb := "changed"
		switch {
		case b == nil || b.Type != TypeRepoMeta:
			verb = "added"
		case t == nil || t.Type != TypeRepoMeta:
			verb = "removed"
		}
		c = Change{Kind: KindNested, Detail: "repository metadata (.git) " + verb + ": never read; what it holds (hooks, configuration, objects) is not shown, and git run here would use it",
			OldOID: sum(b), NewOID: sum(t)}
	default:
		c = Change{Kind: KindSpecial, Detail: fmt.Sprintf("%s, was %s: not a file or symlink, so it is listed, not shown", what(t), what(b)),
			OldOID: sum(b), NewOID: sum(t)}
	}
	c.Path = p
	f.Changes = []Change{c}
	return f
}

// build pairs renames and copies, turns every differing content path into
// a FileChange and computes the line diffs.
func build(ctx context.Context, cs *ChangeSet, base, target map[string]side, o Options) error {
	huge := o.hugeBytes()
	var files []*FileChange
	var deleted, added, modified []candidate
	for p, b := range base {
		t, ok := target[p]
		switch {
		case !ok:
			deleted = append(deleted, candidate{p, b.e.Sum.String(), b.entry()})
		case t.err == "":
			modified = append(modified, candidate{p, b.e.Sum.String(), b.entry()})
		}
	}
	for p, t := range target {
		if t.err != "" {
			f := &FileChange{Status: Unreadable, NewPath: p}
			if b, ok := base[p]; ok {
				f.OldPath, f.Old = p, b.entry()
			}
			f.Changes = []Change{{Kind: KindUnreadable, Path: p, Detail: t.err}}
			files = append(files, f)
			continue
		}
		if _, ok := base[p]; !ok {
			added = append(added, candidate{p, t.e.Sum.String(), t.entry()})
		}
	}
	for _, c := range [][]candidate{deleted, added, modified} {
		slices.SortFunc(c, func(a, b candidate) int { return strings.Compare(a.path, b.path) })
	}

	var renames, copies []pair
	var warning string
	var job *likeJob
	if o.list != nil {
		renames, job = o.list.pair(deleted, added, huge)
	} else {
		renames, copies, warning = pairRenames(deleted, added, modified, huge)
	}
	if warning != "" {
		cs.Warnings = append(cs.Warnings, warning)
	}
	paired := make(map[string]bool) // paths used as a rename source or a rename/copy destination
	for _, pr := range renames {
		paired[pr.from], paired[pr.to] = true, true
		files = append(files, &FileChange{Status: Renamed, OldPath: pr.from, NewPath: pr.to,
			Old: base[pr.from].entry(), New: target[pr.to].entry(), Similarity: pr.score})
	}
	for _, pr := range copies {
		paired[pr.to] = true
		files = append(files, &FileChange{Status: Copied, OldPath: pr.from, NewPath: pr.to,
			Old: base[pr.from].entry(), New: target[pr.to].entry(), Similarity: pr.score})
	}
	for _, c := range deleted {
		if !paired[c.path] {
			files = append(files, &FileChange{Status: Deleted, OldPath: c.path, Old: c.e})
		}
	}
	for _, c := range added {
		if !paired[c.path] {
			files = append(files, &FileChange{Status: Added, NewPath: c.path, New: c.e})
		}
	}
	for _, c := range modified {
		t := target[c.path].entry()
		f := &FileChange{OldPath: c.path, NewPath: c.path, Old: c.e, New: t, Status: Modified}
		switch {
		case typeOf(c.e.Mode) != typeOf(t.Mode):
			f.Status = TypeChanged
		case c.e.sum() == t.sum():
			f.Status = ModeChanged
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b *FileChange) int {
		return cmp.Or(strings.Compare(a.Path(), b.Path()), strings.Compare(a.OldPath, b.OldPath))
	})
	if job != nil {
		var err error
		if files, err = job.apply(ctx, cs, files, base, target, huge, o.Deadline); err != nil {
			return err
		}
	} else if err := parallel(ctx, len(files), func(i int) error { return fillChanges(ctx, files[i], huge, o.Deadline) }); err != nil {
		return err
	}
	cs.Files = files
	cs.base, cs.target = make(map[string]Entry), make(map[string]Entry)
	for p, b := range base {
		cs.base[p] = b.entry()
	}
	for p, t := range target {
		if t.err == "" {
			cs.target[p] = t.entry()
		}
	}
	return nil
}
