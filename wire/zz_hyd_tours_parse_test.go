package wire

import (
	"strings"
	"testing"
)

func TestHydToursBadLineRangeRefusedAsStop(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{
			name: "backwards_range_after_good_stop",
			text: "# T\n\nFirst.\na.go:1-2\n\nSecond.\na.go:5-3\n",
			want: "must not run backwards",
		},
		{
			name: "zero_line_after_good_stop",
			text: "# T\n\nFirst.\na.go:1-2\n\nSecond.\na.go:0-2\n",
			want: "1-based",
		},
		{
			name: "overflow_range_after_good_stop",
			text: "# T\n\nFirst.\na.go:1-2\n\nSecond.\na.go:1-99999999999999999999999\n",
			want: "not a number",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, ps := ParseTour(c.text)
			if len(ps) == 0 || !strings.Contains(ps.Error(), c.want) {
				t.Fatalf("ParseTour accepted or misreported bad stop line: ps=%v", ps)
			}
		})
	}
}
