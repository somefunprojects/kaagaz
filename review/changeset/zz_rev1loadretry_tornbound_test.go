package changeset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// When a repository's first load of the session hits maxScans and ends torn
// with an empty WorkList, it must not record empty settings as the session's
// baseline and poison every subsequent clean load with LocalRulesChanged=true.
func TestZZRev1LoadRetryTornFirstLoadSettingsPoison(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	r.write("b.txt", "b\n")
	r.commit()
	r.git("config", "core.hooksPath", ".githooks")

	countWaits(t, nil)
	g := &failingList{GitList: testGit, fail: func(n int) error { return goneErr("b.txt") }}
	cs1, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: g, MaxScans: 2})
	if err != nil || !cs1.Torn {
		t.Fatalf("first Load: err=%v torn=%v; want torn", err, cs1 != nil && cs1.Torn)
	}

	cs2, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if cs2.LocalRulesChanged {
		t.Errorf("second Load has LocalRulesChanged=true though no git setting changed (first torn load poisoned settingsSeen with empty Settings)")
	}
}

type failingSubmodulesList struct {
	failingList
	subCalls atomic.Int32
}

func (f *failingSubmodulesList) Submodules(ctx context.Context, dir string, paths []string) (map[string]string, error) {
	f.subCalls.Add(1)
	return nil, errors.New("git status failed (exit 128): fatal: stat 'sub': No such file or directory.")
}

// In a repository with a submodule, giving up on List at maxScans must end
// torn without calling Submodules (which can fail the load with an error
// instead of returning the torn ChangeSet).
func TestZZRev1LoadRetryTornSkipsSubmodules(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	r.commit()
	// A real checked-out submodule so base.go populates bsrc.gitlinks["sub"].
	sub := filepath.Join(r.dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	subRepo := &repoT{t: t, dir: sub}
	subRepo.git("init", "-q")
	subRepo.git("config", "user.name", "t")
	subRepo.git("config", "user.email", "t@t")
	subRepo.write("s.txt", "s\n")
	subRepo.commit()
	r.git("add", "sub")
	r.git("commit", "-q", "-m", "sub")

	countWaits(t, nil)
	g := &failingSubmodulesList{
		failingList: failingList{GitList: testGit, fail: func(n int) error { return goneErr("a.txt") }},
	}
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: g, MaxScans: 2})
	if err != nil {
		t.Fatalf("Load returned error %v; want torn ChangeSet", err)
	}
	if !cs.Torn {
		t.Errorf("cs.Torn = false; want true")
	}
	if n := g.subCalls.Load(); n != 0 {
		t.Errorf("Submodules called %d times after List gave up at MaxScans; want 0", n)
	}
}
