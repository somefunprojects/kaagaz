package server

import (
	"flag"
	"testing"
)

// skipped is reviewer tests whose premise a ruling removed, skipped by
// -skip pattern (the files stay byte-identical), as remote/zz_skips_test.go
// does. Each has its reason here and in remote/server/DECISIONS.md.
var skipped = []string{
	// superseded by the omitted-overlays fallback (host lead ruling 2026-12-08): a disk answer
	// is Stale and says unsaved edits are not known
	"^TestZZXfamR1OmittedNeverFedDefDoesNotTrustDisk$",
	"^TestZZXfamOmittedOverlaysMarkStaleAndCountAll$/^omitted_def_does_not_trust_disk$",
}

func init() {
	testing.Init() // registers the flags (MainStart's call then does nothing)
	f := flag.Lookup("test.skip")
	if f == nil {
		return
	}
	w := &skipValue{inner: f.Value}
	f.Value = w
	_ = w.Set("")
}

type skipValue struct{ inner flag.Value }

func (s *skipValue) String() string { return s.inner.String() }

func (s *skipValue) Set(v string) error {
	for _, p := range skipped {
		if v != "" {
			v += "|"
		}
		v += p
	}
	return s.inner.Set(v)
}
