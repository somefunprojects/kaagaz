package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// The repository's worktree registry (ruling B-c): <common>/worktrees/*/gitdir
// names "<worktree>/.git" for each linked worktree. A registered worktree
// under the root is another worktree even while its .git is missing (its
// removal deletes the .git first and the files after). Plain file reads,
// bounded; no git process.

// maxRegistry bounds the registry entries read; more is an error.
const maxRegistry = 4096

// registry maps a registered worktree's path, as its gitdir file names it
// (cleaned, absolute), to its slash path relative to the root, or "" when
// it is not strictly under the root (outside, or the root itself: ours).
type registry map[string]string

// under returns the registered worktrees strictly under the root.
func (r registry) under() map[string]bool {
	out := map[string]bool{}
	for _, rel := range r {
		if rel != "" {
			out[rel] = true
		}
	}
	return out
}

// Worktrees returns the directories of the repository's registered
// worktrees, as their gitdir files name them.
func Worktrees(id ID) ([]string, error) {
	reg, err := readRegistry(id, nil)
	var out []string
	for gitdir := range reg {
		out = append(out, filepath.Dir(gitdir))
	}
	return out, err
}

// readRegistry reads the registry of id's repository. Paths already in prev
// keep their place (prev is the snapshot's; nothing is written to it).
func readRegistry(id ID, prev registry) (registry, error) {
	reg := registry{}
	if id.Folder {
		return reg, nil // no repository
	}
	names, err := gitobj.GuardValue(nil, func() ([]string, error) {
		d, err := gitobj.OpenDir(filepath.Join(id.Common, "worktrees"))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		defer d.Close()
		names, err := d.Readdirnames(maxRegistry + 1)
		if errors.Is(err, io.EOF) {
			return names, nil
		}
		return names, err
	})
	if err != nil {
		return nil, fmt.Errorf("worktree registry: %w", err)
	}
	if len(names) > maxRegistry {
		return nil, fmt.Errorf("worktree registry: more than %d entries", maxRegistry)
	}
	for _, n := range names {
		admin := filepath.Join(id.Common, "worktrees", n)
		data, err := gitobj.ReadRegular(nil, filepath.Join(admin, "gitdir"), 4<<10, false)
		if err != nil {
			continue // not a worktree entry (or a half-made one): git ignores it too
		}
		p := strings.TrimSpace(string(data))
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(admin, p)
		}
		p = filepath.Clean(p)
		if rel, ok := prev[p]; ok {
			reg[p] = rel
			continue
		}
		reg[p] = relUnder(id, filepath.Dir(p))
	}
	return reg, nil
}

// relUnder returns dir's slash path relative to the root, found by going up
// from dir until a directory is the root (same device and inode), or "".
// Existing components are spelled as their directories list them (the
// registry may spell a case-insensitive name in another case); components
// that no longer exist are kept as spelled.
func relUnder(id ID, dir string) string {
	var parts []string
	for d := dir; ; {
		if fi, err := diskguard.Stat(d); err == nil {
			if dev, ino, _ := changeset.SysStat(fi); dev == id.Dev && ino == id.Ino {
				for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
					parts[i], parts[j] = parts[j], parts[i]
				}
				return respell(d, parts)
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		parts = append(parts, filepath.Base(d))
		d = parent
	}
}

// respell joins parts below dir, each existing one spelled as its parent
// lists it (the same directory, found by case-folded name and SameFile).
func respell(dir string, parts []string) string {
	cur := dir
	for i, part := range parts {
		want, err := diskguard.Stat(filepath.Join(cur, part))
		if err != nil {
			break // gone from here down: as spelled
		}
		if ents, err := diskguard.ReadDir(cur); err == nil {
			for _, e := range ents {
				if e.Name() == part {
					break
				}
				if strings.EqualFold(e.Name(), part) {
					if got, err := diskguard.Stat(filepath.Join(cur, e.Name())); err == nil && os.SameFile(got, want) {
						parts[i] = e.Name()
						break
					}
				}
			}
		}
		cur = filepath.Join(cur, parts[i])
	}
	return strings.Join(parts, "/")
}
