package claim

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
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// The base commit's age comes from the commit as the load reads it (its
// committer date), by id or by ref name, against now.
func TestZZBaseAgeFromRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	day := 24 * time.Hour
	for _, c := range []struct {
		name string
		ago  time.Duration
		base string // "" for the commit id
		want string // after "base <id>"
	}{
		{"1 day", day, "", ""},
		{"exactly 14 days", 14 * day, "", ""},
		{"15 days", 15 * day, "", " · 2 weeks old"},
		{"future-dated", -3 * day, "", ""},
		{"4 months by id", 125 * day, "", " · 4 months old"},
		{"4 months by ref", 125 * day, "refs/remotes/origin/main", " · refs/remotes/origin/main · 4 months old"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			when := "@" + strconv.FormatInt(time.Now().Add(-c.ago).Unix(), 10) + " +0000"
			run := func(args ...string) string {
				t.Helper()
				cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
				cmd.Env = append(cmd.Env, "GIT_COMMITTER_DATE="+when, "GIT_AUTHOR_DATE="+when)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			run("init", "-q", "-b", "main")
			if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run("add", ".")
			run("commit", "-q", "-m", "c1")
			id := run("rev-parse", "HEAD")
			run("update-ref", "refs/remotes/origin/main", id)
			base := c.base
			if base == "" {
				base = id
			}
			cs, err := changeset.Load(context.Background(), dir, base, id, changeset.Options{}) // commit to commit: no worktree listing
			if err != nil {
				t.Fatal(err)
			}
			if got, want := Label(Of(cs), func(s string) string { return s }), "base "+id[:12]+c.want; got != want {
				t.Fatalf("Label = %q, want %q", got, want)
			}
		})
	}
}
