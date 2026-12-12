package gitobj

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// IndexEntry is one entry of a git index file.
type IndexEntry struct {
	// Name is the entry's path; a sparse-directory entry ends in "/".
	Name string
	Mode uint32
	// ID is the staged object id in hexadecimal.
	ID string
	// SkipWorktree and IntentToAdd are the extended flags (git add -N for
	// the second).
	SkipWorktree, IntentToAdd bool
	// Stage is 0, or 1 to 3 for an entry of a conflict.
	Stage int
}

// ErrSplitIndex is a split index, which is not read.
var ErrSplitIndex = errors.New("it is a split index (the shared part is not read)")

// Index entry layout: ctime, mtime (8 bytes each), dev, ino, mode, uid,
// gid, size (4 each), then the object id and 16 bits of flags.
const (
	idxStatBytes    = 40
	idxModeOffset   = 24
	idxFlagExtended = 0x4000
	idxFlagNameMask = 0x0fff
	idxFlagStage    = 0x3000
	idxExtSkipWT    = 0x4000
	idxExtIntent    = 0x2000
)

// ParseIndex parses an index file of version 2, 3 or 4 whose object ids
// are in format a, in file order. It returns an error for anything
// inconsistent, and ErrSplitIndex for a split index. Names in errors are
// Go-quoted.
func ParseIndex(data []byte, a Algo) ([]IndexEntry, error) {
	ents, _, err := parseIndex(data, a, false)
	return ents, err
}

// ParseSplitIndex parses the index file of a split index (git
// update-index --split-index): its own entries (those it replaces by
// position, which carry no name, are left out) and the id of the shared
// index it names (the file sharedindex.<id> beside it). Which shared
// entries it removes is not read. It is ParseIndex for an index that is
// not split, with shared "".
func ParseSplitIndex(data []byte, a Algo) (ents []IndexEntry, shared string, err error) {
	return parseIndex(data, a, true)
}

func parseIndex(data []byte, a Algo, split bool) ([]IndexEntry, string, error) {
	hs := a.Size()
	fail := func(err error) ([]IndexEntry, string, error) { return nil, "", err }
	if len(data) < 12+hs || string(data[:4]) != "DIRC" {
		return fail(errors.New("no index header"))
	}
	ver := binary.BigEndian.Uint32(data[4:8])
	if ver < 2 || ver > 4 {
		return fail(fmt.Errorf("unsupported index version %d", ver))
	}
	body, sum := data[:len(data)-hs], data[len(data)-hs:]
	if !allZero(sum) {
		var got []byte
		if a == SHA256 {
			s := sha256.Sum256(body)
			got = s[:]
		} else {
			s := sha1.Sum(body)
			got = s[:]
		}
		if !bytes.Equal(got, sum) {
			return fail(errors.New("the index checksum does not match"))
		}
	}
	n := uint64(binary.BigEndian.Uint32(data[8:12]))
	minEntry := uint64(idxStatBytes + hs + 2 + 2)
	if n > uint64(len(body)-12)/minEntry {
		return fail(fmt.Errorf("the index claims %d entries, more than its size can hold", n))
	}
	out := make([]IndexEntry, 0, n)
	shared := ""
	off := 12
	prev := ""
	emptyName := false
	for i := uint64(0); i < n; i++ {
		start := off
		p := off + idxStatBytes + hs + 2
		if p > len(body) {
			return fail(fmt.Errorf("entry %d is truncated", i))
		}
		mode := binary.BigEndian.Uint32(body[off+idxModeOffset:])
		flags := binary.BigEndian.Uint16(body[p-2:])
		skip, intent := false, false
		if flags&idxFlagExtended != 0 {
			if ver < 3 {
				return fail(fmt.Errorf("entry %d has extended flags in a version 2 index", i))
			}
			if p+2 > len(body) {
				return fail(fmt.Errorf("entry %d is truncated", i))
			}
			ext := binary.BigEndian.Uint16(body[p:])
			skip, intent = ext&idxExtSkipWT != 0, ext&idxExtIntent != 0
			p += 2
		}
		var name string
		if ver == 4 {
			strip, k, ok := IndexVarint(body[p:])
			if !ok || strip > uint64(len(prev)) {
				return fail(fmt.Errorf("entry %d has a malformed name prefix", i))
			}
			p += k
			nul := bytes.IndexByte(body[p:], 0)
			if nul < 0 {
				return fail(fmt.Errorf("entry %d has an unterminated name", i))
			}
			name = prev[:len(prev)-int(strip)] + string(body[p:p+nul])
			off = p + nul + 1
		} else {
			nul := bytes.IndexByte(body[p:], 0)
			if nul < 0 {
				return fail(fmt.Errorf("entry %d has an unterminated name", i))
			}
			name = string(body[p : p+nul])
			off = start + (p-start+nul+8)&^7
			if off > len(body) || !allZero(body[p+nul:off]) {
				return fail(fmt.Errorf("entry %d has malformed padding", i))
			}
		}
		if l := int(flags & idxFlagNameMask); l < idxFlagNameMask && l != len(name) {
			return fail(fmt.Errorf("entry %d: its name length does not match its flags", i))
		}
		switch {
		case name == "":
			// A split index's own file replaces shared entries by position
			// with empty names; anywhere else it is damage (decided after
			// the extensions say which).
			emptyName = true
		case name[0] == '/' || strings.Contains(name, "//"):
			return fail(fmt.Errorf("entry %d has an invalid name %q", i, name))
		case mode == 0o040000 && !strings.HasSuffix(name, "/"):
			return fail(fmt.Errorf("directory entry %q does not end in a slash", name))
		case mode != 0o040000 && strings.HasSuffix(name, "/"):
			return fail(fmt.Errorf("file entry %q ends in a slash", name))
		default:
			out = append(out, IndexEntry{Name: name, Mode: mode, ID: hex.EncodeToString(body[start+idxStatBytes : start+idxStatBytes+hs]),
				SkipWorktree: skip, IntentToAdd: intent, Stage: int(flags&idxFlagStage) >> 12})
		}
		prev = name
	}
	// Extensions: a four-byte signature and a 32-bit size each.
	for off < len(body) {
		if off+8 > len(body) {
			return fail(errors.New("a truncated extension follows the entries"))
		}
		sig := string(body[off : off+4])
		size := uint64(binary.BigEndian.Uint32(body[off+4:]))
		if sig == "link" {
			if !split {
				return fail(ErrSplitIndex)
			}
			if size < uint64(hs) || uint64(off+8+hs) > uint64(len(body)) {
				return fail(errors.New("the split index's link extension is truncated"))
			}
			shared = hex.EncodeToString(body[off+8 : off+8+hs])
		}
		if size > uint64(len(body)-off-8) {
			return fail(fmt.Errorf("extension %q is truncated", sig))
		}
		off += 8 + int(size)
	}
	if emptyName && shared == "" {
		return fail(errors.New("an entry has an empty name"))
	}
	if split && shared == "" {
		return fail(errors.New("not a split index"))
	}
	return out, shared, nil
}

// IndexVarint decodes git's offset varint: seven bits a byte, most
// significant first, each continuation adding one.
func IndexVarint(b []byte) (val uint64, n int, ok bool) {
	if len(b) == 0 {
		return 0, 0, false
	}
	c := b[0]
	val, n = uint64(c&127), 1
	for c&128 != 0 {
		if n >= len(b) || n >= 9 {
			return 0, 0, false
		}
		val++
		c = b[n]
		n++
		val = val<<7 | uint64(c&127)
	}
	return val, n, true
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
