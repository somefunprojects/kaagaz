package gitlist

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// answers is the part of a fake git that tells its version and the
// repository's top, so New gets as far as the call under attack.
func answers(top, version string) string {
	return `case "$*" in
*" version") echo "git version ` + version + `"; exit 0;;
*"rev-parse --show-toplevel") echo "` + top + `"; exit 0;;
*"rev-parse --show-prefix") echo ""; exit 0;;
*"rev-parse --path-format=absolute --git-path index") echo "` + top + `/.git/index"; exit 0;;
esac`
}

func TestGitNotOnPath(t *testing.T) {
	isolate(t)
	t.Setenv("PATH", "")
	_, err := New(context.Background(), t.TempDir(), Options{})
	if KindOf(err) != NoGit || !strings.Contains(err.(*Error).Sentence(), "git was not found (not on PATH)") {
		t.Fatalf("%v", err)
	}
	t.Log(err.(*Error).Sentence())
}

func TestGitAtAPathThatIsNotThere(t *testing.T) {
	isolate(t)
	_, err := New(context.Background(), t.TempDir(), Options{Git: filepath.Join(t.TempDir(), "nogit")})
	if KindOf(err) != NoGit {
		t.Fatalf("%v", err)
	}
}

func TestOldAndUnreadableVersions(t *testing.T) {
	isolate(t)
	for _, v := range []string{"2.35.9", "1.9.0"} {
		g := fakeGit(t, answers("/x", v))
		_, err := New(context.Background(), t.TempDir(), Options{Git: g})
		if KindOf(err) != OldGit || !strings.Contains(err.Error(), "needs git 2.36 or later") {
			t.Fatalf("%s: %v", v, err)
		}
		t.Log(err.(*Error).Sentence())
	}
	g := fakeGit(t, `echo "hello there"`)
	if _, err := New(context.Background(), t.TempDir(), Options{Git: g}); KindOf(err) != OldGit {
		t.Fatalf("garbage version: %v", err)
	}
	g = fakeGit(t, answers(t.TempDir(), "2.36.0"))
	if _, err := New(context.Background(), t.TempDir(), Options{Git: g}); err != nil {
		t.Fatalf("2.36.0: %v", err)
	}
}

// The version is asked once per git program per process.
func TestVersionAskedOnce(t *testing.T) {
	isolate(t)
	log := filepath.Join(t.TempDir(), "log")
	g := fakeGit(t, `echo "$*" >> "`+log+`"
`+answers(t.TempDir(), "2.40.0"))
	for range 3 {
		if _, err := New(context.Background(), t.TempDir(), Options{Git: g}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(log)
	if n := strings.Count(string(b), " version\n"); n != 1 {
		t.Fatalf("version asked %d times:\n%s", n, b)
	}
}

// A version call that times out is not kept: the next New asks again.
func TestVersionTimeoutNotKept(t *testing.T) {
	isolate(t)
	flag := filepath.Join(t.TempDir(), "slow")
	os.WriteFile(flag, nil, 0o644)
	top := t.TempDir()
	g := fakeGit(t, `if [ -e "`+flag+`" ]; then /bin/sleep 5; fi
`+answers(top, "2.50.0"))
	if _, err := New(context.Background(), top, Options{Git: g, Timeout: 300 * time.Millisecond}); KindOf(err) != Timeout {
		t.Fatalf("slow version: %v", err)
	}
	os.Remove(flag)
	if _, err := New(context.Background(), top, Options{Git: g}); err != nil {
		t.Fatalf("second New: %v", err)
	}
}

func TestGitFailingExit(t *testing.T) {
	isolate(t)
	g := fakeGit(t, `case "$*" in *" version") echo "git version 2.50.0"; exit 0;; esac
echo "fatal: boom" >&2; exit 3`)
	_, err := New(context.Background(), t.TempDir(), Options{Git: g})
	if KindOf(err) != Failed || err.Error() != "git rev-parse failed (exit 3): fatal: boom." {
		t.Fatalf("%v", err)
	}
	// After New: List's calls failing.
	top := t.TempDir()
	g = fakeGit(t, answers(top, "2.50.0")+`
case "$*" in *"rev-parse --verify"*) echo 0123456789012345678901234567890123456789; exit 0;; esac
echo "fatal: list boom" >&2; exit 5`)
	l, err := New(context.Background(), top, Options{Git: g})
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.List(context.Background(), "")
	if KindOf(err) != Failed || !strings.Contains(err.Error(), "failed (exit 5): fatal: list boom.") {
		t.Fatalf("%v", err)
	}
	t.Log(err.(*Error).Sentence())
}

func TestNotARepo(t *testing.T) {
	isolate(t)
	_, err := New(context.Background(), t.TempDir(), Options{})
	if KindOf(err) != NotRepo || !strings.HasPrefix(err.Error(), "not in a git working tree") {
		t.Fatalf("%v", err)
	}
	t.Log(err.(*Error).Sentence())
}

// A git that never answers: the time limit fires, git and the child it
// started are killed (by its process group, whose id is the pid we
// recorded) and reaped: no zombie, nothing left running.
func TestGitThatHangs(t *testing.T) {
	loadbudget.Watch(t)
	isolate(t)
	tmp := t.TempDir()
	pidf := filepath.Join(tmp, "pid")
	g := fakeGit(t, `case "$*" in *" version") echo "git version 2.50.0"; exit 0;; esac
echo $$ > "`+pidf+`"
/bin/sleep 1000 &
echo $! > "`+pidf+`.child"
wait`)
	ps := newPids()
	t0 := time.Now()
	_, err := New(context.Background(), tmp, Options{Git: g, Timeout: time.Second, started: ps.hook()})
	took := time.Since(t0)
	if KindOf(err) != Timeout || !strings.HasPrefix(err.Error(), "git rev-parse did not finish within 1") {
		t.Fatalf("%v", err)
	}
	t.Log(err.(*Error).Sentence())
	if took > loadbudget.Budget(4*time.Second) {
		t.Fatalf("took %v", took)
	}
	started := ps.all()
	b, _ := os.ReadFile(pidf)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if len(started) != 2 || started[1] != pid { // version, then rev-parse
		t.Fatalf("started %v, script pid %d", started, pid)
	}
	if !gone(t, pid, time.Second) {
		t.Fatalf("pid %d still there (zombie or running)", pid)
	}
	b, _ = os.ReadFile(pidf + ".child")
	child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if child == 0 || !gone(t, child, 3*time.Second) {
		t.Fatalf("child %d of the hung git still running", child)
	}
}

// A child of git that leaves git's process group and keeps the output
// pipe open cannot keep a call waiting past its time limit.
func TestStrayChildHoldsThePipe(t *testing.T) {
	loadbudget.Watch(t)
	isolate(t)
	tmp := t.TempDir()
	pidf := filepath.Join(tmp, "stray")
	g := fakeGit(t, answers(tmp, "2.50.0")+`
/usr/bin/perl -e 'use POSIX; POSIX::setsid(); open(my $f, ">", "`+pidf+`"); print $f $$; close $f; sleep 1000' &
sleep 1000`)
	l, err := New(context.Background(), tmp, Options{Git: g, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_, err = l.List(context.Background(), "")
	took := time.Since(t0)
	b, _ := os.ReadFile(pidf)
	if stray, _ := strconv.Atoi(strings.TrimSpace(string(b))); stray > 0 {
		syscall.Kill(stray, syscall.SIGKILL) // ours: the fake started it
	}
	if KindOf(err) != Timeout || took > loadbudget.Budget(5*time.Second) {
		t.Fatalf("err %v after %v", err, took)
	}
}

// Every call carries the guards, uses -z, and never asks for patch text;
// the environment turns optional locks off.
func TestEveryCallIsGuarded(t *testing.T) {
	isolate(t)
	top := t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	g := fakeGit(t, `line=$(printf '%s\037' "$@"); echo "$line|LOCKS=$GIT_OPTIONAL_LOCKS" >> "`+log+`"
`+answers(top, "2.50.0")+`
case "$*" in
*"rev-parse --verify"*) echo 0123456789012345678901234567890123456789;;
*"config -z --get-regexp"*) printf 'filter.x.clean\ncat\000';;
*"ls-files -z --others --exclude-standard --directory"*) printf 'u.txt\000';;
*"cat-file"*) while read cmd id; do echo "$id missing"; done;;
esac
exit 0`)
	l, err := New(context.Background(), top, Options{Git: g})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.List(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Blob(context.Background(), strings.Repeat("ab", 20), 10); KindOf(err) != Missing {
		t.Fatalf("blob: %v", err)
	}
	l.Close()
	b, _ := os.ReadFile(log)
	calls := strings.Split(strings.TrimSpace(string(b)), "\n")
	subs := map[string]bool{}
	for _, line := range calls {
		i := strings.LastIndex(line, "|LOCKS=")
		argv, locks := line[:max(i, 0)], line[i+1:]
		args := strings.Split(strings.TrimSuffix(argv, "\x1f"), "\x1f")
		if locks != "LOCKS=0" {
			t.Errorf("%q: %s", args, locks)
		}
		if len(args) < len(globalArgs) || strings.Join(args[:len(globalArgs)], " ") != strings.Join(globalArgs, " ") {
			t.Errorf("no guards: %q", args)
			continue
		}
		rest := args[len(globalArgs):]
		if len(rest) > 1 && rest[0] == "-C" {
			rest = rest[2:]
		}
		sub := rest[0]
		subs[sub] = true
		for _, a := range rest {
			switch a {
			case "-p", "-u", "--patch", "--stat", "--cc", "-c", "--word-diff", "--textconv", "--ext-diff":
				t.Errorf("%q asks for %s", rest, a)
			}
		}
		has := func(a string) bool {
			for _, x := range rest {
				if x == a {
					return true
				}
			}
			return false
		}
		switch sub {
		case "diff":
			for _, a := range []string{"-z", "--no-ext-diff", "--no-textconv", "--no-color"} {
				if !has(a) {
					t.Errorf("diff without %s: %q", a, rest)
				}
			}
			if !has("--raw") && !has("--numstat") {
				t.Errorf("diff with neither --raw nor --numstat: %q", rest)
			}
		case "ls-files", "config", "check-attr":
			if !has("-z") {
				t.Errorf("%s without -z: %q", sub, rest)
			}
		}
	}
	for _, s := range []string{"version", "rev-parse", "diff", "ls-files", "config", "check-attr", "cat-file"} {
		if !subs[s] {
			t.Errorf("no %s call seen (%v)", s, subs)
		}
	}
}

// A file monitor hook configured in the repository never runs.
func TestFSMonitorHookDoesNotRun(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	commitAll(t, dir)
	marker := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "hook")
	os.WriteFile(hook, []byte("#!/bin/sh\necho ran >> "+marker+"\nexit 1\n"), 0o755)
	git(t, dir, "config", "core.fsmonitor", hook)
	write(t, dir, "a.txt", "b\n")
	// Control: plain git runs it.
	git(t, dir, "status", "--porcelain")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("control: plain git status did not run the hook, so this test proves nothing: %v", err)
	}
	os.Remove(marker)
	_, res := list(t, dir, Options{})
	if len(res.Rows) != 1 {
		t.Fatalf("rows %+v", res.Rows)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the fsmonitor hook ran")
	}
}

// A filter driver is reported (flag and sentence) and the list still
// comes back. Whether git ran the clean command is logged, not promised.
func TestFilterDriverReported(t *testing.T) {
	dir := newRepo(t)
	marker := filepath.Join(t.TempDir(), "cleaned")
	clean := filepath.Join(t.TempDir(), "clean")
	os.WriteFile(clean, []byte("#!/bin/sh\necho \"$1\" >> "+marker+"\ncat\n"), 0o755)
	git(t, dir, "config", "filter.Weird.clean", clean+" %f")
	git(t, dir, "config", "filter.Weird.smudge", "cat")
	write(t, dir, ".gitattributes", "*.dat filter=Weird\n")
	write(t, dir, "a.dat", "a\n")
	write(t, dir, "b.txt", "b\n")
	commitAll(t, dir)
	os.Remove(marker)
	write(t, dir, "a.dat", "a2\n")
	write(t, dir, "b.txt", "b2\n")
	_, res := list(t, dir, Options{})
	if len(res.Rows) != 2 {
		t.Fatalf("rows %+v", res.Rows)
	}
	f := res.Filters
	if !f.Configured() || len(f.Drivers) != 1 || f.Drivers[0] != "Weird" || f.Used != 1 {
		t.Fatalf("filters %+v", f)
	}
	want := "git configuration names filter drivers (Weird); 1 listed file uses one: git compared it through the filter, and its base blob holds the filtered form, not the bytes on disk"
	if f.Sentence() != want {
		t.Fatalf("sentence %q", f.Sentence())
	}
	b, err := os.ReadFile(marker)
	t.Logf("git ran the clean filter during List: %v (%q)", err == nil, strings.TrimSpace(string(b)))

	// A required filter that fails: git itself fails, and the error says so.
	git(t, dir, "config", "filter.Weird.clean", "false")
	git(t, dir, "config", "filter.Weird.required", "true")
	_, err = func() (*Result, error) {
		l, err := New(context.Background(), dir, Options{})
		if err != nil {
			return nil, err
		}
		defer l.Close()
		return l.List(context.Background(), "")
	}()
	if err != nil {
		t.Fatalf("required failing filter: %v", err)
	}
	_, res = list(t, dir, Options{})
	if !res.FiltersOptional || len(res.Rows) != 2 || !res.Filters.Configured() || len(res.Notes) == 0 {
		t.Fatalf("required failing filter: %+v", res)
	}
	t.Logf("required failing filter: claim %q", res.Claim())
}

// No driver configured: no flag, no sentence.
func TestNoFilterDriver(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	commitAll(t, dir)
	write(t, dir, "a.txt", "b\n")
	_, res := list(t, dir, Options{})
	if res.Filters.Configured() || len(res.Claim()) != 1 {
		t.Fatalf("%+v %q", res.Filters, res.Claim())
	}
}
