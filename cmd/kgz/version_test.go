package main

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"
)

const kgzPkg = "github.com/somefunprojects/kaagaz/cmd/kgz"

func vcs(rev, modified string) []debug.BuildSetting {
	return []debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: modified}}
}

// TestVersionLine: what kgz version prints for each way kgz is built, over made build infos.
func TestVersionLine(t *testing.T) {
	const rev = "6717eb06e1a2b3c4d5e6f708192a3b4c5d6e7f80"
	kaagaz := func(v string) debug.Module {
		return debug.Module{Path: "github.com/somefunprojects/kaagaz", Version: v}
	}
	host := debug.Module{Path: "example.com/host", Version: "(devel)"}
	dep := func(m debug.Module) *debug.Module { return &m }
	cases := []struct {
		name string
		bi   *debug.BuildInfo
		ok   bool
		want string
	}{
		{"no build info", nil, false, "kgz unknown (no build info)"},
		// (a) go build ./cmd/kgz in the checkout
		{"checkout devel modified", &debug.BuildInfo{Path: kgzPkg, Main: kaagaz("(devel)"), Settings: vcs(rev, "true")}, true,
			"kgz devel (rev 6717eb06e1a2, modified)"},
		{"checkout clean", &debug.BuildInfo{Path: kgzPkg, Main: kaagaz("(devel)"), Settings: vcs(rev, "false")}, true,
			"kgz devel (rev 6717eb06e1a2)"},
		{"checkout pseudo-version", &debug.BuildInfo{Path: kgzPkg, Main: kaagaz("v0.0.0-20261213101010-6717eb06e1a2+dirty"), Settings: vcs(rev, "true")}, true,
			"kgz v0.0.0-20261213101010-6717eb06e1a2+dirty (rev 6717eb06e1a2, modified)"},
		{"checkout -buildvcs=false", &debug.BuildInfo{Path: kgzPkg, Main: kaagaz("(devel)")}, true, "kgz devel"},
		{"main version empty", &debug.BuildInfo{Path: kgzPkg, Main: kaagaz("")}, true, "kgz devel"},
		{"short revision", &debug.BuildInfo{Path: kgzPkg, Main: kaagaz("(devel)"), Settings: vcs("abc", "false")}, true, "kgz devel (rev abc)"},
		// (b) a host module with replace => ../.. ; the host's own vcs stamp is not kaagaz's
		{"host replace dir", &debug.BuildInfo{Path: kgzPkg, Main: host, Settings: vcs(rev, "true"),
			Deps: []*debug.Module{dep(debug.Module{Path: "github.com/somefunprojects/kaagaz", Version: "v0.0.0", Replace: &debug.Module{Path: "../..", Version: "(devel)"}})}}, true,
			"kgz v0.0.0 (replaced: ../..)"},
		{"host replace module", &debug.BuildInfo{Path: kgzPkg, Main: host,
			Deps: []*debug.Module{dep(debug.Module{Path: "github.com/somefunprojects/kaagaz", Version: "v0.1.0", Replace: &debug.Module{Path: "example.com/fork", Version: "v0.1.1"}})}}, true,
			"kgz v0.1.0 (replaced: example.com/fork v0.1.1)"},
		// (c) a host module requiring the tagged release
		{"host tagged", &debug.BuildInfo{Path: kgzPkg, Main: host, Settings: vcs(rev, "true"),
			Deps: []*debug.Module{dep(debug.Module{Path: "example.com/other", Version: "v1.2.3"}), dep(kaagaz("v0.1.0"))}}, true,
			"kgz v0.1.0"},
		// a renamed module: found by the package path, not by a fixed module path
		{"renamed module", &debug.BuildInfo{Path: "example.org/kaagaz/cmd/kgz", Main: host,
			Deps: []*debug.Module{dep(kaagaz("v0.1.0")), dep(debug.Module{Path: "example.org/kaagaz", Version: "v0.2.0"})}}, true,
			"kgz v0.2.0"},
		// a module whose path is only a string prefix does not hold the package; the first match wins
		{"prefix sibling and duplicate", &debug.BuildInfo{Path: kgzPkg, Main: host,
			Deps: []*debug.Module{dep(debug.Module{Path: "github.com/somefunprojects/kaa", Version: "v9.0.0"}), dep(kaagaz("v0.1.0")), dep(kaagaz("v0.3.0"))}}, true,
			"kgz v0.1.0"},
		// two dependencies hold it, the longer listed first: the longer wins whatever the order
		{"longer dep first", &debug.BuildInfo{Path: kgzPkg, Main: host,
			Deps: []*debug.Module{dep(kaagaz("v0.1.0")), dep(debug.Module{Path: "github.com/somefunprojects", Version: "v9.0.0"})}}, true,
			"kgz v0.1.0"},
		// an empty main module path holds nothing; the dependency does
		{"main path empty", &debug.BuildInfo{Path: kgzPkg, Main: debug.Module{Version: "(devel)"}, Settings: vcs(rev, "true"),
			Deps: []*debug.Module{dep(kaagaz("v0.1.0"))}}, true,
			"kgz v0.1.0"},
		// no module holds the package (go run of a file): the main module's version
		{"no holder", &debug.BuildInfo{Path: "command-line-arguments", Main: kaagaz("(devel)"), Settings: vcs(rev, "false")}, true,
			"kgz devel (rev 6717eb06e1a2)"},
	}
	for _, c := range cases {
		if got := versionLine(c.bi, c.ok); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestVersionCommand: kgz version prints one line on stdout and exits 0 with no editor and a
// socket that cannot be reached; an extra argument is a usage error; --version and -version
// are flags the window does not define, so they are unknown commands; the usage lists it.
func TestVersionCommand(t *testing.T) {
	run := func(args ...string) (int, bool, string, string) {
		var out, errb bytes.Buffer
		windowed := false
		env := clientEnv{getenv: func(k string) string { return map[string]string{"KGZ_SOCKET": "/nonexistent/kgz.sock"}[k] },
			cwd: t.TempDir(), stdin: strings.NewReader(""), stdout: &out, stderr: &errb, dir: "/nonexistent"}
		code := dispatch(args, env, func() { windowed = true })
		return code, windowed, out.String(), errb.String()
	}
	code, windowed, stdout, stderr := run("version")
	if code != exitOK || windowed || stderr != "" || !strings.HasPrefix(stdout, "kgz ") ||
		strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, "\n") || strings.HasSuffix(strings.TrimSuffix(stdout, "\n"), " ") {
		t.Fatalf("kgz version: exit %d, window %v, stdout %q, stderr %q", code, windowed, stdout, stderr)
	}
	code, windowed, stdout, stderr = run("version", "extra")
	if code != exitUsage || windowed || stdout != "" || !strings.Contains(stderr, "kgz version: takes no arguments") {
		t.Fatalf("kgz version extra: exit %d, window %v, stdout %q, stderr %q", code, windowed, stdout, stderr)
	}
	for _, a := range []string{"--version", "-version"} {
		if code, windowed, _, stderr = run(a); code != exitUsage || windowed || !strings.Contains(stderr, "unknown command") {
			t.Fatalf("kgz %s: exit %d, window %v, stderr %q", a, code, windowed, stderr)
		}
	}
	if code, _, stdout, _ = run("version", "-h"); code != exitOK || !strings.Contains(stdout, "kgz version ") {
		t.Fatalf("kgz version -h: exit %d, stdout %q", code, stdout)
	}
}
