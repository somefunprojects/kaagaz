// Package gocmd builds the go command invocations the editor runs (go env
// for the gopls feed's build line, gopls's GOPATH, the index's GOROOT).
//
// Each runs with GO_TELEMETRY_CHILD=2: the go command's telemetry then
// starts no child of its own (golang.org/x/telemetry, start.go: "2" is "a
// child of the child, and no further forking should occur"). Without it,
// every go env leaves a detached uploader behind that writes under the
// user's config directory after the command returned (seen as a test's
// temporary HOME not removable). Counting of the go command's own use is
// unchanged; only the background child is not started by us.
package gocmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// Command is exec.Command("go", args...) with env (nil: this process's)
// plus GO_TELEMETRY_CHILD=2. The go is the one env's PATH finds, as a
// process started with env (gopls) would find it; this process's PATH
// only when env is nil or names none.
func Command(env []string, args ...string) *exec.Cmd {
	cmd := exec.Command(goIn(env), args...)
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(append([]string(nil), env...), "GO_TELEMETRY_CHILD=2")
	return cmd
}

// goIn is the go binary env's PATH finds ("go": this process's PATH, when
// env is nil, names no PATH, or none of its folders holds one).
func goIn(env []string) string {
	path, ok := "", false
	for _, kv := range env {
		if v, found := strings.CutPrefix(kv, "PATH="); found {
			path, ok = v, true // the last one wins, as in exec
		}
	}
	if !ok {
		return "go"
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "go")
		if fi, err := diskguard.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return "go"
}
