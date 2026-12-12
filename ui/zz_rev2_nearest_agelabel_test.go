package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// The age stays where it belongs: a merge base, a host base and a HEAD base
// (no default branch) over two weeks old say "· 4 months old", in the pane's
// header and in the first line of kgz review text; a session-start pin does not.
func TestZZRev2NearestAgeByBaseKind(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	old := "@" + strconv.FormatInt(time.Now().Add(-125*24*time.Hour).Unix(), 10) + " +0000"
	const age = " · 4 months old"
	type fixture struct {
		name     string
		branch   string // the first branch
		feat     bool   // switch to a feature branch with an old commit
		hostBase bool   // LoopOptions.Base = the first commit
		wantSpec string // "" for a host base (named by its id)
		wantAge  bool
	}
	for _, f := range []fixture{
		{name: "merge base", branch: "main", feat: true, wantSpec: " · merge base with main", wantAge: true},
		{name: "host base", branch: "main", hostBase: true, wantAge: true},
		{name: "no default branch", branch: "trunk", wantSpec: " · HEAD, no default branch", wantAge: true},
		{name: "session start", branch: "main", wantSpec: " · session start", wantAge: false},
	} {
		t.Run(f.name, func(t *testing.T) {
			dir := t.TempDir()
			repo := filepath.Join(dir, "repo")
			if err := os.MkdirAll(repo, 0o755); err != nil {
				t.Fatal(err)
			}
			oldGit := func(args ...string) string {
				t.Helper()
				cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
				cmd.Env = append(cmd.Env, "GIT_COMMITTER_DATE="+old, "GIT_AUTHOR_DATE="+old)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			oldGit("init", "-q", "-b", f.branch)
			uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 1\n")
			oldGit("add", ".")
			oldGit("commit", "-q", "-m", "one")
			m1 := oldGit("rev-parse", "HEAD")
			if f.feat {
				oldGit("switch", "-q", "-c", "feat")
				uiMBWrite(t, repo, "b.go", "package p\n\nvar B = 1\n")
				oldGit("add", ".")
				oldGit("commit", "-q", "-m", "feat")
			}
			uiMBWrite(t, repo, "a.go", "package p\n\nvar A = 2\n")
			o := LoopOptions{Root: repo, MergeBase: !f.hostBase, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true}
			if f.hostBase {
				o.Base = m1
			}
			l, err := OpenLoop(o)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			s := newSurface(t, l.W)
			s.settle()
			want := "base " + m1[:12] + f.wantSpec
			if f.wantAge {
				want += age
			}
			if got := l.W.baseLabel(); got != want {
				t.Fatalf("pane header = %q, want %q", got, want)
			}
			b, err := l.W.reviewTextOnce(context.Background(), 1<<20) // kgz review text with no tab
			if err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(b.pageText(1), "\n")
			if !strings.HasPrefix(first, want) || (!f.wantAge && strings.Contains(first, " old")) {
				t.Fatalf("review text first line = %q, want prefix %q", first, want)
			}
		})
	}
}
