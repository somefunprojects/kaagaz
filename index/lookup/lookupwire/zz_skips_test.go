package lookupwire

import (
	"flag"
	"testing"
)

// skipped is reviewer tests whose premise a ruling removed, skipped by
// -skip pattern (the files stay byte-identical), as lookup/front does.
var skipped = []string{
	// hover form (A) (host lead 2026-12-12, t3/hover-plumbing round 2): HoverAt has no feed, so a blocked feed cannot happen; void
	"^TestZZHoverAtRespectsCtxDuringBlockedFeed$",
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
