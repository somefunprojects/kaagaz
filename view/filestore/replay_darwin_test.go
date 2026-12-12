package filestore

// The fake file system holds beliefs about the kernel: what an exchange
// does to times and inodes, what a clone carries, which call a flag or an
// ACL refuses and with which error. The enumeration proves Local against
// those beliefs, so they must be the kernel's. This test runs one script
// of the calls Local uses twice, against real APFS (in the test's
// temporary directory; nothing is mounted, ruling R10) and against the
// fake with APFS capabilities, and compares what each call answered.
// Times and inode numbers are compared as relations (changed or not,
// equal or not), never as values.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type rig interface {
	os() sys
	dir() string
	mkfile(name, content string, mode uint32)
	mkdir(name string)
	symlink(name, target string)
	mkfifo(name string)
	chmod(name string, mode uint32)
	chflags(name string, flags uint32)
	denyDelete(name string) bool
	setxattr(name, k, v string)
	pause() // let the clock move
}

type realRig struct {
	t *testing.T
	d string
}

func (r realRig) os() sys     { return hostSys() }
func (r realRig) dir() string { return r.d }
func (r realRig) p(n string) string {
	return filepath.Join(r.d, n)
}
func (r realRig) mkfile(n, c string, mode uint32) {
	if err := os.WriteFile(r.p(n), []byte(c), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.chmod(n, mode)
}
func (r realRig) mkdir(n string)      { os.Mkdir(r.p(n), 0o755) }
func (r realRig) symlink(n, t string) { os.Symlink(t, r.p(n)) }
func (r realRig) mkfifo(n string)     { unix.Mkfifo(r.p(n), 0o644) }
func (r realRig) chmod(n string, mode uint32) {
	if err := unix.Chmod(r.p(n), mode); err != nil {
		r.t.Fatal(err)
	}
}
func (r realRig) chflags(n string, f uint32) {
	if err := unix.Chflags(r.p(n), int(f)); err != nil {
		r.t.Fatal(err)
	}
}
func (r realRig) denyDelete(n string) bool {
	return exec.Command("chmod", "+a", "everyone deny delete", r.p(n)).Run() == nil
}
func (r realRig) setxattr(n, k, v string) { unix.Setxattr(r.p(n), k, []byte(v), 0) }
func (r realRig) pause()                  { time.Sleep(15 * time.Millisecond) }

type fakeRig struct {
	fs *memfs
	m  *memsys
}

func (r fakeRig) os() sys           { return r.m }
func (r fakeRig) dir() string       { return "/r" }
func (r fakeRig) p(n string) string { return "/r/" + n }
func (r fakeRig) mkfile(n, c string, mode uint32) {
	r.fs.put(r.p(n), c, mode)
}
func (r fakeRig) mkdir(n string)      { r.fs.mkdir(r.p(n), 0o755).uid = memUID }
func (r fakeRig) symlink(n, t string) { r.fs.special(r.p(n), Symlink, t) }
func (r fakeRig) mkfifo(n string)     { r.fs.special(r.p(n), FIFO, "") }
func (r fakeRig) chmod(n string, mode uint32) {
	x := r.fs.get(r.p(n))
	x.mode, x.ctime = mode, r.fs.tick()
}
func (r fakeRig) chflags(n string, f uint32) {
	x := r.fs.get(r.p(n))
	x.flags, x.ctime = f, r.fs.tick()
}
func (r fakeRig) denyDelete(n string) bool {
	x := r.fs.get(r.p(n))
	x.denyDelete, x.acl = true, "deny delete"
	return true
}
func (r fakeRig) setxattr(n, k, v string) {
	x := r.fs.get(r.p(n))
	if x.xattr == nil {
		x.xattr = map[string]string{}
	}
	x.xattr[k] = v
}
func (r fakeRig) pause() { r.fs.clock += int64(15 * time.Millisecond) }

func errName(err error) string {
	if err == nil {
		return "ok"
	}
	var e syscall.Errno
	if errors.As(err, &e) {
		for n, v := range map[string]syscall.Errno{"ENOENT": syscall.ENOENT, "EEXIST": syscall.EEXIST, "EPERM": syscall.EPERM, "EACCES": syscall.EACCES,
			"ELOOP": syscall.ELOOP, "EISDIR": syscall.EISDIR, "ENOTDIR": syscall.ENOTDIR, "ENOTSUP": syscall.ENOTSUP, "EWOULDBLOCK": syscall.EWOULDBLOCK,
			"EINVAL": syscall.EINVAL, "EBADF": syscall.EBADF} {
			if e == v {
				return n
			}
		}
	}
	return err.Error()
}

// replayScript runs the calls and returns what they answered.
func replayScript(r rig) (out []string) {
	s := r.os()
	say := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	D, err := s.OpenDir(r.dir())
	say("opendir %s", errName(err))
	vol, _ := s.Fstatfs(D)
	say("volume excl=%v clone=%v readonly=%v", vol.excl, vol.clone, vol.readOnly)
	st := func(n string) stat {
		x, err := s.Fstatat(D, n)
		if err != nil {
			say("  stat %s: %s", n, errName(err))
		}
		return x
	}
	// how b differs from a
	delta := func(what string, a, b stat) {
		var d []string
		add := func(c bool, s string) {
			if c {
				d = append(d, s)
			}
		}
		add(a.kind != b.kind, "kind")
		add(!a.sameFile(b), "inode")
		add(a.size != b.size, "size")
		add(a.mtime != b.mtime, "mtime")
		add(a.ctime != b.ctime, "ctime")
		add(a.btime != b.btime, "btime")
		add(a.mode != b.mode, fmt.Sprintf("mode(%o->%o)", a.mode, b.mode))
		add(a.uid != b.uid, "uid")
		add(a.flags != b.flags, "flags")
		add(a.nlink != b.nlink, fmt.Sprintf("nlink(%d->%d)", a.nlink, b.nlink))
		say("  %s: differs in %v", what, d)
	}

	say("# what opens, and as what")
	r.mkfile("a", "AAAA", 0o640)
	r.symlink("ln", "a")
	r.mkfifo("fifo")
	r.mkdir("dir")
	for _, n := range []string{"a", "ln", "fifo", "dir", "missing"} {
		x, err := s.Fstatat(D, n)
		say("fstatat %s: %s %v", n, errName(err), x.kind)
		for _, how := range []openHow{openRead, openReadWrite, openCreate} {
			fd, err := s.Openat(D, n, how, 0o600)
			line := fmt.Sprintf("openat %s how %d: %s", n, how, errName(err))
			if err == nil {
				fs, _ := s.Fstat(fd)
				line += fmt.Sprintf(" -> %v", fs.kind)
				s.Close(fd)
			}
			say("%s", line)
		}
		l, err := s.Readlinkat(D, n)
		say("readlinkat %s: %s %q", n, errName(err), l)
		say("faccessat %s: %s", n, errName(s.Faccessat(D, n)))
	}
	unlinkNamed(s, D, "missing") // openCreate made it

	say("# clone")
	r.setxattr("a", "user.x", "1")
	r.chflags("a", 0x8000) // hidden
	r.chmod("a", 0o4750)   // set-user-id
	r.pause()
	a0 := st("a")
	afd, _ := s.Openat(D, "a", openRead, 0)
	say("clone a c: %s", errName(s.Cloneat(afd, D, "c")))
	delta("source after the clone", a0, st("a"))
	delta("clone against its source", a0, st("c"))
	fd, _ := s.Openat(D, "c", openReadWrite, 0)
	x, err := s.Xattrs(fd)
	say("xattrs of the clone: %s user.x=%q", errName(err), x["user.x"])
	say("clone onto an existing name: %s", errName(s.Cloneat(afd, D, "c")))
	// the source is the open file, not the name: rename the name away and
	// clone again
	s.Renameat(D, "a", "a-moved", renameExcl)
	say("clone after the name moved: %s", errName(s.Cloneat(afd, D, "c2")))
	delta("  that clone against the source", a0, st("c2"))
	s.Renameat(D, "a-moved", "a", renameExcl)
	s.Close(afd)

	say("# writing through a descriptor")
	c0 := st("c")
	say("fchmod 4750: %s", errName(s.Fchmod(fd, 0o4750)))
	c1 := st("c")
	delta("after fchmod", c0, c1)
	r.pause()
	n, err := s.Pwrite(fd, []byte("xy"), 0)
	say("pwrite: %d %s", n, errName(err))
	c2 := st("c")
	delta("after pwrite", c1, c2)
	r.pause()
	say("ftruncate 1: %s", errName(s.Ftruncate(fd, 1)))
	delta("after ftruncate", c2, st("c"))
	buf := make([]byte, 8)
	n, err = s.Pread(fd, buf, 0)
	say("pread: %d %s %q", n, errName(err), buf[:n])
	n, err = s.Pread(fd, buf, 1)
	say("pread at the end: %d %s", n, errName(err))
	full, err := s.FullSync(fd)
	say("fullsync file: %v %s", full, errName(err))
	full, err = s.FullSync(D)
	say("fullsync directory: %v %s", full, errName(err))
	s.Close(fd)
	rfd, _ := s.Openat(D, "a", openRead, 0)
	full, err = s.FullSync(rfd)
	say("fullsync through a read-only descriptor: %v %s", full, errName(err))
	s.Close(rfd)

	say("# rename: exclusive, plain")
	r.mkfile("x", "X", 0o644)
	r.mkfile("y", "Y", 0o644)
	r.pause()
	x0, y0 := st("x"), st("y")
	say("excl onto an existing name: %s", errName(s.Renameat(D, "x", "y", renameExcl)))
	delta("x after the refused exclusive rename", x0, st("x"))
	delta("y after the refused exclusive rename", y0, st("y"))
	r.pause()
	x1 := st("x")
	say("excl to a free name: %s", errName(s.Renameat(D, "x", "z", renameExcl)))
	delta("after the exclusive rename", x1, st("z"))
	say("plain file over directory: %s", errName(s.Renameat(D, "z", "dir", renamePlain)))
	say("plain directory over file: %s", errName(s.Renameat(D, "dir", "z", renamePlain)))
	yfd, _ := s.Openat(D, "y", openReadWrite, 0)
	y1, _ := s.Fstat(yfd)
	say("plain z over y: %s", errName(s.Renameat(D, "z", "y", renamePlain)))
	y2, _ := s.Fstat(yfd)
	delta("the replaced file, through a descriptor", y1, y2)
	n, err = s.Pwrite(yfd, []byte("late"), 0)
	say("write into a file that has no name: %d %s", n, errName(err))
	n, _ = s.Pread(yfd, buf, 0)
	say("  and read it back: %q", buf[:n])
	s.Close(yfd)
	say("unlink nothing: %s; unlink a directory: %s", errName(unlinkNamed(s, D, "nope")), errName(unlinkNamed(s, D, "dir")))

	say("# a locked file (immutable flag)")
	r.mkfile("im", "I", 0o644)
	r.mkfile("t1", "T", 0o644)
	r.chflags("im", 0x2)
	say("faccessat: %s", errName(s.Faccessat(D, "im")))
	_, err = s.Openat(D, "im", openReadWrite, 0)
	say("open for writing: %s", errName(err))
	say("unlink: %s", errName(unlinkNamed(s, D, "im")))
	say("rename over it: %s", errName(s.Renameat(D, "t1", "im", renamePlain)))
	say("rename it away: %s", errName(s.Renameat(D, "im", "im2", renameExcl)))
	fd, _ = s.Openat(D, "im", openRead, 0)
	say("clone it: %s", errName(s.Cloneat(fd, D, "imc")))
	s.Close(fd)
	say("  the clone has the flag: %v", st("imc").flags&0x2 != 0)
	say("  unlink the clone: %s", errName(unlinkNamed(s, D, "imc")))
	fd, err = s.Openat(D, "imc", openRead, 0)
	say("  open the clone for reading: %s", errName(err))
	say("  unprotect: %s", errName(s.Unprotect(fd)))
	say("  unlink the clone: %s", errName(unlinkNamed(s, D, "imc")))
	s.Close(fd)
	fd, _ = s.Openat(D, "im", openRead, 0)
	s.Unprotect(fd)
	s.Close(fd)

	say("# an ACL that denies delete")
	r.mkfile("acl", "A", 0o644)
	if r.denyDelete("acl") {
		say("faccessat: %s", errName(s.Faccessat(D, "acl")))
		fd, err = s.Openat(D, "acl", openReadWrite, 0)
		say("open for writing: %s", errName(err))
		s.Close(fd)
		say("unlink: %s", errName(unlinkNamed(s, D, "acl")))
		say("rename over it: %s", errName(s.Renameat(D, "t1", "acl", renamePlain)))
		say("rename it away: %s", errName(s.Renameat(D, "acl", "acl2", renameExcl)))
		fd, _ = s.Openat(D, "acl", openRead, 0)
		say("clone it: %s", errName(s.Cloneat(fd, D, "aclc")))
		s.Close(fd)
		say("  unlink the clone: %s", errName(unlinkNamed(s, D, "aclc")))
		say("  rename the clone: %s", errName(s.Renameat(D, "aclc", "aclc2", renameExcl)))
		fd, err = s.Openat(D, "aclc", openReadWrite, 0)
		say("  open the clone for writing: %s", errName(err))
		say("  unprotect: %s", errName(s.Unprotect(fd)))
		say("  unlink the clone: %s", errName(unlinkNamed(s, D, "aclc")))
		s.Close(fd)
		fd, _ = s.Openat(D, "acl", openRead, 0)
		s.Unprotect(fd)
		s.Close(fd)
	}

	say("# modes")
	r.mkfile("r0", "R", 0o444)
	r.mkfile("w0", "W", 0o200)
	_, e1 := s.Openat(D, "r0", openReadWrite, 0)
	fd, e2 := s.Openat(D, "r0", openRead, 0)
	s.Close(fd)
	say("0444: faccessat %s, open rw %s, open r %s", errName(s.Faccessat(D, "r0")), errName(e1), errName(e2))
	_, e1 = s.Openat(D, "w0", openRead, 0)
	say("0200: faccessat %s, open r %s", errName(s.Faccessat(D, "w0")), errName(e1))

	say("# a directory that cannot be written")
	r.mkdir("ro")
	r.mkfile("ro/f", "F", 0o644)
	r.chmod("ro", 0o555)
	R, err := s.OpenDir(filepath.Join(r.dir(), "ro"))
	say("opendir: %s", errName(err))
	say("faccessat .: %s; faccessat f: %s", errName(s.Faccessat(R, ".")), errName(s.Faccessat(R, "f")))
	_, err = s.Openat(R, "t", openCreate, 0o600)
	say("create: %s", errName(err))
	fd, _ = s.Openat(R, "f", openRead, 0)
	say("clone: %s", errName(s.Cloneat(fd, R, "t")))
	s.Close(fd)
	say("unlink: %s", errName(unlinkNamed(s, R, "f")))
	say("rename: %s", errName(s.Renameat(R, "f", "g", renameExcl)))
	fd, err = s.Openat(R, "f", openReadWrite, 0)
	say("open the file for writing: %s", errName(err))
	s.Close(fd)
	s.Close(R)
	r.chmod("ro", 0o755)

	say("# locks between descriptors")
	f1, _ := s.Openat(D, "a", openReadWrite, 0)
	f2, _ := s.Openat(D, "a", openRead, 0)
	f3, _ := s.Openat(D, "a", openRead, 0)
	say("exclusive on 1: %s", errName(s.TryLock(f1, false)))
	say("shared on 2: %s; exclusive on 2: %s", errName(s.TryLock(f2, true)), errName(s.TryLock(f2, false)))
	s.Close(f1)
	say("after closing 1, shared on 2: %s; shared on 3: %s; exclusive on 3: %s", errName(s.TryLock(f2, true)), errName(s.TryLock(f3, true)), errName(s.TryLock(f3, false)))
	s.Close(f2)
	s.Close(f3)

	say("# names")
	say("spelling of A: %q; of a: %q; of missing: %q", s.Spelling(D, "A"), s.Spelling(D, "a"), s.Spelling(D, "MISSING"))
	_, err = s.Fstatat(D, "A")
	say("fstatat A: %s", errName(err))
	r.mkfile(".dtsave-1", "", 0o600)
	r.mkfile(".dtsave-2", "", 0o600)
	names, err := s.ReadDirNames(D, ".dtsave-")
	sort.Strings(names)
	say("readdirnames: %s %v", errName(err), names)
	s.Close(D)
	return out
}

func TestReplayFakeAgainstAPFS(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root is refused nothing")
	}
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	if D, err := hostSys().OpenDir(dir); err == nil {
		vol, _ := hostSys().Fstatfs(D)
		hostSys().Close(D)
		if !vol.clone {
			t.Skip("the temporary directory is not on APFS")
		}
	}
	real := replayScript(realRig{t, dir})

	fs := newMemfs(volAPFS)
	fs.caseFold = true
	fs.mkdir("/r", 0o755).uid = memUID
	fs.settle()
	fake := replayScript(fakeRig{fs, newMemsys(fs)})

	diff := 0
	for i := 0; i < max(len(real), len(fake)); i++ {
		a, b := "(nothing)", "(nothing)"
		if i < len(real) {
			a = real[i]
		}
		if i < len(fake) {
			b = fake[i]
		}
		if a != b {
			diff++
			t.Errorf("line %d\n  APFS: %s\n  fake: %s", i, a, b)
		}
	}
	if diff == 0 {
		t.Logf("%d answers compared, all equal", len(real))
	} else {
		t.Logf("APFS answered:\n%s", strings.Join(real, "\n"))
	}
}

// unlinkNamed unlinks whatever the name holds: a look, then the unlink of
// the file that look saw (sys has no unlink of a bare name any more).
func unlinkNamed(s sys, D int, name string) error {
	st, err := s.Fstatat(D, name)
	if err != nil {
		return err
	}
	return s.Unlinkat(D, name, st)
}
