package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gitsource"
)

func attackMustMatchGit(t *testing.T, dir, base string, ignored bool) {
	t.Helper()
	got, err := diskGit.List(context.Background(), dir, base, ignored)
	if err != nil {
		t.Fatalf("diskGit.List error: %v", err)
	}
	want, err := gitsource.Git.List(context.Background(), dir, base, ignored)
	if err != nil {
		t.Fatalf("gitsource.Git.List error: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diskGit.List != gitsource.Git.List\ndiskGit: %+v\ngit:     %+v", *got, *want)
	}
}

func attackWrite(t *testing.T, dir, rel, body string, perm os.FileMode) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), perm); err != nil {
		t.Fatal(err)
	}
}

func TestZZDiskGitAttackGitAttributesLineEnds(t *testing.T) {
	r1 := t.TempDir()
	attackWrite(t, r1, ".gitattributes", "*.txt text\n", 0o644)
	attackWrite(t, r1, "attr_a.txt", "hello\n", 0o644)
	b1 := gitCommitBase(t, r1)
	attackWrite(t, r1, "attr_a.txt", "world\n", 0o644)
	if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
		t.Fatal(err)
	}

	r2 := t.TempDir()
	attackWrite(t, r2, ".gitattributes", "*.txt text\n", 0o644)
	attackWrite(t, r2, "attr_a.txt", "hello\n", 0o644)
	b2 := gitCommitBase(t, r2)
	attackWrite(t, r2, "attr_a.txt", "hello\r\n", 0o644)
	attackMustMatchGit(t, r2, b2, true)
}

func TestZZDiskGitAttackExecBitGroupOther(t *testing.T) {
	r1 := t.TempDir()
	attackWrite(t, r1, "execbit.txt", "v1\n", 0o644)
	b1 := gitCommitBase(t, r1)
	if err := os.Chmod(filepath.Join(r1, "execbit.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
		t.Fatal(err)
	}

	r2 := t.TempDir()
	attackWrite(t, r2, "execbit.txt", "v1\n", 0o644)
	b2 := gitCommitBase(t, r2)
	if err := os.Chmod(filepath.Join(r2, "execbit.txt"), 0o655); err != nil {
		t.Fatal(err)
	}
	attackMustMatchGit(t, r2, b2, true)
}

func TestZZDiskGitAttackCaseOnlyRename(t *testing.T) {
	t.Run("composed_flat", func(t *testing.T) {
		r1 := t.TempDir()
		attackWrite(t, r1, "case_a.go", "package p\n", 0o644)
		b1 := gitCommitBase(t, r1)
		if err := os.Remove(filepath.Join(r1, "case_a.go")); err != nil {
			t.Fatal(err)
		}
		if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
			t.Fatal(err)
		}

		r2 := t.TempDir()
		attackWrite(t, r2, "other_a.go", "package p\n", 0o644)
		b2 := gitCommitBase(t, r2)
		attackWrite(t, r2, "CASE_A.go", "package p\n", 0o644)
		if _, err := diskGit.List(context.Background(), r2, b2, true); err != nil {
			t.Fatal(err)
		}

		r3 := t.TempDir()
		attackWrite(t, r3, "case_a.go", "package p\n", 0o644)
		b3 := gitCommitBase(t, r3)
		if err := os.Rename(filepath.Join(r3, "case_a.go"), filepath.Join(r3, "CASE_A.go")); err != nil {
			t.Fatal(err)
		}
		attackMustMatchGit(t, r3, b3, true)
	})

	t.Run("held_same_vs_changed_bytes", func(t *testing.T) {
		r1 := t.TempDir()
		attackWrite(t, r1, "case_b.go", "hello\n", 0o644)
		b1 := gitCommitBase(t, r1)
		if err := os.Rename(filepath.Join(r1, "case_b.go"), filepath.Join(r1, "CASE_B.go")); err != nil {
			t.Fatal(err)
		}
		if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
			t.Fatal(err)
		}

		r2 := t.TempDir()
		attackWrite(t, r2, "case_b.go", "hello\n", 0o644)
		b2 := gitCommitBase(t, r2)
		if err := os.Rename(filepath.Join(r2, "case_b.go"), filepath.Join(r2, "CASE_B.go")); err != nil {
			t.Fatal(err)
		}
		attackWrite(t, r2, "CASE_B.go", "changed\n", 0o644)
		attackMustMatchGit(t, r2, b2, true)
	})
}

func TestZZDiskGitAttackInfoExcludeBeforeCommit(t *testing.T) {
	r1 := t.TempDir()
	attackWrite(t, r1, "ex_base.go", "package p\n", 0o644)
	b1 := gitCommitBase(t, r1)
	attackWrite(t, r1, "ex_a.tmp", "x\n", 0o644)
	if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
		t.Fatal(err)
	}

	r2 := t.TempDir()
	attackWrite(t, r2, ".git/info/exclude", "*.tmp\n", 0o644)
	attackWrite(t, r2, "ex_base.go", "package p\n", 0o644)
	b2 := gitCommitBase(t, r2)
	attackWrite(t, r2, "ex_a.tmp", "x\n", 0o644)
	attackMustMatchGit(t, r2, b2, true)
}

func TestZZDiskGitAttackUppercaseGitignore(t *testing.T) {
	r1 := t.TempDir()
	attackWrite(t, r1, ".GITIGNORE", "", 0o644)
	b1 := gitCommitBase(t, r1)
	attackWrite(t, r1, "upign.tmp", "x\n", 0o644)
	if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
		t.Fatal(err)
	}

	r2 := t.TempDir()
	attackWrite(t, r2, ".GITIGNORE", "*.tmp\n", 0o644)
	b2 := gitCommitBase(t, r2)
	attackWrite(t, r2, "upign.tmp", "x\n", 0o644)
	attackMustMatchGit(t, r2, b2, true)
}

func TestZZDiskGitAttackCancelledContext(t *testing.T) {
	r1 := t.TempDir()
	attackWrite(t, r1, "ctx_a.go", "v1\n", 0o644)
	b1 := gitCommitBase(t, r1)
	attackWrite(t, r1, "ctx_a.go", "v2\n", 0o644)
	if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, errGit := gitsource.Git.List(ctx, r1, b1, true)
	_, errDisk := diskGit.List(ctx, r1, b1, true)
	if (errGit != nil) != (errDisk != nil) {
		t.Fatalf("cancelled ctx: diskGit err=%v, git err=%v", errDisk, errGit)
	}
}

// Mirrors TestR117BLiveHeadGolden's crlf_to_lf followed by lf_to_crlf on the
// same path under a host global core.autocrlf=input setting: gitCommitBase does
// not override core.autocrlf and gitguard.Env keeps GIT_CONFIG_GLOBAL.
func TestZZDiskGitAttackGlobalAutocrlf(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[core]\n\tautocrlf = input\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	r1 := t.TempDir()
	attackWrite(t, r1, "gcrlf.txt", "a\r\nb\r\nc\r\n", 0o644)
	b1 := gitCommitBase(t, r1)
	attackWrite(t, r1, "gcrlf.txt", "a\nb\nc\n", 0o644)
	if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
		t.Fatal(err)
	}

	r2 := t.TempDir()
	attackWrite(t, r2, "gcrlf.txt", "a\nb\nc\n", 0o644)
	b2 := gitCommitBase(t, r2)
	attackWrite(t, r2, "gcrlf.txt", "a\r\nb\r\nc\r\n", 0o644)
	attackMustMatchGit(t, r2, b2, true)
}

func TestZZDiskGitAttackGlobalExcludesFlatComposed(t *testing.T) {
	tmp := t.TempDir()
	excl := filepath.Join(tmp, "excludes")
	if err := os.WriteFile(excl, []byte("*.igntmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(tmp, "gitconfig")
	if err := os.WriteFile(cfg, []byte("[core]\n\texcludesFile = "+excl+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	r1 := t.TempDir()
	attackWrite(t, r1, "gex_a.go", "v1\n", 0o644)
	b1 := gitCommitBase(t, r1)
	attackWrite(t, r1, "gex_a.go", "v2\n", 0o644)
	if _, err := diskGit.List(context.Background(), r1, b1, true); err != nil {
		t.Fatal(err)
	}

	r2 := t.TempDir()
	attackWrite(t, r2, "gex_c.go", "v1\n", 0o644)
	b2 := gitCommitBase(t, r2)
	attackWrite(t, r2, "gex_b.igntmp", "x\n", 0o644)
	if _, err := diskGit.List(context.Background(), r2, b2, true); err != nil {
		t.Fatal(err)
	}

	r3 := t.TempDir()
	attackWrite(t, r3, "gex_a.go", "v1\n", 0o644)
	b3 := gitCommitBase(t, r3)
	attackWrite(t, r3, "gex_a.go", "v2\n", 0o644)
	attackWrite(t, r3, "gex_b.igntmp", "x\n", 0o644)
	attackMustMatchGit(t, r3, b3, true)
}
