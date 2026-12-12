package changeset_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B review, question 2/R103: a repository's agent can put a FIFO
// where git opens a file of the object store (objects/info/alternates, a
// pack's .idx). The object reader's load is not held by it (this test's
// first load); git cat-file blocks on the open until gitguard's
// BlobsTimeout (60 s), and only then does the object reader fill in. A
// review load that took well under a second now shows nothing for a
// minute. (Runs about 60 s a case while it fails.)
func TestZZR117BBytesFifoInObjectStore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, where := range []string{"objects/info/alternates", "objects/pack/pack-" + strings.Repeat("1", 40) + ".idx"} {
		t.Run(filepath.Base(where), func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			run := func(args ...string) {
				t.Helper()
				cmd := testgit.Command(dir, args...)
				cmd.Env = testgit.Env("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			run("init", "-q")
			if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run("add", "a.txt")
			run("-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "-m", "base")
			if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			fifo := filepath.Join(dir, ".git", filepath.FromSlash(where))
			if err := syscall.Mkfifo(fifo, 0o644); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(where, ".idx") {
				if err := os.WriteFile(strings.TrimSuffix(fifo, ".idx")+".pack", nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			load := func(o changeset.Options) (time.Duration, []byte) {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				start := time.Now()
				o.Git = gitsource.Git
				cs, err := changeset.Load(ctx, dir, "HEAD", "", o)
				took := time.Since(start)
				if err != nil {
					t.Fatalf("load: %v (after %v)", err, took)
				}
				for _, fc := range cs.Files {
					if fc.OldPath == "a.txt" {
						return took, fc.Old.Data
					}
				}
				t.Fatalf("no change of a.txt")
				return 0, nil
			}
			objTook, objData := load(changeset.Options{})
			if string(objData) != "one\ntwo\n" {
				t.Skipf("the object reader's load does not read through this FIFO either (%q, %v)", objData, objTook)
			}
			gitTook, gitData := load(changeset.Options{BaseBlobs: gitguard.Blobs})
			if string(gitData) != string(objData) {
				t.Errorf("base bytes %q with git's reader, %q without", gitData, objData)
			}
			if gitTook > objTook+5*time.Second {
				t.Errorf("load with git's reader took %v; without it %v", gitTook, objTook)
			}
		})
	}
}
