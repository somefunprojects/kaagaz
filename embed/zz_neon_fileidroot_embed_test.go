package embed

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// seedSweepDelay writes stale session.json.tmp.* entries in StateDir so
// loadBook's onQueue("opening the comments") -> sweepSession takes a few
// milliseconds between close(e.rooted) and e.makeWorkspace().
func seedSweepDelay(t *testing.T, stateDir string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		p := filepath.Join(stateDir, fmt.Sprintf("session.json.tmp.%04d", i))
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func waitReady(t *testing.T, ed *Editor) {
	t.Helper()
	select {
	case <-ed.ready:
	case <-time.After(20 * time.Second):
		t.Fatal("editor did not become ready in 20s")
	}
}

// Attack 1 & 5: embed.New with wrong-case, symlinked, and NFD roots (and with
// a custom Options.Store where e.local is false) must unify a.go and its
// symlinks into one document/tab.
func TestZZNeonFileidrootCanonicalizedRootsAndCustomStore(t *testing.T) {
	base := t.TempDir()
	realBase, err := comments.Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(realBase, "Proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "a.go"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.go", filepath.Join(proj, "rel.go")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(proj, "a.go"), filepath.Join(proj, "abs.go")); err != nil {
		t.Fatal(err)
	}
	via := filepath.Join(realBase, "via")
	if err := os.Symlink(proj, via); err != nil {
		t.Fatal(err)
	}

	checkOneTab := func(t *testing.T, label string, o Options) {
		t.Helper()
		r := newRig(t, o)
		waitReady(t, r.ed)
		r.open("a.go", Lines{})
		r.open("rel.go", Lines{})
		r.open("abs.go", Lines{})
		r.settle()
		tabs := tabPaths(r.tabs())
		if len(tabs) != 1 || tabs[0] != "a.go" {
			t.Fatalf("%s: tabs = %v, want [a.go]", label, tabs)
		}
	}

	t.Run("symlink_root", func(t *testing.T) {
		checkOneTab(t, "symlink_root", Options{Root: via})
	})
	if _, err := os.Stat(filepath.Join(realBase, "proj")); err == nil {
		t.Run("wrong_case_root", func(t *testing.T) {
			checkOneTab(t, "wrong_case_root", Options{Root: filepath.Join(realBase, "proj")})
		})
	}
	t.Run("custom_store_symlink_root", func(t *testing.T) {
		checkOneTab(t, "custom_store", Options{
			Root:  via,
			Store: filestore.Local{Poll: 300 * time.Millisecond},
		})
	})
	t.Run("nfd_root", func(t *testing.T) {
		nfc, nfd := "caf\u00e9", "cafe\u0301"
		dir := filepath.Join(realBase, nfc)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(realBase, nfd)); err != nil {
			t.Skip("volume does not fold NFC/NFD")
		}
		diskRoot, err := comments.Canonical(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(diskRoot, "a.go"), []byte(sample), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("a.go", filepath.Join(diskRoot, "rel.go")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(diskRoot, "a.go"), filepath.Join(diskRoot, "abs.go")); err != nil {
			t.Fatal(err)
		}
		other := nfd
		if filepath.Base(diskRoot) == nfd {
			other = nfc
		}
		checkOneTab(t, "nfd_root", Options{Root: filepath.Join(realBase, other)})
	})
}

// Attack 6 (R102): embed.New with a symlinked/wrong-case root does no directory
// listing or EvalSymlinks on the host thread, and frames after ready do zero disk work.
func TestZZNeonFileidrootNoHostThreadDiskWork(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("diskguard not armed")
	}
	base := t.TempDir()
	realBase, err := comments.Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(realBase, "Proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "a.go"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	via := filepath.Join(base, "via")
	if err := os.Symlink(proj, via); err != nil {
		t.Skip(err)
	}
	state := filepath.Join(t.TempDir(), "state")

	diskguard.Take()
	const mark = "New (TestZZNeonFileidrootNoHostThreadDiskWork)"
	fm := &fakeMaker{}
	h := &host{t: t}
	var ed *Editor
	done := diskguard.UI(mark)
	diskguard.Allow(func() {
		ed, err = newEditor(Options{Root: via, StateDir: state, Deliver: h.deliver, OnEvent: h.onEvent}, fm.make)
	})
	done()
	hits := diskguard.Take()
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, ed: ed, h: h, m: fm}
	t.Cleanup(func() {
		r95Close(ed)
		<-ed.Done()
	})
	stateReal, err := filepath.EvalSymlinks(state)
	if err != nil {
		t.Fatal(err)
	}
	inState := func(p string) bool {
		return strings.HasPrefix(p, state+string(filepath.Separator)) || strings.HasPrefix(p, stateReal+string(filepath.Separator))
	}
	for _, hit := range hits {
		switch {
		case hit.In != mark:
			t.Errorf("disk call under another mark: %s %s inside %s", hit.Op, hit.Path, hit.In)
		case hit.Op == "readdir" || hit.Op == "walk" || hit.Op == "evalsymlinks":
			t.Errorf("New ran %s %s on host thread", hit.Op, hit.Path)
		case hit.Op == "glob" && !inState(hit.Path):
			t.Errorf("New globbed outside StateDir: %s", hit.Path)
		}
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	r.sf = fm.last()
	waitReady(t, ed)
	r.open("a.go", Lines{})
	r.settle()
	if got := diskguard.Take(); len(got) != 0 {
		t.Errorf("disk calls during UI frames: %v", got)
	}
}
