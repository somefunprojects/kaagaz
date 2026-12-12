// Package gitlist is the review's file list as git gives it (ruling R99,
// "boring first"; R103, R104): every path the working tree differs in from
// a base commit, with git's status, modes, blob ids, renames and line
// counts, and each path's group and generated-by-name flag from its name
// alone. It also reads base blobs on demand through one long-lived
// `git cat-file` per repository (Blob).
//
// It reads no file of the tree itself: every byte of the list comes from
// git (the one file it reads is the index, copied whole for git), run as
// a program with arguments (no shell), under a time limit, with the file
// monitor hook off, external diff and textconv off, no optional locks,
// -z output, and never patch text. Each List (and Tracked) gives git its
// own copy of the index (index.go). The promise: "a list never creates,
// writes or replaces the index, index.lock or sharedindex files, and
// takes no lock an agent's git could collide with; in a sparse-index
// repository git may add or freshen tree objects under .git/objects, as
// its own status does." (TestSparseIndexNoLockNoIndexWrite: git itself
// bumps a sharedindex file's mtime whenever it reads a split index.)
// What it returns is what git reports (claim.AsGitReports): git trusts the
// index's file stats, skips ignored files, and reads configuration that an
// agent can write; a configured filter driver is reported (Filters).
//
// Nothing outside this package runs git for the review; review/changeset
// stays free of programs (its noexec_test).
package gitlist

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/pathkind"
)

// Defaults for Options' zero values.
const (
	DefaultTimeout   = 60 * time.Second
	DefaultMaxRows   = 200_000
	DefaultMaxOutput = 64 << 20
	DefaultIdleBlobs = 2 * time.Minute
)

// Options tune a Lister. The zero value is the defaults.
type Options struct {
	// Git is the git program; "" finds "git" on PATH.
	Git string
	// Timeout bounds each git call (and each Blob read); 0 is
	// DefaultTimeout.
	Timeout time.Duration
	// MaxRows caps the rows of a List; the rest are counted (Result.More).
	MaxRows int
	// MaxOutput caps the bytes read from one git call's output.
	MaxOutput int64
	// IdleBlobs ends the cat-file process after this long without a Blob
	// call; 0 is DefaultIdleBlobs.
	IdleBlobs time.Duration
	// FindCopies adds copy detection (-C) to rename detection (-M). Off by
	// default: on a large change it costs time and can make git skip
	// rename detection altogether (see DECISIONS.md).
	FindCopies bool

	// started, if set, is told every git process's pid (tests).
	started func(what string, pid int)
	// at: the top and prefix, known (NewAt).
	at *[2]string
}

// Lister lists one working tree's changes. It holds the repository's top,
// the root it was opened at, and the cat-file process (started at the
// first Blob, ended by Close or after IdleBlobs). It is safe for
// concurrent use.
type Lister struct {
	r      runner
	top    string // the repository's top, as git prints it
	prefix string // the root below top, "a/b/", or ""
	index  string // the working tree's index file (List copies it; index.go)
	opt    Options

	// closed is done once Close is called: a List in flight stops its
	// git calls and returns Closed.
	closed     context.Context
	closeLists context.CancelFunc

	blobs blobReader

	// precompose is core.precomposeunicode as git reads it (macOS only):
	// set by List's config read, or asked once (precomposes).
	precompose struct {
		once sync.Once
		on   bool
	}
}

// New opens the working tree that holds root (root may be the top or a
// folder below it). It finds git, checks its version once per process,
// and asks git for the top and root's place below it.
func New(ctx context.Context, root string, opt Options) (*Lister, error) {
	if opt.Timeout <= 0 {
		opt.Timeout = DefaultTimeout
	}
	if opt.MaxRows <= 0 {
		opt.MaxRows = DefaultMaxRows
	}
	if opt.MaxOutput <= 0 {
		opt.MaxOutput = DefaultMaxOutput
	}
	if opt.IdleBlobs <= 0 {
		opt.IdleBlobs = DefaultIdleBlobs
	}
	git := opt.Git
	if git == "" {
		p, err := exec.LookPath("git")
		if err != nil {
			return nil, &Error{Kind: NoGit, Detail: "not on PATH", err: err}
		}
		git = p
	}
	r := runner{git: git, dir: root, env: gitEnv(), timeout: opt.Timeout, maxOut: opt.MaxOutput, started: opt.started}
	if _, err := checkVersion(ctx, &r); err != nil {
		return nil, err
	}
	if opt.at != nil {
		r.dir = opt.at[0]
		l := &Lister{r: r, top: opt.at[0], prefix: opt.at[1], opt: opt}
		l.closed, l.closeLists = context.WithCancel(context.Background())
		l.blobs.l = l
		return l, nil
	}
	top, err := revParseLine(ctx, &r, "--show-toplevel")
	if err != nil {
		return nil, err
	}
	// The index's path is asked beside the prefix: one more git call,
	// not one more wait.
	var index string
	var indexErr error
	asked := make(chan struct{})
	safego.Go("gitlist index path", func(_ string, rec any, _ []byte) {
		indexErr = &Error{Kind: Failed, Call: "git rev-parse", Exit: -1, Stderr: "internal error: " + display.SafeLine(anyString(rec))}
		close(asked)
	}, func() {
		index, indexErr = indexPath(ctx, &r)
		close(asked)
	})
	prefix, err := revParseLine(ctx, &r, "--show-prefix")
	<-asked
	if err != nil {
		return nil, err
	}
	if indexErr != nil {
		return nil, indexErr
	}
	r.dir = top
	l := &Lister{r: r, top: top, prefix: prefix, index: index, opt: opt}
	l.closed, l.closeLists = context.WithCancel(context.Background())
	l.blobs.l = l
	return l, nil
}

// NewAt is New for a root whose top and prefix a Lister of it gave
// (Top, Prefix): no git rev-parse. For a call or two after a load (a
// save's check); a repository moved since makes git fail, not lie.
func NewAt(ctx context.Context, root, top, prefix string, opt Options) (*Lister, error) {
	opt.at = &[2]string{top, prefix}
	return New(ctx, root, opt)
}

// Top is the repository's top folder as git names it.
func (l *Lister) Top() string { return l.top }

// Prefix is the root's place below Top, "a/b/" (with the slash), or ""
// when the root is the top.
func (l *Lister) Prefix() string { return l.prefix }

func revParseLine(ctx context.Context, r *runner, flag string, more ...string) (string, error) {
	var out string
	_, err := r.run(ctx, call{name: "git rev-parse", args: append([]string{"rev-parse", flag}, more...)}, func(t *tokens) error {
		b, err := readAllCapped(t, 1<<20)
		out = string(b)
		return err
	})
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Kind == Failed && e.Exit == 128 {
			return "", &Error{Kind: NotRepo, Call: "git rev-parse", Detail: e.Stderr, err: err}
		}
		return "", err
	}
	// One line: the name and a newline. Names may hold newlines; only
	// the last one is git's.
	out, ok := strings.CutSuffix(out, "\n")
	if !ok || flag == "--show-toplevel" && out == "" {
		return "", &Error{Kind: BadOutput, Call: "git rev-parse", Detail: "no " + strings.TrimPrefix(flag, "--show-")}
	}
	return out, nil
}

// ---------------------------------------------------------------- rows

// Status is how a path differs from the base.
type Status uint8

const (
	Added Status = iota + 1
	Modified
	Deleted
	Renamed
	Copied
	TypeChanged
	Unmerged
	Untracked
	// Unknown is git's "X": a change git could not name.
	Unknown
)

var statusNames = [...]string{Added: "added", Modified: "modified", Deleted: "deleted", Renamed: "renamed",
	Copied: "copied", TypeChanged: "type changed", Unmerged: "unmerged", Untracked: "untracked", Unknown: "unknown"}

func (s Status) String() string {
	if int(s) < len(statusNames) && statusNames[s] != "" {
		return statusNames[s]
	}
	return "status " + strconv.Itoa(int(s))
}

// Row is one changed path.
type Row struct {
	// Path is the path below the repository's top, slash-separated, as
	// its bytes (any bytes, not always UTF-8). An untracked folder listed
	// as one row ends in "/".
	Path string
	// OldPath is the path before a rename or copy, else "".
	OldPath string
	// Rel and OldRel are Path and OldPath below the Lister's root: equal
	// to them when the root is the top; "" for a path outside the root
	// (a row is listed when either path is inside); "./" for an untracked
	// row that is the root itself.
	Rel, OldRel string

	Status Status
	// Score is git's similarity percent for a rename or copy.
	Score int
	// OldMode and NewMode are git's modes (0o100644, 0o100755, 0o120000
	// symlink, 0o160000 submodule, 0 for none).
	OldMode, NewMode uint32
	// BaseID is the base's blob (a submodule's commit), "" when the base
	// has none. WorkID is the working side's blob when git knows it
	// without reading the file (it is in the index, unchanged since);
	// else "".
	BaseID, WorkID string
	// Added and Deleted are git's line counts, valid when Counted; Binary
	// when git counts the file as binary (no line counts).
	Added, Deleted  int
	Counted, Binary bool
	// Files is how many files an untracked row holds (1 for a file, 0
	// for a nested repository); FilesAtLeast when the count stopped at
	// the output cap.
	Files        int
	FilesAtLeast bool
	// Nested: an untracked folder that is a repository of its own (git
	// found a .git there that it accepts as one: a folder holding HEAD,
	// or a "gitdir:" file naming one). git does not walk it, so nothing
	// inside is listed or counted; the row ends in "/" like a folder row.
	Nested bool
	// NestedRepos, for an untracked folder row, is how many nested
	// repositories it holds; they are not in Files.
	NestedRepos int
	// BaseFiles, for an untracked folder row, is how many of its files
	// the base has though the index does not (see NoLongerTracked).
	BaseFiles int
	// Unmerged rows: the index stages git holds (bit 1<<stage).
	Stages uint8
	// Ignored: an Untracked row for a file the base has and the index
	// does not, which is on disk and matched by an ignore rule (see
	// NoLongerTracked).
	Ignored bool
	// Converts: git may convert this file's text between disk and the
	// object store (attributes text, eol, crlf or working-tree-encoding,
	// or core.autocrlf true or input), so its blob's bytes may differ
	// from the bytes on disk in line endings or encoding. Unknown (false)
	// for rows past an attribute check that was cut (Result.AttrsCut).
	Converts bool
	// LineEnds: Converts, and only by line ends (no filter driver, ident
	// or working-tree-encoding): git's clean is CRLF to LF.
	LineEnds bool

	// Group and Generated are decided from Path alone (pathkind).
	Group     pathkind.Group
	Generated bool
}

// Submodule reports whether either side is a submodule (gitlink).
func (r *Row) Submodule() bool { return r.OldMode == 0o160000 || r.NewMode == 0o160000 }

// IsDir reports whether the row is an untracked folder (a nested
// repository is one too: see Nested).
func (r *Row) IsDir() bool { return strings.HasSuffix(r.Path, "/") }

// NoLongerTracked reports a file the base has, which is on disk but not in
// the index (git rm --cached, or deleted on the branch and made again):
// untracked now, so a commit would delete it from the repository. Its
// BaseID is the base's blob and its line counts are against it. For an
// untracked folder row, BaseFiles of its files are such files (they are
// not listed one by one: a folder row is never walked).
func (r *Row) NoLongerTracked() bool {
	return r.Status == Untracked && (r.BaseID != "" || r.BaseFiles > 0)
}

// Result is one List.
type Result struct {
	// Base is the base as asked; BaseID the commit (or, with no commit
	// yet, the empty tree) it named.
	Base, BaseID string
	// Unborn: the repository has no commit yet (Base was HEAD); every
	// tracked file is compared with nothing.
	Unborn bool
	Rows   []Row
	// More rows were not kept (MaxRows or the output cap);
	// MoreAtLeast when reading stopped before git's output ended.
	More        int
	MoreAtLeast bool
	// Uncounted rows have no line counts though git would give them: the
	// output cap cut the counts, the tree changed between git's two
	// passes, or they are CountsPending.
	Uncounted int
	// CountsPending rows (files no longer tracked, deleted files) were
	// too many to count before the list went out; CountPending counts
	// them.
	CountsPending int
	pendingBase   string
	Filters       Filters
	// FiltersOptional: git refused the diff while a filter was required
	// (its command failed), the list was made with every filter optional,
	// and a listed file uses a filter; Notes hold git's words for it.
	FiltersOptional bool
	// BlobsMissing: this clone lacks base blobs the counts needed (a
	// partial clone): the rows are all there, some without line counts.
	BlobsMissing bool
	// AttrsCut: git's attributes were read for only some rows (output cap
	// or failure); Converts and Filters.Used are then not all known.
	AttrsCut bool
	// Notes are git's warnings on stderr (rename detection skipped, say),
	// raw: escape before display.
	Notes []string
	// Took is the wall time of the List; Calls the wall time of each git
	// call in it, by name (calls in parallel overlap), after the copy of
	// the index ("index copy").
	Took  time.Duration
	Calls []CallTime
	// Untracked is git's full untracked listing (every file, not ignored,
	// below the root; a nested repository as its folder with a slash), as
	// paths below the top: the files of the untracked folder rows (the
	// review shows them one by one, R107).
	Untracked []string
	// CaseOnly are untracked names git (core.ignorecase) took for a
	// tracked file of another case (a.go renamed A.GO), below the top;
	// also any name only ignored by a rule of another case. The caller
	// keeps those that are the same file as a tracked one.
	CaseOnly []string
	// Hollow are the untracked folders below the top that hold no
	// untracked file (empty, only ignored files, or only a folder named
	// .git, which git never enters), with a slash. They are no row.
	Hollow []string
	// Unreadable are the folders (below the top, with a slash) git could
	// not open while it listed untracked files, with its reason.
	Unreadable map[string]string
	// Unconfirmed are git's could-not-open warnings that name no folder
	// below the top the disk has unreadable: short labels. The caller
	// fails closed on them (what git could not open is not known).
	Unconfirmed []string
	// Settings are the watched settings' values in git's order, one
	// "key=value" each, NUL-separated: core.hooksPath, core.excludesFile
	// and filter.* (they change what git does and no diff shows them).
	Settings string
	// HooksPath is core.hooksPath as configured ("" unset).
	HooksPath string
}

// FilterSentence is the review's sentence about filter drivers, "" when
// no listed tracked file uses one.
func (res *Result) FilterSentence() string {
	if !res.Filters.Configured() || res.Filters.Used == 0 {
		return ""
	}
	return res.Filters.Sentence()
}

// CallTime is one git call's wall time.
type CallTime struct {
	Name string
	Took time.Duration
}

// Claim is what the result can claim, as sentences, untrusted words
// escaped for one line each (display.SafeLine).
func (res *Result) Claim() []string {
	out := []string{claim.AsGitReports}
	if res.Unborn {
		out = append(out, claim.NoCommits)
	}
	if res.More > 0 {
		out = append(out, claim.AndMore(res.More, res.MoreAtLeast))
	}
	if res.Uncounted > 0 {
		out = append(out, claim.Uncounted(res.Uncounted))
	}
	switch {
	case res.FiltersOptional:
		out = append(out, claim.GitFiltersFailed(res.Filters.Drivers, res.Filters.Used, display.SafeLine))
	case res.Filters.Configured():
		out = append(out, res.Filters.Sentence())
	}
	if res.AttrsCut {
		out = append(out, claim.AttrsCut)
	}
	if res.BlobsMissing {
		out = append(out, claim.BlobsMissing)
	}
	for _, n := range res.Notes {
		out = append(out, "git: "+display.SafeLine(n))
	}
	return out
}

// Filters says whether git's configuration names filter drivers.
type Filters struct {
	// Drivers are the names whose clean or process command is set and
	// not empty (the last value git reads wins; an empty one turns the
	// driver off). A smudge-only driver plays no part in a diff.
	Drivers []string
	// Used is how many listed tracked files (not untracked ones: git ran
	// no filter on those) an attribute assigns to one of them, by the
	// working path or, for a rename or copy, the base path; -1 when not
	// known (the check was cut or failed).
	Used int
	// CheckErr is the check's error when it failed.
	CheckErr error
}

// Configured reports whether any filter driver is configured.
func (f Filters) Configured() bool { return len(f.Drivers) > 0 }

// Sentence is the one sentence for a configured driver (claim.GitFilters).
func (f Filters) Sentence() string { return claim.GitFilters(f.Drivers, f.Used, display.SafeLine) }
