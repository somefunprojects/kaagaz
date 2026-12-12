package changeset

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
)

// The truth of a change set (ruling R22) is the comparison of two content
// manifests. A manifest lists every path of a file tree with its type, mode,
// size and the full SHA-256 of its content, and has a hash of its own. The
// working side is the base's manifest with the paths git's list names read
// from disk (fromgit.go, readpath.go; R117 B).
// The base is a manifest built from a commit with our object reader (B,
// base.go). The change set is the difference of the two manifests plus the
// bytes needed to show hunks. Git's list decides which paths are read
// (R104: as git reports it); their bytes decide what differs.

// EntryType is the type of a manifest entry.
type EntryType uint8

// Entry types. Paths of directory-like entries (an empty directory, a tree
// not examined, a directory that could not be read) end in "/".
const (
	// TypeFile is a regular file; Mode says whether it is executable.
	TypeFile EntryType = iota + 1
	// TypeSymlink is a symbolic link; the content is its target.
	TypeSymlink
	// TypeRepoMeta is a nested repository's .git (a directory, a file or
	// anything else at a name ".git" in any case), one opaque unit hashed
	// whole and never parsed (R22.3).
	TypeRepoMeta
	// TypeSpecial is a FIFO, socket or device: never opened; Detail says
	// which.
	TypeSpecial
	// TypeEmptyDir is a directory without entries.
	TypeEmptyDir
	// TypeUnexamined is a directory tree absent from the base that is too
	// large to examine; Detail gives its size.
	TypeUnexamined
	// TypeUnreadable is a path whose content could not be read; Detail
	// says why. Nothing about its content is known.
	TypeUnreadable
	// TypeScanChanged is a path that changed while it was scanned: its
	// size, change time or content differed between the walk and the
	// check after it (R22.5). Nothing about its content is known.
	TypeScanChanged
)

var typeNames = [...]string{TypeFile: "file", TypeSymlink: "symlink", TypeRepoMeta: "repo-meta",
	TypeSpecial: "special", TypeEmptyDir: "empty-dir", TypeUnexamined: "unexamined",
	TypeUnreadable: "unreadable", TypeScanChanged: "scan-changed"}

func (t EntryType) String() string {
	if int(t) < len(typeNames) && typeNames[t] != "" {
		return typeNames[t]
	}
	return fmt.Sprintf("EntryType(%d)", uint8(t))
}

// known reports whether an entry of type t has known content: only those
// can be equal to anything. The others are atoms that cannot be reviewed,
// whatever the other side holds.
func (t EntryType) known() bool {
	return t != TypeUnreadable && t != TypeScanChanged && t != TypeUnexamined
}

// Sum is a full SHA-256.
type Sum [32]byte

func (s Sum) String() string { return hex.EncodeToString(s[:]) }

// IsZero reports whether s is all zeroes (no content recorded).
func (s Sum) IsZero() bool { return s == Sum{} }

// SumOf returns the SHA-256 of data.
func SumOf(data []byte) Sum { return sha256.Sum256(data) }

// MEntry is one path of a manifest.
type MEntry struct {
	Type EntryType
	// Mode is ModeFile or ModeExec for a file, ModeSymlink for a symlink,
	// zero otherwise.
	Mode Mode
	// Size is the number of content bytes.
	Size int64
	// Sum is the SHA-256 of the content: a file's bytes, a symlink's target,
	// the canonical listing of a .git unit (repoMetaSum), a description of
	// anything else.
	Sum Sum
	// Detail describes special, unexamined, unreadable and scan-changed
	// entries in words; never machine-specific text.
	Detail string
}

// Same reports whether e and f are the same known content. Entries of a type
// whose content is unknown are never the same as anything.
func (e MEntry) Same(f MEntry) bool {
	return e.Type.known() && e == f
}

// Manifest is a file tree by content.
type Manifest struct {
	Entries map[string]MEntry
}

// NewManifest returns an empty manifest.
func NewManifest() *Manifest { return &Manifest{Entries: map[string]MEntry{}} }

// Paths returns the paths of m in byte order.
func (m *Manifest) Paths() []string {
	out := make([]string, 0, len(m.Entries))
	for p := range m.Entries {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// Hash returns the manifest's own hash: SHA-256 over every entry in path
// order, each field length-prefixed, so that two manifests have one hash
// exactly when they hold the same entries.
func (m *Manifest) Hash() Sum {
	h := sha256.New()
	num := func(v uint64) {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], v)
		h.Write(b[:])
	}
	str := func(s string) {
		num(uint64(len(s)))
		h.Write([]byte(s))
	}
	str("kaagaz manifest v2")
	num(uint64(len(m.Entries)))
	for _, p := range m.Paths() {
		e := m.Entries[p]
		str(p)
		num(uint64(e.Type))
		num(uint64(e.Mode))
		num(uint64(e.Size))
		h.Write(e.Sum[:])
		str(e.Detail)
	}
	var s Sum
	copy(s[:], h.Sum(nil))
	return s
}

// underAny returns the entry of set that is a directory ("d/") holding p,
// or "".
func underAny(set map[string]bool, p string) string {
	if len(set) == 0 {
		return ""
	}
	for i := 0; i < len(p)-1; i++ {
		if p[i] == '/' && set[p[:i+1]] {
			return p[:i+1]
		}
	}
	return ""
}
