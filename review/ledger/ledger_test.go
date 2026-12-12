package ledger

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/changeset/changesettest"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

func seeds() int {
	if n, err := strconv.Atoi(os.Getenv("KAAGAZ_SEEDS")); err == nil && n > 0 {
		return n
	}
	if testing.Short() {
		return 1
	}
	return 4
}

// needGit skips only when git is missing: small repositories run under
// -short (ruling R30); tests on generated repositories say so themselves.
func needGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
}

func load(t *testing.T, dir, base, target string) *Ledger {
	t.Helper()
	cs, err := changeset.Load(context.Background(), dir, base, target, changeset.Options{Git: gitsource.Git, HugeBytes: changesettest.HugeBytes})
	if err != nil {
		t.Fatal(err)
	}
	l, err := Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func generated(t *testing.T, seed uint64) (*changesettest.Repo, string, *Ledger) {
	r := changesettest.New(t, seed)
	base := r.Head()
	r.Round()
	r.EditAll()
	r.EditRandom(10)
	return r, base, load(t, r.Dir, base, "")
}

// TestLedgerInvariants checks, on generated change sets: the change set's
// own checks pass (I1-I5) and the partition holds (I6); and building twice,
// with one thread and with many, gives identical ids (I10).
func TestLedgerInvariants(t *testing.T) {
	needGit(t)
	for seed := range seeds() {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r, base, l := generated(t, uint64(seed))
			if err := l.ChangeSet.Verify(); err != nil {
				t.Fatalf("ChangeSet.Verify: %v", err)
			}
			if err := l.CheckPartition(); err != nil {
				t.Fatalf("CheckPartition: %v", err)
			}

			prev := runtime.GOMAXPROCS(1)
			l1 := load(t, r.Dir, base, "")
			runtime.GOMAXPROCS(prev)
			if !slices.Equal(ids(l), ids(l1)) {
				t.Fatal("atom ids differ between loads with 1 and many threads")
			}
		})
	}
}

func ids(l *Ledger) []AtomID {
	var out []AtomID
	for _, a := range l.Atoms {
		out = append(out, a.ID)
	}
	return out
}

// TestPartitionDetectsDamage breaks the partition in each way it can break
// and checks that CheckPartition reports it.
func TestPartitionDetectsDamage(t *testing.T) {
	if testing.Short() {
		t.Skip("generated repository; full tier (TestLedgerInvariants checks the partition under -short)")
	}
	needGit(t)
	_, _, l := generated(t, 7)
	if err := l.CheckPartition(); err != nil {
		t.Fatal(err)
	}
	if len(l.Units) < 3 {
		t.Fatal("too few units")
	}
	damage := map[string]func(l *Ledger){
		"atom in two units": func(l *Ledger) { l.Units[1].Atoms = append(l.Units[1].Atoms, l.Units[0].Atoms[0]) },
		"atom in no unit":   func(l *Ledger) { l.Units[1].Atoms = nil },
		"unit dropped":      func(l *Ledger) { l.Units = l.Units[1:] },
		"unit id changed":   func(l *Ledger) { l.Units[0].ID[0] ^= 1 },
		"atom id changed":   func(l *Ledger) { l.Atoms[0].ID[0] ^= 1 },
		"atom content changed": func(l *Ledger) {
			c := *l.Atoms[2].Change
			c.Path += "x"
			l.Atoms[2].Change = &c
		},
		"unknown atom in unit": func(l *Ledger) { l.Units[0].Atoms = []AtomID{{1, 2, 3}} },
		"atom dropped":         func(l *Ledger) { l.Atoms = l.Atoms[:len(l.Atoms)-1] },
	}
	for name, f := range damage {
		c := clone(l)
		f(c)
		if err := c.CheckPartition(); err == nil {
			t.Errorf("%s: not detected", name)
		}
	}
}

// clone returns a deep enough copy of l for damaging.
func clone(l *Ledger) *Ledger {
	c := *l
	c.Atoms = slices.Clone(l.Atoms)
	c.Units = slices.Clone(l.Units)
	for i := range c.Units {
		c.Units[i].Atoms = slices.Clone(c.Units[i].Atoms)
	}
	return &c
}

// TestUnreadableFingerprint: the fingerprint of a unit whose file cannot be
// read does not depend on the error text.
func TestUnreadableFingerprint(t *testing.T) {
	needGit(t)
	r := changesettest.New(t, 21)
	base := r.Head()
	p := filepath.Join(r.Dir, "secret.txt")
	os.WriteFile(p, []byte("s\n"), 0)
	t.Cleanup(func() { os.Chmod(p, 0o644) })
	l := load(t, r.Dir, base, "")
	var u *Unit
	for i := range l.Units {
		for _, id := range l.Units[i].Atoms {
			if a, ok := l.Atom(id); ok && a.Change.Kind == changeset.KindUnreadable {
				u = &l.Units[i]
			}
		}
	}
	if u == nil {
		t.Skip("file readable (running as root?)")
	}
	a, _ := l.Atom(u.Atoms[0])
	c := *a.Change
	c.Detail = "some other machine's error text"
	if Fingerprint(a.File, &c) != a.ID {
		t.Fatal("the fingerprint of an unreadable atom depends on the error text")
	}
}
