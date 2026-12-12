package claim

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

func TestZZBaseAgeWords(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	day := int64(86400)
	for _, c := range []struct {
		ago  int64 // seconds before now; negative is after now
		want string
	}{
		{1 * day, ""},
		{14 * day, ""},               // exactly two weeks: not over
		{14*day + 3600, ""},          // still day 14
		{15 * day, "2 weeks old"},    // over two weeks
		{30 * day, "4 weeks old"},    //
		{31 * day, "1 month old"},    //
		{125 * day, "4 months old"},  //
		{364 * day, "11 months old"}, //
		{365 * day, "1 year old"},    //
		{800 * day, "2 years old"},   //
		{-30 * day, ""},              // dated after now: clock skew
		{now.Unix(), ""},             // time 0: unknown
	} {
		if got := Age(now.Unix()-c.ago, now); got != c.want {
			t.Errorf("Age(%d days ago) = %q, want %q", c.ago/day, got, c.want)
		}
	}
}

func TestZZBaseLabelSaysAge(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef01234567"
	old := time.Now().Add(-125 * 24 * time.Hour).Unix()
	esc := func(s string) string { return s }
	for _, c := range []struct {
		rev  changeset.Rev
		want string
	}{
		{changeset.Rev{Spec: "merge base with origin/main", ID: id, ByName: true, Source: changeset.SourceRepository, Time: old},
			"base 0123456789ab · merge base with origin/main · 4 months old"},
		{changeset.Rev{Spec: id, ID: id, Source: changeset.SourceRepository, Time: old}, // a host base given as an id
			"base 0123456789ab · 4 months old"},
		{changeset.Rev{Spec: "origin/main", ID: id, ByName: true, Source: changeset.SourceRepository, Time: old, ReadByHost: true},
			"base 0123456789ab · origin/main · 4 months old · read by host"},
		{changeset.Rev{Spec: "merge base with main", ID: id, ByName: true, Source: changeset.SourceRepository, Time: time.Now().Unix()},
			"base 0123456789ab · merge base with main"},
	} {
		if got := Label(Claim{Base: c.rev}, esc); got != c.want {
			t.Errorf("Label = %q, want %q", got, c.want)
		}
	}
}
