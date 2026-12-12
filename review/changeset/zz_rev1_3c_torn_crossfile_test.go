package changeset

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// R117 B 3c review (round 1): R22.5 cross-file torn read (TestTornRead and
// TestZZReview5_PayloadMovesBetweenFilesDuringTheWalk were deleted in 3c).
// Two unstaged modified files exist (a.txt="1\n", z.txt="EVIL\n"). Between
// reading a.txt and reading z.txt, an ordinary writer moves "EVIL\n" from
// z.txt to a.txt. "EVIL\n" is on disk at every instant before, during and
// after the load, yet Load returns Torn=false showing both files as "1\n".
func TestZZRev1_3c_TornCrossFileMove(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "0\n")
	r.write("z.txt", "0\n")
	base := r.commit()
	r.write("a.txt", "1\n")
	r.write("z.txt", "EVIL\n")
	past := time.Now().Add(-time.Minute)
	os.Chtimes(filepath.Join(r.dir, "a.txt"), past, past)
	os.Chtimes(filepath.Join(r.dir, "z.txt"), past, past)

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	aFull := filepath.Join(r.dir, "a.txt")
	zFull := filepath.Join(r.dir, "z.txt")
	swapped := false
	testHookBeforeOpen = func(full string) {
		if full == zFull && !swapped {
			swapped = true
			os.WriteFile(aFull, []byte("EVIL\n"), 0o644)
			os.WriteFile(zFull, []byte("1\n"), 0o644)
		}
	}
	defer func() { testHookBeforeOpen = nil }()

	cs, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit})
	testHookBeforeOpen = nil
	if err != nil {
		t.Fatal(err)
	}
	if !swapped {
		t.Fatal("premise: swap hook did not run")
	}
	hasEvil := false
	for _, f := range cs.Files {
		if strings.Contains(string(f.New.Data), "EVIL") {
			hasEvil = true
		}
	}
	if !cs.Torn && !hasEvil {
		t.Fatalf("cross-file move during load hid EVIL with Torn=false (Verify=%v):\n%s", cs.Verify(), dump(cs))
	}
}
