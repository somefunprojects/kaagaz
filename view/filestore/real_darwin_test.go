package filestore

// The promises again, on real APFS in the test's temporary directory
// (nothing is mounted: ruling R10). What the fake enumerates by step, this
// file drives through the same seam on the real kernel: tapSys wraps the
// operating system and runs a hook before each call, so another program's
// action, or a kill, lands at an exact call instead of at a lucky time.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func isCommit(call string) bool {
	return strings.HasPrefix(call, "Renameat") && strings.Contains(call, " f.txt ")
}

// ---- another program at an exact call, on the real kernel -------------------

// Attack B1. Another program writes into our new file after the commit,
// while the directory is being synced. The result must not vouch for the
// file with hints taken after that write.
func TestRealWriteAfterTheCommitIsNotAbsorbed(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	os.WriteFile(p, []byte("old\n"), 0o644)
	tap := &tapSys{sys: hostSys()}
	committed := false
	tap.before = func(k int, call string) {
		if isCommit(call) {
			committed = true
		} else if committed && call == "FullSync" {
			os.WriteFile(p, []byte("theirs, right after the commit\n"), 0o644)
			committed = false
		}
	}
	l := Local{sys: tap}
	_, seen, _ := l.Read(bg, p)
	res, err := l.Replace(bg, p, Expect{Hash: seen.Hash}, sha256.Sum256([]byte("ours\n")), []byte("ours\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.ChangedSince || res.Now.Hashed {
		t.Errorf("the file was changed after the commit and the result vouches for it: %+v", res)
	}
	if got, _ := os.ReadFile(p); string(got) != "theirs, right after the commit\n" {
		t.Errorf("file %q", got)
	}
	if es, _ := os.ReadDir(filepath.Dir(p)); len(es) != 1 {
		t.Errorf("left: %v", es)
	}
}

// Attack B4 on the real kernel: an ACL that denies delete. The clone
// inherits it; the save must end as a refusal that offers the overwrite,
// with nothing left beside the file and the ACL where it was.
func TestRealDenyDeleteACL(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	os.WriteFile(p, []byte("old\n"), 0o644)
	if exec.Command("chmod", "+a", "everyone deny delete", p).Run() != nil {
		t.Skip("cannot set an ACL here")
	}
	defer exec.Command("chmod", "-N", p).Run()
	l := Local{}
	_, seen, _ := l.Read(bg, p)
	_, err := l.Write(bg, p, []byte("new\n"), &seen)
	if !errors.Is(err, ErrNeedsOverwrite) {
		t.Fatalf("%v, want ErrNeedsOverwrite", err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("left beside the file: %v", es)
	}
	if got, _ := os.ReadFile(p); string(got) != "old\n" {
		t.Errorf("file %q", got)
	}
	res, err := l.write(bg, p, []byte("new\n"), &seen, Options{Overwrite: true})
	if got, _ := os.ReadFile(p); err != nil || res.How != Overwritten || string(got) != "new\n" {
		t.Errorf("overwrite: %v %+v %q", err, res, got)
	}
	if out, _ := exec.Command("ls", "-le", p).CombinedOutput(); !strings.Contains(string(out), "deny delete") {
		t.Errorf("the ACL is gone: %s", out)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("left beside the file: %v", es)
	}
}

// A save of unchanged text, and a retry of a save that already happened,
// write nothing: same inode, same times.
func TestRealAlreadyTouchesNothing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(p, []byte("text\n"), 0o644)
	var before unix.Stat_t
	unix.Stat(p, &before)
	l := Local{}
	_, seen, _ := l.Read(bg, p)
	res, err := l.write(bg, p, []byte("text\n"), &seen, Options{})
	var after unix.Stat_t
	unix.Stat(p, &after)
	if err != nil || res.How != Already || !res.Durable || before.Ino != after.Ino || before.Mtim != after.Mtim || before.Ctim != after.Ctim {
		t.Errorf("%v %+v; inode %d -> %d", err, res, before.Ino, after.Ino)
	}
	// a retry with the condition of the first attempt, after it succeeded
	old := Identity{Exists: true, Hashed: true, Hash: sha256.Sum256([]byte("older\n"))}
	if res, err := l.write(bg, p, []byte("text\n"), &old, Options{}); err != nil || res.How != Already {
		t.Errorf("retry: %v %+v", err, res)
	}
}

// ---- a kill before every call, on the real kernel ---------------------------

const (
	realKillSize = 3<<20 + 123 // several write calls
)

func realContent(b byte) []byte {
	d := bytes.Repeat([]byte{b}, realKillSize)
	copy(d, fmt.Sprintf("content %c\n", b))
	return d
}

// TestRealKillChild is the process that gets killed: it saves once and
// stops dead, waiting, immediately before call number DT_KILL_AT.
func TestRealKillChild(t *testing.T) {
	name := os.Getenv("DT_KILL_FILE")
	if name == "" {
		t.Skip("child only")
	}
	at, _ := strconv.Atoi(os.Getenv("DT_KILL_AT"))
	out := bufio.NewWriter(os.Stdout)
	tap := &tapSys{sys: hostSys()}
	l := Local{sys: tap}
	_, seen, err := l.Read(bg, name)
	if err != nil {
		os.Exit(3)
	}
	tap.n = 0
	tap.before = func(k int, call string) {
		if k == at {
			fmt.Fprintf(out, "AT %d %s\n", k, call)
			out.Flush()
			select {} // wait for the kill
		}
	}
	_, err = l.write(bg, name, realContent('N'), &seen, Options{Overwrite: os.Getenv("DT_KILL_OVERWRITE") != ""})
	fmt.Fprintf(out, "DONE %d %v\n", tap.n, err)
	out.Flush()
	os.Exit(0)
}

func TestRealKillBeforeEveryCall(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a process per call")
	}
	type mode struct {
		name      string
		create    bool
		hardlink  bool
		overwrite bool
	}
	total := 0
	for _, md := range []mode{{name: "replace"}, {name: "create", create: true}, {name: "overwrite in place", hardlink: true, overwrite: true}} {
		oldC, newC := realContent('O'), realContent('N')
		if md.overwrite {
			oldC = append(realContent('O'), bytes.Repeat([]byte("tail"), 1<<18)...) // longer: overwrite, then truncate
		}
		counts := map[string]int{}
		for at := 0; ; at++ {
			dir := t.TempDir()
			name := filepath.Join(dir, "f.txt")
			if !md.create {
				os.WriteFile(name, oldC, 0o640)
				unix.Setxattr(name, "user.mine", []byte("v"), 0)
			}
			if md.hardlink {
				os.Link(name, filepath.Join(dir, "alias"))
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestRealKillChild$")
			cmd.Env = append(os.Environ(), "DT_KILL_FILE="+name, "DT_KILL_AT="+strconv.Itoa(at))
			if md.overwrite {
				cmd.Env = append(cmd.Env, "DT_KILL_OVERWRITE=1")
			}
			stdout, _ := cmd.StdoutPipe()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pid := cmd.Process.Pid // the one process this iteration kills
			line, _ := bufio.NewReader(stdout).ReadString('\n')
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && strings.HasPrefix(line, "AT") {
				t.Fatalf("kill %d: %v", pid, err)
			}
			cmd.Wait()
			if strings.HasPrefix(line, "DONE") {
				if !strings.HasSuffix(strings.TrimSpace(line), "<nil>") {
					t.Fatalf("%s: the undisturbed save failed: %s", md.name, line)
				}
				break // the save ended before call number at: every call has been covered
			}
			if !strings.HasPrefix(line, "AT") {
				t.Fatalf("%s, call %d: child said %q", md.name, at, line)
			}
			total++
			id := fmt.Sprintf("%s, killed before call %s", md.name, strings.TrimSpace(strings.TrimPrefix(line, "AT ")))

			// what the kill left under the name
			got, err := os.ReadFile(name)
			mixture := false
			switch {
			case md.create && errors.Is(err, os.ErrNotExist):
				counts["nothing"]++
			case bytes.Equal(got, newC):
				counts["new"]++
			case !md.create && bytes.Equal(got, oldC):
				counts["old"]++
			case md.overwrite:
				mixture = true
				counts["mixture"]++
			default:
				t.Errorf("%s: the name holds neither the old nor the new content (%d bytes, %v)", id, len(got), err)
			}
			if !md.create {
				if fi, _ := os.Stat(name); fi.Mode().Perm() != 0o640 {
					t.Errorf("%s: mode %v", id, fi.Mode())
				}
				if _, err := unix.Getxattr(name, "user.mine", make([]byte, 8)); err != nil {
					t.Errorf("%s: extended attribute lost: %v", id, err)
				}
			}
			// the next open (R43): what the kill left beside the file is
			// deleted, nothing is offered; a mixture under the name is the
			// overwrite in place's stated loss
			l := Local{}
			if err := l.RemoveLeftovers(bg, name); err != nil {
				t.Errorf("%s: %v", id, err)
			}
			want := 1
			if md.hardlink {
				want = 2
			}
			if md.create && !bytes.Equal(got, newC) {
				want--
			}
			if es, _ := os.ReadDir(dir); len(es) != want {
				t.Errorf("%s: after the next open, beside the file: %v", id, es)
			}
			_ = mixture
			// the user saves again
			_, cur, _ := l.Read(bg, name)
			if _, err := l.write(bg, name, newC, &cur, Options{Overwrite: md.overwrite}); err != nil {
				t.Errorf("%s: saving again: %v", id, err)
			}
			if got, _ := os.ReadFile(name); !bytes.Equal(got, newC) {
				t.Errorf("%s: after saving again the file is not the new content", id)
			}
			want = 1
			if md.hardlink {
				want = 2
			}
			if es, _ := os.ReadDir(dir); len(es) != want {
				t.Errorf("%s: after saving again: %v", id, es)
			}
		}
		t.Logf("%s: %v", md.name, counts)
	}
	t.Logf("%d kills, one before each call of a save", total)
}

// TestRealMeasureWindows measures, on this machine's APFS, how wide the
// stated windows are in time and what a save costs. It asserts nothing
// about speed; the numbers are quoted in view/DECISIONS.md.
func TestRealMeasureWindows(t *testing.T) {
	if testing.Short() {
		t.Skip("measurement")
	}
	for _, size := range []int{4 << 10, 100 << 10, 8 << 20} {
		dir := t.TempDir()
		p := filepath.Join(dir, "f.txt")
		content := [2][]byte{bytes.Repeat([]byte("a"), size), bytes.Repeat([]byte("b"), size)}
		os.WriteFile(p, content[0], 0o644)
		var gap, tail, whole []time.Duration
		for i := 0; i < 60; i++ {
			var at []time.Time
			var calls []string
			tap := &tapSys{sys: hostSys()}
			tap.before = func(k int, call string) {
				at = append(at, time.Now())
				calls = append(calls, call)
			}
			l := Local{sys: tap}
			_, seen, _ := l.Read(bg, p)
			at, calls = at[:0], calls[:0]
			tap.n = 0
			if _, err := l.write(bg, p, content[(i+1)%2], &seen, Options{}); err != nil {
				t.Fatal(err)
			}
			end := time.Now()
			commit, look, sync := -1, -1, -1
			for k, c := range calls {
				switch {
				case isCommit(c):
					commit = k
				case commit < 0 && c == "Fstatat f.txt":
					look = k
				case commit >= 0 && sync < 0 && c == "FullSync":
					sync = k
				}
			}
			if commit < 0 || look < 0 || sync < 0 {
				t.Fatalf("calls %v", calls)
			}
			gap = append(gap, at[commit+1].Sub(at[look]))
			tail = append(tail, end.Sub(at[commit+1]))
			whole = append(whole, end.Sub(at[0]))
		}
		med := func(d []time.Duration) time.Duration {
			sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
			return d[len(d)/2]
		}
		max := func(d []time.Duration) time.Duration { return d[len(d)-1] }
		t.Logf("%7d bytes: last look to commit done: median %v, max %v; commit to return (sync and read back): %v; whole save: %v, max %v",
			size, med(gap), max(gap), med(tail), med(whole), max(whole))
	}
}
