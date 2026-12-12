// Package diskguard keeps the file system off the host's UI thread (R102).
//
// The promise (front ruling R102, 2026-11-26): no Frame and no host-thread
// call (Open, SetFrame, focus, keys, Event) does a file system call. A
// stat of a stalled mount never returns, and a listing of a wide directory
// costs as much as the directory is wide; on the host's UI thread either is
// a frozen window.
//
// Two halves keep it:
//
//   - The packages the UI goroutine reaches (see Covered) make every file
//     system call through this package's functions (Stat, Lstat, ReadDir,
//     Open, ...), never through os or filepath directly. A source test
//     (covered_test.go) fails on a direct call in any of them.
//   - Each such function calls Touch first. The UI entry points (ui's Frame
//     and Event, embed's host-thread methods) mark their goroutine with UI
//     while they run. When the guard is armed (tests: Arm), a Touch on a
//     marked goroutine is a Hit, reported with its stack.
//
// Unarmed (production), UI and Touch cost one atomic load each.
package diskguard

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	goidpkg "github.com/somefunprojects/kaagaz/internal/goid"
)

// Covered is the module's packages whose file system calls go through
// this package (relative to the module root). covered_test.go holds them
// to it.
var Covered = []string{
	"internal/fileid",
	"view/filestore",
	"comments",
	"review/gitobj",
	"text/buffer",
	"ui",
	"ui/mbuf",
	"ui/reviewcomp",
	"view",
	"embed",
	"review/changeset",
	"review/wsfacts",
	"review/reviewdoc",
	"index/workspace",
	"index/lookup",
	"lookup/front",
	"lookup/goplsclient",
}

// Hit is a file system call made while a UI entry point ran on the
// calling goroutine.
type Hit struct {
	Op, Path string
	// In is the entry point the goroutine was in (the innermost UI mark).
	In    string
	Stack string
	// Allowed: made inside Allow, a named exception. Seen (Take), not a
	// failure (Report).
	Allowed bool
}

var (
	armed atomic.Bool
	// marked is how many goroutines are inside a UI mark (len(in)): with
	// none, no call can be a hit, and Touch and Carry return before they
	// ask for the goroutine's number (a stack trace each, the guard's own
	// cost on every file system call of an armed test binary: a review
	// load's thousands of reads)
	marked atomic.Int32

	mu   sync.Mutex
	in   map[uint64][]string // goroutine -> its UI marks, innermost last
	hits []Hit
	// allow counts the goroutines inside Allow (by goroutine).
	allow map[uint64]int
	// from: a goroutine carrying a waiter's marks -> the waiter's stack
	from map[uint64]string
	// said: the call paths already written to sayTo
	said  map[string]bool
	sayTo io.Writer
)

func nop() {}

// UI marks the calling goroutine as running a host UI-thread call named
// what until the returned function is called. Unarmed it does nothing.
func UI(what string) (done func()) {
	if !armed.Load() {
		return nop
	}
	g := goid()
	mu.Lock()
	if in != nil {
		in[g] = append(in[g], what)
		marked.Store(int32(len(in)))
	}
	mu.Unlock()
	return func() {
		mu.Lock()
		if s := in[g]; len(s) > 0 {
			if s = s[:len(s)-1]; len(s) == 0 {
				delete(in, g)
			} else {
				in[g] = s
			}
		}
		marked.Store(int32(len(in)))
		mu.Unlock()
	}
}

// Allow runs fn with the calling goroutine's file system calls allowed
// under its UI marks, where it is named: they are hits all the same
// (Take sees them, Hit.Allowed), not failures (Report). The named ones:
// ui's demo script's disk checks (inside a frame, not the host's work)
// and the comments journal's append (comments.FileJournal), until the
// state writer. The review marks store is no longer one: it writes behind
// the marks on a goroutine of its own (reviewdoc.FileStore, Stage 0).
func Allow(fn func()) {
	if !armed.Load() {
		fn()
		return
	}
	g := goid()
	mu.Lock()
	if allow != nil {
		allow[g]++
	}
	mu.Unlock()
	defer func() {
		mu.Lock()
		if allow[g]--; allow[g] <= 0 {
			delete(allow, g)
		}
		mu.Unlock()
	}()
	fn()
}

// Touch says that the calling goroutine is about to make file system call
// op on path. On a goroutine inside a UI mark, with the guard armed, it is
// a Hit.
func Touch(op, path string) {
	if o := observer.Load(); o != nil {
		(*o)(op, path)
	}
	// a goroutine's own marks are set on it (UI, As), before its calls
	if !armed.Load() || marked.Load() == 0 {
		return
	}
	g := goid()
	mu.Lock()
	marks := in[g]
	allowed := allow[g] > 0
	waiter := from[g]
	mu.Unlock()
	if len(marks) == 0 {
		return
	}
	buf := make([]byte, 64<<10)
	buf = buf[:runtime.Stack(buf, false)]
	stack := string(buf)
	if waiter != "" {
		stack += "\n... waited for by (diskguard.Carry):\n" + waiter
	}
	h := Hit{Op: op, Path: path, In: marks[len(marks)-1], Stack: stack, Allowed: allowed}
	k := op + "\x00" + shape(h.Stack)
	mu.Lock()
	hits = append(hits, h)
	first := !said[k] && !allowed
	said[k] = true
	out := sayTo
	mu.Unlock()
	if first && out != nil { // now, as well as in Report: a run that dies of a timeout still says it
		fmt.Fprintf(out, "DISK ON THE UI THREAD (R102): %s %s inside %s\n%s\n", h.Op, h.Path, h.In, h.Stack)
	}
}

// HostUnknown is the opUnknown hit: a host-thread call (call: ui's Open,
// DocumentOf, CheckDisk, CloseFile, Opening.Show) made where the
// workspace cannot know the host's thread: before its first Frame, made
// off the host's thread (no Config.MadeOnHost), and outside EnterUI. Such
// a call names on the disk (it takes its caller for another goroutine),
// which on the host's thread is R102's freeze; out of the port's contract
// (manager ruling, 2026-11-27: ui/DECISIONS.md, "Which goroutine is the UI
// goroutine"). Armed, it is a hit with the caller's stack whatever the
// call then touches, so a host that breaks the contract fails its tests
// rather than freezing on a slow disk. Unarmed it does nothing.
func HostUnknown(call string) {
	if !armed.Load() {
		return
	}
	buf := make([]byte, 64<<10)
	buf = buf[:runtime.Stack(buf, false)]
	h := Hit{Op: OpHostUnknown, Path: call, In: call, Stack: string(buf)}
	k := h.Op + "\x00" + shape(h.Stack)
	g := goid()
	mu.Lock()
	hits = append(hits, h)
	first := !said[k] && expected[g] == 0
	said[k] = true
	out := sayTo
	mu.Unlock()
	if first && out != nil {
		fmt.Fprintf(out, "DISK ON THE UI THREAD (R102): %s: %s before the first Frame, outside EnterUI, on a workspace not made on the host's thread\n%s\n", h.Op, call, h.Stack)
	}
}

// OpHostUnknown is HostUnknown's hits' Op.
const OpHostUnknown = "host thread unknown"

// expected counts, by goroutine, the Expect calls under way (mu).
var expected = map[uint64]int{}

// Expect is for a test that makes HostUnknown's hits on purpose: until
// done runs, the calling goroutine's are collected (Take, TakeIf) but not
// written out as they happen, so a log of the run (LogEnv) holds only the
// ones nobody asked for. Report still lists any left untaken.
func Expect() (done func()) {
	g := goid()
	mu.Lock()
	expected[g]++
	mu.Unlock()
	return func() {
		mu.Lock()
		if expected[g]--; expected[g] <= 0 {
			delete(expected, g)
		}
		mu.Unlock()
	}
}

// Carried is what a goroutine is marked with (its UI marks, its Allows),
// to be carried to a helper goroutine it waits for: that goroutine's file
// system calls are the waiter's (a helper that bounds a call in time,
// gitobj.GuardValue, is the UI thread waiting all the same).
type Carried struct {
	marks []string
	allow int
	stack string // the waiter's, for the hit's report
}

// Carry is what the calling goroutine is marked with (Carried).
func Carry() Carried {
	if !armed.Load() || marked.Load() == 0 {
		return Carried{}
	}
	g := goid()
	mu.Lock()
	c := Carried{marks: append([]string(nil), in[g]...), allow: allow[g]}
	mu.Unlock()
	if len(c.marks) > 0 {
		buf := make([]byte, 64<<10)
		c.stack = string(buf[:runtime.Stack(buf, false)])
	}
	return c
}

// As marks the calling goroutine with c until the returned function runs.
func (c Carried) As() (done func()) {
	if !armed.Load() || len(c.marks) == 0 {
		return nop
	}
	g := goid()
	mu.Lock()
	n := len(in[g])
	in[g] = append(in[g], c.marks...)
	marked.Store(int32(len(in)))
	allow[g] += c.allow
	old, had := from[g]
	from[g] = c.stack
	mu.Unlock()
	return func() {
		mu.Lock()
		if had {
			from[g] = old
		} else {
			delete(from, g)
		}
		if s := in[g]; len(s) >= n {
			if s = s[:n]; len(s) == 0 {
				delete(in, g)
			} else {
				in[g] = s
			}
		}
		marked.Store(int32(len(in)))
		if allow[g] -= c.allow; allow[g] <= 0 {
			delete(allow, g)
		}
		mu.Unlock()
	}
}

// observer, when set (Observe), is told every call on every goroutine.
var observer atomic.Pointer[func(op, path string)]

// Observe makes fn see every file system call made through this package,
// on every goroutine, whatever the guard (tests count the calls a load
// makes under a directory: fn must be safe for concurrent use), until the
// returned function is called.
func Observe(fn func(op, path string)) (stop func()) {
	observer.Store(&fn)
	return func() { observer.Store(nil) }
}

// LogEnv names a file that a hit's report is appended to as well, whole
// (each first hit as it happens, and Report's), when set in the test
// binary's environment: a run's output cut short (a tail, a CI log's
// limit) keeps the stacks there.
const LogEnv = "KAAGAZ_DISKGUARD_LOG"

// logTo is LogEnv's file, opened by Arm.
var logTo io.Writer

// Arm turns the guard on (tests). Hits are collected from now until Take;
// the first hit of each call path is also written to out at once (nil: not),
// and to LogEnv's file when it is set.
func Arm(out io.Writer) {
	mu.Lock()
	if in == nil {
		in, allow, said, from = map[uint64][]string{}, map[uint64]int{}, map[string]bool{}, map[uint64]string{}
	}
	if p := os.Getenv(LogEnv); p != "" && logTo == nil {
		if f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644); err == nil {
			logTo = f // open till the binary exits
		} else {
			fmt.Fprintf(os.Stderr, "diskguard: %s: %v\n", LogEnv, err)
		}
	}
	sayTo = withLog(out)
	mu.Unlock()
	armed.Store(true)
}

// withLog is out and LogEnv's file, either of which may be absent.
func withLog(out io.Writer) io.Writer {
	switch {
	case logTo == nil:
		return out
	case out == nil:
		return logTo
	}
	return io.MultiWriter(out, logTo)
}

// Armed reports whether the guard is on.
func Armed() bool { return armed.Load() }

// TakeIf returns the hits so far that mine says are the caller's and
// forgets them, keeping the others for Report (a test that makes hits on
// purpose takes only its own).
func TakeIf(mine func(Hit) bool) []Hit {
	mu.Lock()
	defer mu.Unlock()
	var out, rest []Hit
	for _, h := range hits {
		if mine(h) {
			out = append(out, h)
		} else {
			rest = append(rest, h)
		}
	}
	hits = rest
	return out
}

// Take returns the hits so far and forgets them.
func Take() []Hit {
	mu.Lock()
	defer mu.Unlock()
	h := hits
	hits = nil
	return h
}

// goid is the calling goroutine's number (internal/goid: no runtime.Stack).
func goid() uint64 { return goidpkg.ID() }

// ---------------------------------------------------------------- the calls

// Stat is os.Stat.
func Stat(name string) (os.FileInfo, error) { Touch("stat", name); return os.Stat(name) }

// Lstat is os.Lstat.
func Lstat(name string) (os.FileInfo, error) { Touch("lstat", name); return os.Lstat(name) }

// ReadDir is os.ReadDir.
func ReadDir(name string) ([]os.DirEntry, error) { Touch("readdir", name); return os.ReadDir(name) }

// Open is os.Open.
func Open(name string) (*os.File, error) { Touch("open", name); return os.Open(name) }

// OpenFile is os.OpenFile.
func OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	Touch("open", name)
	return os.OpenFile(name, flag, perm)
}

// ReadFile is os.ReadFile.
func ReadFile(name string) ([]byte, error) { Touch("read", name); return os.ReadFile(name) }

// WriteFile is os.WriteFile.
func WriteFile(name string, data []byte, perm os.FileMode) error {
	Touch("write", name)
	return os.WriteFile(name, data, perm)
}

// CreateTemp is os.CreateTemp.
func CreateTemp(dir, pattern string) (*os.File, error) {
	Touch("create", dir)
	return os.CreateTemp(dir, pattern)
}

// Rename is os.Rename.
func Rename(from, to string) error { Touch("rename", to); return os.Rename(from, to) }

// Remove is os.Remove.
func Remove(name string) error { Touch("remove", name); return os.Remove(name) }

// RemoveAll is os.RemoveAll.
func RemoveAll(name string) error { Touch("remove", name); return os.RemoveAll(name) }

// MkdirAll is os.MkdirAll.
func MkdirAll(name string, perm os.FileMode) error {
	Touch("mkdir", name)
	return os.MkdirAll(name, perm)
}

// Chtimes is os.Chtimes.
func Chtimes(name string, atime, mtime time.Time) error {
	Touch("chtimes", name)
	return os.Chtimes(name, atime, mtime)
}

// Readlink is os.Readlink.
func Readlink(name string) (string, error) { Touch("readlink", name); return os.Readlink(name) }

// Getwd is os.Getwd.
func Getwd() (string, error) { Touch("getwd", "."); return os.Getwd() }

// EvalSymlinks is filepath.EvalSymlinks.
func EvalSymlinks(p string) (string, error) {
	Touch("evalsymlinks", p)
	return filepath.EvalSymlinks(p)
}

// Abs is filepath.Abs (it asks for the working directory of a relative
// path).
func Abs(p string) (string, error) {
	if !filepath.IsAbs(p) {
		Touch("getwd", p)
	}
	return filepath.Abs(p)
}

// Glob is filepath.Glob.
func Glob(pattern string) ([]string, error) { Touch("glob", pattern); return filepath.Glob(pattern) }

// WalkDir is filepath.WalkDir.
func WalkDir(root string, fn fs.WalkDirFunc) error {
	Touch("walk", root)
	return filepath.WalkDir(root, fn)
}

// Report writes the hits so far to out, one entry per distinct call path
// (with a count), forgets them, and returns how many there were. A test
// binary's TestMain fails the run when it is not 0.
func Report(out io.Writer) int {
	mu.Lock()
	out = withLog(out)
	mu.Unlock()
	if out == nil {
		out = io.Discard
	}
	var hs []Hit
	for _, h := range Take() {
		if !h.Allowed {
			hs = append(hs, h)
		}
	}
	type group struct {
		n   int
		hit Hit
	}
	var order []string
	groups := map[string]*group{}
	for _, h := range hs {
		k := h.Op + "\x00" + shape(h.Stack)
		if g := groups[k]; g != nil {
			g.n++
			continue
		}
		groups[k] = &group{n: 1, hit: h}
		order = append(order, k)
	}
	for _, k := range order {
		g := groups[k]
		fmt.Fprintf(out, "DISK ON THE UI THREAD (R102): %s %s inside %s (%d times)\n%s\n", g.hit.Op, g.hit.Path, g.hit.In, g.n, g.hit.Stack)
	}
	return len(hs)
}

// shape is a stack without its goroutine number, arguments and offsets:
// two hits by one call path have one shape.
func shape(stack string) string {
	var b strings.Builder
	for i, l := range strings.Split(stack, "\n") {
		if i == 0 {
			continue
		}
		if j := strings.LastIndex(l, " +0x"); j >= 0 {
			l = l[:j]
		}
		if j := strings.LastIndex(l, "("); j >= 0 && !strings.HasPrefix(l, "\t") {
			l = l[:j]
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}
