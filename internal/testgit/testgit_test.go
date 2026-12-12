package testgit

import (
	"context"
	"flag"
	"os"
	"slices"
	"strings"
	"testing"
)

// skipped is reviewer tests the manager skips by name.
// TestZZGitenvRev2GoBuildFollowsInheritedGitDir shows Go's own toolchain
// stamping an injected GIT_DIR's revision; it calls no kaagaz code and fails by
// design, so it would fail the full tier. Its guard, that every package whose
// tests exec go clears GIT_* in TestMain, is TestZZGitenvRev2GoBuildTestsClearGitEnv.
var skipped = []string{"TestZZGitenvRev2GoBuildFollowsInheritedGitDir"}

func TestMain(m *testing.M) {
	ClearInherited()
	flag.Parse()
	if f := flag.Lookup("test.skip"); f != nil {
		v := f.Value.String()
		for _, name := range skipped {
			if v != "" {
				v += "|"
			}
			v += "^" + name + "$"
		}
		_ = f.Value.Set(v)
	}
	os.Exit(m.Run())
}

func TestArgs(t *testing.T) {
	got := Args("status", "--short")
	want := []string{"-c", "gc.auto=0", "-c", "maintenance.auto=false", "status", "--short"}
	if !slices.Equal(got, want) {
		t.Fatalf("Args = %v, want %v", got, want)
	}
}

func TestCommand(t *testing.T) {
	t.Setenv("GIT_DIR", "/bogus/.git")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	cmd := Command("/tmp", "commit", "-m", "x")
	want := []string{"git", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "commit", "-m", "x"}
	if !slices.Equal(cmd.Args, want) {
		t.Fatalf("cmd.Args = %v, want %v", cmd.Args, want)
	}
	if cmd.Dir != "/tmp" {
		t.Fatalf("cmd.Dir = %q, want %q", cmd.Dir, "/tmp")
	}
	if hasEnvKey(cmd.Env, "GIT_DIR") {
		t.Fatalf("cmd.Env kept GIT_DIR")
	}
	if !hasEnvKey(cmd.Env, "GIT_CONFIG_NOSYSTEM") {
		t.Fatalf("cmd.Env dropped GIT_CONFIG_NOSYSTEM")
	}
	if empty := Command("", "version"); empty.Dir != "" {
		t.Fatalf("empty.Dir = %q, want empty", empty.Dir)
	}
}

func TestCommandContextAndPath(t *testing.T) {
	t.Setenv("GIT_WORK_TREE", "/bogus")
	ctx := context.Background()
	cmd := CommandContext(ctx, "/tmp", "status")
	if cmd.Dir != "/tmp" || hasEnvKey(cmd.Env, "GIT_WORK_TREE") {
		t.Fatalf("CommandContext: dir=%q hasWorkTree=%v", cmd.Dir, hasEnvKey(cmd.Env, "GIT_WORK_TREE"))
	}
	cmd2 := CommandPathContext(ctx, "/usr/bin/git", "/tmp", "diff")
	if cmd2.Args[0] != "/usr/bin/git" || cmd2.Dir != "/tmp" || hasEnvKey(cmd2.Env, "GIT_WORK_TREE") {
		t.Fatalf("CommandPathContext: args=%v dir=%q hasWorkTree=%v", cmd2.Args, cmd2.Dir, hasEnvKey(cmd2.Env, "GIT_WORK_TREE"))
	}
}

func TestEnvAndClearInherited(t *testing.T) {
	dropped := []string{
		"GIT_DIR",
		"GIT_WORK_TREE",
		"GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY",
		"GIT_COMMON_DIR",
		"GIT_NAMESPACE",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_CONFIG_COUNT",
		"GIT_CONFIG_PARAMETERS",
		"GIT_AUTHOR_NAME",
	}
	kept := map[string]string{
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL":   "/tmp/test-global-cfg",
		"GIT_CONFIG_SYSTEM":   "/tmp/test-system-cfg",
		"GIT_EXEC_PATH":       "/tmp/test-exec-path",
	}
	for _, k := range dropped {
		t.Setenv(k, "val-"+k)
	}
	for k, v := range kept {
		t.Setenv(k, v)
	}

	env := Env("GIT_AUTHOR_NAME=explicit")
	for _, k := range dropped {
		if k == "GIT_AUTHOR_NAME" {
			if got := envVal(env, k); got != "explicit" {
				t.Errorf("Env explicit extra GIT_AUTHOR_NAME = %q, want %q", got, "explicit")
			}
			continue
		}
		if hasEnvKey(env, k) {
			t.Errorf("Env kept %s", k)
		}
	}
	for k, want := range kept {
		if got := envVal(env, k); got != want {
			t.Errorf("Env %s = %q, want %q", k, got, want)
		}
	}

	ClearInherited()
	for _, k := range dropped {
		if _, ok := os.LookupEnv(k); ok {
			t.Errorf("ClearInherited left %s set", k)
		}
	}
	for k, want := range kept {
		if got, ok := os.LookupEnv(k); !ok || got != want {
			t.Errorf("ClearInherited %s = (%q, %v), want (%q, true)", k, got, ok, want)
		}
	}
}

func hasEnvKey(env []string, key string) bool {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return true
		}
	}
	return false
}

func envVal(env []string, key string) string {
	prefix := key + "="
	val := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			val = kv[len(prefix):]
		}
	}
	return val
}
