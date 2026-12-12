//go:build darwin

package filestore

// Review 2: the save, killed. The child (this test binary, re-run with
// REVIEW2_CRASH set) does one Local.Write; the parent kills it with SIGKILL
// at a moment chosen by watching the directory or after a random delay, and
// then looks at what is on disk. There are no hooks in Local, so the points
// are found from outside: "the temporary file exists", "the name's first
// byte changed", "N microseconds in".

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const r2size = 48 << 20

func r2content(b byte) []byte {
	d := bytes.Repeat([]byte{b}, r2size)
	copy(d, fmt.Sprintf("content %c\n", b))
	return d
}

func TestReview2CrashChild(t *testing.T) {
	name := os.Getenv("REVIEW2_CRASH")
	if name == "" {
		t.Skip("child only")
	}
	l := Local{} // Changed (R43): no journal directory
	_, seen, err := l.Read(bg, name)
	if err != nil {
		os.Exit(3)
	}
	fmt.Println("READY")
	// Changed (ruling R15): the in-place runs ask for the overwrite in
	// place explicitly, as the user now has to; without that the save of a
	// hard-linked file is refused and there would be nothing to kill.
	opt := Options{Overwrite: os.Getenv("REVIEW2_OVERWRITE") != ""}
	if _, err := l.write(bg, name, r2content('N'), &seen, opt); err != nil {
		fmt.Println("ERR", err)
		os.Exit(4)
	}
	fmt.Println("DONE")
	os.Exit(0)
}

type r2outcome struct {
	old, new, mixed, strays, journals, doneBeforeKill int
	strayNames                                        map[string]int
	// added with ruling R15: what the next open made of what was left
	cleaned, offered, unhandled, mixedWithoutCopy int
}

func r2crash(t *testing.T, inPlace bool, runs int, when func(i int, dir, name string, start time.Time)) r2outcome {
	t.Helper()
	out := r2outcome{strayNames: map[string]int{}}
	oldC, newC := r2content('O'), r2content('N')
	for i := 0; i < runs; i++ {
		dir := t.TempDir()
		name := filepath.Join(dir, "f.txt")
		if inPlace { // longer than the new content: overwrite, then truncate
			oldC = append(r2content('O'), bytes.Repeat([]byte("tail"), 64<<20/4)...)
		}
		os.WriteFile(name, oldC, 0o644)
		if inPlace {
			os.Link(name, filepath.Join(dir, "hardlink"))
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestReview2CrashChild$", "-test.v")
		cmd.Env = append(os.Environ(), "REVIEW2_CRASH="+name)
		if inPlace {
			cmd.Env = append(cmd.Env, "REVIEW2_OVERWRITE=1")
		}
		var so bytes.Buffer
		cmd.Stdout = &so
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid // the only process this test ever kills
		start := time.Now()
		when(i, dir, name, start)
		cmd.Process.Kill()
		cmd.Wait()
		_ = pid
		if strings.Contains(so.String(), "DONE") {
			out.doneBeforeKill++
		}
		got, _ := os.ReadFile(name)
		switch {
		case bytes.Equal(got, oldC):
			out.old++
		case bytes.Equal(got, newC):
			out.new++
		default:
			out.mixed++
		}
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			if e.Name() != "f.txt" && e.Name() != "hardlink" {
				out.strays++
				k := "tmp"
				if strings.Contains(e.Name(), "probe") {
					k = "probe"
				}
				out.strayNames[k]++
			}
		}
		// Changed (R43): the next open deletes what the kill left beside the
		// file (RemoveLeftovers) and offers nothing; it must leave the
		// directory clean. There is no journal any more.
		before := len(es) - 1
		if inPlace {
			before--
		}
		if err := (Local{}).RemoveLeftovers(bg, name); err != nil {
			t.Errorf("run %d: RemoveLeftovers: %v", i, err)
		}
		es, _ = os.ReadDir(dir)
		after := len(es) - 1
		if inPlace {
			after--
		}
		out.cleaned += before - after
		out.unhandled += after
	}
	return out
}

func r2waitTemp(dir string) {
	for dl := time.Now().Add(5 * time.Second); time.Now().Before(dl); {
		// changed: the temporary file's name is now ".dtsave-…" (note 10)
		if m, _ := filepath.Glob(filepath.Join(dir, tempPrefix+"*")); len(m) > 0 {
			return
		}
		time.Sleep(50 * time.Microsecond)
	}
}

// Exchange path. Expected after a kill at any point: the name holds the
// old or the new content in full (holds), and nothing else is left in the
// user's directory, or something on the next open finds and removes it.
// Actual: every kill between "temporary file created" and "old file
// removed" leaves a hidden 48 MB ".f.txt.<n>.tmp" beside the file for good;
// no code in the repository looks for such files.
func TestReview2CrashDuringExchangeLeavesHiddenFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("crash and race soak (15-90 s): runs in scripts/check full")
	}
	rng := rand.New(rand.NewSource(1))
	o := r2crash(t, false, 60, func(i int, dir, name string, start time.Time) {
		r2waitTemp(dir)
		if i%2 == 1 { // some way into the write, sync, exchange, hash, remove
			time.Sleep(time.Duration(rng.Intn(250000)) * time.Microsecond)
		}
	})
	t.Logf("exchange, 60 kills: name holds old %d, new %d, mixture %d; runs that finished first %d; stray files %d %v", o.old, o.new, o.mixed, o.doneBeforeKill, o.strays, o.strayNames)
	if o.mixed > 0 {
		t.Errorf("%d kills left neither the old nor the new content", o.mixed)
	}
	// Changed expectation (ruling R15, note 10 promise S7): a kill cannot
	// clean up after itself, so a temporary file may be left. What must
	// hold is the second half of the reviewer's sentence: the next open
	// finds every one of them, deletes the redundant ones and offers the
	// rest, and nothing remains that it did not handle.
	t.Logf("next open: %d leftovers deleted as redundant, %d offered (then discarded), %d not handled", o.cleaned, o.offered, o.unhandled)
	if o.unhandled > 0 {
		t.Errorf("%d of 60 kills left a hidden temporary file in the user's directory that nothing ever removes", o.unhandled)
	}
	if o.strays == 0 {
		t.Errorf("no kill left a temporary file: the kills did not land inside the save, the test shows nothing")
	}
}
