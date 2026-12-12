// Package resizetrace is a measurement aid (branch t3/resize-lag-measurement,
// not for editor): with KGZ_TRACE_RESIZE=<file> set, Mark records named
// events with a monotonic timestamp, and Flush writes them to the file. Off
// (the default), Mark is one load and a branch.
package resizetrace

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	path  = os.Getenv("KGZ_TRACE_RESIZE")
	on    = path != ""
	start = time.Now()
	mu    sync.Mutex
	lines []string
)

// On says whether the trace is being recorded.
func On() bool { return on }

// Now is the trace's clock: microseconds since the process loaded it.
func Now() int64 { return time.Since(start).Microseconds() }

// Mark records ev with its numbers at Now.
func Mark(ev string, nums ...float64) {
	if !on {
		return
	}
	t := Now()
	var b strings.Builder
	fmt.Fprintf(&b, "%d %s", t, ev)
	for _, n := range nums {
		fmt.Fprintf(&b, " %.2f", n)
	}
	mu.Lock()
	lines = append(lines, b.String())
	mu.Unlock()
}

// Lines returns what was recorded so far, and clears it.
func Lines() []string {
	mu.Lock()
	defer mu.Unlock()
	l := lines
	lines = nil
	return l
}

// Flush appends what was recorded to the file and clears it.
func Flush() error {
	if !on {
		return nil
	}
	l := Lines()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(strings.Join(l, "\n") + "\n")
	return err
}
