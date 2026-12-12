// Package changeset loads the set of changes between two file trees: a base
// and the working tree (or a second commit).
//
// The truth is a comparison of two content manifests (manifest.go, ruling
// R22): every path with its type, mode, size and full SHA-256. The base
// manifest comes from the repository (SourceRepository): a commit read
// with our object reader (review/gitobj), every object verified against
// its id (Load). The comparison is complete as far as this repository's
// object store is honest. It is not made hostile-proof: an agent that can
// write the object store and the refs can choose what a name resolves to.
//
// The result is total. Everything that differs between the two manifests is
// represented by exactly one list of Changes. Content differences of text
// files are line hunks from diffcore; everything else (additions, deletions,
// renames, copies, mode and type changes, symlink targets, binary and huge
// files, whole-file line-ending and byte-order-mark changes, .git units,
// objects that cannot be stored, and paths that could not be read or
// changed while they were read) is a meta Change. Nothing is skipped: size
// and type decide only how a difference is represented, never whether.
//
// Bytes are compared as they are, never decoded and never converted. No git
// command runs, and no index, attribute or configuration is consulted.
package changeset

import (
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// Mode is a git tree entry mode.
type Mode uint32

// The modes git records for tree entries. A zero Mode means the path is
// absent.
const (
	ModeAbsent  Mode = 0
	ModeFile    Mode = 0o100644
	ModeExec    Mode = 0o100755
	ModeSymlink Mode = 0o120000
	ModeGitlink Mode = 0o160000
)

// String returns the mode in git's octal notation.
func (m Mode) String() string { return fmt.Sprintf("%06o", uint32(m)) }

// IsRegular reports whether m is a regular file, executable or not.
func (m Mode) IsRegular() bool { return m == ModeFile || m == ModeExec }

// Entry is one path of a tree.
type Entry struct {
	Mode Mode
	// Data is the file's bytes or a symlink's target. It is nil for content
	// too large to be shown (Content Huge): Size and Sum still say what it
	// is.
	Data []byte
	// Size and Sum are the content's size and SHA-256. Entries made by
	// callers (tests, models) may leave them zero: then Data is the content.
	Size int64
	Sum  Sum
}

// size returns the content's size.
func (e Entry) size() int64 {
	if e.Data != nil || e.Sum.IsZero() {
		return int64(len(e.Data))
	}
	return e.Size
}

// sum returns the content's SHA-256.
func (e Entry) sum() Sum {
	if !e.Sum.IsZero() {
		return e.Sum
	}
	return SumOf(e.Data)
}

// Status classifies a FileChange.
type Status uint8

// File change statuses.
const (
	Added       Status = iota + 1
	Deleted            // the path exists only in the base
	Modified           // content changed, perhaps the mode too
	Renamed            // OldPath was deleted and NewPath added with similar content
	Copied             // NewPath was added with content similar to OldPath, which remains
	TypeChanged        // e.g. a file became a symlink; the content may differ too
	ModeChanged        // only the executable bit changed
	Unreadable         // the target side could not be read
	// WorktreeOnly: the directory differs from the base outside what git
	// would commit: bytes git's conversion would change, a name differing
	// in case or normalization, files of a nested repository, a file left
	// out of a sparse checkout, an object git cannot store, a tree too
	// large to examine.
	WorktreeOnly
	// Ignored is no longer produced: an ignored, untracked path is left
	// out of the change set and named in ChangeSet.Ignored. The constant
	// stays so that clients keep their numbers.
	Ignored
)

var statusNames = [...]string{Added: "added", Deleted: "deleted", Modified: "modified",
	Renamed: "renamed", Copied: "copied", TypeChanged: "type-changed",
	ModeChanged: "mode-only", Unreadable: "unreadable", WorktreeOnly: "worktree-only", Ignored: "ignored"}

func (s Status) String() string {
	if int(s) < len(statusNames) && statusNames[s] != "" {
		return statusNames[s]
	}
	return fmt.Sprintf("Status(%d)", uint8(s))
}

// Letter returns the one-letter code git uses for s (U for Unreadable, W
// for WorktreeOnly, I for Ignored).
func (s Status) Letter() string {
	return [...]string{"?", "A", "D", "M", "R", "C", "T", "M", "U", "W", "I"}[min(int(s), 10)]
}

// Content says what kind of bytes a side of a file holds.
type Content uint8

// Content kinds.
const (
	Text    Content = iota + 1 // a regular file shown as lines
	Binary                     // a regular file with a NUL byte in its first 8000 raw bytes
	Huge                       // a regular file larger than Options.HugeBytes
	Symlink                    // the bytes are the link target
	// Submodule is no longer produced (ruling R22): a submodule is a
	// directory of files, and its .git one opaque unit.
	Submodule
)

var contentNames = [...]string{Text: "text", Binary: "binary", Huge: "huge",
	Symlink: "symlink", Submodule: "submodule"}

func (c Content) String() string {
	if int(c) < len(contentNames) && contentNames[c] != "" {
		return contentNames[c]
	}
	return fmt.Sprintf("Content(%d)", uint8(c))
}

// Kind is the kind of a Change.
type Kind uint8

// Change kinds. Only Hunk changes show file content line by line; the others
// are meta changes, each shown as one line.
const (
	// KindAdd creates Path with NewMode. For text it creates an empty file, and
	// Hunk changes fill it; for other content New holds the bytes.
	KindAdd Kind = iota + 1
	// KindDelete removes Path, which must have OldMode and hold Old: empty for
	// text, whose lines are removed by Hunk changes first.
	KindDelete
	// KindRename moves the base entry at From to Path. Later changes to Path
	// edit the moved content. (A copy has no such change: the copied file
	// is an addition, so its whole content is shown as new.)
	KindRename
	// KindMode changes the mode of Path from OldMode to NewMode, including
	// changes of type, such as a file becoming a symlink.
	KindMode
	// KindHunk applies one line hunk to Path.
	KindHunk
	// KindEOL applies Hunks that change only line terminators: every line pair
	// is equal once terminators are removed. It is one change, however many
	// lines it touches.
	KindEOL
	// KindBOM applies Hunks that only add or remove a UTF-8 byte order mark.
	KindBOM
	// KindReplace replaces the bytes Old of Path by New, for content not shown
	// as lines (Content is binary, huge, symlink or submodule).
	KindReplace
	// KindUnreadable records that Path cannot be reviewed: the file or
	// directory could not be read, the base's content for it is missing,
	// damaged or over a limit, a read did not return in time, or the path
	// changed while it was scanned (Detail starts "changed during scan").
	// It cannot be applied or marked, a change set holding one cannot be
	// verified, and it never counts as covered.
	KindUnreadable

	// KindWorktree is no longer produced (ruling R22: there is one tree,
	// the directory, and no view of git's beside it). The constant stays so
	// that clients keep their numbers.
	KindWorktree
	// KindName is no longer produced (ruling R9).
	KindName
	// KindNested: repository metadata changed: a .git unit (directory or
	// file) at Path was added, removed or changed. No byte inside it is read
	// (ruling B-d); OldOID and NewOID are sums of the names, sizes and times
	// of its Internals, so "changed" is a hint that may miss. What it holds
	// (hooks, configuration, objects) is not shown, and it is not reviewed
	// content (ruling B-a): it can never be marked and is not counted.
	KindNested
	// KindIgnored is no longer produced (see Status Ignored). A mark
	// recorded on such a change lapses quietly. Were it produced, it would
	// create Path like KindAdd.
	KindIgnored
	// KindSpecial: an object that is not a file or symlink (a FIFO, socket,
	// device or empty directory) was added, removed or changed type
	// (Detail says which). It cannot be reconstructed, only listed.
	KindSpecial
	// KindUnexamined: a directory tree, absent from the base, too large to
	// examine (Detail gives its size). Its content is unknown; it counts as
	// unreviewed until the reviewer waives it.
	KindUnexamined
)

// InTree reports whether k changes a file or symlink, so that Apply applies
// it.
func (k Kind) InTree() bool { return k < KindUnreadable || k == KindIgnored }

// OnDisk is false for every kind since ruling R22 (there is no second tree
// beside the directory). It stays for clients.
func (k Kind) OnDisk() bool { return false }

var kindNames = [...]string{KindAdd: "add", KindDelete: "delete", KindRename: "rename",
	KindMode: "mode", KindHunk: "hunk", KindEOL: "eol", KindBOM: "bom", KindReplace: "replace",
	KindUnreadable: "unreadable", KindWorktree: "worktree", KindName: "name", KindNested: "nested",
	KindIgnored: "ignored", KindSpecial: "special", KindUnexamined: "unexamined"}

func (k Kind) String() string {
	if int(k) < len(kindNames) && kindNames[k] != "" {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", uint8(k))
}

// Change is one indivisible difference between the trees: the atom of the
// review Ledger. A Change carries everything needed to apply it.
type Change struct {
	Kind Kind
	// Path is the target path the change applies to; for Delete, the
	// removed base path.
	Path string
	// From is the base path of a Rename.
	From string
	// OldMode and NewMode are set for Mode; OldMode for Delete; NewMode for
	// Add.
	OldMode, NewMode Mode
	// Old and New are the replaced bytes of Replace, the bytes created by
	// Add and removed by Delete when the content is not text, and nil
	// otherwise.
	Old, New []byte
	// Content is the kind of Old and New, or of the added or deleted file.
	Content Content
	// Hunks holds one hunk for Hunk, and all of the file's hunks for EOL
	// and BOM.
	Hunks []diffcore.Hunk
	// Similarity is the percentage of a Rename's content that is
	// unchanged.
	Similarity int
	// Detail explains a meta change in words. It never holds
	// machine-specific text such as absolute paths.
	Detail string
	// OldOID and NewOID are the full SHA-256 (hex) of the old and new
	// content of an Add, Delete, Replace, Ignored, Nested or Special
	// change, set even when the bytes are not held ("" for an absent
	// side).
	OldOID, NewOID string
	// Rule is no longer set (ruling R9). The field stays for clients.
	Rule string
}

// IsMeta reports whether c is shown as a one-line summary rather than as
// lines of content.
func (c *Change) IsMeta() bool { return c.Kind != KindHunk }

// FileChange is everything that changed at one path, or at a pair of paths
// for a rename or copy.
type FileChange struct {
	Status Status
	// OldPath is the base path ("" for an added file), NewPath the target
	// path ("" for a deleted file). They differ only for renames and copies.
	OldPath, NewPath string
	// Old and New are the base and target entries. Old is the copy source
	// for a copy. An absent side has Mode ModeAbsent.
	Old, New Entry
	// Content is the kind of the target side, or of the base side when the
	// file was deleted. Unreadable files have no Content.
	Content Content
	// Similarity is set for renames and copies.
	Similarity int
	// Precision is Coarse when the line diff ran out of time.
	Precision diffcore.Precision
	// Changes are the atoms, in display order: meta changes first, then
	// hunks in file order, then changes outside the tree.
	Changes []Change
	// Note is no longer set (ruling R9). The field stays for clients.
	Note string
	// Grouped asks for all of Changes to be reviewed as one unit: the
	// files added under one ignored entry.
	Grouped bool
	// Units, when not nil, partitions Changes into review units: each
	// element lists indexes into Changes, in order, and every change is in
	// exactly one (ledger.Build refuses anything else). The loader never sets
	// it; review/gounits does, for one unit per Go declaration. It decides
	// grouping only, never what is in the change set. Grouped wins over it.
	Units [][]int
	// Labels classify the change for views (ignored by a rule, inside a
	// nested repository, not checked out, ...). They never decide whether
	// a change is in the change set.
	Labels []string
}

// Path returns the path the file change is listed under: the target path, or
// the base path of a deleted file.
func (f *FileChange) Path() string {
	if f.NewPath != "" {
		return f.NewPath
	}
	return f.OldPath
}

// Source says where a base manifest came from, and so what a change set
// built on it can claim (ruling R22).
type Source uint8

// Base sources.
const (
	// SourceRepository (B): a commit or tree read from the repository with
	// our object reader. Complete as far as this repository's object store
	// is honest; not hostile-proof.
	SourceRepository Source = iota + 1
)

// Rev describes one side of a change set.
type Rev struct {
	// Spec is the revision as given ("HEAD", a ref, a commit id), "session
	// snapshot", or "" for the working tree.
	Spec string
	// ID is the full id Spec resolved to: a commit or tree id, or a
	// snapshot's manifest hash.
	ID string
	// Tree is the git tree id for a repository side, the manifest hash for
	// a snapshot, "" for the working tree.
	Tree string
	// ByName is set when Spec was not a full object id and was resolved
	// through refs, which whoever controls the repository can rewrite.
	ByName bool
	// Source is where the side's manifest came from (zero for the working
	// tree).
	Source Source
	// Manifest is the hex SHA-256 of the side's manifest (Manifest.Hash):
	// the identity review state is keyed by.
	Manifest string
	// ReadByHost is set when the base was read by a remote host rather than
	// locally on this machine (remote review). The claim says so honestly.
	ReadByHost bool
	// Time is the commit's committer time in Unix seconds, read with the
	// commit; 0 when the side is not a commit or the time is unknown.
	Time int64
}

// IsWorktree reports whether r is the working tree.
func (r Rev) IsWorktree() bool { return r.Tree == "" }

// String returns r for display.
func (r Rev) String() string {
	if r.IsWorktree() {
		return "working tree"
	}
	return fmt.Sprintf("%s (tree %.12s)", r.Spec, r.Tree)
}

// ChangeSet is the list of changes between a base tree and a target tree.
type ChangeSet struct {
	// Dir is the top-level directory of the working tree the change set
	// was loaded from.
	Dir string
	// GitDir is the git directory of that working tree (for a linked
	// worktree, its own directory under the main repository's .git).
	GitDir       string
	Base, Target Rev
	// Files are sorted by Path, byte-wise.
	Files []*FileChange
	// Warnings report conditions a reviewer must know about: files whose
	// filters were not run, a working tree that kept changing while it was
	// read, and every warning git itself printed while listing files.
	Warnings []string
	// Ignored names the paths left out because an ignore rule matches them
	// and git does not track them (skipignored.go), sorted by Path: an
	// ignored directory once, its content not listed. They are not
	// changes, and nothing in them was read.
	Ignored []IgnoredPath
	// IgnoredAsOf is when the walk that named Ignored ended: the names are
	// as of then. Nothing refreshes them but the next load.
	IgnoredAsOf time.Time
	// LocalRulesChanged: .git/info/exclude or the file core.excludesFile
	// names was modified after the base (its commit's time; a snapshot's
	// taking), by modification time. Those rules hide paths and no diff
	// shows them changed.
	LocalRulesChanged bool
	// Torn is set when some path changed while it was scanned: each such
	// path is a KindUnreadable change ("changed during scan"); the change
	// set must not be verified or counted as covered.
	Torn bool
	// Unclaimed lists the .git units below the top that a base from a
	// repository cannot hold and so are not compared (R22.2): their
	// content is outside this change set's claim.
	Unclaimed []string
	// RemoteReviewID is the id a remote server gave this load (remote
	// review.moved); copies carry it. Never encoded: it stays in the process.
	RemoteReviewID string `json:"-"`

	// baseM and targetM are the two manifests compared. Verify rebuilds
	// targetM from baseM and the changes.
	baseM, targetM *Manifest
	// loaded is what the walk saw of the working tree (Moved); nil when
	// the target is not the working tree.
	loaded *asLoaded
	// listed is what a load from git's list keeps (fromgit.go); nil for
	// the walk's.
	listed *listed
	// rawSums: TargetSum of files shown on git's cleaned side (fromgit.go).
	rawSums map[string]Sum

	// base and target hold the entries of every content path a change
	// touches (paths not touched are equal in both manifests).
	base, target map[string]Entry
	// again is what Refresh needs to load this change set again with a few
	// paths read anew; nil when it cannot (refresh.go).
	again *refreshState
}

// Manifests returns the two manifests the change set compares.
func (cs *ChangeSet) Manifests() (base, target *Manifest) { return cs.baseM, cs.targetM }

// Changes returns every change of every file, in file order.
func (cs *ChangeSet) Changes() []*Change {
	var out []*Change
	for _, f := range cs.Files {
		for i := range f.Changes {
			out = append(out, &f.Changes[i])
		}
	}
	return out
}

// TargetSum is the SHA-256 of the target content at path, as loaded; false
// for a path no change touches on the target side.
func (cs *ChangeSet) TargetSum(path string) (Sum, bool) {
	if s, ok := cs.rawSums[path]; ok {
		return s, true
	}
	e, ok := cs.target[path]
	if !ok {
		return Sum{}, false
	}
	if e.Sum.IsZero() {
		return SumOf(e.Data), true
	}
	return e.Sum, true
}

// Touched returns the base and target entries of every path some change
// touches; a path absent on a side has no entry in that map. All other paths
// are equal in the two trees. The maps are copies.
func (cs *ChangeSet) Touched() (base, target map[string]Entry) {
	base = make(map[string]Entry, len(cs.base))
	for p, e := range cs.base {
		base[p] = e
	}
	target = make(map[string]Entry, len(cs.target))
	for p, e := range cs.target {
		target[p] = e
	}
	return base, target
}

// quote returns s quoted for messages when it holds anything unusual: what
// internal/display's one rule calls unsafe to show (display.UnsafeAfter:
// controls, invisible and direction-changing characters, path-separator
// look-alikes, a mark on a separator), anything else Go does not print,
// invalid UTF-8, a quote or a backslash. It is then quoted in ASCII (%+q),
// which escapes all of them (a look-alike or a Hangul filler is printable
// to Go, so %q would keep it), and a message never carries them raw to
// whoever prints it.
func quote(s string) string {
	prev, odd := rune(0), false
	for _, r := range s {
		odd = odd || r == '"' || r == '\\' || r == utf8.RuneError || !strconv.IsPrint(r) || display.UnsafeAfter(prev, r)
		prev = r
	}
	if odd {
		return fmt.Sprintf("%+q", s)
	}
	return s
}
