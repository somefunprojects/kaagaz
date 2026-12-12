package embed

import (
	"runtime/debug"
	"testing"
)

// SMALL: embed/version.go:42-55 returns rev without "+dirty" when vcs.revision
// is present and vcs.modified is missing (or neither "true" nor "false"),
// guessing clean instead of returning "unknown".
func TestZZWhyReviewVersionMissingVCSModified(t *testing.T) {
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "5c56eaef1abc"}
	for _, c := range []struct {
		name     string
		settings []debug.BuildSetting
	}{
		{"missing vcs.modified", []debug.BuildSetting{rev}},
		{"empty vcs.modified", []debug.BuildSetting{rev, {Key: "vcs.modified", Value: ""}}},
		{"unexpected vcs.modified", []debug.BuildSetting{rev, {Key: "vcs.modified", Value: "maybe"}}},
	} {
		bi := &debug.BuildInfo{
			Main:     debug.Module{Path: modulePath, Version: "(devel)"},
			Settings: c.settings,
		}
		if got := version(bi); got != "unknown" {
			t.Errorf("%s: version = %q, want %q", c.name, got, "unknown")
		}
	}
}
