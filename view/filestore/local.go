package filestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// Local is the local disk. The zero value is ready to use.
type Local struct {
	// Poll is how often Watch looks at a file. Default 1 s.
	Poll time.Duration
	// Root, when non-empty, confines every operation to this directory tree
	// via a step-by-step O_NOFOLLOW walk anchored at an open descriptor on
	// Root. Paths or symlinks that escape Root fail with ErrOutside.
	Root string
	// OnPanic is the owner's report of a panic on Watch's goroutine (the
	// look, or the fn it was given): R100, an embedded editor's host is
	// told (embed sets it). nil: safego.Unowned. The watch goes on.
	OnPanic func(what string, r any, stack []byte)

	sys sys // nil: the operating system
}

const (
	defaultPoll = time.Second
	// smallFile: Watch hashes files up to this size on stat changes and on
	// its round-robin slow sweep; larger files rely on stat hints only.
	smallFile = 1 << 20
	ioChunk   = 1 << 20
)

func (l Local) os() sys {
	if l.sys != nil {
		return l.sys
	}
	return hostSys()
}

// ---- names ---------------------------------------------------------------

// target is a name resolved through symbolic links: a directory that is
// open, and the entry in it that holds, or would hold, the content.
type target struct {
	D      int
	dir    string
	b      string
	linked bool // the last name was a link, followed (Identity.Linked)
}

func (t target) path() string { return filepath.Join(t.dir, t.b) }

func (l Local) resolve(s sys, name string) (target, error) {
	return l.resolveHow(s, name, true)
}

// resolveHow is resolve; with follow false a link at the last name is
// not followed: the target is the link itself (an exclusive create's: a
// link there, to anything or nothing, is something at the name). Links
// in the folders on the way are followed either way.
func (l Local) resolveHow(s sys, name string, follow bool) (target, error) {
	if l.Root != "" {
		return resolveConfinedHow(s, l.Root, name, follow)
	}
	return resolveHow(s, name, follow)
}

const maxResolveHops = 40

// splitLastPOSIX splits p into (dir, base) without lexically collapsing ".."
// so intermediate symlinks are resolved by the OS before any subsequent "..".
// dir always ends with a path separator.
func splitLastPOSIX(p string) (dir, base string, ok bool) {
	slash := filepath.ToSlash(p)
	// Strip trailing slashes only to detect directory paths (e.g. "a/").
	if strings.HasSuffix(slash, "/") {
		return "", "", false
	}
	i := strings.LastIndexByte(slash, '/')
	if i < 0 {
		return "", slash, false
	}
	return filepath.FromSlash(slash[:i+1]), slash[i+1:], true
}

func splitNonEmpty(p string) []string {
	var out []string
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg != "" && seg != "." {
			out = append(out, seg)
		}
	}
	return out
}

// resolve follows symbolic links by hand, one look per hop, so a loop is
// an error after maxResolveHops hops and nothing is ever opened to find out
// what it is. A link to a file that does not exist resolves to that missing
// file: a save creates the link's target and keeps the link.
//
// Neither name nor any symlink target is lexically cleaned before resolution,
// so "a/../../x" evaluates symlink "a" before ".." as POSIX requires.
func resolve(s sys, name string) (target, error) { return resolveHow(s, name, true) }

func resolveHow(s sys, name string, follow bool) (target, error) {
	linked := false
	if strings.ContainsRune(name, 0) {
		return target{}, fmt.Errorf("%s: %w", name, syscall.EINVAL)
	}
	p := name
	if !filepath.IsAbs(p) {
		wd, err := diskguard.Getwd()
		if err != nil {
			return target{}, err
		}
		p = wd + string(filepath.Separator) + p
	}
	for range maxResolveHops {
		dir, base, ok := splitLastPOSIX(p)
		if !ok || base == "" || base == "." || base == ".." {
			return target{}, &RefusedError{Name: name, Kind: ErrNotRegular, Why: "it is a directory"}
		}
		D, err := s.OpenDir(dir)
		if err != nil {
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		st, err := s.Fstatat(D, base)
		if err == nil && st.kind == Symlink && !follow {
			return target{D: D, dir: filepath.Clean(dir), b: base}, nil // the link itself (the last name: folders open through the kernel)
		}
		if err == nil && st.kind == Symlink {
			linked = true
			l, err := s.Readlinkat(D, base)
			s.Close(D)
			if err != nil {
				return target{}, fmt.Errorf("%s: %w", name, err)
			}
			if filepath.IsAbs(l) {
				p = l
			} else {
				p = dir + l
			}
			continue
		}
		if err != nil && !errors.Is(err, syscall.ENOENT) {
			s.Close(D)
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		if err == nil && st.kind == Regular {
			base = s.Spelling(D, base)
		}
		return target{D: D, dir: filepath.Clean(dir), b: base, linked: linked}, nil
	}
	return target{}, fmt.Errorf("%s: %w", name, syscall.ELOOP)
}

type dirFrame struct {
	fd   int
	name string
}

// relFromRootPOSIX returns the portion of name beneath root without lexically
// collapsing ".." inside the workspace. It matches both exact prefixes of root
// and symlinked or case-folded prefixes (e.g. /var -> /private/var or APFS
// case-folding) by comparing directory identity against rootStat.
func relFromRootPOSIX(s sys, root string, rootStat stat, name string) (string, bool) {
	if !filepath.IsAbs(name) {
		return name, true
	}
	cleanRoot := filepath.ToSlash(filepath.Clean(root))
	slash := filepath.ToSlash(name)
	if slash == cleanRoot {
		return "", true
	}
	prefix := cleanRoot
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	if strings.HasPrefix(slash, prefix) {
		return slash[len(prefix):], true
	}
	// Walk prefixes left-to-right (stopping before any "..") to match
	// symlinked or case-folded spellings of root (e.g. /var vs /private/var).
	parts := strings.Split(strings.TrimPrefix(slash, "/"), "/")
	cur := ""
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			break
		}
		cur += "/" + part
		fd, err := s.OpenDir(cur)
		if err != nil {
			continue
		}
		st, serr := s.Fstat(fd)
		s.Close(fd)
		if serr == nil && st.sameFile(rootStat) {
			return strings.Join(parts[i+1:], "/"), true
		}
	}
	return "", false
}

// resolveConfined resolves name strictly inside root using an open directory
// descriptor stack and O_NOFOLLOW at every intermediate component. Neither
// symlink targets with ".." nor concurrent swaps of parent directories to
// symlinks can escape root.
func resolveConfined(s sys, root, name string) (target, error) {
	return resolveConfinedHow(s, root, name, true)
}

func resolveConfinedHow(s sys, root, name string, follow bool) (target, error) {
	linked := false
	if strings.ContainsRune(name, 0) {
		return target{}, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
	}
	rootFD, err := s.OpenDir(root)
	if err != nil {
		return target{}, fmt.Errorf("%s: %w", name, err)
	}
	rootStat, err := s.Fstat(rootFD)
	if err != nil {
		s.Close(rootFD)
		return target{}, fmt.Errorf("%s: %w", name, err)
	}
	rel, ok := relFromRootPOSIX(s, root, rootStat, name)
	if !ok {
		s.Close(rootFD)
		return target{}, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
	}

	stack := []dirFrame{{fd: rootFD, name: filepath.Clean(root)}}
	closeAll := func() {
		for i := len(stack) - 1; i >= 0; i-- {
			s.Close(stack[i].fd)
		}
		stack = nil
	}
	stackPath := func() string {
		parts := make([]string, len(stack))
		for i, f := range stack {
			parts[i] = f.name
		}
		return filepath.Join(parts...)
	}

	comps := splitNonEmpty(rel)
	trailingSlash := strings.HasSuffix(filepath.ToSlash(rel), "/")
	hops := 0

	for len(comps) > 0 {
		comp := comps[0]
		comps = comps[1:]
		if comp == "" || comp == "." {
			continue
		}
		if comp == ".." {
			if len(stack) == 1 {
				closeAll()
				return target{}, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
			}
			top := stack[len(stack)-1]
			s.Close(top.fd)
			stack = stack[:len(stack)-1]
			continue
		}
		cur := stack[len(stack)-1]
		st, err := s.Fstatat(cur.fd, comp)
		if err == nil && st.kind == Symlink && !follow && len(comps) == 0 && !trailingSlash {
			// the last name is a link: not followed, the link itself
			dirPath := stackPath()
			for i := 0; i < len(stack)-1; i++ {
				s.Close(stack[i].fd)
			}
			return target{D: cur.fd, dir: dirPath, b: comp}, nil
		}
		if err == nil && st.kind == Symlink {
			hops++
			if hops > maxResolveHops {
				closeAll()
				return target{}, fmt.Errorf("%s: %w", name, syscall.ELOOP)
			}
			l, rerr := s.Readlinkat(cur.fd, comp)
			if rerr != nil {
				closeAll()
				return target{}, fmt.Errorf("%s: %w", name, rerr)
			}
			lTrailing := strings.HasSuffix(filepath.ToSlash(l), "/")
			wasEmpty := len(comps) == 0
			if wasEmpty && !trailingSlash {
				linked = true
			}
			if filepath.IsAbs(l) {
				lRel, inside := relFromRootPOSIX(s, root, rootStat, l)
				if !inside {
					closeAll()
					return target{}, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
				}
				for i := len(stack) - 1; i >= 1; i-- {
					s.Close(stack[i].fd)
				}
				stack = stack[:1]
				comps = append(splitNonEmpty(lRel), comps...)
			} else {
				comps = append(splitNonEmpty(l), comps...)
			}
			if wasEmpty {
				trailingSlash = trailingSlash || lTrailing
			}
			continue
		}

		isLast := len(comps) == 0 && !trailingSlash
		if isLast {
			if err != nil && !errors.Is(err, syscall.ENOENT) {
				closeAll()
				return target{}, fmt.Errorf("%s: %w", name, err)
			}
			if err == nil && st.kind == Regular {
				comp = s.Spelling(cur.fd, comp)
			}
			dirPath := stackPath()
			for i := 0; i < len(stack)-1; i++ {
				s.Close(stack[i].fd)
			}
			return target{D: cur.fd, dir: dirPath, b: comp, linked: linked}, nil
		}

		if err != nil {
			closeAll()
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		nextFD, oerr := s.OpenDirat(cur.fd, comp)
		if errors.Is(oerr, syscall.ELOOP) || errors.Is(oerr, syscall.ENOTDIR) {
			// Directory was swapped for a symlink between Fstatat and OpenDirat
			// (Linux returns ELOOP, macOS returns ENOTDIR for O_DIRECTORY|O_NOFOLLOW
			// on a symlink): re-stat and re-evaluate comp if it is now a symlink.
			if st2, serr := s.Fstatat(cur.fd, comp); serr == nil && st2.kind == Symlink {
				hops++
				if hops > maxResolveHops {
					closeAll()
					return target{}, fmt.Errorf("%s: %w", name, syscall.ELOOP)
				}
				comps = append([]string{comp}, comps...)
				continue
			}
		}
		if oerr != nil {
			closeAll()
			return target{}, fmt.Errorf("%s: %w", name, oerr)
		}
		stack = append(stack, dirFrame{fd: nextFD, name: comp})
	}

	closeAll()
	return target{}, &RefusedError{Name: name, Kind: ErrNotRegular, Why: "it is a directory"}
}

// resolveConfinedDir resolves name to an open directory descriptor strictly
// inside root using O_NOFOLLOW at every component.
func resolveConfinedDir(s sys, root, name string) (int, error) {
	if strings.ContainsRune(name, 0) {
		return -1, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
	}
	rootFD, err := s.OpenDir(root)
	if err != nil {
		return -1, fmt.Errorf("%s: %w", name, err)
	}
	rootStat, err := s.Fstat(rootFD)
	if err != nil {
		s.Close(rootFD)
		return -1, fmt.Errorf("%s: %w", name, err)
	}
	rel, ok := relFromRootPOSIX(s, root, rootStat, name)
	if !ok {
		s.Close(rootFD)
		return -1, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
	}
	stack := []dirFrame{{fd: rootFD, name: filepath.Clean(root)}}
	closeAll := func() {
		for i := len(stack) - 1; i >= 0; i-- {
			s.Close(stack[i].fd)
		}
		stack = nil
	}
	comps := splitNonEmpty(rel)
	hops := 0
	for len(comps) > 0 {
		comp := comps[0]
		comps = comps[1:]
		if comp == "" || comp == "." {
			continue
		}
		if comp == ".." {
			if len(stack) == 1 {
				closeAll()
				return -1, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
			}
			top := stack[len(stack)-1]
			s.Close(top.fd)
			stack = stack[:len(stack)-1]
			continue
		}
		cur := stack[len(stack)-1]
		st, err := s.Fstatat(cur.fd, comp)
		if err == nil && st.kind == Symlink {
			hops++
			if hops > maxResolveHops {
				closeAll()
				return -1, fmt.Errorf("%s: %w", name, syscall.ELOOP)
			}
			l, rerr := s.Readlinkat(cur.fd, comp)
			if rerr != nil {
				closeAll()
				return -1, fmt.Errorf("%s: %w", name, rerr)
			}
			if filepath.IsAbs(l) {
				lRel, inside := relFromRootPOSIX(s, root, rootStat, l)
				if !inside {
					closeAll()
					return -1, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
				}
				for i := len(stack) - 1; i >= 1; i-- {
					s.Close(stack[i].fd)
				}
				stack = stack[:1]
				comps = append(splitNonEmpty(lRel), comps...)
			} else {
				comps = append(splitNonEmpty(l), comps...)
			}
			continue
		}
		if err != nil {
			closeAll()
			return -1, fmt.Errorf("%s: %w", name, err)
		}
		nextFD, oerr := s.OpenDirat(cur.fd, comp)
		if errors.Is(oerr, syscall.ELOOP) || errors.Is(oerr, syscall.ENOTDIR) {
			if st2, serr := s.Fstatat(cur.fd, comp); serr == nil && st2.kind == Symlink {
				hops++
				if hops > maxResolveHops {
					closeAll()
					return -1, fmt.Errorf("%s: %w", name, syscall.ELOOP)
				}
				comps = append([]string{comp}, comps...)
				continue
			}
		}
		if oerr != nil {
			closeAll()
			return -1, fmt.Errorf("%s: %w", name, oerr)
		}
		stack = append(stack, dirFrame{fd: nextFD, name: comp})
	}
	dirFD := stack[len(stack)-1].fd
	for i := 0; i < len(stack)-1; i++ {
		s.Close(stack[i].fd)
	}
	return dirFD, nil
}

// ReadDir lists entries of directory name. When l.Root is set, name is opened
// via a step-by-step O_NOFOLLOW walk confined to l.Root.
func (l Local) ReadDir(name string) ([]fs.DirEntry, error) {
	if l.Root == "" {
		return diskguard.ReadDir(name)
	}
	fd, err := resolveConfinedDir(l.os(), l.Root, name)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	return f.ReadDir(-1)
}

// IsDir reports whether name resolves to a directory (confined to l.Root when
// set). Returns false on any error or confinement refusal.
func (l Local) IsDir(name string) bool {
	if l.Root == "" {
		fi, err := diskguard.Stat(name)
		return err == nil && fi.IsDir()
	}
	fd, err := resolveConfinedDir(l.os(), l.Root, name)
	if err != nil {
		return false
	}
	l.os().Close(fd)
	return true
}

// A save's temporary file sits beside its target:
//
//	.dtsave-<name16>-<rand8>
//
// name16 is a hash of the entry's spelling, so RemoveLeftovers finds the
// files of one target only. Files of earlier versions carried more fields
// after name16 and are found alike.
const tempPrefix = ".dtsave-"

func nameKey(b string) string {
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:8])
}

func tempName(b string, r uint32) string {
	return fmt.Sprintf("%s%s-%08x", tempPrefix, nameKey(b), r)
}

// ---- reading -------------------------------------------------------------

func identityOf(st stat) Identity {
	return Identity{
		Exists: true, Size: st.size, ModTime: time.Unix(0, st.mtime), Mode: fs.FileMode(st.mode & 0o777),
		Kind: st.kind, Dev: st.dev, Ino: st.ino, ChangeTime: time.Unix(0, st.ctime),
		Bits: st.mode, UID: st.uid, GID: st.gid, Flags: st.flags, Nlink: st.nlink,
	}
}

func hashedIdentity(st stat, h Hash) Identity {
	id := identityOf(st)
	id.Hash, id.Hashed = h, true
	return id
}

// readFd reads the regular file behind fd to its end and hashes it. The
// look before and the look after must agree, so the bytes, the hash and
// the returned stat belong together; three tries, then ErrTorn.
func readFd(ctx context.Context, s sys, fd int, keep bool) (data []byte, h Hash, st stat, err error) {
	for range 3 {
		st1, err := s.Fstat(fd)
		if err != nil {
			return nil, h, st, err
		}
		if st1.kind != Regular {
			return nil, h, st, &RefusedError{Kind: ErrNotRegular, Why: "it is " + st1.kind.String()}
		}
		hh := sha256.New()
		chunk := int64(ioChunk)
		if !keep {
			chunk = 32 << 10
		}
		buf := make([]byte, min(max(st1.size+1, 512), chunk))
		data = data[:0]
		var off int64
		for {
			if err := ctx.Err(); err != nil {
				return nil, h, st, err
			}
			n, err := s.Pread(fd, buf, off)
			if err != nil {
				return nil, h, st, err
			}
			if n == 0 {
				break
			}
			hh.Write(buf[:n])
			if keep {
				data = append(data, buf[:n]...)
			}
			off += int64(n)
		}
		st2, err := s.Fstat(fd)
		if err != nil {
			return nil, h, st, err
		}
		if st1 == st2 && off == st2.size {
			hh.Sum(h[:0])
			return data, h, st2, nil
		}
	}
	return nil, h, st, ErrTorn
}

func writeAll(s sys, fd int, data []byte) error {
	var off int64
	for len(data) > 0 {
		n, err := s.Pwrite(fd, data[:min(len(data), ioChunk)], off)
		if err != nil {
			return err
		}
		if n == 0 {
			return syscall.EIO
		}
		data, off = data[n:], off+int64(n)
	}
	return nil
}

// openRegular opens the entry for reading only after a look said it is a
// regular file, and checks that what was opened is that file.
func openRegular(s sys, t target, name string) (fd int, st stat, err error) {
	st, err = s.Fstatat(t.D, name)
	if err != nil {
		return -1, st, err
	}
	if st.kind != Regular {
		return -1, st, &RefusedError{Kind: ErrNotRegular, Why: "it is " + st.kind.String()}
	}
	fd, err = s.Openat(t.D, name, openRead, 0)
	if err != nil {
		return -1, st, err
	}
	fst, err := s.Fstat(fd)
	if err != nil || fst.kind != Regular || !fst.sameFile(st) {
		s.Close(fd)
		if err == nil {
			err = &ChangedError{Note: "replaced while it was opened"}
		}
		return -1, st, err
	}
	return fd, st, nil
}

func named(name string, err error) error {
	switch e := err.(type) {
	case *RefusedError:
		if e.Name == "" {
			e.Name = name
		}
		return e
	case *ChangedError:
		if e.Name == "" {
			e.Name = name
		}
		return e
	}
	return fmt.Errorf("%s: %w", name, err)
}

// Read returns the bytes of name and their identity. The kind is looked at
// before anything is opened, the open never blocks, and what was opened is
// checked again: a FIFO, socket, device or directory is ErrNotRegular.
//
// R109: with an At in ctx (WithAt) the file is read through its held
// directory and name, name used only in messages; with a Binder in ctx
// (Bind) the directory this read resolved is held and bound.
func (l Local) Read(ctx context.Context, name string) ([]byte, Identity, error) {
	s := l.os()
	if a, ok := atFrom(ctx); ok {
		if !a.Acquire() {
			return nil, Identity{}, named(name, errReleased)
		}
		defer a.Release()
		return l.readAt(ctx, s, a.target(), name)
	}
	var t target
	var err error
	if noLinksFrom(ctx) {
		t, err = l.resolveNoLinks(s, name)
	} else {
		t, err = l.resolve(s, name)
	}
	if err != nil {
		if errors.Is(err, syscall.ENOENT) { // no such directory: no such file
			if b := binderFrom(ctx); b != nil {
				b.set(At{}, named(name, ErrNoFolder))
			}
			return nil, Identity{}, nil
		}
		return nil, Identity{}, err
	}
	data, id, err := l.readAt(ctx, s, t, name)
	id.Linked = err == nil && t.linked
	if b := binderFrom(ctx); b != nil && err == nil {
		b.set(l.holdAt(s, t))
	} else {
		s.Close(t.D)
	}
	return data, id, err
}

// errReleased: an At whose directory was released (its document closed).
var errReleased = errors.New("the folder handle was released")

// holdAt holds t's directory (taking over t.D) as an At.
func (l Local) holdAt(s sys, t target) (At, error) {
	d, err := l.hold(s, t)
	if err != nil {
		return At{}, err
	}
	return At{Dir: d, Base: t.b}, nil
}

func (l Local) readAt(ctx context.Context, s sys, t target, name string) ([]byte, Identity, error) {
	at, _ := l.entryOf(s, t) // zero if the folder cannot be looked at: nothing to check later
	for range 3 {
		fd, _, err := openRegular(s, t, t.b)
		if errors.Is(err, syscall.ENOENT) {
			return nil, Identity{Entry: at}, nil
		}
		if errors.Is(err, ErrChanged) || errors.Is(err, syscall.ELOOP) {
			continue // replaced between the look and the open: look again
		}
		if err != nil {
			return nil, Identity{}, named(name, err)
		}
		data, h, st, err := readFd(ctx, s, fd, true)
		s.Close(fd)
		if err != nil {
			return nil, Identity{}, named(name, err)
		}
		if data == nil {
			data = []byte{}
		}
		id := hashedIdentity(st, h)
		id.Entry = at
		return data, id, nil
	}
	return nil, Identity{}, named(name, ErrTorn)
}

func canStatPath(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if name[len(name)-1] == '/' || strings.HasSuffix(name, "/.") || strings.HasSuffix(name, "/..") {
		return false
	}
	return true
}

// Stat returns hints only. A missing file is not an error.
func (l Local) Stat(ctx context.Context, name string) (Identity, error) {
	s := l.os()
	var t target
	if a, ok := atFrom(ctx); ok {
		if !a.Acquire() {
			return Identity{}, named(name, errReleased)
		}
		defer a.Release()
		t = a.target()
	} else {
		if l.Root == "" && canStatPath(name) {
			if ps, ok := s.(pathStatter); ok {
				st, err := ps.StatPath(name)
				if !errors.Is(err, errors.ErrUnsupported) {
					if errors.Is(err, syscall.ENOENT) {
						return Identity{}, nil
					}
					if err != nil {
						return Identity{}, named(name, err)
					}
					if st.kind != Regular {
						return Identity{}, &RefusedError{Name: name, Kind: ErrNotRegular, Why: "it is " + st.kind.String()}
					}
					return identityOf(st), nil
				}
			}
		}
		var err error
		t, err = l.resolve(s, name)
		if err != nil {
			if errors.Is(err, syscall.ENOENT) {
				return Identity{}, nil
			}
			return Identity{}, err
		}
		defer s.Close(t.D)
	}
	st, err := s.Fstatat(t.D, t.b)
	if errors.Is(err, syscall.ENOENT) {
		return Identity{}, nil
	}
	if err != nil {
		return Identity{}, named(name, err)
	}
	if st.kind != Regular {
		return Identity{}, &RefusedError{Name: name, Kind: ErrNotRegular, Why: "it is " + st.kind.String()}
	}
	return identityOf(st), nil
}

// ---- one save at a time per file, within one process ---------------------

type lockKey struct {
	s        sys
	dev, ino uint64
	b        string
}

var pathLocks = struct {
	mu sync.Mutex
	m  map[lockKey]*pathLock
}{m: map[lockKey]*pathLock{}}

type pathLock struct {
	mu sync.Mutex
	n  int
}

// lockTarget serialises Replace and RemoveLeftovers on one entry of one
// directory within this process. Other processes are not held off by it:
// a running save of another kaagaz holds its temporary file locked
// (TryLock), and RemoveLeftovers leaves a locked file alone.
func lockTarget(s sys, t target) (unlock func(), dir Entry, err error) {
	ds, err := s.Fstat(t.D)
	if err != nil {
		return nil, Entry{}, err
	}
	dir = Entry{Dev: ds.dev, Ino: ds.ino, Name: t.b}
	k := lockKey{s, ds.dev, ds.ino, t.b}
	pathLocks.mu.Lock()
	pl := pathLocks.m[k]
	if pl == nil {
		pl = &pathLock{}
		pathLocks.m[k] = pl
	}
	pl.n++
	pathLocks.mu.Unlock()
	pl.mu.Lock()
	return func() {
		pl.mu.Unlock()
		pathLocks.mu.Lock()
		if pl.n--; pl.n == 0 {
			delete(pathLocks.m, k)
		}
		pathLocks.mu.Unlock()
	}, dir, nil
}

// ---- Replace -------------------------------------------------------------

// Replace puts content under name if the name still holds what expect
// says, through symbolic links (R39: the person's text, written
// atomically, conditional on what they were shown).
//
// Promises:
//
//   - After a kill or a power loss at any point the name holds entirely the
//     old or entirely the new content (not on the Overwrite route, which
//     says so).
//   - No completed step is undone: nothing is renamed back or restored.
//   - A refusal changed nothing under the name and says why.
//   - A killed save is not recovered (R43): the temporary file it leaves is
//     deleted by RemoveLeftovers at the next open, never offered as text.
//
// Route. The new content goes to ".dtsave-…" beside the target (on APFS a
// clone of the target, so that attributes, ACL and creation time come
// along; elsewhere they are copied), is synced, the file under the name is
// hashed once more and looked at, and one rename commits. A writer that
// changes the file between that last look and the rename, or writes
// through a descriptor it opened before, loses those bytes: accepted by
// R39 (an agent re-reads and retries). The name holding nothing: an
// exclusive rename, so a file that appeared is ErrChanged.
//
// A file that cannot be replaced (other hard links, another owner, a
// directory that cannot be written, an ACL or flag that forbids it) is
// refused with ErrNeedsOverwrite. With Options.Overwrite its bytes are
// overwritten in place instead: the file is hashed once more through the
// descriptor used for writing, overwritten, truncated, synced and read
// back. A failure after the first byte is ErrDamaged; no copy is kept.
//
// After the commit the directory is synced (Result.Durable) and the new
// file is read back through our descriptor: only if it still holds the
// new content are its hints returned; otherwise Result.ChangedSince.
func (l Local) Replace(ctx context.Context, name string, expect Expect, new Hash, content []byte, opt Options) (Result, error) {
	if sha256.Sum256(content) != new {
		return Result{}, named(name, ErrContentMismatch)
	}
	s := l.os()
	var t target
	bind := binderFrom(ctx)
	if a, ok := atFrom(ctx); ok {
		// R109: through the held directory; name is for messages only.
		if !a.Acquire() {
			return Result{}, named(name, errReleased)
		}
		defer a.Release()
		t, bind = a.target(), nil
	} else {
		var err error
		t, err = l.resolveHow(s, name, !expect.Exclusive) // an exclusive create never follows a link at the name
		if err != nil && expect.Exclusive && l.Root == "" && errors.Is(err, syscall.ENOENT) {
			t, err = makeFolders(s, name) // its folder is gone: made, as a save into a new folder
		}
		if err != nil {
			return Result{}, err
		}
		D := t.D
		defer func() {
			if D >= 0 {
				s.Close(D)
			}
		}()
		if bind != nil { // the file created where a read found no folder
			defer func() {
				b := bind
				if b == nil {
					return
				}
				b.set(l.holdAt(s, t))
				D = -1
			}()
		}
	}
	unlock, at, err := lockTarget(s, t)
	if err != nil {
		return Result{}, named(name, err)
	}
	defer unlock()
	// The directory entry the caller read: the folder's (dev, inode) and
	// the name, from the descriptor every step below goes through (the
	// rename included), so a link retargeted after this check changes
	// nothing of where it writes. No system call more than before: the
	// lock's look at the folder is the check's.
	if !expect.Entry.IsZero() && !at.Same(expect.Entry) {
		return Result{}, &RefusedError{Name: name, Kind: ErrOtherFile, Why: "it was " + expect.Entry.Path + ", now " + l.realPath(t)}
	}
	var res Result
	if expect.Exclusive {
		res, err = l.exclusive(ctx, s, t, name, new, content)
	} else {
		res, err = l.replace(ctx, s, t, expect, new, content, opt)
	}
	if err != nil {
		bind = nil
		return Result{}, named(name, err)
	}
	if res.Now.Exists {
		at.Path = expect.Entry.Path
		if at.Path == "" {
			at.Path = l.realPath(t)
		}
		res.Now.Entry = at
	}
	return res, nil
}

// CreatesExclusively: Local creates with Expect.Exclusive by an exclusive
// rename (renamex_np RENAME_EXCL, renameat2 RENAME_NOREPLACE) and refuses
// on a volume without one.
func (Local) CreatesExclusively() bool { return true }

// resolveNoLinks resolves name by path with no link followed anywhere:
// from the root (or Root) each folder is opened by openat with O_NOFOLLOW,
// and the last name is looked at without following. A link on the way or
// at the name, or a "..", refuses (ErrOtherFile); a folder missing is
// ENOENT.
func (l Local) resolveNoLinks(s sys, name string) (target, error) {
	if strings.ContainsRune(name, 0) {
		return target{}, fmt.Errorf("%s: %w", name, syscall.EINVAL)
	}
	other := func(why string) error { return &RefusedError{Name: name, Kind: ErrOtherFile, Why: why} }
	p := name
	if !filepath.IsAbs(p) {
		wd, err := diskguard.Getwd()
		if err != nil {
			return target{}, err
		}
		p = wd + string(filepath.Separator) + p
	}
	start, rel := string(filepath.Separator), p
	if l.Root != "" {
		rootFD, err := s.OpenDir(l.Root)
		if err != nil {
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		rootStat, err := s.Fstat(rootFD)
		s.Close(rootFD)
		if err != nil {
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		r, ok := relFromRootPOSIX(s, l.Root, rootStat, p)
		if !ok {
			return target{}, &RefusedError{Name: name, Kind: ErrOutside, Why: "outside workspace"}
		}
		start, rel = l.Root, r
	}
	if strings.HasSuffix(filepath.ToSlash(rel), "/") {
		return target{}, &RefusedError{Name: name, Kind: ErrNotRegular, Why: "it is a directory"}
	}
	comps := splitNonEmpty(rel)
	if len(comps) == 0 {
		return target{}, &RefusedError{Name: name, Kind: ErrNotRegular, Why: "it is a directory"}
	}
	D, err := s.OpenDir(start)
	if err != nil {
		return target{}, fmt.Errorf("%s: %w", name, err)
	}
	dir := filepath.Clean(start)
	for _, c := range comps[:len(comps)-1] {
		if c == ".." {
			s.Close(D)
			return target{}, other("a \"..\" on the way")
		}
		nd, err := s.OpenDirat(D, c)
		s.Close(D)
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
			return target{}, other("a link or a file on the way: " + c)
		}
		if err != nil {
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		D, dir = nd, filepath.Join(dir, c)
	}
	b := comps[len(comps)-1]
	if b == ".." {
		s.Close(D)
		return target{}, other("a \"..\" at the name")
	}
	st, err := s.Fstatat(D, b)
	if err == nil && st.kind == Symlink {
		s.Close(D)
		return target{}, other("a symbolic link is at the name")
	}
	if err == nil && st.kind == Regular {
		b = s.Spelling(D, b)
	}
	return target{D: D, dir: dir, b: b}, nil
}

// mkdirer is a sys that can make a folder (realSys; a test's sys may not:
// makeFolders then makes none).
type mkdirer interface {
	Mkdirat(dirfd int, name string, perm uint32) error
}

// makeFolders makes the folders missing on the way to name, for an
// exclusive create, and returns the last one open as its target. From the
// nearest folder that opens (links on the way followed, as every save
// does), each missing one is made by mkdirat and opened by openat with
// O_NOFOLLOW: a folder this save made that is swapped for a link before
// the create is never followed (ErrOtherFile).
func makeFolders(s sys, name string) (target, error) {
	mk, ok := s.(mkdirer)
	if !ok {
		return target{}, fmt.Errorf("%s: %w", name, syscall.ENOENT)
	}
	p := name
	if !filepath.IsAbs(p) {
		wd, err := diskguard.Getwd()
		if err != nil {
			return target{}, err
		}
		p = wd + string(filepath.Separator) + p
	}
	dir, base, ok := splitLastPOSIX(p)
	if !ok || base == "" || base == "." || base == ".." {
		return target{}, &RefusedError{Name: name, Kind: ErrNotRegular, Why: "it is a directory"}
	}
	cur := strings.TrimRight(filepath.ToSlash(dir), "/")
	var missing []string
	D := -1
	for D < 0 {
		fd, err := s.OpenDir(filepath.FromSlash(cur + "/"))
		if err == nil {
			D = fd
			break
		}
		if !errors.Is(err, syscall.ENOENT) {
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		i := strings.LastIndexByte(cur, '/')
		if i < 0 {
			return target{}, fmt.Errorf("%s: %w", name, syscall.ENOENT)
		}
		switch c := cur[i+1:]; c {
		case "..":
			return target{}, fmt.Errorf("%s: %w", name, syscall.ENOENT)
		case "", ".":
		default:
			missing = append([]string{c}, missing...)
		}
		cur = cur[:i]
	}
	for _, c := range missing {
		if err := mk.Mkdirat(D, c, 0o755); err != nil && !errors.Is(err, syscall.EEXIST) {
			s.Close(D)
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		nd, err := s.OpenDirat(D, c)
		s.Close(D)
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
			return target{}, &RefusedError{Name: name, Kind: ErrOtherFile, Why: "a folder on the way is not a folder any more"}
		}
		if err != nil {
			return target{}, fmt.Errorf("%s: %w", name, err)
		}
		D = nd
	}
	return target{D: D, dir: filepath.Clean(filepath.FromSlash(cur + "/" + strings.Join(missing, "/"))), b: base}, nil
}

// exclusive is Replace with Expect.Exclusive, under lockTarget: nothing
// may be at the name, a link included (Fstatat never follows one), and the
// commit is the exclusive rename alone, so a file or link that appears
// after the look makes the rename fail and nothing is written.
func (l Local) exclusive(ctx context.Context, s sys, t target, name string, new Hash, content []byte) (Result, error) {
	other := func(why string) error { return &RefusedError{Name: name, Kind: ErrOtherFile, Why: why} }
	if _, err := s.Fstatat(t.D, t.b); err == nil {
		return Result{}, other("something is at the name")
	} else if !errors.Is(err, syscall.ENOENT) {
		return Result{}, err
	}
	vol, err := s.Fstatfs(t.D)
	if err != nil {
		return Result{}, err
	}
	if !vol.excl {
		return Result{}, other("this volume cannot create a file exclusively")
	}
	vol.strict = true
	res, err := l.create(ctx, s, t, vol, Expect{Absent: true}, new, content)
	if errors.Is(err, ErrChanged) || errors.Is(err, ErrNotRegular) {
		return Result{}, other("something appeared at the name")
	}
	return res, err
}

// entryOf is the directory entry t names: its open folder's (dev, inode),
// the name in it, the real path.
func (l Local) entryOf(s sys, t target) (Entry, error) {
	ds, err := s.Fstat(t.D)
	if err != nil {
		return Entry{}, err
	}
	return Entry{Dev: ds.dev, Ino: ds.ino, Name: t.b, Path: l.realPath(t)}, nil
}

// realPath is t's path with every link resolved (for what is said and
// recorded; the check is the folder's (dev, inode) and the name). On the
// operating system's disk only; t's own path otherwise (a test's).
func (l Local) realPath(t target) string {
	if l.sys != nil {
		return t.path()
	}
	d, err := diskguard.EvalSymlinks(t.dir)
	if err != nil {
		return t.path()
	}
	return filepath.Join(d, t.b)
}

func refuse(kind error, why string, err error) error {
	return &RefusedError{Kind: kind, Why: why, Err: err}
}

func noSpace(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) || errors.Is(err, syscall.EFBIG)
}

func denied(err error) bool {
	return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS)
}

func noSuchCall(err error) bool {
	return errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOSYS)
}

// ownTemp is a temporary file of this call: its name and the inode behind
// our descriptor. Nothing is ever removed under the name unless it is
// still that inode.
type ownTemp struct {
	dirfd int
	name  string
	fd    int
	st    stat
}

// remove deletes our temporary file. If it inherited an ACL or a flag that
// forbids deleting (a clone does), those are cleared on our own file first.
func (o *ownTemp) remove(s sys) {
	if o.name == "" {
		return
	}
	if st, err := s.Fstatat(o.dirfd, o.name); err != nil || !st.sameFile(o.st) {
		return // gone, or no longer ours: not ours to delete
	}
	err := s.Unlinkat(o.dirfd, o.name, o.st)
	if err == nil || !denied(err) {
		return
	}
	fd := o.fd
	if fd < 0 { // no descriptor yet (a clone): open it, and check it is the file we mean
		var err error
		if fd, err = s.Openat(o.dirfd, o.name, openRead, 0); err != nil {
			return
		}
		defer s.Close(fd)
		if st, err := s.Fstat(fd); err != nil || !st.sameFile(o.st) {
			return
		}
	}
	if s.Unprotect(fd) == nil {
		s.Unlinkat(o.dirfd, o.name, o.st)
	}
}

// changed is the refusal "the name no longer holds what was shown".
func changed(st stat, err error) error {
	switch {
	case errors.Is(err, syscall.ENOENT):
		return &ChangedError{Note: "it was deleted"}
	case err != nil:
		return err
	}
	return &ChangedError{Now: identityOf(st), Note: "it changed during the save"}
}
func (l Local) replace(ctx context.Context, s sys, t target, expect Expect, new Hash, content []byte, opt Options) (res Result, err error) {
	vol, err := s.Fstatfs(t.D)
	if err != nil {
		return res, err
	}
	// What is there, and may it be read: the kind first, then a
	// descriptor, then the hash through that descriptor.
	F, st0, err := openRegular(s, t, t.b)
	switch {
	case errors.Is(err, syscall.ENOENT):
		return l.create(ctx, s, t, vol, expect, new, content)
	case errors.Is(err, syscall.EACCES):
		return res, refuse(ErrUnreadable, fmt.Sprintf("mode %04o: a change by another program could not be noticed", st0.mode&0o777), nil)
	case errors.Is(err, syscall.ELOOP):
		return res, &ChangedError{Note: "it became a symbolic link"}
	case err != nil:
		return res, err
	}
	defer s.Close(F)
	_, cur, stF, err := readFd(ctx, s, F, false)
	if err != nil {
		return res, err
	}
	if cur == new {
		// Already there (a retry, or a save of unchanged text). Nothing is
		// written, but "saved" must be as durable as any save.
		f1, e1 := s.FullSync(F)
		f2, e2 := s.FullSync(t.D)
		return Result{Now: hashedIdentity(stF, cur), How: Already, Durable: e1 == nil && e2 == nil && f1 && f2}, nil
	}
	if expect.Absent || cur != expect.Hash {
		return res, &ChangedError{Now: hashedIdentity(stF, cur)}
	}
	// May the user write it? Never worked around.
	switch {
	case vol.readOnly:
		return res, refuse(ErrReadOnly, "read-only volume", nil)
	case st0.flags&immutableFlags != 0:
		return res, refuse(ErrReadOnly, "locked", nil)
	}
	if err := s.Faccessat(t.D, t.b); err != nil {
		switch {
		case denied(err):
			return res, refuse(ErrReadOnly, fmt.Sprintf("mode %04o", st0.mode&0o777), nil)
		case errors.Is(err, syscall.ENOENT):
			return res, &ChangedError{Note: "it was deleted"}
		}
		return res, err
	}
	// Can it be replaced by another file without losing something?
	why := ""
	switch {
	case st0.nlink > 1:
		why = "it has other hard links, which a replacement would break"
	case st0.uid != s.Euid():
		why = "it belongs to another user"
	case s.Faccessat(t.D, ".") != nil:
		why = "its directory cannot be written"
	}
	irreplaceable := func(why string) (Result, error) {
		if opt.Overwrite {
			return l.overwrite(ctx, s, t, st0, expect, new, content)
		}
		return res, refuse(ErrNeedsOverwrite, why, nil)
	}
	if why != "" {
		return irreplaceable(why)
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}

	// The temporary file: ours from here until the commit.
	tmp := ownTemp{dirfd: t.D, fd: -1}
	cloned := false
	for try := 0; ; try++ {
		tw := tempName(t.b, s.Rand())
		if vol.clone {
			err = s.Cloneat(F, t.D, tw) // of the file we hashed, by descriptor: never of a newcomer
			if noSuchCall(err) {
				vol.clone = false
			}
		}
		if !vol.clone {
			tmp.fd, err = s.Openat(t.D, tw, openCreate, 0o600)
		}
		if errors.Is(err, syscall.EEXIST) && try < 8 {
			continue
		}
		switch {
		case err == nil:
		case noSpace(err):
			return res, refuse(ErrNoSpace, "", err)
		case denied(err):
			return irreplaceable("its directory cannot be written")
		case errors.Is(err, syscall.ENOENT):
			return res, &ChangedError{Note: "it was deleted"}
		default:
			return res, err
		}
		tmp.name = tw
		break
	}
	if vol.clone {
		// A clone returns no descriptor for the new file. Bind the name to
		// one: a new file of its own with the target's creation time and
		// one name, and the descriptor must be that file. If the name does
		// not hold what we hashed any more, this is a refusal, and the
		// clone is removed if it is provably ours.
		cloned = true
		cs, cerr := s.Fstatat(t.D, tmp.name)
		ours := cerr == nil && cs.kind == Regular && cs.nlink == 1 && cs.btime == st0.btime && !cs.sameFile(st0)
		if st1, err := s.Fstatat(t.D, t.b); err != nil || st1 != st0 {
			if ours {
				tmp.st = cs
				tmp.remove(s)
			}
			return res, changed(st1, err)
		}
		if !ours {
			return res, fmt.Errorf("the temporary file %s was replaced by another program; nothing was saved", tmp.name)
		}
		tmp.st = cs
		tmp.fd, err = s.Openat(t.D, tmp.name, openReadWrite, 0)
		if err != nil {
			// The clone inherited a flag set since our look, or was taken
			// away. It is ours by the checks above: remove it if we can.
			tmp.fd = -1
			tmp.remove(s)
			if denied(err) {
				return res, refuse(ErrReadOnly, "locked", err)
			}
			return res, err
		}
	}
	T := tmp.fd
	defer s.Close(T)
	ts, err := s.Fstat(T)
	if err != nil || ts.kind != Regular || ts.nlink != 1 || (cloned && !ts.sameFile(tmp.st)) {
		if !cloned {
			tmp.st = ts
			tmp.remove(s)
		}
		return res, fmt.Errorf("the temporary file %s was replaced by another program; nothing was saved", tmp.name)
	}
	tmp.st = ts
	fail := func(err error) (Result, error) {
		tmp.remove(s)
		return Result{}, err
	}
	// Held while the save runs: another kaagaz's RemoveLeftovers leaves it
	// alone.
	s.TryLock(T, false)

	// Content, then attributes (writing clears set-id bits), then sync.
	if cloned {
		err = s.Ftruncate(T, 0)
	}
	if err == nil {
		err = writeAll(s, T, content)
	}
	if err != nil {
		if noSpace(err) {
			return fail(refuse(ErrNoSpace, "", err))
		}
		return fail(err)
	}
	if !cloned {
		x, err := s.Xattrs(F)
		if err == nil {
			err = s.SetAttrs(T, x, st0.flags)
		}
		if err != nil {
			tmp.remove(s)
			return irreplaceable("its attributes cannot be given to a replacement")
		}
	}
	if ts.gid != st0.gid {
		if err := s.Fchgrp(T, st0.gid); err != nil {
			tmp.remove(s)
			return irreplaceable("its group cannot be given to a replacement")
		}
	}
	if err := s.Fchmod(T, st0.mode); err != nil {
		return fail(err)
	}
	ts, err = s.Fstat(T)
	if err != nil {
		return fail(err)
	}
	if ts.mode != st0.mode || ts.uid != st0.uid || ts.gid != st0.gid || ts.flags != st0.flags {
		tmp.remove(s)
		return irreplaceable("its mode, owner or flags cannot be given to a replacement")
	}
	full, err := s.FullSync(T)
	if err != nil {
		return fail(err)
	}

	// Last look, as late as possible: the hash through the descriptor,
	// then the name and the descriptor once more.
	if _, h, _, err := readFd(ctx, s, F, false); err != nil {
		return fail(err)
	} else if h != expect.Hash {
		return fail(&ChangedError{Note: "it changed during the save"})
	}
	if st1, err := s.Fstatat(t.D, t.b); err != nil || st1 != st0 {
		return fail(changed(st1, err))
	}
	if stF1, err := s.Fstat(F); err != nil || stF1 != stF {
		return fail(changed(stF1, err))
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}

	// COMMIT: one rename. Before it the name holds the old content, after
	// it the new; the old file goes with it. Nothing below undoes it.
	err = s.Renameat(t.D, tmp.name, t.b, renamePlain)
	switch {
	case err == nil:
	case errors.Is(err, syscall.ENOENT):
		if _, e := s.Fstatat(t.D, t.b); errors.Is(e, syscall.ENOENT) {
			return fail(&ChangedError{Note: "it was deleted"})
		}
		return fail(fmt.Errorf("the temporary file %s was removed by another program; nothing was saved", tmp.name))
	case denied(err):
		tmp.remove(s)
		return irreplaceable("an access rule or a flag forbids replacing it")
	case errors.Is(err, syscall.EISDIR) || errors.Is(err, syscall.ENOTDIR):
		return fail(refuse(ErrNotRegular, "it became a directory", nil))
	default:
		return fail(err)
	}
	res.How = Renamed
	f2, e2 := s.FullSync(t.D)
	res.Durable = full && f2 && e2 == nil
	l.readBack(context.Background(), s, t, T, ts, new, &res)
	return res, nil
}

// complete renames a temporary file onto a name that must be free. A
// volume that answers "no such call" to the exclusive rename gets the
// plain rename after a look that the name is free (the gap between the
// two is stated at create).
func (l Local) complete(s sys, D int, from, to string, how renameHow, strict bool) error {
	err := s.Renameat(D, from, to, how)
	if how == renameExcl && noSuchCall(err) && strict {
		return syscall.EEXIST // no look-then-rename for an exclusive create: refused
	}
	if how == renameExcl && noSuchCall(err) {
		if _, e := s.Fstatat(D, to); errors.Is(e, syscall.ENOENT) {
			err = s.Renameat(D, from, to, renamePlain)
		} else if e == nil {
			err = syscall.EEXIST
		}
	}
	return err
}

// readBack reads the file we put under the name through our descriptor
// and returns its hints only together with proof of the content they
// belong to. A write by another program after the commit makes the hash
// differ, or the name hold another inode: then the result says
// ChangedSince and the caller reads the disk.
func (l Local) readBack(ctx context.Context, s sys, t target, T int, own stat, new Hash, res *Result) {
	_, h, hst, e1 := readFd(ctx, s, T, false)
	bs, e2 := s.Fstatat(t.D, t.b)
	if e1 == nil && e2 == nil && h == new && bs == hst && bs.sameFile(own) {
		res.Now = hashedIdentity(hst, h)
		return
	}
	res.ChangedSince = true
	if e2 == nil {
		res.Now = identityOf(bs)
	}
}

// create: the name held nothing. A file that appears under it before the
// commit is ErrChanged; on a volume without an exclusive rename, one that
// appears between the last look and the rename is replaced.
func (l Local) create(ctx context.Context, s sys, t target, vol volume, expect Expect, new Hash, content []byte) (res Result, err error) {
	if !expect.Absent {
		return res, &ChangedError{Note: "it was deleted"}
	}
	if vol.readOnly {
		return res, refuse(ErrReadOnly, "read-only volume", nil)
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	tmp := ownTemp{dirfd: t.D, fd: -1}
	for try := 0; ; try++ {
		tw := tempName(t.b, s.Rand())
		tmp.fd, err = s.Openat(t.D, tw, openCreate, 0o666)
		if errors.Is(err, syscall.EEXIST) && try < 8 {
			continue
		}
		switch {
		case err == nil:
		case noSpace(err):
			return res, refuse(ErrNoSpace, "", err)
		case denied(err):
			return res, refuse(ErrReadOnly, "its directory cannot be written", err)
		default:
			return res, err
		}
		tmp.name = tw
		break
	}
	T := tmp.fd
	defer s.Close(T)
	fail := func(err error) (Result, error) {
		tmp.remove(s)
		return Result{}, err
	}
	if tmp.st, err = s.Fstat(T); err != nil {
		return res, err
	}
	s.TryLock(T, false)
	if err := writeAll(s, T, content); err != nil {
		if noSpace(err) {
			return fail(refuse(ErrNoSpace, "", err))
		}
		return fail(err)
	}
	full, err := s.FullSync(T)
	if err != nil {
		return fail(err)
	}
	ts, err := s.Fstat(T)
	if err != nil {
		return fail(err)
	}
	if st, err := s.Fstatat(t.D, t.b); err == nil {
		return fail(&ChangedError{Now: identityOf(st), Note: "a file appeared under the name"})
	} else if !errors.Is(err, syscall.ENOENT) {
		return fail(err)
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	// COMMIT
	how := renamePlain
	if vol.excl {
		how = renameExcl
	}
	err = l.complete(s, t.D, tmp.name, t.b, how, vol.strict)
	switch {
	case err == nil:
	case errors.Is(err, syscall.EEXIST):
		return fail(&ChangedError{Note: "a file appeared under the name"})
	case errors.Is(err, syscall.EISDIR) || errors.Is(err, syscall.ENOTDIR):
		return fail(refuse(ErrNotRegular, "a directory appeared under the name", nil))
	case errors.Is(err, syscall.ENOENT):
		return fail(fmt.Errorf("the temporary file %s was removed by another program; nothing was saved", tmp.name))
	default:
		return fail(err)
	}
	res.How = Created
	f2, e2 := s.FullSync(t.D)
	res.Durable = full && f2 && e2 == nil
	l.readBack(context.Background(), s, t, T, ts, new, &res)
	return res, nil
}

// overwrite is the explicit non-atomic route. st0 is the look Replace
// took; the content was hashed equal to expect a moment ago and is hashed
// again here through the descriptor that writes. No copy of the new text
// is kept (R43): a crash during the overwrite loses it with the old.
func (l Local) overwrite(ctx context.Context, s sys, t target, st0 stat, expect Expect, new Hash, content []byte) (res Result, err error) {
	W, err := s.Openat(t.D, t.b, openReadWrite, 0)
	if err != nil {
		if denied(err) {
			return res, refuse(ErrReadOnly, fmt.Sprintf("mode %04o", st0.mode&0o777), err)
		}
		return res, &ChangedError{Note: "it was replaced during the save"}
	}
	defer s.Close(W)
	if ws, err := s.Fstat(W); err != nil || ws.kind != Regular || !ws.sameFile(st0) {
		return res, &ChangedError{Note: "it was replaced during the save"}
	}

	// Last look, through the descriptor that writes, immediately before
	// the first write.
	_, cur, ws, err := readFd(ctx, s, W, false)
	if err == nil && cur != expect.Hash {
		err = &ChangedError{Now: hashedIdentity(ws, cur), Note: "it changed during the save"}
	}
	if err == nil {
		var bs stat
		if bs, err = s.Fstatat(t.D, t.b); err == nil && bs != ws {
			err = &ChangedError{Now: identityOf(bs), Note: "it changed during the save"}
		} else if errors.Is(err, syscall.ENOENT) {
			err = &ChangedError{Note: "it was deleted"}
		}
	}
	if err == nil {
		var ws2 stat
		if ws2, err = s.Fstat(W); err == nil && ws2 != ws {
			err = &ChangedError{Now: identityOf(ws2), Note: "it changed during the save"}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return res, err
	}

	// The overwrite. Not atomic from the first byte on.
	damaged := func(err error) (Result, error) {
		return Result{}, &RefusedError{Kind: ErrDamaged, Err: err}
	}
	if err := writeAll(s, W, content); err != nil {
		return damaged(err)
	}
	if err := s.Ftruncate(W, int64(len(content))); err != nil {
		return damaged(err)
	}
	// Writing clears set-id bits: put those back, and only those. A mode
	// that differs in any other way was changed by someone else since our
	// last look and is theirs.
	if post, err := s.Fstat(W); err == nil && post.mode != ws.mode && post.mode == ws.mode&^0o6000 {
		s.Fchmod(W, ws.mode)
	}
	full, err := s.FullSync(W)
	if err != nil {
		return damaged(err)
	}
	_, h, hst, err := readFd(context.Background(), s, W, false)
	if err != nil {
		return damaged(err)
	}
	if h != new {
		return damaged(errors.New("another program wrote during the overwrite, or the write did not hold"))
	}
	bs, err := s.Fstatat(t.D, t.b)
	switch {
	case errors.Is(err, syscall.ENOENT), err == nil && !bs.sameFile(hst):
		return res, &ChangedError{Note: "it was replaced during the overwrite in place; your text did not reach it"}
	case err != nil:
		return Result{How: Overwritten, Durable: full, ChangedSince: true}, nil
	}
	res = Result{How: Overwritten, Durable: full}
	if bs == hst {
		res.Now = hashedIdentity(hst, h)
	} else {
		res.ChangedSince, res.Now = true, identityOf(bs)
	}
	return res, nil
}

// ---- leftovers -----------------------------------------------------------

// RemoveLeftovers deletes the temporary files that killed saves of name
// left beside it: whatever their bytes (complete text, a torn write with
// zeros at its end, a true prefix), none is ever offered as text (R34,
// R43). A file that a running save holds locked (another kaagaz's) is
// left alone; saves of this process are held off by the lock on the name.
func (l Local) RemoveLeftovers(ctx context.Context, name string) error {
	s := l.os()
	t, err := l.resolve(s, name)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return err
	}
	defer s.Close(t.D)
	unlock, _, err := lockTarget(s, t)
	if err != nil {
		return named(name, err)
	}
	defer unlock()
	names, err := s.ReadDirNames(t.D, tempPrefix+nameKey(t.b)+"-")
	if err != nil {
		return named(name, err)
	}
	for _, n := range names {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fd, st, err := openRegular(s, t, n)
		if err != nil {
			continue // gone, or not a file: not ours
		}
		if s.TryLock(fd, false) == nil {
			own := ownTemp{dirfd: t.D, name: n, fd: fd, st: st}
			own.remove(s)
		}
		s.Close(fd)
	}
	return nil
}
