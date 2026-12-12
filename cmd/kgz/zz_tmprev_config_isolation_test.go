//go:build darwin || cgo

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func replaceEnv(env []string, overrides map[string]string) []string {
	out := make([]string, 0, len(env)+len(overrides))
	for _, e := range env {
		k, _, ok := strings.Cut(e, "=")
		if ok {
			if _, drop := overrides[k]; drop {
				continue
			}
		}
		out = append(out, e)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func pathWithoutGopls(orig string) string {
	var kept []string
	for _, d := range filepath.SplitList(orig) {
		if _, err := os.Stat(filepath.Join(d, "gopls")); err != nil {
			kept = append(kept, d)
		}
	}
	return strings.Join(kept, string(os.PathListSeparator))
}

func setupCanaryHome(t *testing.T) (canaryHome, appSupport string) {
	t.Helper()
	canaryHome = t.TempDir()
	appSupport = filepath.Join(canaryHome, "Library", "Application Support")
	if err := os.MkdirAll(appSupport, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(appSupport, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(appSupport, 0o755) })
	return canaryHome, appSupport
}

// TestZZTmprevNonShortLookupEndToEndIsolatesRealConfigDir verifies that
// TestLookupEndToEnd in non--short mode does not write comments or editor state
// into the caller's real os.UserConfigDir (on macOS, $HOME/Library/Application Support).
func TestZZTmprevNonShortLookupEndToEndIsolatesRealConfigDir(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS os.UserConfigDir follows HOME, ignoring XDG_CONFIG_HOME")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores 0555 directory permissions")
	}
	canaryHome, appSupport := setupCanaryHome(t)
	canaryXDG := filepath.Join(canaryHome, ".config")

	cmd := exec.Command(os.Args[0], "-test.run=^TestLookupEndToEnd$")
	cmd.Env = withChildTmpDir(t, replaceEnv(os.Environ(), map[string]string{
		"HOME":            canaryHome,
		"XDG_CONFIG_HOME": canaryXDG,
		"PATH":            pathWithoutGopls(os.Getenv("PATH")),
	}))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("non--short TestLookupEndToEnd wrote to or failed against caller's real config dir (%s): %v\n%s", appSupport, err, out)
	}
	for _, dir := range []string{
		filepath.Join(appSupport, "kaagaz"),
		filepath.Join(canaryXDG, "kaagaz"),
	} {
		if _, err := os.Stat(dir); err == nil {
			t.Fatalf("non--short TestLookupEndToEnd created state under caller config dir %s", dir)
		}
	}
}

// TestZZTmprevDefKeyRealGoplsIsolatesRealConfigDir verifies that
// TestDefKeyRealGopls does not write comments or editor state into the caller's
// real os.UserConfigDir on macOS.
func TestZZTmprevDefKeyRealGoplsIsolatesRealConfigDir(t *testing.T) {
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("macOS os.UserConfigDir follows HOME, ignoring XDG_CONFIG_HOME")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores 0555 directory permissions")
	}
	goplsBin, err := exec.LookPath("gopls")
	if err != nil {
		home, _ := os.UserHomeDir()
		if home == "" {
			t.Skip("no gopls")
		}
		candidate := filepath.Join(home, "go", "bin", "gopls")
		if _, serr := os.Stat(candidate); serr != nil {
			t.Skip("no gopls")
		}
		goplsBin = candidate
	}
	canaryHome, appSupport := setupCanaryHome(t)
	canaryXDG := filepath.Join(canaryHome, ".config")
	pathEnv := filepath.Dir(goplsBin) + string(os.PathListSeparator) + os.Getenv("PATH")

	cmd := exec.Command(os.Args[0], "-test.run=^TestDefKeyRealGopls$")
	cmd.Env = withChildTmpDir(t, replaceEnv(os.Environ(), map[string]string{
		"HOME":            canaryHome,
		"XDG_CONFIG_HOME": canaryXDG,
		"PATH":            pathEnv,
	}))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("TestDefKeyRealGopls wrote to or failed against caller's real config dir (%s): %v\n%s", appSupport, err, out)
	}
	for _, dir := range []string{
		filepath.Join(appSupport, "kaagaz"),
		filepath.Join(canaryXDG, "kaagaz"),
	} {
		if _, err := os.Stat(dir); err == nil {
			t.Fatalf("TestDefKeyRealGopls created state under caller config dir %s", dir)
		}
	}
}
