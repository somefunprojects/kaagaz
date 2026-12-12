package fyneembed

import (
	"fmt"
	"os"
	"time"
)

// KAAGAZ_FOCUS_TRACE=1 prints the pane's focus events and actions to
// stderr (for chasing focus races on a real display).
var traceOn = os.Getenv("KAAGAZ_FOCUS_TRACE") != ""

var traceT0 = time.Now()

func tracef(format string, args ...any) {
	if traceOn {
		fmt.Fprintf(os.Stderr, "TRACE %7.1fms %s\n", float64(time.Since(traceT0).Microseconds())/1000, fmt.Sprintf(format, args...))
	}
}

func (e focusEnv) String() string {
	b := func(n string, v bool) string {
		if v {
			return n
		}
		return "-"
	}
	return b("K", e.windowKey) + b("P", e.paneFocus) + b("S", e.shown) + b("H", e.viewHas) + b("A", e.viewAsked) + b("O", e.overlay)
}
