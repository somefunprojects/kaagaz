package filestore

// Single cases over the fake file system: the things the enumeration does
// not vary (what the file is like before the save, what the volume is
// like), and the findings of the attack on note 10 that are about a
// sequence of calls rather than one boundary.

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/trace-*.txt from the current call sequences")

var tempRe = regexp.MustCompile(`\.dtsave-[0-9a-f]+-[0-9a-f]{8}\b`)

func normalTrace(trace []string) string {
	var b strings.Builder
	for _, c := range trace {
		b.WriteString(tempRe.ReplaceAllString(c, "TEMP"))
		b.WriteByte('\n')
	}
	return b.String()
}

// The call sequence of an undisturbed save is pinned, per scenario. The
// stated windows are positions in these sequences (the enumeration finds
// its markers in the trace it is given), so a change to the order of
// calls (a look moved away from the commit, a sync dropped) must show up
// here and be accepted on purpose: go test -run TestFakeGoldenTraces
// -update-golden.
func TestFakeGoldenTraces(t *testing.T) {
	for _, sc := range scenarios() {
		got := normalTrace(cleanRun(t, sc).trace)
		file := filepath.Join("testdata", "trace-"+sc.name+".txt")
		if *updateGolden {
			os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: the sequence of system calls of a save changed.\n--- got\n%s--- want\n%s", sc.name, got, want)
		}
	}
}

type fakeCase struct {
	e *env
	m *memsys
	l Local
}

func newCase(sc scenario) *fakeCase {
	e := newEnv(sc)
	m := newMemsys(e.fs)
	return &fakeCase{e: e, m: m, l: Local{sys: m}}
}

func (c *fakeCase) save(content string, opt Options) (Result, error) {
	return c.l.Replace(context.Background(), eTarget, c.e.expect(), sha256.Sum256([]byte(content)), []byte(content), opt)
}

func (c *fakeCase) clean(t *testing.T, what string) {
	t.Helper()
	if n := leftNames(c.e.fs); len(n) > 0 {
		t.Errorf("%s: left behind %v", what, n)
	}
	if len(c.m.misuse) > 0 {
		t.Errorf("%s: %v", what, c.m.misuse)
	}
}

var apfs = scenario{name: "apfs", vol: volAPFS, old: strp(eOld)}

// Attack B4. A file whose ACL denies deleting it: the clone inherits the
// entry, the exchange is refused, and our own clone cannot be unlinked
// until its ACL is cleared. Expected: a refusal that offers the overwrite,
// nothing left beside the file, the file and its ACL untouched.
func TestFakeDenyDeleteACL(t *testing.T) {
	c := newCase(apfs)
	c.e.orig.denyDelete = true
	c.e.fs.settle()
	_, err := c.save(eNew, Options{})
	if !errors.Is(err, ErrNeedsOverwrite) {
		t.Fatalf("%v, want ErrNeedsOverwrite", err)
	}
	c.clean(t, "refused")
	if got, _ := c.e.content(); got != eOld || !c.e.orig.denyDelete || c.e.orig.acl == "" {
		t.Errorf("the file or its ACL changed: %q", got)
	}
	// the overwrite the user is offered
	res, err := c.save(eNew, Options{Overwrite: true})
	if got, _ := c.e.content(); err != nil || res.How != Overwritten || got != eNew || !c.e.orig.denyDelete {
		t.Errorf("overwrite: %v %+v %q", err, res, got)
	}
	c.clean(t, "overwritten")
}

// The immutable flag is set after our look: the clone carries it and can
// neither be written nor unlinked as it is.
func TestFakeFlagSetAfterTheLook(t *testing.T) {
	c := newCase(apfs)
	c.m.hook = func(k int, call string) {
		if strings.HasPrefix(call, "Cloneat") {
			c.e.orig.flags |= 0x2
		}
	}
	_, err := c.save(eNew, Options{})
	if !errors.Is(err, ErrReadOnly) && !errors.Is(err, ErrChanged) {
		t.Fatalf("%v", err)
	}
	c.clean(t, "refused")
	if got, _ := c.e.content(); got != eOld {
		t.Errorf("file %q", got)
	}
}

// A mode that cannot be reproduced: set-group-id for a group the user is
// not in is dropped silently by fchmod. The save must notice and refuse,
// not replace the file by one without the bit.
func TestFakeModeThatCannotBeReproduced(t *testing.T) {
	c := newCase(apfs)
	c.e.orig.gid, c.e.orig.mode = memDirGID, 0o2640
	c.e.fs.settle()
	_, err := c.save(eNew, Options{})
	if !errors.Is(err, ErrNeedsOverwrite) {
		t.Fatalf("%v, want ErrNeedsOverwrite", err)
	}
	c.clean(t, "refused")
	if c.e.orig.mode != 0o2640 {
		t.Errorf("mode %o", c.e.orig.mode)
	}
	// a group the user is not in at all
	c = newCase(apfs)
	c.e.orig.gid = 99
	c.e.fs.settle()
	if _, err := c.save(eNew, Options{}); !errors.Is(err, ErrNeedsOverwrite) {
		t.Fatalf("foreign group: %v, want ErrNeedsOverwrite", err)
	}
	c.clean(t, "refused")
	// set-id bits that can be kept are kept (writing clears them, the
	// clone drops them)
	c = newCase(apfs)
	c.e.orig.mode = 0o6750
	c.e.fs.settle()
	if _, err := c.save(eNew, Options{}); err != nil || c.e.under().mode != 0o6750 {
		t.Errorf("set-id bits: %v, mode %o", err, c.e.under().mode)
	}
}

// Another user's file, a read-only file, a read-only volume, a full
// volume, a sync that is not a full sync.
func TestFakeRefusals(t *testing.T) {
	c := newCase(apfs)
	c.e.orig.uid = 0
	c.e.orig.mode = 0o666
	if _, err := c.save(eNew, Options{}); !errors.Is(err, ErrNeedsOverwrite) {
		t.Errorf("another user's file: %v", err)
	}
	c = newCase(apfs)
	c.e.orig.mode = 0o440
	if _, err := c.save(eNew, Options{Overwrite: true}); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only file: %v", err)
	}
	c = newCase(apfs)
	c.e.orig.mode = 0o200
	if _, err := c.save(eNew, Options{Overwrite: true}); !errors.Is(err, ErrUnreadable) {
		t.Errorf("unreadable file: %v", err)
	}
	c = newCase(apfs)
	c.e.fs.vol.readOnly = true
	if _, err := c.save(eNew, Options{Overwrite: true}); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only volume: %v", err)
	}
	for _, sc := range scenarios() {
		c = newCase(sc)
		c.e.fs.full = true
		_, err := c.save(eNew, Options{Overwrite: sc.overwrite})
		got, _ := c.e.content()
		old := ""
		if sc.old != nil {
			old = *sc.old
		}
		switch {
		case sc.overwrite: // in place, no longer than the old content: no room needed (R43: no copy)
			if err != nil || got != eNew {
				t.Errorf("%s, full volume: %v, file %q", sc.name, err, got)
			}
		case !errors.Is(err, ErrNoSpace) || got != old:
			t.Errorf("%s, full volume: %v, file %q", sc.name, err, got)
		}
		c.clean(t, sc.name+", full volume")
	}
	c = newCase(apfs)
	c.e.fs.notFull = true
	if res, err := c.save(eNew, Options{}); err != nil || res.Durable {
		t.Errorf("only a weak sync was possible: %v, durable %v", err, res.Durable)
	}
	c = newCase(apfs)
	if _, err := c.l.Replace(context.Background(), eTarget, c.e.expect(), Hash{1}, []byte(eNew), Options{}); !errors.Is(err, ErrContentMismatch) {
		t.Errorf("content that is not what its hash says: %v", err)
	}
}

// Things that are not regular files are refused before they are opened,
// in reads and in saves, and nothing is ever read from one.
func TestFakeNotRegular(t *testing.T) {
	for _, k := range []Kind{Dir, FIFO, Socket, Device} {
		c := newCase(scenario{name: "x", vol: volAPFS})
		if k == Dir {
			c.e.fs.mkdir(eTarget, 0o755)
		} else {
			c.e.fs.special(eTarget, k, "")
		}
		ctx := context.Background()
		if _, _, err := c.l.Read(ctx, eTarget); !errors.Is(err, ErrNotRegular) {
			t.Errorf("Read of %v: %v", k, err)
		}
		if _, err := c.l.Stat(ctx, eTarget); !errors.Is(err, ErrNotRegular) {
			t.Errorf("Stat of %v: %v", k, err)
		}
		for _, e := range []Expect{{Absent: true}, {Hash: sha256.Sum256(nil)}} {
			if _, err := c.l.Replace(ctx, eTarget, e, sha256.Sum256([]byte(eNew)), []byte(eNew), Options{Overwrite: true}); !errors.Is(err, ErrNotRegular) && !errors.Is(err, ErrChanged) {
				t.Errorf("Replace over %v: %v", k, err)
			}
		}
		if err := c.l.RemoveLeftovers(ctx, eTarget); err != nil {
			t.Errorf("RemoveLeftovers of %v: %v", k, err)
		}
		for _, call := range c.m.trace {
			if strings.HasPrefix(call, "Openat f.txt") || strings.HasPrefix(call, "Pread") {
				t.Errorf("%v under the name: %s", k, call)
			}
		}
		c.clean(t, k.String())
		if n := c.e.under(); n == nil || n.kind != k {
			t.Errorf("%v is gone", k)
		}
	}
}

// Symbolic links: saved through, the link kept; a dangling link's target
// is created; a loop is an error after a bounded number of looks.
func TestFakeSymlinks(t *testing.T) {
	ctx := context.Background()
	c := newCase(apfs)
	fs := c.e.fs
	fs.mkdir("/links", 0o755).uid = memUID
	fs.special("/links/a", Symlink, "b")
	fs.special("/links/b", Symlink, eTarget)
	fs.special("/links/dangling", Symlink, "/w/not-yet")
	fs.special("/links/loop1", Symlink, "loop2")
	fs.special("/links/loop2", Symlink, "loop1")
	data, id, err := c.l.Read(ctx, "/links/a")
	if err != nil || string(data) != eOld {
		t.Fatalf("read through two links: %q %v", data, err)
	}
	e, _ := id.Expect()
	if _, err := c.l.Replace(ctx, "/links/a", e, sha256.Sum256([]byte(eNew)), []byte(eNew), Options{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.e.content(); got != eNew || fs.get("/links/a").kind != Symlink || fs.get("/links/b").kind != Symlink {
		t.Errorf("target %q, links %v %v", got, fs.get("/links/a").kind, fs.get("/links/b").kind)
	}
	if _, id, err := c.l.Read(ctx, "/links/dangling"); err != nil || id.Exists {
		t.Errorf("dangling link: %+v %v", id, err)
	}
	if _, err := c.l.Replace(ctx, "/links/dangling", Expect{Absent: true}, sha256.Sum256([]byte(eNew)), []byte(eNew), Options{}); err != nil {
		t.Fatal(err)
	}
	if n := fs.get("/w/not-yet"); n == nil || string(n.data) != eNew || fs.get("/links/dangling").kind != Symlink {
		t.Errorf("dangling link: target %v", n)
	}
	calls := len(c.m.trace)
	if _, _, err := c.l.Read(ctx, "/links/loop1"); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("loop: %v", err)
	}
	if _, err := c.l.Replace(ctx, "/links/loop1", Expect{Absent: true}, sha256.Sum256(nil), nil, Options{}); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("loop: %v", err)
	}
	if n := len(c.m.trace) - calls; n > 250 {
		t.Errorf("a loop of links took %d calls", n)
	}
	c.clean(t, "links")
}

// A volume that folds case and has no exchange: the entry keeps its
// spelling when the file is saved under another one. (On such a volume a
// plain rename takes the spelling it is given; Local passes the stored
// one.)
func TestFakeSpellingIsKept(t *testing.T) {
	for _, vol := range []volume{volRename, volAPFS} {
		c := newCase(scenario{name: "fold", vol: vol, old: strp(eOld)})
		c.e.fs.caseFold = true
		res, err := c.l.Replace(context.Background(), "/w/F.TXT", c.e.expect(), sha256.Sum256([]byte(eNew)), []byte(eNew), Options{})
		if err != nil || res.ChangedSince {
			t.Fatalf("%v %+v", err, res)
		}
		names := c.e.fs.names(eDir)
		ok := false
		for _, n := range names {
			ok = ok || n == "f.txt"
			if n == "F.TXT" {
				t.Errorf("the entry was respelled: %v", names)
			}
		}
		if got, _ := c.e.content(); !ok || got != eNew {
			t.Errorf("entries %v, content %q", names, got)
		}
	}
}
