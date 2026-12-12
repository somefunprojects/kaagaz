package changeset

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Head returns the commit HEAD names in dir, or "" when there is none. It
// is read from the repository's refs, which the agent can write: a caller
// that takes it as a base says so (source B, by name).
func Head(ctx context.Context, dir string) (string, error) {
	r, err := openRepo(gitobj.NewBudget(ctx, 0, 0), dir)
	if err != nil {
		return "", err
	}
	defer r.close()
	head, err := r.resolveName("HEAD")
	if err != nil {
		return "", nil
	}
	return head, nil
}

// ResolveID resolves a revision spec (commit SHA, branch name, tag, HEAD~1,
// etc.) in dir to its pinned commit or tree object id. It fails if the object
// does not exist or resolves to a non-commit/non-tree object (such as a blob).
func ResolveID(ctx context.Context, dir, spec string) (string, error) {
	b := gitobj.NewBudget(ctx, 2*time.Second, 0)
	r, err := openRepo(b, dir)
	if err != nil {
		return "", err
	}
	defer r.close()
	id, err := r.resolveName(spec)
	if err != nil {
		return "", err
	}
	algo, ok := gitobj.AlgoOf(id)
	if !ok {
		return "", fmt.Errorf("revision %q: invalid object id %q", spec, id)
	}
	if id == algo.EmptyTree() {
		return id, nil
	}
	peeled, _, _, err := r.store(algo).Peel(id)
	if err != nil {
		return "", fmt.Errorf("revision %q: %w", spec, err)
	}
	return peeled, nil
}

// HeadID returns the id HEAD names now, or the empty tree for a repository
// that shows no history (no ref, packed-refs or reflog); anything else is
// an error. It reads no object. A caller taking it as a base says "through refs".
func HeadID(ctx context.Context, dir string) (string, error) {
	b := gitobj.NewBudget(ctx, 2*time.Second, 0)
	r, err := openRepo(b, dir)
	if err != nil {
		return "", err
	}
	id, ref, err := r.gr.Ref("HEAD")
	common := r.gr.CommonDir
	if err == nil {
		// Ref takes a packed id for a branch file it cannot read (detached: common, a directory).
		_, rerr := gitobj.ReadRegular(b, filepath.Join(common, ref), 4096, true)
		fi, serr := gitobj.GuardValue(b, func() (fs.FileInfo, error) { return diskguard.Lstat(filepath.Join(common, ref)) })
		readable := rerr == nil
		absent := errors.Is(serr, fs.ErrNotExist)
		directory := serr == nil && fi.IsDir()
		writtenSince := serr == nil && fi.Mode().IsRegular() && errors.Is(rerr, fs.ErrNotExist) // the packed id was HEAD
		emptyTree := id == gitobj.SHA1.EmptyTree() || id == gitobj.SHA256.EmptyTree()           // no commit has that id
		if emptyTree || !(readable || absent || directory || writtenSince) {
			return "", errNoHead
		}
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(ref, "refs/heads/") || strings.Contains(ref, "/.") {
		return "", errNoHead // no unborn branch ("/.": reftable, a clone under way)
	}
	return gitobj.GuardValue(b, func() (string, error) {
		// refs first: pack-refs writes packed-refs before it removes a ref.
		if err := diskguard.WalkDir(filepath.Join(common, "refs"), func(_ string, d fs.DirEntry, err error) error {
			if err != nil || b.Err() != nil || !d.IsDir() {
				return errNoHead
			}
			return nil
		}); err != nil {
			return "", err
		}
		for _, name := range []string{"packed-refs", "logs"} {
			if _, err := diskguard.Lstat(filepath.Join(common, name)); !errors.Is(err, fs.ErrNotExist) {
				return "", errNoHead
			}
		}
		return r.configAlgo().EmptyTree(), nil
	})
}

var errNoHead = errors.New("HEAD does not resolve, and the repository shows history or cannot be read")

// CrossCheck recounts the working tree with a deliberately simple walk of
// its own that shares no code with Load's read of git's list (no
// budget-aware reader, no retries, no rechecks: lstat, read, SHA-256). It is
// a raw recount of the disk, so it does not see the tree as git reports it
// (R104: ignored paths, index flags, core.fileMode); tests use it. It
// compares that recount with the change set: every path whose recount differs from the base must
// be mentioned by a change, and every file or symlink the target manifest
// records must hash as recorded. A difference is an error. Nested .git units
// are recounted by presence and type only; the top's own .git is left out.
// It runs no program.
func (cs *ChangeSet) CrossCheck(ctx context.Context) (warnings []string, err error) {
	if cs.baseM == nil || cs.targetM == nil {
		return nil, errors.New("the change set has no manifests")
	}
	if !cs.Target.IsWorktree() || cs.Dir == "" {
		return nil, nil // two manifests from objects: Verify's rebuild is the check
	}
	b := gitobj.NewBudget(ctx, 0, 0)
	type rec struct {
		typ  EntryType
		sum  Sum
		mode Mode
	}
	got := map[string]rec{}
	var walk func(rel string) error
	walk = func(rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		full := filepath.Join(cs.Dir, filepath.FromSlash(rel))
		names, err := listDir(b, full)
		if err != nil {
			got[rel+"/"] = rec{typ: TypeUnreadable}
			return nil
		}
		if rel != "" && len(names) == 0 {
			got[rel+"/"] = rec{typ: TypeEmptyDir}
		}
		for _, n := range names {
			p := n
			if rel != "" {
				p = rel + "/" + n
			}
			if rel == "" && n == ".git" {
				continue // the top's own .git: outside a repository base's claim
			}
			fi, err := diskguard.Lstat(filepath.Join(full, n))
			switch {
			case err != nil:
				got[p] = rec{typ: TypeUnreadable}
			case isDotGit(n):
				got[p] = rec{typ: TypeRepoMeta}
			case fi.IsDir():
				if err := walk(p); err != nil {
					return err
				}
			case fi.Mode()&fs.ModeSymlink != 0:
				t, err := diskguard.Readlink(filepath.Join(full, n))
				if err != nil {
					got[p] = rec{typ: TypeUnreadable}
				} else {
					got[p] = rec{TypeSymlink, SumOf([]byte(filepath.ToSlash(t))), ModeSymlink}
				}
			case fi.Mode().IsRegular():
				data, err := gitobj.ReadRegular(b, filepath.Join(full, n), 1<<40, false)
				if err != nil {
					got[p] = rec{typ: TypeUnreadable}
				} else {
					m := ModeFile
					if fi.Mode()&0o100 != 0 {
						m = ModeExec
					}
					got[p] = rec{TypeFile, SumOf(data), m}
				}
			default:
				got[p] = rec{typ: TypeSpecial}
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return nil, err
	}
	mentioned := map[string]bool{}
	for _, f := range cs.Files {
		mentioned[f.OldPath], mentioned[f.NewPath] = true, true
		for _, c := range f.Changes {
			mentioned[c.Path], mentioned[c.From] = true, true
		}
	}
	unknown := unknownDirs(cs.targetM)
	for d := range unknownDirs(cs.baseM) {
		unknown[d] = true
	}
	var errs []error
	fail := func(format string, a ...any) {
		if len(errs) < 20 {
			errs = append(errs, fmt.Errorf(format, a...))
		}
	}
	var paths []string
	for p := range got {
		paths = append(paths, p)
	}
	for p := range cs.baseM.Entries {
		if _, ok := got[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	scanned := 0
	for _, p := range paths {
		if unknown[p] || underAny(unknown, p) != "" {
			continue
		}
		g, onDisk := got[p]
		t, recorded := cs.targetM.Entries[p]
		if recorded && t.Type == TypeScanChanged {
			scanned++
			continue
		}
		if onDisk && (g.typ == TypeFile || g.typ == TypeSymlink) && recorded && isContent(t.Type) && g.sum != t.Sum {
			warnings = append(warnings, fmt.Sprintf("%s changed since the load (the recount reads other content)", quote(p)))
			continue
		}
		b, inBase := cs.baseM.Entries[p]
		var differs bool
		switch {
		case !onDisk:
			differs = inBase
		case !inBase:
			differs = !(g.typ == TypeRepoMeta && cs.Base.Source == SourceRepository)
		case g.typ == TypeRepoMeta:
			differs = b.Type != TypeRepoMeta
		case g.typ == TypeFile || g.typ == TypeSymlink:
			differs = b.Type != g.typ || b.Sum != g.sum || b.Mode != g.mode
		default:
			differs = b.Type != g.typ
		}
		if differs && !mentioned[p] {
			fail("%s differs from the base in the recount, and no change mentions it", quote(p))
		}
	}
	if scanned > 0 {
		warnings = append(warnings, fmt.Sprintf("%d paths changed during the load's scan and were not recounted", scanned))
	}
	return warnings, errors.Join(errs...)
}
