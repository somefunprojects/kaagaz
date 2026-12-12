package filestore

// The exhaustive enumeration (note 10, section 7). Local is straight-line
// code over the sys seam, and over the fake every call is a numbered step.
// So for every scenario this file runs Replace once per step boundary and
// checks the promises mechanically:
//
//	TestEnumCrash                    kill before every call; then every
//	                                 state a power loss at that moment
//	                                 could leave
//	TestEnumRemoveLeftoversDuringSave a second kaagaz opening the file
//	                                 (RemoveLeftovers) before every call
//	TestEnumErrors                   every call failing, once each
//
// Since R43 a killed save is not recovered: the next open deletes what it
// left, and the only stated loss is the overwrite in place's (a mixture
// under the name after a kill or power loss once its first byte is
// written).

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
	"syscall"
	"testing"
)

const (
	eDir    = "/w"
	eTarget = "/w/f.txt"
	eOld    = "old content, as the user was shown it\n"
	eNew    = "NEW content: what the user is saving, a little longer than the old\n"
	eHidden = 0x8000 // UF_HIDDEN
)

var (
	volAPFS   = volume{excl: true, clone: true}
	volLinux  = volume{excl: true}
	volRename = volume{}
)

type scenario struct {
	name      string
	vol       volume
	old       *string // nil: the name holds nothing
	overwrite bool    // the file has a second hard link; saved with Options.Overwrite
	rodir     bool    // ... or sits in a directory that cannot be written
	nolink    bool    // the volume has no hard links either
	maxWrite  int
}

func strp(s string) *string { return &s }

func scenarios() []scenario {
	empty := ""
	return []scenario{
		{name: "apfs", vol: volAPFS, old: strp(eOld)},
		{name: "apfs-empty-old", vol: volAPFS, old: &empty},
		{name: "linux", vol: volLinux, old: strp(eOld)},
		{name: "rename", vol: volRename, old: strp(eOld)},
		{name: "rename-nolink", vol: volRename, old: strp(eOld), nolink: true},
		{name: "apfs-create", vol: volAPFS},
		{name: "rename-create", vol: volRename},
		{name: "overwrite-hardlink", vol: volAPFS, old: strp(eOld + eOld + eOld), overwrite: true, maxWrite: 40},
		{name: "overwrite-rodir", vol: volAPFS, old: strp(eOld + eOld + eOld), overwrite: true, rodir: true, maxWrite: 40},
	}
}

// env is one run's world.
type env struct {
	sc   scenario
	fs   *memfs
	orig *inode // the file as the user was shown it (nil: none)
}

func newEnv(sc scenario) *env {
	fs := newMemfs(sc.vol)
	fs.maxWrite, fs.noLink = sc.maxWrite, sc.nolink
	d := fs.mkdir(eDir, 0o755)
	d.uid = memUID
	e := &env{sc: sc, fs: fs}
	if sc.old != nil {
		n := fs.put(eTarget, *sc.old, 0o640)
		n.gid, n.flags, n.acl = memOtherGID, eHidden, "everyone allow read"
		n.xattr = map[string]string{"user.tag": "v", "com.apple.quarantine": "0083;x"}
		e.orig = n
		if sc.overwrite && !sc.rodir {
			fs.link(eTarget, eDir+"/alias")
		}
	}
	fs.put(eDir+"/victim", "an unrelated file", 0o644)
	fs.put(eDir+"/elsewhere", "E", 0o644)
	if sc.rodir {
		d.mode = 0o555
	}
	fs.clock += 3600e9 // an hour later
	fs.settle()
	return e
}

func (e *env) expect() Expect {
	if e.sc.old == nil {
		return Expect{Absent: true}
	}
	return Expect{Hash: sha256.Sum256([]byte(*e.sc.old))}
}

func (e *env) local(m *memsys) Local { return Local{sys: m} }

func (e *env) replace(m *memsys, content string) (Result, error) {
	return e.local(m).Replace(context.Background(), eTarget, e.expect(), sha256.Sum256([]byte(content)), []byte(content), Options{Overwrite: e.sc.overwrite})
}

// under returns what the name holds: "" kind for nothing.
func (e *env) under() *inode { return e.fs.get(eTarget) }

func (e *env) content() (string, bool) {
	n := e.under()
	if n == nil || n.kind != Regular {
		return "", false
	}
	return string(n.data), true
}

// markers of a clean run.
type markers struct {
	n      int // number of calls
	commit int // the one call that changes what the name holds (first Pwrite for an overwrite)
	trace  []string
}

func cleanRun(t *testing.T, sc scenario) markers {
	t.Helper()
	e := newEnv(sc)
	m := newMemsys(e.fs)
	res, err := e.replace(m, eNew)
	if err != nil {
		t.Fatalf("%s: clean run: %v\n%s", sc.name, err, strings.Join(m.trace, "\n"))
	}
	if got, _ := e.content(); got != eNew || !res.Now.Hashed || res.ChangedSince || !res.Durable {
		t.Fatalf("%s: clean run: file %q, result %+v", sc.name, got, res)
	}
	mk := markers{n: len(m.trace), commit: -1, trace: m.trace}
	wfd := ""
	for i, c := range m.trace {
		switch {
		case strings.HasPrefix(c, "Renameat ") && strings.Contains(c, " f.txt "):
			mk.commit = i
		case sc.overwrite && strings.HasPrefix(c, "Openat f.txt 1"):
			wfd = strings.Fields(m.trace[i+1])[1] // the Fstat that follows names the descriptor
		case sc.overwrite && mk.commit < 0 && wfd != "" && strings.HasPrefix(c, "Pwrite "+wfd+" "):
			mk.commit = i
		}
	}
	if mk.commit < 0 {
		t.Fatalf("%s: no commit call in the trace\n%s", sc.name, strings.Join(m.trace, "\n"))
	}
	return mk
}

// ---- promises that hold in every run --------------------------------------

// noUndo checks the trace of one Replace: at most one call touches the
// name, nothing is renamed after it, the name is never unlinked.
func noUndo(t *testing.T, id string, trace []string) {
	t.Helper()
	commits := 0
	for _, c := range trace {
		f := strings.Fields(c)
		switch {
		case f[0] == "Renameat" && (f[1] == "f.txt" || f[2] == "f.txt"):
			if commits++; commits > 1 || f[1] == "f.txt" {
				t.Errorf("%s: a second rename touches the name, or the name was renamed away: %s", id, c)
			}
		case f[0] == "Renameat" && commits > 0:
			t.Errorf("%s: a rename after the commit: %s", id, c)
		case f[0] == "Unlinkat" && f[1] == "f.txt":
			t.Errorf("%s: the name was unlinked", id)
		}
	}
}

// leftNames lists what saves left beside the file.
func leftNames(fs *memfs) []string {
	var out []string
	for _, n := range fs.names(eDir) {
		if strings.HasPrefix(n, tempPrefix) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// nextOpen is what the next open of the file does: delete what saves left
// beside it. Nothing may remain, and nothing else may change.
func nextOpen(t *testing.T, id string, e *env) {
	t.Helper()
	m := newMemsys(e.fs)
	others := map[string]*inode{}
	for _, n := range e.fs.names(eDir) {
		if !strings.HasPrefix(n, tempPrefix) {
			others[n] = e.fs.get(eDir + "/" + n)
		}
	}
	if err := (Local{sys: m}).RemoveLeftovers(context.Background(), eTarget); err != nil {
		t.Errorf("%s: RemoveLeftovers: %v", id, err)
	}
	if got := leftNames(e.fs); len(got) > 0 {
		t.Errorf("%s: left behind after the next open: %v", id, got)
	}
	for n, i := range others {
		if e.fs.get(eDir+"/"+n) != i {
			t.Errorf("%s: the next open touched %s", id, n)
		}
	}
	if len(m.misuse) > 0 {
		t.Errorf("%s: next open: %v", id, m.misuse)
	}
}

// attrsKept: the file under the name has the attributes the user's file
// had (promise S8).
func (e *env) attrsKept(n *inode) string {
	o := e.orig
	switch {
	case n.mode != 0o640:
		return fmt.Sprintf("mode %o", n.mode)
	case n.uid != memUID || n.gid != memOtherGID:
		return fmt.Sprintf("owner %d:%d", n.uid, n.gid)
	case n.flags != eHidden:
		return fmt.Sprintf("flags %x", n.flags)
	case n.xattr["user.tag"] != "v" || n.xattr["com.apple.quarantine"] != "0083;x":
		return fmt.Sprintf("xattrs %v", n.xattr)
	case e.sc.vol.clone && n.acl != "everyone allow read":
		return "ACL lost"
	case e.sc.vol.clone && o != nil && n.btime != o.btime:
		return "creation time changed"
	}
	return ""
}

// ---- TestEnumCrash ---------------------------------------------------------

func TestEnumCrash(t *testing.T) {
	kills, losses := 0, 0
	for _, sc := range scenarios() {
		mk := cleanRun(t, sc)
		for k := 0; k <= mk.n; k++ {
			id := fmt.Sprintf("%s kill before call %d (%s)", sc.name, k, at(mk, k))
			e := newEnv(sc)
			m := newMemsys(e.fs)
			m.hook = func(n int, _ string) {
				if n == k {
					m.kill()
				}
			}
			res, err := e.replace(m, eNew)
			if k == mk.n {
				m.kill()
			}
			noUndo(t, id, m.trace)
			kills++
			// every state a power loss now could leave, and the state a
			// kill leaves (the live one, checked last)
			states := e.fs.powerLoss()
			losses += len(states)
			for i, fs := range append(states, e.fs) {
				sid := fmt.Sprintf("%s, power-loss state %d of %d", id, i, len(states))
				if i == len(states) {
					sid = id
				}
				ce := *e
				ce.fs = fs
				ce.orig = nil
				if e.orig != nil {
					ce.orig = fs.inodes[e.orig.ino]
				}
				checkCrash(t, sid, &ce, mk, k, res, err, i == len(states))
			}
		}
	}
	t.Logf("%d kill points, %d power-loss states", kills, losses)
}

func at(mk markers, k int) string {
	if k >= len(mk.trace) {
		return "after the last call"
	}
	return mk.trace[k]
}

func checkCrash(t *testing.T, id string, e *env, mk markers, k int, res Result, err error, killed bool) {
	t.Helper()
	got, isFile := e.content()
	old := ""
	if e.sc.old != nil {
		old = *e.sc.old
	}
	mixture := false
	switch {
	case e.sc.old == nil && !isFile && e.under() == nil: // still nothing
	case isFile && got == eNew:
		if e.sc.old != nil && !e.sc.overwrite {
			if why := e.attrsKept(e.under()); why != "" {
				t.Errorf("%s: the new file lost attributes: %s", id, why)
			}
		}
	case isFile && e.sc.old != nil && got == old:
	case e.sc.overwrite && isFile:
		mixture = true // the stated loss: only on the overwrite route, from its first byte on
		if k <= mk.commit {
			t.Errorf("%s: a mixture under the name before the first byte was written: %q", id, got)
		}
	default:
		t.Errorf("%s: the name holds neither the old nor the new content: %q (file %v)", id, got, isFile)
	}
	// "saved" was reported before the crash: it must have survived it
	if k == mk.n && err == nil && res.Durable && got != eNew {
		t.Errorf("%s: reported saved and durable, yet the name holds %q", id, got)
	}
	nextOpen(t, id, e)
	if !killed {
		return
	}
	// The user saves again (a retry of the same request), conditional on
	// what is there.
	m := newMemsys(e.fs)
	exp := e.expect()
	if mixture {
		exp = Expect{Hash: sha256.Sum256([]byte(got))}
	}
	rres, rerr := e.local(m).Replace(context.Background(), eTarget, exp, sha256.Sum256([]byte(eNew)), []byte(eNew), Options{Overwrite: e.sc.overwrite})
	if got, _ := e.content(); rerr != nil || got != eNew {
		t.Errorf("%s: saving again after the crash: %v, file %q", id, rerr, got)
	}
	// The retry may find the new content already there (the crash came
	// after the commit) and write nothing. "Saved" must then be as durable
	// as after any save: no power loss from here on may bring the old
	// content back.
	if rerr == nil && rres.Durable {
		for i, fs := range e.fs.powerLoss() {
			if n := fs.get(eTarget); n == nil || string(n.data) != eNew {
				t.Errorf("%s: saved again (how %d) and reported durable, yet power-loss state %d does not hold the new content", id, rres.How, i)
			}
		}
	}
	if rest := leftNames(e.fs); len(rest) > 0 {
		t.Errorf("%s: after saving again, still there: %v", id, rest)
	}
}

// ---- TestEnumRemoveLeftoversDuringSave -----------------------------------

// A second kaagaz opens the file (and so deletes leftovers) before every
// call of a save. The running save holds its temporary file locked from
// soon after it is made; before that (a clone not yet bound to a
// descriptor) the second process may delete it, and the save then fails.
// Nothing may be lost and nothing wrong may be reported.
func TestEnumRemoveLeftoversDuringSave(t *testing.T) {
	cases, failed := 0, 0
	for _, sc := range scenarios() {
		mk := cleanRun(t, sc)
		for k := 0; k <= mk.n; k++ {
			id := fmt.Sprintf("%s: second process opens the file before call %d (%s)", sc.name, k, at(mk, k))
			e := newEnv(sc)
			m := newMemsys(e.fs)
			m.hook = func(n int, _ string) {
				if n == k {
					m2 := newMemsys(e.fs)
					(Local{sys: m2}).RemoveLeftovers(context.Background(), eTarget)
					m2.kill()
				}
			}
			res, err := e.replace(m, eNew)
			cases++
			got, _ := e.content()
			old := ""
			if e.sc.old != nil {
				old = *e.sc.old
			}
			switch {
			case err == nil && (got != eNew || res.ChangedSince):
				t.Errorf("%s: saved, file %q, result %+v", id, got, res)
			case err != nil && got != old && !(e.sc.overwrite && errors.Is(err, ErrDamaged)):
				t.Errorf("%s: the save failed (%v) and the file is %q", id, err, got)
			case err != nil:
				failed++
			}
			if rest := leftNames(e.fs); len(rest) > 0 {
				t.Errorf("%s: left: %v", id, rest)
			}
		}
	}
	t.Logf("%d cases, %d saves failed safely", cases, failed)
}

// ---- TestEnumErrors ---------------------------------------------------------

// Every call fails once. A refusal leaves the name and its attributes as
// they were and nothing behind (promise S5) unless the call that failed
// was the removal of the temporary file itself; the next open removes
// that. After the commit no failure is reported as a failed save.
func TestEnumErrors(t *testing.T) {
	cases := 0
	for _, sc := range scenarios() {
		mk := cleanRun(t, sc)
		for _, errno := range []error{errIO, errNoSpace, errPerm} {
			for k := 0; k < mk.n; k++ {
				id := fmt.Sprintf("%s: call %d (%s) fails with %v", sc.name, k, at(mk, k), errno)
				e := newEnv(sc)
				before := e.fs.copy()
				m := newMemsys(e.fs)
				m.failAt, m.failErr = k, errno
				res, err := e.replace(m, eNew)
				cases++
				noUndo(t, id, m.trace)
				got, isFile := e.content()
				old := ""
				if e.sc.old != nil {
					old = *e.sc.old
				}
				switch {
				case err == nil:
					if got != eNew {
						t.Errorf("%s: reported saved, file %q", id, got)
					}
					if strings.HasPrefix(at(mk, k), "FullSync") && res.Durable {
						t.Errorf("%s: a sync failed and the result says durable", id)
					}
					if k < mk.commit && !tolerated(at(mk, k)) {
						t.Errorf("%s: a failure before the commit was ignored", id)
					}
				case errors.Is(err, ErrDamaged):
					if !e.sc.overwrite || k < mk.commit {
						t.Errorf("%s: %v", id, err)
					}
				case k > mk.commit && !e.sc.overwrite:
					t.Errorf("%s: a failure after the commit was reported as a failed save: %v", id, err)
				default:
					// refused: nothing changed
					if e.sc.old == nil && e.under() != nil {
						t.Errorf("%s: refused (%v) and the name exists", id, err)
					}
					if e.sc.old != nil && (!isFile || got != old) {
						t.Errorf("%s: refused (%v) and the file is %q", id, err, got)
					}
					if e.orig != nil {
						o := before.inodes[e.orig.ino]
						if n := e.under(); n != e.orig || n.mode != o.mode || n.gid != o.gid || n.flags != o.flags || n.nlink != o.nlink || n.mtime != o.mtime || n.acl != o.acl || fmt.Sprint(n.xattr) != fmt.Sprint(o.xattr) {
							t.Errorf("%s: refused (%v) and the file's attributes changed", id, err)
						}
					}
					// (a failed look at our own temporary file cannot prove it
					// ours: it stays, and the next open removes it)
					if rest := leftNames(e.fs); len(rest) > 0 && !strings.HasPrefix(at(mk, k), "Unlinkat") && !strings.HasPrefix(at(mk, k), "Fstatat "+tempPrefix) && !strings.HasPrefix(at(mk, k), "Fstat ") {
						t.Errorf("%s: refused (%v) and left %v behind", id, err, rest)
					}
				}
				nextOpen(t, id, e)
			}
		}
	}
	t.Logf("%d (call, error) cases", cases)
}

// tolerated: a call whose failure before the commit may be ignored.
// The lock is advisory, the spelling falls back to the name given, and a
// directory that cannot be asked about is one that cannot be written (the
// route for that is refusal, or the overwrite that was asked for).
func tolerated(call string) bool {
	return strings.HasPrefix(call, "TryLock") || strings.HasPrefix(call, "Spelling") || call == "Faccessat ."
}

var (
	errIO      error = syscall.EIO
	errNoSpace error = syscall.ENOSPC
	errPerm    error = syscall.EPERM
)
