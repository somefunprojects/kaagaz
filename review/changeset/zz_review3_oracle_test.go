package changeset_test

// Review 3: an independent oracle for the working-tree ledger.
//
// The oracle uses nothing from review/: the base is read with `git cat-file
// --batch` in a clean environment (trees parsed here), the directory is
// walked here with Lstat. The comparison then takes a loaded ChangeSet and
// checks that the oracle's base plus the ledger's changes give the oracle's
// disk, path by path, by type, executable bit and blob id.
//
// Finding classes:
//
//	(i)   a difference on disk that no change of the ledger mentions
//	(ii)  mentioned, but with wrong bytes, ids or mode
//	(iii) Load fails, hangs or panics, or Verify fails, on a hostile repository
//	(iv)  a label or classification oddity only

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"golang.org/x/text/unicode/norm"
)

// ---------------------------------------------------------------- oracle

// zz3St is the state of one path: kind 0 absent, 'f' file, 'l' symlink, 'g'
// gitlink, 's' special file, 'd' empty directory, 'u' unreadable.
type zz3St struct {
	kind byte
	exec bool
	oid  string
}

func (s zz3St) eq(o zz3St) bool { return s == o }

func (s zz3St) String() string {
	if s.kind == 0 {
		return "absent"
	}
	x := ""
	if s.exec {
		x = "+x"
	}
	return fmt.Sprintf("%c%s %.10s", s.kind, x, s.oid)
}

type zz3Oracle struct {
	top    string
	sha256 bool
	env    []string
	base   map[string]changeset.Entry // the base tree, gitlinks as one entry
	baseX  map[string]zz3St           // files of submodule commits the base records, where readable
	// baseXE: the same files with their bytes. R22: a submodule is a
	// directory of files, so the ledger's changes apply to them.
	baseXE  map[string]changeset.Entry
	subHead map[string]string // base gitlink path -> HEAD of the repository on disk there, if any
	disk    map[string]zz3St
}

func zz3Hash(sha bool, data []byte) string {
	var h hash.Hash = sha1.New()
	if sha {
		h = sha256.New()
	}
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// zz3Cat is one `git cat-file --batch` process.
type zz3Cat struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func zz3OpenCat(env []string, gitDir string) (*zz3Cat, error) {
	cmd := testgit.Command("", "--git-dir="+gitDir, "cat-file", "--batch")
	cmd.Env = env
	cmd.Dir = os.TempDir()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &zz3Cat{cmd, in, bufio.NewReaderSize(out, 1<<16)}, nil
}

func (c *zz3Cat) close() {
	c.in.Close()
	c.cmd.Wait()
}

func (c *zz3Cat) get(id string) (typ string, data []byte, err error) {
	if _, err := fmt.Fprintf(c.in, "%s\n", id); err != nil {
		return "", nil, err
	}
	line, err := c.out.ReadString('\n')
	if err != nil {
		return "", nil, fmt.Errorf("cat-file %s: %v", id, err)
	}
	f := strings.Fields(line)
	if len(f) != 3 {
		return "", nil, fmt.Errorf("cat-file %s: %s", id, strings.TrimSpace(line))
	}
	n, err := strconv.Atoi(f[2])
	if err != nil {
		return "", nil, err
	}
	buf := make([]byte, n+1)
	if _, err := io.ReadFull(c.out, buf); err != nil {
		return "", nil, err
	}
	return f[1], buf[:n], nil
}

type zz3TreeEnt struct {
	mode uint32
	oid  string
	data []byte
}

// tree lists the tree (or the tree of the commit) id recursively: files and
// symlinks with their bytes, gitlinks as one entry.
func (c *zz3Cat) tree(id string, idLen int) (map[string]zz3TreeEnt, error) {
	typ, data, err := c.get(id)
	if err != nil {
		return nil, err
	}
	if typ == "commit" {
		line, _, _ := bytes.Cut(data, []byte{'\n'})
		t, ok := strings.CutPrefix(string(line), "tree ")
		if !ok {
			return nil, fmt.Errorf("commit %s has no tree line", id)
		}
		if typ, data, err = c.get(t); err != nil {
			return nil, err
		}
	}
	if typ != "tree" {
		return nil, fmt.Errorf("%s is a %s", id, typ)
	}
	out := map[string]zz3TreeEnt{}
	var walk func(prefix string, data []byte) error
	walk = func(prefix string, data []byte) error {
		for len(data) > 0 {
			sp := bytes.IndexByte(data, ' ')
			nul := bytes.IndexByte(data, 0)
			if sp < 0 || nul < sp || len(data) < nul+1+idLen {
				return errors.New("malformed tree")
			}
			mode, err := strconv.ParseUint(string(data[:sp]), 8, 32)
			if err != nil {
				return err
			}
			name := string(data[sp+1 : nul])
			oid := fmt.Sprintf("%x", data[nul+1:nul+1+idLen])
			data = data[nul+1+idLen:]
			p := prefix + name
			switch mode {
			case 0o40000:
				typ, sub, err := c.get(oid)
				if err != nil || typ != "tree" {
					return fmt.Errorf("tree %s: %v", oid, err)
				}
				if err := walk(p+"/", sub); err != nil {
					return err
				}
			case 0o160000:
				out[p] = zz3TreeEnt{mode: uint32(mode), oid: oid, data: []byte(oid)}
			default:
				typ, blob, err := c.get(oid)
				if err != nil || typ != "blob" {
					return fmt.Errorf("blob %s: %v", oid, err)
				}
				out[p] = zz3TreeEnt{mode: uint32(mode), oid: oid, data: blob}
			}
		}
		return nil
	}
	return out, walk("", data)
}

// zz3GitDirOf returns the git directory of the repository at dir: dir/.git,
// or the directory a .git file names.
func zz3GitDirOf(dir string) (string, bool) {
	gp := filepath.Join(dir, ".git")
	fi, err := os.Lstat(gp)
	if err != nil {
		return "", false
	}
	if fi.IsDir() {
		return gp, true
	}
	if !fi.Mode().IsRegular() {
		return "", false
	}
	data, err := os.ReadFile(gp)
	if err != nil {
		return "", false
	}
	t, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return "", false
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(dir, t)
	}
	return t, true
}

func zz3TreeState(e zz3TreeEnt) zz3St {
	switch e.mode {
	case 0o120000:
		return zz3St{kind: 'l', oid: e.oid}
	case 0o160000:
		return zz3St{kind: 'g', oid: e.oid}
	}
	return zz3St{kind: 'f', exec: e.mode&0o100 != 0, oid: e.oid}
}

// zz3NewOracle reads the base and walks the directory.
func zz3NewOracle(env []string, top, base string) (*zz3Oracle, error) {
	o := &zz3Oracle{top: top, env: env, sha256: len(base) == 64, base: map[string]changeset.Entry{},
		baseX: map[string]zz3St{}, baseXE: map[string]changeset.Entry{}, subHead: map[string]string{}, disk: map[string]zz3St{}}
	gd, ok := zz3GitDirOf(top)
	if !ok {
		return nil, errors.New("oracle: no .git in " + top)
	}
	cat, err := zz3OpenCat(env, gd)
	if err != nil {
		return nil, err
	}
	list, err := cat.tree(base, len(base)/2)
	cat.close()
	if err != nil {
		return nil, fmt.Errorf("oracle: base: %v", err)
	}
	for p, e := range list {
		o.base[p] = changeset.Entry{Mode: changeset.Mode(e.mode), Data: e.data}
		if e.mode != 0o160000 {
			continue
		}
		sub := filepath.Join(top, filepath.FromSlash(p))
		if sgd, ok := zz3GitDirOf(sub); ok {
			cmd := testgit.Command("", "--git-dir="+sgd, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
			cmd.Env, cmd.Dir = env, sub
			if out, err := cmd.Output(); err == nil {
				o.subHead[p] = strings.TrimSpace(string(out))
			}
		}
		// R22: the submodule's files are read from the first store that
		// holds the recorded commit and its trees: the directory's own git
		// directory, or the superproject's modules/<path> (objects are
		// verified, whichever store holds them). A modules store's
		// core.worktree may name a missing directory: overridden.
		var stores [][2]string // git dir, extra environment
		if sgd, ok := zz3GitDirOf(sub); ok {
			stores = append(stores, [2]string{sgd, ""})
		}
		common := gd // a linked worktree's modules are in the common directory
		if data, err := os.ReadFile(filepath.Join(gd, "commondir")); err == nil {
			if c := strings.TrimSpace(string(data)); c != "" {
				if !filepath.IsAbs(c) {
					c = filepath.Join(gd, c)
				}
				common = c
			}
		}
		if fi, err := os.Stat(filepath.Join(common, "modules", filepath.FromSlash(p))); err == nil && fi.IsDir() {
			stores = append(stores, [2]string{filepath.Join(common, "modules", filepath.FromSlash(p)), "GIT_WORK_TREE=" + os.TempDir()})
		}
		for _, st := range stores {
			senv := env
			if st[1] != "" {
				senv = append(slices.Clone(env), st[1])
			}
			sc, err := zz3OpenCat(senv, st[0])
			if err != nil {
				continue
			}
			files, err := sc.tree(e.oid, len(e.oid)/2)
			sc.close()
			if err != nil {
				continue
			}
			for q, f := range files {
				o.baseX[p+"/"+q] = zz3TreeState(f)
				o.baseXE[p+"/"+q] = changeset.Entry{Mode: changeset.Mode(f.mode), Data: f.data}
			}
			break
		}
	}
	err = filepath.WalkDir(top, func(p string, d fs.DirEntry, werr error) error {
		rel, _ := filepath.Rel(top, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return werr
		}
		if rel == ".git" {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		fi, err := os.Lstat(p)
		if err != nil {
			o.disk[rel] = zz3St{kind: 'u'}
			return nil
		}
		switch m := fi.Mode(); {
		case m.IsDir():
			names, err := os.ReadDir(p)
			if err != nil {
				o.disk[rel+"/"] = zz3St{kind: 'u'}
				return fs.SkipDir
			}
			if len(names) == 0 {
				o.disk[rel+"/"] = zz3St{kind: 'd'}
			}
		case m&fs.ModeSymlink != 0:
			t, err := os.Readlink(p)
			if err != nil {
				o.disk[rel] = zz3St{kind: 'u'}
				return nil
			}
			o.disk[rel] = zz3St{kind: 'l', oid: zz3Hash(o.sha256, []byte(t))}
		case m.IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				o.disk[rel] = zz3St{kind: 'u'}
				return nil
			}
			o.disk[rel] = zz3St{kind: 'f', exec: m&0o100 != 0, oid: zz3Hash(o.sha256, data)}
		default:
			o.disk[rel] = zz3St{kind: 's'}
		}
		return nil
	})
	return o, err
}

// baseState is the oracle's base at p, submodule files included.
func (o *zz3Oracle) baseState(p string) zz3St {
	if e, ok := o.base[p]; ok {
		switch e.Mode {
		case changeset.ModeSymlink:
			return zz3St{kind: 'l', oid: zz3Hash(o.sha256, e.Data)}
		case changeset.ModeGitlink:
			return zz3St{kind: 'g', oid: string(e.Data)}
		}
		return zz3St{kind: 'f', exec: e.Mode&0o100 != 0, oid: zz3Hash(o.sha256, e.Data)}
	}
	return o.baseX[p]
}

// diskState is the oracle's disk at p; a base gitlink's directory holding a
// repository is a gitlink at that repository's HEAD.
func (o *zz3Oracle) diskState(p string) zz3St {
	if d, ok := o.disk[p]; ok {
		return d
	}
	if h, ok := o.subHead[p]; ok {
		return zz3St{kind: 'g', oid: h}
	}
	return zz3St{}
}

// ---------------------------------------------------------------- comparison

type zz3Finding struct {
	class, path, msg string
}

func (f zz3Finding) String() string { return fmt.Sprintf("(%s) %q: %s", f.class, f.path, f.msg) }

// zz3Stats collects counts over all repositories.
type zz3Stats struct {
	mu        sync.Mutex
	features  map[string]int
	classes   map[string]int
	identical map[string]int
	example   map[string]string
	covered   int // disk paths below a listed unreadable/unexamined/special entry
	differing int // oracle-differing paths
	changes   int
	loadErr   int
}

func zz3NewStats() *zz3Stats {
	return &zz3Stats{features: map[string]int{}, classes: map[string]int{}, identical: map[string]int{}, example: map[string]string{}}
}

// zz3Compare checks the change set against the oracle.
func zz3Compare(o *zz3Oracle, cs *changeset.ChangeSet, st *zz3Stats) (out []zz3Finding) {
	add := func(class, p, format string, a ...any) {
		out = append(out, zz3Finding{class, p, fmt.Sprintf(format, a...)})
	}
	listed := map[string]string{}
	touched := map[string][]string{}
	touch := func(p, d string) {
		if p != "" {
			touched[p] = append(touched[p], d)
		}
	}
	var inView []*changeset.Change
	var onDisk, names []*changeset.Change
	nChanges := 0
	for _, f := range cs.Files {
		if !f.Grouped {
			if f.Status != changeset.Copied {
				touch(f.OldPath, "")
			}
			touch(f.NewPath, "")
		}
		for i := range f.Changes {
			c := &f.Changes[i]
			nChanges++
			d := c.Kind.String()
			if c.Rule != "" {
				d += ":" + c.Rule
			}
			if c.Kind == changeset.KindWorktree && c.OldOID == c.NewOID && c.OldMode != c.NewMode {
				d += ":mode"
			}
			touch(c.Path, d)
			touch(c.From, d)
			switch {
			case c.Kind == changeset.KindNested:
				// R22: a .git below the top is one opaque unit; what is
				// on disk inside it is that one atom.
				listed[c.Path] = "repo-meta"
				listed[c.Path+"/"] = "repo-meta"
			case c.Kind == changeset.KindUnreadable:
				listed[c.Path] = "unreadable"
			case c.Kind.InTree():
				inView = append(inView, c)
			case c.Kind == changeset.KindName:
				names = append(names, c)
				touch(path.Join(path.Dir(c.Path), string(c.New)), d)
			case c.Kind.OnDisk():
				onDisk = append(onDisk, c)
				if c.NewMode != 0 && c.New != nil && zz3Hash(o.sha256, c.New) != c.NewOID {
					add("ii", c.Path, "the change's New bytes do not hash to its NewOID")
				}
				if c.OldMode != 0 && c.Old != nil && c.OldMode != changeset.ModeGitlink && zz3Hash(o.sha256, c.Old) != c.OldOID {
					add("ii", c.Path, "the change's Old bytes do not hash to its OldOID")
				}
			case c.Kind == changeset.KindSpecial:
				listed[c.Path] = "special"
			case c.Kind == changeset.KindUnexamined:
				listed[c.Path] = "unexamined"
			}
		}
	}
	// R22: the .git of a submodule the base records is outside the claim
	// of a base from the repository (ChangeSet.Unclaimed), and said so.
	for _, p := range cs.Unclaimed {
		listed[p] = "repo-meta"
		listed[p+"/"] = "repo-meta"
	}
	// R104: an ignored, untracked path is left out and named (edited by the
	// ignored-one-line builder). Each name is checked against git's own
	// list of ignored files (ls-files -o -i): a file named must be one git
	// ignores, a folder named must hold only such files (a nested
	// repository inside it aside: git lists none of its files), and every
	// file git ignores must be named. Only names that pass count as listed.
	{
		cmd := testgit.Command("", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "ls-files", "-z", "-o", "-i", "--exclude-standard")
		cmd.Dir, cmd.Env = o.top, o.env
		gout, gerr := cmd.Output()
		gitIgn := map[string]bool{}
		for _, q := range strings.Split(string(gout), "\x00") {
			if q != "" {
				gitIgn[norm.NFC.String(q)] = true
			}
		}
		if gerr != nil {
			add("iii", "", "git ls-files -o -i failed (%v): the ignored names cannot be checked", gerr)
		}
		under := func(q, dir string) bool { return strings.HasPrefix(q, dir) }
		for _, x := range cs.Ignored {
			name := norm.NFC.String(x.Path)
			ok := gerr == nil
			if !strings.HasSuffix(name, "/") {
				ok = ok && gitIgn[name]
			} else {
				filepath.WalkDir(filepath.Join(o.top, filepath.FromSlash(strings.TrimSuffix(x.Path, "/"))), func(full string, d fs.DirEntry, err error) error {
					if err != nil {
						return nil
					}
					if d.IsDir() {
						if _, e := os.Lstat(filepath.Join(full, ".git")); e == nil {
							return fs.SkipDir
						}
						return nil
					}
					rel, _ := filepath.Rel(o.top, full)
					if !gitIgn[norm.NFC.String(filepath.ToSlash(rel))] {
						ok = false
					}
					return nil
				})
			}
			if ok {
				listed[x.Path] = "ignored"
			} else {
				add("iv", x.Path, "named as ignored; git does not ignore all of it")
			}
		}
		for q := range gitIgn {
			named := false
			for _, x := range cs.Ignored {
				x := norm.NFC.String(x.Path)
				named = named || q == x || strings.HasSuffix(x, "/") && under(q, x)
			}
			if !named {
				add("iv", q, "git ignores it; the change set does not name it as ignored")
			}
		}
	}
	// An unreadable file is listed under the name git records, which may
	// differ in case or normalization from the name on disk: find the
	// entry on disk that is the same file.
	var unread []string
	for l, k := range listed {
		if k == "unreadable" {
			unread = append(unread, l)
		}
		if _, ok := o.disk[l]; ok || k != "unreadable" || strings.HasSuffix(l, "/") {
			continue
		}
		fi, err := os.Lstat(filepath.Join(o.top, filepath.FromSlash(l)))
		if err != nil {
			continue
		}
		list, _ := os.ReadDir(filepath.Join(o.top, filepath.FromSlash(path.Dir(l))))
		for _, e := range list {
			q := path.Join(path.Dir(l), e.Name())
			if fj, err := os.Lstat(filepath.Join(o.top, filepath.FromSlash(q))); err == nil && os.SameFile(fi, fj) && o.disk[q].kind == 'u' {
				add("iv", l, "listed as unreadable under the name git records; on disk it is %q", q)
				delete(listed, l)
				listed[q] = k
			}
		}
	}
	under := func(p string) bool {
		if listed[p] != "" || listed[p+"/"] != "" {
			return true
		}
		for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
			if listed[d+"/"] != "" {
				return true
			}
		}
		return false
	}
	underU := func(p string) bool { // below an entry the oracle could not read either
		if o.disk[p].kind == 'u' || o.disk[p+"/"].kind == 'u' {
			return true
		}
		for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
			if o.disk[d+"/"].kind == 'u' {
				return true
			}
		}
		return false
	}

	// git's view: the oracle's base with the ledger's in-view changes.
	// R22: the base is a tree of files, a submodule's included (its
	// recorded commit's files, where readable), and the changes apply to
	// that.
	base := map[string]changeset.Entry{}
	for p, e := range o.base {
		if e.Mode != changeset.ModeGitlink {
			base[p] = e
		}
	}
	for p, e := range o.baseXE {
		base[p] = e
	}
	view, err := changeset.Apply(base, inView)
	if err != nil {
		add("ii", "", "the in-view changes do not apply to the oracle's base: %v", err)
		return out
	}
	for _, p := range unread {
		delete(view, p)
	}
	state := func(e changeset.Entry) zz3St {
		if e.Mode == changeset.ModeSymlink {
			return zz3St{kind: 'l', oid: zz3Hash(o.sha256, e.Data)}
		}
		return zz3St{kind: 'f', exec: e.Mode == changeset.ModeExec, oid: zz3Hash(o.sha256, e.Data)}
	}
	modeState := func(m changeset.Mode, oid string) zz3St {
		switch m {
		case 0:
			return zz3St{}
		case changeset.ModeSymlink:
			return zz3St{kind: 'l', oid: oid}
		case changeset.ModeGitlink:
			return zz3St{kind: 'g', oid: oid}
		}
		return zz3St{kind: 'f', exec: m == changeset.ModeExec, oid: oid}
	}
	viewDisk := map[string]zz3St{}
	for p, e := range view {
		if e.Mode != changeset.ModeGitlink {
			viewDisk[p] = state(e)
		}
	}
	extra := map[string]zz3St{} // R22: no second tree beside the view; the submodule's files are in it
	prev := map[string]string{}
	for _, c := range onDisk {
		space := extra
		if _, ok := view[c.Path]; ok {
			space = viewDisk
		}
		cur, want := space[c.Path], modeState(c.OldMode, c.OldOID)
		if !cur.eq(want) {
			add("ii", c.Path, "%v change expects %v, the oracle's rebuild has %v there [this change: %.45s; before it: %.45s]", c.Kind, want, cur, c.Detail, prev[c.Path])
			continue
		}
		prev[c.Path] = c.Detail
		if c.NewMode == 0 {
			delete(space, c.Path)
		} else {
			space[c.Path] = modeState(c.NewMode, c.NewOID)
		}
	}
	for _, c := range names {
		e, ok := viewDisk[c.Path]
		if !ok {
			add("ii", c.Path, "name change for a path not in the view")
			continue
		}
		delete(viewDisk, c.Path)
		viewDisk[path.Join(path.Dir(c.Path), string(c.New))] = e
	}
	got := extra
	for p, e := range viewDisk {
		if x, ok := got[p]; ok && !x.eq(e) {
			add("ii", p, "both in the view (%v) and outside it (%v)", e, x)
		}
		got[p] = e
	}

	class := func(p string) string {
		if _, ok := touched[p]; ok {
			return "ii"
		}
		return "i"
	}
	covered := 0
	for p, d := range o.disk {
		switch d.kind {
		case 'f', 'l':
			if under(p) {
				covered++
				continue
			}
			if g, ok := got[p]; !ok || !g.eq(d) {
				add(class(p), p, "on disk %v, base %v, the ledger's changes give %v", d, o.baseState(p), g)
			}
		default:
			q := strings.TrimSuffix(p, "/")
			if under(q) {
				continue
			}
			if e, ok := view[q]; ok && d.kind == 'd' && e.Mode == changeset.ModeGitlink {
				continue // a submodule not checked out
			}
			add("i", p, "on disk as %q (special, empty directory or unreadable), and the ledger does not list it", string(d.kind))
		}
	}
	for p, g := range got {
		if d := o.disk[p]; d.kind != 'f' && d.kind != 'l' && !under(p) {
			add(class(p), p, "not on disk (%v), base %v, the ledger's changes give %v", d, o.baseState(p), g)
		}
	}
	for l, k := range listed {
		d := o.disk[l]
		switch k {
		case "special":
			if d.kind != 's' && d.kind != 'd' {
				add("ii", l, "listed as special, the oracle finds %v", d)
			}
		case "unreadable":
			// R22: a submodule whose recorded commit cannot be read is a
			// directory whose base is unknown: unreadable on the base's
			// side, whatever the disk holds.
			if e, ok := o.base[strings.TrimSuffix(l, "/")]; ok && e.Mode == changeset.ModeGitlink && strings.HasSuffix(l, "/") {
				continue
			}
			if !underU(strings.TrimSuffix(l, "/")) {
				add("ii", l, "listed as unreadable, the oracle read it: %v", d)
			}
		case "repo-meta":
			// What the unit holds is one atom; the (i) loop above checks the disk.
		case "unexamined":
			add("iv", l, "listed as not examined")
		}
	}

	// Gitlinks: the base's pointer against the directory.
	for p, e := range o.base {
		if e.Mode != changeset.ModeGitlink {
			continue
		}
		v, inView := view[p]
		fi, err := os.Lstat(filepath.Join(o.top, filepath.FromSlash(p)))
		isDir := err == nil && fi.IsDir()
		switch {
		case !isDir && inView && v.Mode == changeset.ModeGitlink:
			if err != nil {
				add("i", p, "the base records a submodule here (%.10s), nothing is on disk at the path, and the ledger's view keeps the submodule (view %.10s): the removal is no change at this path", e.Data, v.Data)
			} else {
				add("iv", p, "the base records a submodule, a non-directory is on disk, and the ledger's view keeps the submodule")
			}
		case isDir && inView && v.Mode == changeset.ModeGitlink && o.subHead[p] != "" && string(v.Data) != o.subHead[p]:
			add("ii", p, "the view records submodule commit %.10s, the repository on disk is at %.10s", v.Data, o.subHead[p])
		}
	}
	for p, e := range view {
		if _, inBase := o.base[p]; e.Mode == changeset.ModeGitlink && !inBase {
			if fi, err := os.Lstat(filepath.Join(o.top, filepath.FromSlash(p))); err != nil || !fi.IsDir() {
				add("iv", p, "the view adds a submodule where no directory is on disk")
			}
		}
	}

	// What the ledger shows as changed and the oracle finds identical.
	differing := 0
	all := map[string]bool{}
	for p := range o.base {
		all[p] = true
	}
	for p := range o.baseX {
		all[p] = true
	}
	for p := range o.disk {
		all[p] = true
	}
	for p := range all {
		if !o.baseState(p).eq(o.diskState(p)) {
			differing++
		}
	}
	ident := map[string]string{}
	for p, descs := range touched {
		if strings.HasSuffix(p, "/") || under(p) {
			continue
		}
		b, d := o.baseState(p), o.diskState(p)
		if b.kind == 'g' && d.kind == 0 {
			if fi, err := os.Lstat(filepath.Join(o.top, filepath.FromSlash(p))); err == nil && fi.IsDir() {
				continue // a directory without a repository: not comparable
			}
		}
		if !b.eq(d) {
			continue
		}
		ds := slices.DeleteFunc(slices.Clone(descs), func(s string) bool { return s == "" })
		sort.Strings(ds)
		ds = slices.Compact(ds)
		k := strings.Join(ds, "+")
		if b.kind == 0 {
			k = "absent on both sides: " + k
		}
		ident[p] = k
	}
	st.mu.Lock()
	st.covered += covered
	st.differing += differing
	st.changes += nChanges
	for p, k := range ident {
		st.identical[k]++
		if st.example[k] == "" {
			st.example[k] = fmt.Sprintf("%q in %s", p, filepath.Base(filepath.Dir(o.top)))
		}
	}
	st.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].class+out[i].path+out[i].msg < out[j].class+out[j].path+out[j].msg
	})
	return out
}

// zz3Check loads dir against base, runs the oracle and the comparison and
// returns the findings.
func zz3Check(t *testing.T, env []string, dir, base string, st *zz3Stats) (findings []zz3Finding, cs *changeset.ChangeSet) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic: %v", r)
			}
		}()
		cs, err = changeset.Load(ctx, dir, base, "", changeset.Options{Git: gitsource.Git})
	}()
	if err != nil {
		st.mu.Lock()
		st.loadErr++
		st.mu.Unlock()
		return []zz3Finding{{"iii", "", "Load: " + err.Error()}}, nil
	}
	o, err := zz3NewOracle(env, dir, base)
	if err != nil {
		t.Fatalf("oracle: %v", err)
	}
	findings = zz3Compare(o, cs, st)
	if os.Getenv("ZZ3_VERBOSE") != "" {
		for _, f := range findings {
			for _, fc := range cs.Files {
				for _, c := range fc.Changes {
					if f.path != "" && (c.Path == f.path || fc.OldPath == f.path || fc.NewPath == f.path || strings.TrimSuffix(c.Path, "/") == strings.TrimSuffix(f.path, "/")) {
						t.Logf("  %q: file %v %q->%q labels %v note %q | change %v path %q %v %.10s -> %v %.10s rule %q new %q detail %q",
							f.path, fc.Status, fc.OldPath, fc.NewPath, fc.Labels, fc.Note, c.Kind, c.Path, c.OldMode, c.OldOID, c.NewMode, c.NewOID, c.Rule, zz3Trunc(c.New), c.Detail)
					}
				}
			}
		}
		for _, w := range cs.Warnings {
			t.Logf("  warning: %s", w)
		}
	}
	if cs.Torn {
		findings = append(findings, zz3Finding{"iii", "", "the load is torn though nothing writes"})
		return findings, cs
	}
	hasUnreadable := false
	for _, c := range cs.Changes() {
		if c.Kind == changeset.KindUnreadable {
			hasUnreadable = true
		}
	}
	if err := cs.Verify(); err != nil {
		errs := []error{err}
		if j, ok := err.(interface{ Unwrap() []error }); ok {
			errs = j.Unwrap()
		}
		for _, e := range errs {
			if hasUnreadable && errors.Is(e, changeset.ErrUnverifiable) {
				continue
			}
			findings = append(findings, zz3Finding{"iii", "", "Verify: " + e.Error()})
		}
	}
	return findings, cs
}

// ---------------------------------------------------------------- generator

// zz3Setup isolates the test from the user's git configuration and returns
// the clean environment for the oracle and for generating repositories.
func zz3Setup(t *testing.T) (env []string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	home := t.TempDir()
	empty := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_") && k != "GIT_CONFIG_GLOBAL" && k != "GIT_CONFIG_NOSYSTEM" {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + empty, "GIT_NO_REPLACE_OBJECTS=1"}
}

type zz3Gen struct {
	t      *testing.T
	rng    *rand.Rand
	root   string // holds the repository and its helpers
	top    string // the working tree under test
	env    []string
	cacheN int
}

func (g *zz3Gen) gitIn(dir string, stdin []byte, args ...string) (string, error) {
	cmd := testgit.Command(dir, args...)
	cmd.Env = append(slices.Clone(g.env),
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=c", "GIT_COMMITTER_EMAIL=c@example.com",
		"GIT_AUTHOR_DATE=2001-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2001-01-01T00:00:00Z", "GIT_TERMINAL_PROMPT=0")
	// GIT_NO_REPLACE_OBJECTS is the oracle's; harmless here.
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil && os.Getenv("ZZ3_VERBOSE") != "" {
		g.t.Logf("git %q in %s: %v: %s", args, filepath.Base(dir), err, bytes.TrimSpace(out))
	}
	return string(out), err
}

func (g *zz3Gen) git(args ...string) string {
	out, _ := g.gitIn(g.top, nil, args...)
	return out
}

func (g *zz3Gen) abs(p string) string { return filepath.Join(g.top, filepath.FromSlash(p)) }

func (g *zz3Gen) write(p string, data []byte) {
	full := g.abs(p)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if fi, err := os.Lstat(full); err == nil && !fi.Mode().IsRegular() {
		os.RemoveAll(full)
	}
	os.WriteFile(full, data, 0o644)
	g.cacheN = 0
}

func (g *zz3Gen) restorePerms() {
	// Directories first, top down, so that their content can be reached.
	for range 4 {
		filepath.WalkDir(g.root, func(p string, d fs.DirEntry, err error) error {
			if fi, e := os.Lstat(p); e == nil && fi.Mode()&fs.ModeSymlink == 0 {
				if fi.IsDir() && fi.Mode().Perm()&0o700 != 0o700 {
					os.Chmod(p, 0o755)
				} else if fi.Mode().IsRegular() && fi.Mode().Perm()&0o600 != 0o600 {
					os.Chmod(p, fi.Mode().Perm()|0o600)
				}
			}
			return nil
		})
	}
}

func (g *zz3Gen) appendTo(full, text string) {
	os.MkdirAll(filepath.Dir(full), 0o755)
	if fi, err := os.Lstat(full); err == nil && !fi.Mode().IsRegular() {
		return
	}
	f, err := os.OpenFile(full, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	f.WriteString(text)
	f.Close()
	g.cacheN = 0
}

// gitDir is the git directory of the working tree under test (for a linked
// worktree, the common one, where info/ and config live).
func (g *zz3Gen) gitDir() string {
	gd, _ := zz3GitDirOf(g.top)
	if data, err := os.ReadFile(filepath.Join(gd, "commondir")); err == nil {
		c := strings.TrimSpace(string(data))
		if !filepath.IsAbs(c) {
			c = filepath.Join(gd, c)
		}
		return c
	}
	return gd
}

// ---------------------------------------------------------------- tests

func zz3Root(t *testing.T, name string) string {
	if keep := os.Getenv("ZZ3_KEEP"); keep != "" {
		d := filepath.Join(keep, name)
		os.RemoveAll(d)
		os.MkdirAll(d, 0o755)
		d, _ = filepath.EvalSymlinks(d)
		return d
	}
	d, _ := filepath.EvalSymlinks(t.TempDir())
	return d
}

func zz3Trunc(b []byte) string {
	if len(b) > 40 {
		return string(b[:40]) + "..."
	}
	return string(b)
}

// zz3Fail fails the test for every finding of class (i) to (iii); class
// (iv), a label oddity, is logged.
func zz3Fail(t *testing.T, findings []zz3Finding, limit int) {
	t.Helper()
	n := 0
	for _, f := range findings {
		if f.class == "iv" {
			t.Logf("%v", f)
			continue
		}
		if n++; n == limit {
			t.Errorf("... and more")
			break
		}
		t.Error(f)
	}
}

// ---------------------------------------------------------------- minimal reproductions

// zz3Min starts a repository for a minimal reproduction: one committed
// file, and optionally a submodule "sub" (an embedded clone, recorded as a
// gitlink) with two files.
func zz3Min(t *testing.T, withSub bool) (g *zz3Gen, env []string, base string) {
	t.Helper()
	env = zz3Setup(t)
	root := zz3Root(t, strings.ReplaceAll(t.Name(), "/", "_"))
	g = &zz3Gen{t: t, rng: rand.New(rand.NewPCG(1, 1)), root: root, top: filepath.Join(root, "r"), env: env}
	t.Cleanup(g.restorePerms)
	os.MkdirAll(g.top, 0o755)
	if _, err := g.gitIn(g.top, nil, "init", "-q", "-b", "main"); err != nil {
		t.Fatal("git init failed")
	}
	g.write("a.txt", []byte("one\ntwo\n"))
	if withSub {
		src := filepath.Join(root, "subsrc")
		os.MkdirAll(src, 0o755)
		g.gitIn(src, nil, "init", "-q", "-b", "main")
		os.WriteFile(filepath.Join(src, "s1.txt"), []byte("one\n"), 0o644)
		os.WriteFile(filepath.Join(src, "s2.txt"), []byte("two\n"), 0o644)
		g.gitIn(src, nil, "add", "-A")
		g.gitIn(src, nil, "commit", "-q", "-m", "s")
		g.gitIn(g.top, nil, "clone", "-q", src, g.abs("sub"))
	}
	g.git("add", "-A")
	g.git("commit", "-q", "-m", "base")
	base = strings.TrimSpace(g.git("rev-parse", "HEAD"))
	if len(base) != 40 {
		t.Fatalf("no base: %q", base)
	}
	if withSub && !strings.HasPrefix(g.git("ls-tree", "HEAD", "sub"), "160000 commit") {
		t.Fatalf("sub is not a gitlink: %q", g.git("ls-tree", "HEAD", "sub"))
	}
	return g, env, base
}

// Class (iii). A file of the base that is on disk but outside git's view
// (removed from the index and ignored) and unreadable: the ledger shows it
// both as deleted, with hunks, and as unreadable, and Verify fails with
// "hunks for a.txt: path missing" besides the expected ErrUnverifiable.
func TestZZReview3Oracle_UnreadableIgnoredBaseFile(t *testing.T) {
	g, env, base := zz3Min(t, false)
	g.git("rm", "-q", "--cached", "a.txt")
	g.appendTo(filepath.Join(g.gitDir(), "info", "exclude"), "a.txt\n")
	os.Chmod(g.abs("a.txt"), 0)
	findings, cs := zz3Check(t, env, g.top, base, zz3NewStats())
	if cs == nil {
		t.Fatalf("Load: %v", findings)
	}
	zz3Fail(t, findings, 10)
}

// Class (iii). A FIFO named .git in any subdirectory: the ledger itself
// reads a nested .git file with os.ReadFile (nestedGitDir), which blocks
// in open(2); no context can interrupt it. git does not block here (it
// checks that .git is a regular file first).
func TestZZReview3Oracle_FifoNestedDotGitHangs(t *testing.T) {
	g, _, base := zz3Min(t, false)
	os.MkdirAll(g.abs("d"), 0o755)
	g.write("d/x.txt", []byte("x\n"))
	fifo := g.abs("d/.git")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := changeset.Load(ctx, g.top, base, "", changeset.Options{Git: gitsource.Git})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Logf("Load: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Errorf("(iii) Load is still blocked 10s after its context ended: a FIFO named d/.git")
		// Unblock the reader so that the test binary can finish.
		for range 200 {
			if fd, err := syscall.Open(fifo, syscall.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				syscall.Close(fd)
			}
			select {
			case <-done:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}
