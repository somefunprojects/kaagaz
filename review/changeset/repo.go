package changeset

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// No git here. The working tree under review may have been written by the
// agent under review, its git directory included, so nothing in this
// package runs git:
//
//   - a base from the repository (source B) is read by review/gitobj, object
//     by object, each hashed and compared with the id it was asked by, in
//     the id format the reviewer's own base id has (40 hexadecimal digits:
//     SHA-1; 64: SHA-256), and turned into a manifest (base.go). Such a base
//     is only as honest as the repository's object store (R22.2);
//   - the working side is the paths git's list names, read from disk
//     (fromgit.go, readpath.go; R117 B);
//   - refs are read only to resolve a name the caller passed instead of an
//     id ("HEAD", a branch); Rev.ByName says so. They are never a default.
//
// TestNoExec fails if anything under review/ can reach os/exec.

// repo is a working tree and its git directory, or a bare git directory.
type repo struct {
	top    string // working tree top level; "" for a bare repository
	gitDir string
	gr     *gitobj.Repo
	b      *gitobj.Budget

	mu     sync.Mutex
	stores map[gitobj.Algo]*gitobj.Store
	extra  []*gitobj.Store // submodules' stores
	// memo: Options.Memo, the caller's facts by object id across loads
	memo *gitobj.Memo
}

// findRepo finds the repository of dir by looking at the file system only:
// the nearest directory, from dir up, holding a .git directory or a regular
// .git file naming one. The working tree is that directory. A directory
// that is itself a git directory is a bare repository.
func findRepo(b *gitobj.Budget, dir string) (top, gitDir string, err error) {
	abs, err := diskguard.Abs(dir)
	if err != nil {
		return "", "", err
	}
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := diskguard.Lstat(filepath.Join(d, ".git")); err == nil {
			gd, ok := gitobj.GitDirAt(b, d)
			if !ok {
				return "", "", fmt.Errorf("%s: neither a git directory nor a link to one", filepath.Join(d, ".git"))
			}
			return d, gd, nil
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if fi, err := diskguard.Lstat(filepath.Join(abs, "objects")); err == nil && fi.IsDir() {
		if _, err := diskguard.Lstat(filepath.Join(abs, "HEAD")); err == nil {
			return "", abs, nil
		}
	}
	return "", "", fmt.Errorf("%s: not in a git repository", dir)
}

func openRepo(b *gitobj.Budget, dir string) (*repo, error) {
	top, gitDir, err := findRepo(b, dir)
	if err != nil {
		return nil, err
	}
	return &repo{top: top, gitDir: gitDir, b: b, gr: gitobj.OpenRepo(b, gitDir), stores: map[gitobj.Algo]*gitobj.Store{}}, nil
}

// Top returns the top of the working tree holding dir, found as Load finds
// it, for callers that key their own state by it.
func Top(dir string) (string, error) {
	top, _, err := findRepo(gitobj.NewBudget(context.Background(), time.Minute, 0), dir)
	if err == nil && top == "" {
		err = fmt.Errorf("%s: a bare repository has no working tree", dir)
	}
	return top, err
}

// store returns the repository's object store read in format a.
func (r *repo) store(a gitobj.Algo) *gitobj.Store {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.stores[a]
	if !ok {
		s = r.gr.Store(a, gitobj.Limits{})
		r.stores[a] = s
	}
	return s
}

func (r *repo) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.stores {
		s.Close()
	}
	for _, s := range r.extra {
		s.Close()
	}
	r.stores, r.extra = map[gitobj.Algo]*gitobj.Store{}, nil
}

// readObject reads a verified object with a time limit.
func readObject(s *gitobj.Store, id string) (typ string, data []byte, err error) {
	type res struct {
		typ  string
		data []byte
	}
	out, err := gitobj.GuardValue(s.Budget(), func() (res, error) {
		t, d, err := s.Read(id)
		return res{t, d}, err
	})
	if err != nil {
		return "", nil, err
	}
	return out.typ, out.data, nil
}

// configAlgo is the id format the repository's configuration claims. It is
// used only where no object id tells: a repository without a commit.
func (r *repo) configAlgo() gitobj.Algo {
	if v, _ := readConfig(r.b, filepath.Join(r.gr.CommonDir, "config"))["extensions.objectformat"]; strings.EqualFold(v, "sha256") {
		return gitobj.SHA256
	}
	return gitobj.SHA1
}

// readConfig reads the last value of every key of a git configuration
// file: "section.key" or "section.subsection.key", section and key in lower
// case. Includes are not followed. It is used for labels only.
func readConfig(b *gitobj.Budget, path string) map[string]string {
	out := map[string]string{}
	data, err := gitobj.ReadRegular(b, path, 1<<20, true)
	if err != nil {
		return out
	}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[':
			end := strings.IndexByte(line, ']')
			if end < 0 {
				continue
			}
			name, sub, has := strings.Cut(line[1:end], " ")
			section = strings.ToLower(strings.TrimSpace(name))
			if has {
				section += "." + strings.Trim(strings.TrimSpace(sub), "\"")
			}
		default:
			k, v, _ := strings.Cut(line, "=")
			v = strings.TrimSpace(v)
			if i := strings.IndexAny(v, "#;"); i >= 0 && !strings.HasPrefix(v, "\"") {
				v = strings.TrimSpace(v[:i])
			}
			if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
				v = v[1 : len(v)-1]
			}
			out[section+"."+strings.ToLower(strings.TrimSpace(k))] = v
		}
	}
	return out
}

// resolved is a revision resolved to a tree.
type resolved struct {
	rev    Rev
	algo   gitobj.Algo
	commit *gitobj.Commit // nil for a tree or the empty tree
}

// rev resolves a revision. A full object id is used as it is, and its
// length fixes the id format; nothing in the repository is asked. Anything
// else is a name, resolved through the repository's refs, which whoever
// controls the repository can rewrite: Rev.ByName says so. "HEAD" in a
// repository without commits is the empty tree.
func (r *repo) rev(spec string) (resolved, error) {
	out := resolved{rev: Rev{Spec: spec}}
	if spec == "" || strings.HasPrefix(spec, "-") {
		return out, fmt.Errorf("invalid revision %q", spec)
	}
	id := spec
	if _, ok := gitobj.AlgoOf(spec); !ok {
		out.rev.ByName = true
		var err error
		if id, err = r.resolveName(spec); err != nil {
			if spec == "HEAD" && errors.Is(err, errUnborn) {
				out.algo = r.configAlgo()
				out.rev.ID, out.rev.Tree = out.algo.EmptyTree(), out.algo.EmptyTree()
				return out, nil
			}
			return out, err
		}
	}
	out.algo, _ = gitobj.AlgoOf(id)
	if id == out.algo.EmptyTree() {
		out.rev.ID, out.rev.Tree = id, id
		return out, nil
	}
	s := r.store(out.algo)
	p, err := peel(r.b, s, id)
	if err != nil {
		return out, fmt.Errorf("revision %q: %w", spec, err)
	}
	out.rev.ID = p.id
	if p.typ == "commit" {
		out.rev.Tree, out.commit, out.rev.Time = p.c.Tree, p.c, p.c.Time
	} else {
		out.rev.Tree = p.id
	}
	return out, nil
}

// peeled is what Store.Peel returns, as one value for GuardValue.
type peeled struct {
	id, typ string
	c       *gitobj.Commit
}

// peel peels id in s under the budget's time limit.
func peel(b *gitobj.Budget, s *gitobj.Store, id string) (peeled, error) {
	return gitobj.GuardValue(b, func() (peeled, error) {
		pid, typ, c, err := s.Peel(id)
		return peeled{pid, typ, c}, err
	})
}

var errUnborn = errors.New("HEAD names a branch without commits")

// resolveName resolves a revision name through refs: "HEAD", a full ref
// name, a tag, a branch or a remote branch, optionally followed by "~N" or
// "^" steps to first parents and by "^{commit}" or "^{tree}".
func (r *repo) resolveName(spec string) (string, error) {
	name := spec
	for _, peel := range []string{"^{commit}", "^{tree}", "^{}"} {
		name = strings.TrimSuffix(name, peel)
	}
	steps := 0
	for {
		if n, ok := strings.CutSuffix(name, "^"); ok {
			name, steps = n, steps+1
			continue
		}
		if i := strings.LastIndexByte(name, '~'); i > 0 {
			k := 1
			if s := name[i+1:]; s != "" {
				var err error
				if k, err = strconv.Atoi(s); err != nil || k < 0 || k > 1<<20 {
					break
				}
			}
			name, steps = name[:i], steps+k
			continue
		}
		break
	}
	id := ""
	if _, ok := gitobj.AlgoOf(name); ok {
		id = name
	} else {
		var candidates []string
		if name == "HEAD" || strings.HasPrefix(name, "refs/") {
			candidates = []string{name}
		} else {
			candidates = []string{"refs/" + name, "refs/tags/" + name, "refs/heads/" + name, "refs/remotes/" + name, "refs/remotes/" + name + "/HEAD"}
		}
		for _, c := range candidates {
			got, symref, err := r.gr.Ref(c)
			if err == nil {
				id = got
				break
			}
			if c == "HEAD" && symref != "" && errors.Is(err, fs.ErrNotExist) {
				return "", errUnborn
			}
		}
		if id == "" {
			return "", fmt.Errorf("revision %q does not name a commit or tree (names are resolved through refs here; abbreviated ids are not: pass a full object id)", spec)
		}
	}
	algo, _ := gitobj.AlgoOf(id)
	for ; steps > 0; steps-- {
		_, typ, c, err := r.store(algo).Peel(id)
		if err != nil {
			return "", fmt.Errorf("revision %q: %w", spec, err)
		}
		if typ != "commit" || len(c.Parents) == 0 {
			return "", fmt.Errorf("revision %q: no parent commit", spec)
		}
		id = c.Parents[0]
	}
	return id, nil
}

// treeEntry is a path of a tree, before its content is read.
type treeEntry struct {
	mode Mode
	oid  string // blob id, or commit id for a gitlink
}

// Limits of a base tree. A directory beyond them is not expanded and is
// reported as a problem, which becomes a visible change that cannot be
// reviewed.
const (
	maxTreeDepth   = 512
	maxTreeEntries = 4 << 20
)

// treeProblem is a directory of a tree that could not be listed.
type treeProblem struct {
	dir string // "a/b/"
	err error
}

// listTree lists the files of the tree root recursively, every tree object
// verified and parsed strictly. A subtree that is missing, damaged, too
// deep or beyond the entry limit is returned as a problem, not expanded;
// the root itself failing is an error.
func listTree(s *gitobj.Store, root string, allowDotGit bool) (map[string]treeEntry, []treeProblem, error) {
	return listTreeMax(s, root, allowDotGit, maxTreeEntries)
}

// listTreeMax is listTree with its own bound on the number of files.
func listTreeMax(s *gitobj.Store, root string, allowDotGit bool, maxEntries int) (map[string]treeEntry, []treeProblem, error) {
	out := map[string]treeEntry{}
	if root == s.Algo().EmptyTree() {
		return out, nil, nil
	}
	var problems []treeProblem
	// empty remembers the trees that were read and hold no file at any
	// depth: visiting one again adds nothing. Without it a tree whose
	// entries are the same subtree again and again costs 2^depth visits for
	// a handful of objects. failed remembers trees that could not be read:
	// every directory holding one is a problem at its own path (review 5: a
	// failed read once counted as "holds no file", and a second directory
	// with the same tree vanished). A tree that does hold files is bounded
	// by maxTreeEntries, and every visit and entry draws on the budget.
	empty := map[string]bool{}
	failed := map[string]error{}
	var walk func(id, prefix string, depth int) error
	walk = func(id, prefix string, depth int) error {
		if empty[id] {
			return nil
		}
		if err, ok := failed[id]; ok {
			return err
		}
		before, problemsBefore := len(out), len(problems)
		if depth > maxTreeDepth {
			return fmt.Errorf("the tree is nested deeper than %d directories", maxTreeDepth)
		}
		typ, data, err := readObject(s, id)
		if err == nil && typ != "tree" {
			err = fmt.Errorf("object %s is a %s, not a tree", id, typ)
		}
		var entries []gitobj.TreeEntry
		if err == nil {
			if entries, err = gitobj.ParseTree(s.Algo(), data, allowDotGit); err != nil {
				err = fmt.Errorf("tree %s: %w", id, err)
			}
		}
		if err != nil {
			failed[id] = err
			return err
		}
		defer func() {
			if len(out) == before && len(problems) == problemsBefore {
				empty[id] = true
			}
		}()
		if err := s.Budget().Spend(int64(len(entries)) + 1); err != nil {
			return err
		}
		for _, e := range entries {
			p := prefix + e.Name
			if e.Mode == gitobj.ModeTree {
				if err := walk(e.ID, p+"/", depth+1); err != nil {
					problems = append(problems, treeProblem{p + "/", err})
				}
				continue
			}
			if len(out) >= maxEntries {
				return fmt.Errorf("the tree holds more than %d files", maxEntries)
			}
			out[p] = treeEntry{mode: Mode(e.Mode), oid: e.ID}
		}
		return nil
	}
	if err := walk(root, "", 0); err != nil {
		return nil, nil, fmt.Errorf("tree %s: %w", root, err)
	}
	return out, problems, nil
}
