package gitobj

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// ErrNotRegular is returned for a path that is not a regular file (or not a
// directory, where one is asked for): a FIFO, socket, device or symlink is
// never opened for reading.
var ErrNotRegular = errors.New("not a regular file")

// ErrTimeout is returned when a file system call did not return in time.
var ErrTimeout = errors.New("the file system did not answer in time")

// IOTimeout bounds one guarded file system operation. It is a variable for
// tests.
var IOTimeout = 20 * time.Second

// OpenRegular opens path for reading if it is a regular file, and never
// blocks on a FIFO or device: the open is non-blocking, does not follow a
// symlink at the last element unless follow is set, and the type is checked
// on the open descriptor, so a swap between check and open cannot matter.
func OpenRegular(path string, follow bool) (*os.File, fs.FileInfo, error) {
	flags := openFlags
	if follow {
		flags = openFlagsFollow
	}
	f, err := diskguard.OpenFile(path, flags, 0)
	if err != nil {
		if fi, lerr := diskguard.Lstat(path); lerr == nil && !fi.Mode().IsRegular() && !fi.IsDir() && (!follow || fi.Mode()&fs.ModeSymlink == 0) {
			return nil, nil, ErrNotRegular
		}
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, ErrNotRegular
	}
	return f, fi, nil
}

// OpenDir opens path if it is a directory, without blocking and without
// following a symlink.
func OpenDir(path string) (*os.File, error) {
	f, err := diskguard.OpenFile(path, openFlags, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.IsDir() {
		f.Close()
		if err == nil {
			err = ErrNotRegular
		}
		return nil, err
	}
	return f, nil
}

// ReadRegular returns the content of the regular file at path, at most max
// bytes of it (a longer file is an error), within the budget's time. It is
// the one way the ledger reads a file: never blocking, never a FIFO or
// device, and a symlink only where follow says so.
func ReadRegular(b *Budget, path string, max int64, follow bool) ([]byte, error) {
	if err := b.Spend(1 + max/(64<<10)/16); err != nil {
		return nil, err
	}
	return GuardValue(b, func() ([]byte, error) {
		f, fi, err := OpenRegular(path, follow)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if fi.Size() > max {
			return nil, fmt.Errorf("file larger than %d bytes", max)
		}
		got, err := io.ReadAll(io.LimitReader(f, max+1))
		if err != nil {
			return nil, err
		}
		if int64(len(got)) > max {
			return nil, fmt.Errorf("file larger than %d bytes", max)
		}
		return got, nil
	})
}

// ReadRegularIn is ReadRegular of name in the folder root holds: the
// folder that root was opened on, even if another folder was made at its
// path since (a symbolic link is followed only within root).
func ReadRegularIn(b *Budget, root *os.Root, name string, max int64) ([]byte, error) {
	if err := b.Spend(1 + max/(64<<10)/16); err != nil {
		return nil, err
	}
	return GuardValue(b, func() ([]byte, error) {
		diskguard.Touch("open", filepath.Join(root.Name(), name))
		f, err := root.OpenFile(name, openFlagsFollow, 0)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !fi.Mode().IsRegular() {
			return nil, ErrNotRegular
		}
		if fi.Size() > max {
			return nil, fmt.Errorf("file larger than %d bytes", max)
		}
		got, err := io.ReadAll(io.LimitReader(f, max+1))
		if err != nil {
			return nil, err
		}
		if int64(len(got)) > max {
			return nil, fmt.Errorf("file larger than %d bytes", max)
		}
		return got, nil
	})
}

// DirSupplier supplies the files of a local object directory, under a
// budget.
type DirSupplier struct {
	Dir string
	B   *Budget
}

type osFile struct {
	*os.File
	size int64
}

func (f osFile) Size() int64 { return f.size }

func (d DirSupplier) path(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return "", fs.ErrNotExist
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fs.ErrNotExist
		}
	}
	return filepath.Join(d.Dir, filepath.FromSlash(name)), nil
}

// Open implements Supplier. Only regular files are opened.
func (d DirSupplier) Open(name string) (File, error) {
	p, err := d.path(name)
	if err != nil {
		return nil, err
	}
	return GuardValue(d.B, func() (File, error) {
		f, fi, err := OpenRegular(p, true)
		if err != nil {
			return nil, err
		}
		return osFile{f, fi.Size()}, nil
	})
}

// List implements Supplier.
func (d DirSupplier) List(dir string) ([]string, error) {
	p, err := d.path(dir)
	if err != nil {
		return nil, err
	}
	names, err := GuardValue(d.B, func() ([]string, error) {
		f, err := diskguard.OpenFile(p, openFlagsFollow, 0)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if fi, err := f.Stat(); err != nil || !fi.IsDir() {
			if err == nil {
				err = ErrNotRegular
			}
			return nil, err
		}
		return f.Readdirnames(-1)
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

// Repo is a git directory on disk, as far as this package reads it: where
// its objects are and what its refs say. Refs are not verified by anything:
// whoever can write the repository decides what they name.
type Repo struct {
	// GitDir is the git directory; CommonDir the directory holding objects
	// and shared refs (different for a linked worktree).
	GitDir, CommonDir string
	b                 *Budget
}

// OpenRepo describes the git directory at gitDir.
func OpenRepo(b *Budget, gitDir string) *Repo {
	r := &Repo{GitDir: gitDir, CommonDir: gitDir, b: b}
	if data, err := ReadRegular(b, filepath.Join(gitDir, "commondir"), 4096, true); err == nil {
		c := strings.TrimSpace(string(data))
		if c != "" {
			if !filepath.IsAbs(c) {
				c = filepath.Join(gitDir, c)
			}
			r.CommonDir = filepath.Clean(c)
		}
	}
	return r
}

// GitDirAt returns the git directory of the working tree at dir: dir/.git
// when it is a directory, or the directory a regular file dir/.git names
// ("gitdir: path"). Anything else (a FIFO, a symlink, garbage) is no
// repository.
func GitDirAt(b *Budget, dir string) (string, bool) {
	gp := filepath.Join(dir, ".git")
	fi, err := diskguard.Lstat(gp)
	if err != nil {
		return "", false
	}
	if fi.IsDir() {
		return gp, true
	}
	if !fi.Mode().IsRegular() {
		return "", false
	}
	data, err := ReadRegular(b, gp, 4096, false)
	if err != nil {
		return "", false
	}
	t, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok || t == "" {
		return "", false
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(dir, t)
	}
	return filepath.Clean(t), true
}

// ObjectsDir returns the repository's object directory.
func (r *Repo) ObjectsDir() string { return filepath.Join(r.CommonDir, "objects") }

// Store returns a store over the repository's objects and its alternates
// (objects/info/alternates, followed five levels deep). Alternates are just
// more suppliers: what they hold is verified like everything else.
func (r *Repo) Store(a Algo, lim Limits) *Store {
	var sups []Supplier
	seen := map[string]bool{}
	var add func(dir string, depth int)
	add = func(dir string, depth int) {
		dir = filepath.Clean(dir)
		if seen[dir] || depth > 5 || len(sups) >= 32 {
			return
		}
		seen[dir] = true
		sups = append(sups, DirSupplier{dir, r.b})
		data, err := ReadRegular(r.b, filepath.Join(dir, "info", "alternates"), 1<<16, true)
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "\"") {
				continue
			}
			if !filepath.IsAbs(line) {
				line = filepath.Join(dir, line)
			}
			add(line, depth+1)
		}
	}
	add(r.ObjectsDir(), 0)
	return NewStore(a, lim, r.b, sups...)
}

func validRefName(name string) bool {
	if name != "HEAD" && !strings.HasPrefix(name, "refs/") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	// Control characters other than these are not refused here: a ref name
	// is untrusted text whoever checks it, and what prints it escapes it.
	return !strings.ContainsAny(name, "\\\x00\n ~^:?*[")
}

// Ref returns what the ref name ("HEAD" or "refs/...") says: a full object
// id, following symbolic refs. symref is the last ref followed when name is
// symbolic. A ref that does not exist gives fs.ErrNotExist (with symref set
// for a symbolic ref to a branch not yet born).
func (r *Repo) Ref(name string) (id, symref string, err error) {
	for range 6 {
		if !validRefName(name) {
			return "", symref, fmt.Errorf("invalid ref name %q", name)
		}
		dir := r.CommonDir
		if name == "HEAD" || strings.HasPrefix(name, "refs/worktree/") || strings.HasPrefix(name, "refs/bisect/") {
			dir = r.GitDir
		}
		data, err := ReadRegular(r.b, filepath.Join(dir, filepath.FromSlash(name)), 4096, true)
		if err != nil {
			id, perr := r.packedRef(name)
			if perr != nil {
				return "", symref, perr
			}
			return id, symref, nil
		}
		s := strings.TrimSpace(string(data))
		if t, ok := strings.CutPrefix(s, "ref:"); ok {
			name = strings.TrimSpace(t)
			symref = name
			continue
		}
		if _, ok := AlgoOf(s); !ok {
			return "", symref, fmt.Errorf("ref %s holds no object id", name)
		}
		return s, symref, nil
	}
	return "", symref, fmt.Errorf("ref %s: too many symbolic links", name)
}

func (r *Repo) packedRef(name string) (string, error) {
	data, err := ReadRegular(r.b, filepath.Join(r.CommonDir, "packed-refs"), 256<<20, true)
	if err != nil {
		return "", fs.ErrNotExist
	}
	for _, line := range strings.Split(string(data), "\n") {
		if id, n, ok := strings.Cut(line, " "); ok && n == name {
			if _, valid := AlgoOf(id); valid {
				return id, nil
			}
		}
	}
	return "", fs.ErrNotExist
}
