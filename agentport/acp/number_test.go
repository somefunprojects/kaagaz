package acp

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestJSONInt(t *testing.T) {
	for _, c := range []struct {
		in string
		v  int64
		ok bool
	}{
		{"7", 7, true}, {"7.0", 7, true}, {"70e-1", 7, true}, {"1e1", 10, true}, {"1E+1", 10, true},
		{"-0", 0, true}, {"0.0e999999", 0, true}, {"4294967295", math.MaxUint32, true},
		{"4294967296", 0, false}, {"-1", 0, false}, {"7.5", 0, false}, {"1e-1", 0, false},
		{"1e400", 0, false}, {"1e9223372036854775807", 0, false}, {`"7"`, 0, false},
		{"null", 0, false}, {"", 0, false}, {"true", 0, false}, {"07", 0, false},
		{"0.00000000000000000000000000000000000000000000000000000000000001", 0, false},
	} {
		v, ok := jsonInt(json.RawMessage(c.in), 0, math.MaxUint32)
		if v != c.v || ok != c.ok {
			t.Errorf("jsonInt(%s) = %d, %v; want %d, %v", c.in, v, ok, c.v, c.ok)
		}
	}
	for _, c := range []struct {
		in string
		v  int64
	}{{"-9223372036854775808", math.MinInt64}, {"9223372036854775807", math.MaxInt64}, {"-9.223372036854775808e18", math.MinInt64}} {
		if v, ok := jsonInt(json.RawMessage(c.in), math.MinInt64, math.MaxInt64); !ok || v != c.v {
			t.Errorf("jsonInt(%s) = %d, %v", c.in, v, ok)
		}
	}
	if _, ok := jsonInt(json.RawMessage("9223372036854775808"), math.MinInt64, math.MaxInt64); ok {
		t.Error("2^63 accepted")
	}
}

func TestLocationBounds(t *testing.T) {
	var es []string
	for i := range maxLocations + 5 {
		es = append(es, fmt.Sprintf(`{"path":"/p%d"}`, i))
	}
	if got := locations(json.RawMessage("[" + strings.Join(es, ",") + "]")); len(got) != maxLocations {
		t.Errorf("read %d locations, want %d", len(got), maxLocations)
	}
	long := `[{"path":"/` + strings.Repeat("a", maxPathLen) + `"},{"path":"/ok"}]`
	if got := locations(json.RawMessage(long)); len(got) != 1 || got[0].Path != "/ok" {
		t.Errorf("long path: %+v", got)
	}
}

func TestCallsBounded(t *testing.T) {
	c := &Client{calls: map[string]*callState{}}
	loc := json.RawMessage(`[{"path":"/a"}]`)
	for i := range maxCalls + 10 {
		c.noteCall(fmt.Sprint(i), true, "t", loc)
	}
	c.noteCall(strings.Repeat("x", maxCallIDLen+1), true, "t", loc)
	if len(c.calls) != maxCalls {
		t.Errorf("remembered %d calls, want %d", len(c.calls), maxCalls)
	}
	// A call not remembered still gives its own state to the request.
	if st := c.noteCall("new", false, "t", loc); st.title != "t" || len(st.locs) != 1 {
		t.Errorf("unremembered call state %+v", st)
	}
}
