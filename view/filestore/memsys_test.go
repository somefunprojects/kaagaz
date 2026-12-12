package filestore

// memfs is a deterministic file system in memory and memsys is one
// process's view of it through the sys seam. Together they let a test
//
//   - stop a process dead before any of its calls (a kill),
//   - compute what a power loss at that moment could leave (see powerLoss),
//   - run another program's action, or another kaagaz step by step,
//     between any two calls,
//   - make any one call fail.
//
// What the fake believes about the kernel (an exchange changes both ctimes
// and nothing else, a clone drops set-id bits and takes the directory's
// group, a deny-delete ACL travels with a clone, ...) is replayed against
// real APFS in replay_darwin_test.go, so it cannot drift from it unseen.

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
)

const (
	memUID      = 501
	memGID      = 20 // the user's own group
	memDirGID   = 0  // the directory's group (as under /private/tmp)
	memOtherGID = 12 // a group the user is in
	tornData    = "\x00torn by power loss\x00"
)

type inode struct {
	ino   uint64
	kind  Kind
	data  []byte
	link  string            // target of a symbolic link
	ents  map[string]uint64 // entries of a directory
	mode  uint32
	uid   uint32
	gid   uint32
	flags uint32
	nlink int
	xattr map[string]string
	// acl is the text of an access control list; denyDelete is the one
	// entry the kernel acts on here: the file may not be unlinked, renamed
	// away or exchanged.
	acl        string
	denyDelete bool

	mtime, ctime, btime int64

	// durability: the content as of the last full sync of this file
	synced   []byte
	syncedOK bool

	lockEx *mfd
	lockSh map[*mfd]bool

	// writers: descriptors another program has open for writing on this
	// file (hold, release).
	writers int
	// dev: the volume, 0 for the one everything is on (dev 1).
	dev uint64
}

func (n *inode) clone() *inode {
	c := *n
	c.data = slices.Clone(n.data)
	c.synced = slices.Clone(n.synced)
	c.ents = maps.Clone(n.ents)
	c.xattr = maps.Clone(n.xattr)
	c.lockEx, c.lockSh = nil, nil
	c.writers = 0 // a snapshot is the disk, and a disk has no open files
	return &c
}

type memfs struct {
	inodes  map[uint64]*inode
	nextIno uint64
	root    uint64
	clock   int64
	vol     volume
	// caseFold: names that differ in case are one entry (default macOS).
	caseFold bool
	// noLink: the volume has no hard links (FAT, some network volumes).
	noLink bool
	// maxWrite: a Pwrite takes at most this many bytes (0: all).
	maxWrite int
	// full: no room for more data.
	full bool
	// notFull: FullSync can only do the weaker flush.
	notFull bool
	groups  map[uint32]bool // groups the user is in
	rnd     uint32

	// journal holds the metadata (names, attributes) after each metadata
	// operation since the last full sync of a directory. A power loss
	// leaves the metadata of one of these states (operations persist as a
	// prefix, in call order) and, for each file, the content of its last
	// full sync; a file changed since is torn.
	journal []map[uint64]*inode
}

func newMemfs(vol volume) *memfs {
	fs := &memfs{inodes: map[uint64]*inode{}, nextIno: 2, root: 1, clock: 1_700_000_000_000_000_000, vol: vol,
		groups: map[uint32]bool{memGID: true, memOtherGID: true}}
	fs.inodes[1] = &inode{ino: 1, kind: Dir, ents: map[string]uint64{}, mode: 0o755, uid: 0, nlink: 2}
	return fs
}

func (fs *memfs) tick() int64 { fs.clock += 1000; return fs.clock }

func (fs *memfs) snapshot() map[uint64]*inode {
	m := make(map[uint64]*inode, len(fs.inodes))
	for k, v := range fs.inodes {
		m[k] = v.clone()
	}
	return m
}

// meta records a metadata operation for the power-loss model.
func (fs *memfs) meta() { fs.journal = append(fs.journal, fs.snapshot()) }

// settle makes everything durable: the state a test starts from.
func (fs *memfs) settle() {
	for _, n := range fs.inodes {
		n.synced, n.syncedOK = slices.Clone(n.data), true
	}
	fs.journal = []map[uint64]*inode{fs.snapshot()}
}

// powerLoss returns the file systems a power loss now could leave: one per
// metadata state in the journal, each with every file's content as of its
// last full sync (torn if it changed since).
func (fs *memfs) powerLoss() []*memfs {
	var out []*memfs
	for _, snap := range fs.journal {
		c := *fs
		c.inodes = map[uint64]*inode{}
		for k, v := range snap {
			n := v.clone()
			if n.kind == Regular {
				if live := fs.inodes[k]; live != nil && live.syncedOK {
					n.data = slices.Clone(live.synced)
				} else if v.syncedOK && live == nil {
					n.data = slices.Clone(v.synced)
				} else {
					n.data = []byte(tornData)
				}
				n.synced, n.syncedOK = slices.Clone(n.data), true
			}
			c.inodes[k] = n
		}
		c.journal = nil
		c.settle()
		out = append(out, &c)
	}
	return out
}

// copy returns an independent copy of the file system (no open files).
func (fs *memfs) copy() *memfs {
	c := *fs
	c.inodes = fs.snapshot()
	c.groups = maps.Clone(fs.groups)
	c.journal = nil
	for _, j := range fs.journal {
		m := make(map[uint64]*inode, len(j))
		for k, v := range j {
			m[k] = v.clone()
		}
		c.journal = append(c.journal, m)
	}
	return &c
}

func (fs *memfs) newInode(kind Kind, mode, gid uint32) *inode {
	now := fs.tick()
	n := &inode{ino: fs.nextIno, kind: kind, mode: mode, uid: memUID, gid: gid, nlink: 1, mtime: now, ctime: now, btime: now}
	if kind == Dir {
		n.ents, n.nlink = map[string]uint64{}, 2
	}
	fs.nextIno++
	fs.inodes[n.ino] = n
	return n
}

// find looks name up in dir: the stored spelling and the inode.
func (fs *memfs) find(dir *inode, name string) (string, *inode) {
	if ino, ok := dir.ents[name]; ok {
		return name, fs.inodes[ino]
	}
	if fs.caseFold {
		for k, ino := range dir.ents {
			if strings.EqualFold(k, name) {
				return k, fs.inodes[ino]
			}
		}
	}
	return name, nil
}

// walk resolves a path to a directory, following links.
func (fs *memfs) walk(path string) (*inode, error) {
	cur := fs.inodes[fs.root]
	parts := strings.Split(strings.Trim(filepath.Clean(path), "/"), "/")
	for hops := 0; len(parts) > 0; {
		p := parts[0]
		parts = parts[1:]
		if p == "" || p == "." {
			continue
		}
		_, n := fs.find(cur, p)
		if n == nil {
			return nil, syscall.ENOENT
		}
		if n.kind == Symlink {
			if hops++; hops > 32 {
				return nil, syscall.ELOOP
			}
			t := strings.Split(strings.Trim(n.link, "/"), "/")
			if strings.HasPrefix(n.link, "/") {
				cur = fs.inodes[fs.root]
			}
			parts = append(t, parts...)
			continue
		}
		if n.kind != Dir {
			return nil, syscall.ENOTDIR
		}
		cur = n
	}
	return cur, nil
}

func (fs *memfs) canWrite(n *inode) error {
	if n.flags&immutableFlags != 0 {
		return syscall.EPERM
	}
	bit := uint32(0o002)
	if n.uid == memUID {
		bit = 0o200
	}
	if n.mode&bit == 0 {
		return syscall.EACCES
	}
	return nil
}

func (fs *memfs) canRead(n *inode) error {
	bit := uint32(0o004)
	if n.uid == memUID {
		bit = 0o400
	}
	if n.mode&bit == 0 {
		return syscall.EACCES
	}
	return nil
}

// canMove: may this entry be unlinked, renamed away or exchanged.
func (fs *memfs) canMove(n *inode) error {
	if n.flags&immutableFlags != 0 {
		return syscall.EPERM
	}
	if n.denyDelete {
		return syscall.EACCES // measured on APFS: the ACL answers EACCES, the flag EPERM
	}
	return nil
}

func (fs *memfs) drop(n *inode) {
	n.nlink--
	n.ctime = fs.tick()
}

// ---- helpers for tests and for the other program -------------------------

func (fs *memfs) mustDir(path string) *inode {
	d, err := fs.walk(path)
	if err != nil {
		panic(fmt.Sprintf("memfs: %s: %v", path, err))
	}
	return d
}

func (fs *memfs) mkdir(path string, mode uint32) *inode {
	d := fs.mustDir(filepath.Dir(path))
	n := fs.newInode(Dir, mode, memDirGID)
	d.ents[filepath.Base(path)] = n.ino
	fs.meta()
	return n
}

// put creates a regular file with one name (replacing any entry).
func (fs *memfs) put(path string, data string, mode uint32) *inode {
	d := fs.mustDir(filepath.Dir(path))
	n := fs.newInode(Regular, mode, d.gid)
	n.data = []byte(data)
	if _, old := fs.find(d, filepath.Base(path)); old != nil {
		fs.drop(old)
		k, _ := fs.find(d, filepath.Base(path))
		delete(d.ents, k)
	}
	d.ents[filepath.Base(path)] = n.ino
	fs.meta()
	return n
}

func (fs *memfs) special(path string, kind Kind, link string) *inode {
	d := fs.mustDir(filepath.Dir(path))
	n := fs.newInode(kind, 0o644, d.gid)
	n.link = link
	d.ents[filepath.Base(path)] = n.ino
	fs.meta()
	return n
}

func (fs *memfs) get(path string) *inode {
	d, err := fs.walk(filepath.Dir(path))
	if err != nil {
		return nil
	}
	_, n := fs.find(d, filepath.Base(path))
	return n
}

// writeInto is another program's write through a descriptor on n: the
// whole content, in place. blind leaves the times as they were (a coarse
// clock, a tool that puts them back, a mapping not yet flushed).
func (fs *memfs) writeInto(n *inode, data string, blind bool) {
	n.data = []byte(data)
	n.syncedOK = false
	if !blind {
		now := fs.tick()
		n.mtime, n.ctime = now, now
	}
}

// hold is another program opening n for writing (or mapping it) and
// keeping it open; release is its close.
func (fs *memfs) hold(n *inode)    { n.writers++ }
func (fs *memfs) release(n *inode) { n.writers-- }

// truncate is another program's open with O_TRUNC. Truncating an empty
// file changes nothing a stat can see.
func (fs *memfs) truncate(n *inode) {
	if len(n.data) == 0 {
		return
	}
	fs.writeInto(n, "", false)
}

func (fs *memfs) unlink(path string) {
	d := fs.mustDir(filepath.Dir(path))
	k, n := fs.find(d, filepath.Base(path))
	if n == nil {
		return
	}
	delete(d.ents, k)
	fs.drop(n)
	fs.meta()
}

func (fs *memfs) link(from, to string) {
	n := fs.get(from)
	fs.mustDir(filepath.Dir(to)).ents[filepath.Base(to)] = n.ino
	n.nlink++
	n.ctime = fs.tick()
	fs.meta()
}

func (fs *memfs) names(path string) []string {
	d := fs.mustDir(path)
	out := slices.Collect(maps.Keys(d.ents))
	sort.Strings(out)
	return out
}

// linked reports whether n still has a name somewhere.
func (fs *memfs) linked(n *inode) (paths []string) {
	var visit func(d *inode, at string)
	visit = func(d *inode, at string) {
		for k, ino := range d.ents {
			c := fs.inodes[ino]
			if c == n {
				paths = append(paths, at+"/"+k)
			}
			if c != nil && c.kind == Dir {
				visit(c, at+"/"+k)
			}
		}
	}
	visit(fs.inodes[fs.root], "")
	sort.Strings(paths)
	return paths
}

// ---- memsys --------------------------------------------------------------

type mfd struct {
	n    *inode
	path string // of a directory
	rw   bool
}

type memsys struct {
	fs   *memfs
	fds  map[int]*mfd
	next int
	n    int // calls made so far
	// hook runs before call k takes effect.
	hook func(k int, call string)
	dead bool
	// failAt: call number failAt fails with failErr and has no effect.
	failAt  int
	failErr error
	trace   []string
	// misuse collects things Local must never do (read a FIFO, ...).
	misuse []string
}

func newMemsys(fs *memfs) *memsys {
	return &memsys{fs: fs, fds: map[int]*mfd{}, next: 3, failAt: -1}
}

// kill stops the process: no further call has any effect, its descriptors
// and locks are gone.
func (m *memsys) kill() {
	m.dead = true
	for fd := range m.fds {
		m.release(fd)
	}
}

func (m *memsys) release(fd int) {
	f := m.fds[fd]
	if f == nil {
		return
	}
	if f.n.lockEx == f {
		f.n.lockEx = nil
	}
	delete(f.n.lockSh, f)
	delete(m.fds, fd)
}

func (m *memsys) step(format string, args ...any) error {
	if m.dead {
		return syscall.EIO
	}
	call := fmt.Sprintf(format, args...)
	k := m.n
	m.n++
	m.trace = append(m.trace, call)
	if m.hook != nil {
		m.hook(k, call)
	}
	if m.dead {
		return syscall.EIO
	}
	if k == m.failAt {
		return m.failErr
	}
	return nil
}

func (m *memsys) open(n *inode, path string, rw bool) int {
	fd := m.next
	m.next++
	m.fds[fd] = &mfd{n: n, path: path, rw: rw}
	return fd
}

func (m *memsys) dir(fd int) (*inode, error) {
	f := m.fds[fd]
	if f == nil || f.n.kind != Dir {
		return nil, syscall.EBADF
	}
	return f.n, nil
}

func (m *memsys) file(fd int) (*mfd, error) {
	f := m.fds[fd]
	if f == nil {
		return nil, syscall.EBADF
	}
	return f, nil
}

func (m *memsys) OpenDir(path string) (int, error) {
	if err := m.step("OpenDir %s", path); err != nil {
		return -1, err
	}
	d, err := m.fs.walk(path)
	if err != nil {
		return -1, err
	}
	return m.open(d, filepath.Clean(path), false), nil
}

func (m *memsys) OpenDirat(dirfd int, name string) (int, error) {
	if err := m.step("OpenDirat %s", name); err != nil {
		return -1, err
	}
	df, err := m.file(dirfd)
	if err != nil {
		return -1, err
	}
	_, n := m.fs.find(df.n, name)
	if n == nil {
		return -1, syscall.ENOENT
	}
	if n.kind == Symlink {
		return -1, syscall.ELOOP
	}
	if n.kind != Dir {
		return -1, syscall.ENOTDIR
	}
	return m.open(n, filepath.Join(df.path, name), false), nil
}

func (m *memsys) Fstatfs(fd int) (volume, error) {
	if err := m.step("Fstatfs"); err != nil {
		return volume{}, err
	}
	return m.fs.vol, nil
}

func statOf(n *inode) stat {
	st := stat{kind: n.kind, dev: max(n.dev, 1), ino: n.ino, size: int64(len(n.data)), mtime: n.mtime, ctime: n.ctime, btime: n.btime,
		mode: n.mode, uid: n.uid, gid: n.gid, flags: n.flags, nlink: uint64(max(n.nlink, 0))}
	if n.kind == Symlink {
		st.size = int64(len(n.link))
	}
	return st
}

func (m *memsys) Fstatat(dirfd int, name string) (stat, error) {
	if err := m.step("Fstatat %s", name); err != nil {
		return stat{}, err
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return stat{}, err
	}
	if name == "." {
		return statOf(d), nil
	}
	_, n := m.fs.find(d, name)
	if n == nil {
		return stat{}, syscall.ENOENT
	}
	return statOf(n), nil
}

func (m *memsys) Readlinkat(dirfd int, name string) (string, error) {
	if err := m.step("Readlinkat %s", name); err != nil {
		return "", err
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return "", err
	}
	_, n := m.fs.find(d, name)
	if n == nil {
		return "", syscall.ENOENT
	}
	if n.kind != Symlink {
		return "", syscall.EINVAL
	}
	return n.link, nil
}

func (m *memsys) Faccessat(dirfd int, name string) error {
	if err := m.step("Faccessat %s", name); err != nil {
		return err
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return err
	}
	if name == "." {
		return m.fs.canWrite(d)
	}
	_, n := m.fs.find(d, name)
	if n == nil {
		return syscall.ENOENT
	}
	return m.fs.canWrite(n)
}

func (m *memsys) Openat(dirfd int, name string, how openHow, perm uint32) (int, error) {
	if err := m.step("Openat %s %d", name, how); err != nil {
		return -1, err
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return -1, err
	}
	_, n := m.fs.find(d, name)
	if how == openCreate {
		if n != nil {
			return -1, syscall.EEXIST
		}
		if err := m.fs.canWrite(d); err != nil {
			return -1, syscall.EACCES
		}
		if m.fs.full {
			return -1, syscall.ENOSPC
		}
		n = m.fs.newInode(Regular, perm&^0o022, d.gid)
		d.ents[name] = n.ino
		m.fs.meta()
		return m.open(n, "", true), nil
	}
	if n == nil {
		return -1, syscall.ENOENT
	}
	switch n.kind {
	case Symlink:
		return -1, syscall.ELOOP
	case Dir:
		if how == openReadWrite {
			return -1, syscall.EISDIR
		}
	case Regular:
		if err := m.fs.canRead(n); err != nil {
			return -1, err
		}
		if how == openReadWrite {
			if err := m.fs.canWrite(n); err != nil {
				return -1, err
			}
		}
	default:
		// A FIFO, socket or device: the open itself never blocks (the real
		// call passes O_NONBLOCK). Local looks first, so it gets here only
		// when the name changed between its look and its open; it must
		// then see the kind on the descriptor and never read (Pread).
	}
	return m.open(n, "", how == openReadWrite), nil
}

func (m *memsys) Fstat(fd int) (stat, error) {
	if err := m.step("Fstat %d", fd); err != nil {
		return stat{}, err
	}
	f, err := m.file(fd)
	if err != nil {
		return stat{}, err
	}
	return statOf(f.n), nil
}

func (m *memsys) Pread(fd int, p []byte, off int64) (int, error) {
	if err := m.step("Pread %d @%d", fd, off); err != nil {
		return 0, err
	}
	f, err := m.file(fd)
	if err != nil {
		return 0, err
	}
	if f.n.kind != Regular {
		m.misuse = append(m.misuse, fmt.Sprintf("read from %v (would block or never end)", f.n.kind))
		return 0, syscall.EINVAL
	}
	if off >= int64(len(f.n.data)) {
		return 0, nil
	}
	return copy(p, f.n.data[off:]), nil
}

func (m *memsys) Pwrite(fd int, p []byte, off int64) (int, error) {
	if err := m.step("Pwrite %d @%d +%d", fd, off, len(p)); err != nil {
		return 0, err
	}
	f, err := m.file(fd)
	if err != nil {
		return 0, err
	}
	if !f.rw || f.n.kind != Regular {
		return 0, syscall.EBADF
	}
	if m.fs.maxWrite > 0 && len(p) > m.fs.maxWrite {
		p = p[:m.fs.maxWrite]
	}
	end := int(off) + len(p)
	if end > len(f.n.data) {
		if m.fs.full {
			return 0, syscall.ENOSPC
		}
		f.n.data = append(f.n.data, make([]byte, end-len(f.n.data))...)
	}
	copy(f.n.data[off:], p)
	now := m.fs.tick()
	f.n.mtime, f.n.ctime = now, now
	f.n.mode &^= 0o6000 // writing clears the set-id bits
	f.n.syncedOK = false
	return len(p), nil
}

func (m *memsys) Ftruncate(fd int, size int64) error {
	if err := m.step("Ftruncate %d %d", fd, size); err != nil {
		return err
	}
	f, err := m.file(fd)
	if err != nil {
		return err
	}
	if !f.rw {
		return syscall.EBADF
	}
	if int(size) < len(f.n.data) {
		f.n.data = f.n.data[:size]
	} else {
		f.n.data = append(f.n.data, make([]byte, int(size)-len(f.n.data))...)
	}
	now := m.fs.tick()
	f.n.mtime, f.n.ctime = now, now
	f.n.syncedOK = false
	return nil
}

func (m *memsys) Fchmod(fd int, mode uint32) error {
	if err := m.step("Fchmod %d %o", fd, mode); err != nil {
		return err
	}
	f, err := m.file(fd)
	if err != nil {
		return err
	}
	if f.n.uid != memUID {
		return syscall.EPERM
	}
	if !m.fs.groups[f.n.gid] {
		mode &^= 0o2000 // set-group-id for a group the user is not in: dropped silently
	}
	f.n.mode = mode
	f.n.ctime = m.fs.tick()
	m.fs.meta()
	return nil
}

func (m *memsys) Fchgrp(fd int, gid uint32) error {
	if err := m.step("Fchgrp %d %d", fd, gid); err != nil {
		return err
	}
	f, err := m.file(fd)
	if err != nil {
		return err
	}
	if f.n.uid != memUID || !m.fs.groups[gid] {
		return syscall.EPERM
	}
	f.n.gid = gid
	f.n.ctime = m.fs.tick()
	m.fs.meta()
	return nil
}

func (m *memsys) Xattrs(fd int) (map[string][]byte, error) {
	if err := m.step("Xattrs %d", fd); err != nil {
		return nil, err
	}
	f, err := m.file(fd)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for k, v := range f.n.xattr {
		out[k] = []byte(v)
	}
	return out, nil
}

func (m *memsys) SetAttrs(fd int, x map[string][]byte, flags uint32) error {
	if err := m.step("SetAttrs %d", fd); err != nil {
		return err
	}
	f, err := m.file(fd)
	if err != nil {
		return err
	}
	if len(x) > 0 && f.n.xattr == nil {
		f.n.xattr = map[string]string{}
	}
	for k, v := range x {
		f.n.xattr[k] = string(v)
	}
	f.n.flags = flags
	f.n.ctime = m.fs.tick()
	m.fs.meta()
	return nil
}

func (m *memsys) Unprotect(fd int) error {
	if err := m.step("Unprotect %d", fd); err != nil {
		return err
	}
	f, err := m.file(fd)
	if err != nil {
		return err
	}
	if f.n.uid != memUID {
		return syscall.EPERM
	}
	f.n.flags, f.n.acl, f.n.denyDelete = 0, "", false
	f.n.ctime = m.fs.tick()
	m.fs.meta()
	return nil
}

func (m *memsys) TryLock(fd int, shared bool) error {
	if err := m.step("TryLock %d %v", fd, shared); err != nil {
		return err
	}
	f, err := m.file(fd)
	if err != nil {
		return err
	}
	n := f.n
	if n.lockEx != nil && n.lockEx != f {
		return syscall.EWOULDBLOCK
	}
	if shared {
		if n.lockSh == nil {
			n.lockSh = map[*mfd]bool{}
		}
		n.lockSh[f] = true
		return nil
	}
	for o := range n.lockSh {
		if o != f {
			return syscall.EWOULDBLOCK
		}
	}
	n.lockEx = f
	return nil
}

func (m *memsys) Cloneat(srcfd, dirfd int, to string) error {
	if err := m.step("Cloneat %d %s", srcfd, to); err != nil {
		return err
	}
	if !m.fs.vol.clone {
		return syscall.ENOTSUP
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return err
	}
	f, err := m.file(srcfd)
	if err != nil {
		return err
	}
	src := f.n
	if src.kind != Regular {
		return syscall.EINVAL
	}
	if _, dst := m.fs.find(d, to); dst != nil {
		return syscall.EEXIST
	}
	if m.fs.canWrite(d) != nil {
		return syscall.EACCES
	}
	if m.fs.full {
		return syscall.ENOSPC
	}
	d.ents[to] = m.fs.cloneInode(src, d.gid).ino
	m.fs.meta()
	return nil
}

func (fs *memfs) cloneInode(src *inode, gid uint32) *inode {
	n := fs.newInode(src.kind, src.mode&^0o6000, gid) // set-id bits are not cloned; the group is the directory's
	n.data = slices.Clone(src.data)
	n.flags, n.xattr, n.acl, n.denyDelete = src.flags, maps.Clone(src.xattr), src.acl, src.denyDelete
	n.mtime, n.btime = src.mtime, src.btime // the clone keeps both; its ctime is new
	return n
}

func (m *memsys) Renameat(dirfd int, from, to string, how renameHow) error {
	if err := m.step("Renameat %s %s %d", from, to, how); err != nil {
		return err
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return err
	}
	fk, src := m.fs.find(d, from)
	tk, dst := m.fs.find(d, to)
	switch {
	case how == renameExcl && !m.fs.vol.excl:
		return syscall.ENOTSUP
	case src == nil:
		return syscall.ENOENT
	case m.fs.canWrite(d) != nil:
		return syscall.EACCES
	}
	if err := m.fs.canMove(src); err != nil {
		return err
	}
	switch how {
	case renameExcl:
		if dst != nil {
			return syscall.EEXIST
		}
		delete(d.ents, fk)
		d.ents[to] = src.ino
		src.ctime = m.fs.tick()
	default:
		if dst != nil {
			if dst == src {
				return nil
			}
			if dst.kind == Dir && src.kind != Dir {
				return syscall.EISDIR
			}
			if dst.kind != Dir && src.kind == Dir {
				return syscall.ENOTDIR
			}
			if err := m.fs.canMove(dst); err != nil {
				return err
			}
			m.fs.drop(dst)
			delete(d.ents, tk)
		}
		delete(d.ents, fk)
		d.ents[to] = src.ino // a plain rename takes the spelling it is given
		src.ctime = m.fs.tick()
	}
	m.fs.meta()
	return nil
}

func (m *memsys) Unlinkat(dirfd int, name string, is stat) error {
	if err := m.step("Unlinkat %s", name); err != nil {
		return err
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return err
	}
	k, n := m.fs.find(d, name)
	switch {
	case n == nil:
		return syscall.ENOENT
	case n.ino != is.ino || max(n.dev, 1) != is.dev:
		return syscall.ESTALE // the name holds another file than the one proved
	case m.fs.canWrite(d) != nil:
		return syscall.EACCES
	case n.kind == Dir:
		return syscall.EPERM
	}
	if err := m.fs.canMove(n); err != nil {
		return err
	}
	delete(d.ents, k)
	m.fs.drop(n)
	m.fs.meta()
	return nil
}

func (m *memsys) ReadDirNames(dirfd int, prefix string) ([]string, error) {
	if err := m.step("ReadDirNames %s", prefix); err != nil {
		return nil, err
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return nil, err
	}
	var out []string
	for k := range d.ents {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (m *memsys) Spelling(dirfd int, name string) string {
	if m.step("Spelling %s", name) != nil {
		return name
	}
	d, err := m.dir(dirfd)
	if err != nil {
		return name
	}
	k, n := m.fs.find(d, name)
	if n == nil {
		return name
	}
	if n.kind != Regular {
		return name // the real call looks first and opens only a regular file
	}
	return k
}

func (m *memsys) FullSync(fd int) (bool, error) {
	if err := m.step("FullSync %d", fd); err != nil {
		return false, err
	}
	f, err := m.file(fd)
	if err != nil {
		return false, err
	}
	if f.n.kind == Dir {
		m.fs.journal = []map[uint64]*inode{m.fs.snapshot()}
	} else {
		f.n.synced, f.n.syncedOK = slices.Clone(f.n.data), true
	}
	return !m.fs.notFull, nil
}

func (m *memsys) Close(fd int) error {
	if !m.dead {
		m.release(fd)
	}
	return nil
}

func (m *memsys) Euid() uint32 { return memUID }
func (m *memsys) Rand() uint32 { m.fs.rnd++; return m.fs.rnd }
