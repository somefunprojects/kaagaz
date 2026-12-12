package embed

import (
	"runtime/debug"
	"testing"
)

func TestVersionBranches(t *testing.T) {
	main := func(s ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: modulePath, Version: "(devel)"}, Settings: s}
	}
	dep := func(m debug.Module) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "example.com/host"}, Deps: []*debug.Module{{Path: "example.com/other", Version: "v1.0.0"}, &m}}
	}
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "5c56eaef1abc"}
	for _, c := range []struct {
		name string
		bi   *debug.BuildInfo
		want string
	}{
		{"no build info", nil, "unknown"},
		{"main, clean", main(rev, debug.BuildSetting{Key: "vcs.modified", Value: "false"}), "5c56eaef1abc"},
		{"main, modified", main(rev, debug.BuildSetting{Key: "vcs.modified", Value: "true"}), "5c56eaef1abc+dirty"},
		{"main, no vcs", main(), "unknown"},
		{"dependency, tag", dep(debug.Module{Path: modulePath, Version: "v0.3.0"}), "v0.3.0"},
		{"dependency, pseudo-version", dep(debug.Module{Path: modulePath, Version: "v0.0.0-20261208101010-5c56eaef1abc"}), "v0.0.0-20261208101010-5c56eaef1abc"},
		{"local replace", dep(debug.Module{Path: modulePath, Version: "v0.3.0", Replace: &debug.Module{Path: "../kaagaz"}}), "unknown"},
		{"replace by another version", dep(debug.Module{Path: modulePath, Version: "v0.3.0", Replace: &debug.Module{Path: "example.com/fork", Version: "v0.3.1"}}), "unknown"},
		{"go.work module", dep(debug.Module{Path: modulePath, Version: "(devel)"}), "unknown"},
		{"not a dependency", dep(debug.Module{Path: "example.com/x", Version: "v1.0.0"}), "unknown"},
	} {
		if got := version(c.bi); got != c.want {
			t.Errorf("%s: version = %q, want %q", c.name, got, c.want)
		}
	}
	if Version() == "" {
		t.Error("Version is empty")
	}
}
