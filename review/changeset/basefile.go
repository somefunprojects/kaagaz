package changeset

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// ErrNotInBase is BaseFile's and Snap.File's answer for a path the base
// holds no regular file at: a new or untracked file, a symlink, a
// submodule, a folder.
var ErrNotInBase = errors.New("no file there in the base")

// BaseFile reads the one file name (slash-separated, below dir) of base as
// Load reads a base from the repository (source B): base resolved as Load
// resolves it (a name through the refs now, so a moved HEAD is seen), the
// tree walked to name with the object reader, the blob checked against its
// id. key is the blob's id: the same key, the same bytes. A blob over max
// bytes is refused unread. No git process runs.
func BaseFile(ctx context.Context, dir, base, name string, max int64) (data []byte, key string, err error) {
	bud := Options{}.budget(ctx)
	r, err := openRepo(bud, dir)
	if err != nil {
		return nil, "", err
	}
	defer r.close()
	if r.top == "" {
		return nil, "", errors.New("a bare repository has no working tree")
	}
	b, err := r.rev(base)
	if err != nil {
		return nil, "", err
	}
	// dir below the top as Load's Confine finds it: both by real path
	abs, err := diskguard.Abs(dir)
	if err != nil {
		return nil, "", err
	}
	if real, err := diskguard.EvalSymlinks(abs); err == nil {
		abs = real
	}
	top := r.top
	if real, err := diskguard.EvalSymlinks(top); err == nil {
		top = real
	}
	sub, err := filepath.Rel(top, abs)
	if err != nil || sub == ".." || strings.HasPrefix(sub, ".."+string(filepath.Separator)) || filepath.IsAbs(sub) {
		return nil, "", fmt.Errorf("%s: not under the repository's top", dir)
	}
	full := name
	if sub != "." {
		full = filepath.ToSlash(sub) + "/" + name
	}
	store := r.store(b.algo)
	id := b.rev.Tree
	segs := strings.Split(full, "/")
	for i, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || id == b.algo.EmptyTree() {
			return nil, "", ErrNotInBase
		}
		typ, tdata, err := readObject(store, id)
		if err != nil {
			return nil, "", fmt.Errorf("tree %s: %w", id, err)
		}
		if typ != "tree" {
			return nil, "", ErrNotInBase
		}
		ents, err := gitobj.ParseTree(store.Algo(), tdata, false)
		if err != nil {
			return nil, "", fmt.Errorf("tree %s: %w", id, err)
		}
		var found *gitobj.TreeEntry
		for k := range ents {
			if ents[k].Name == seg {
				found = &ents[k]
				break
			}
		}
		last := i == len(segs)-1
		switch {
		case found == nil:
			return nil, "", ErrNotInBase
		case !last && found.Mode != gitobj.ModeTree:
			return nil, "", ErrNotInBase
		case last && found.Mode != gitobj.ModeFile && found.Mode != gitobj.ModeExec:
			return nil, "", ErrNotInBase
		}
		id = found.ID
	}
	typ, data, err := readObject(store, id)
	switch {
	case err != nil:
		return nil, "", err
	case typ != "blob":
		return nil, "", ErrNotInBase
	case int64(len(data)) > max:
		return nil, "", fmt.Errorf("the base's %s is over %d bytes", name, max)
	}
	return data, id, nil
}
