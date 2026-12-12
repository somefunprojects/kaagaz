package view

import (
	"fmt"
	"time"
)

// Stats keeps a one-second window of frames for the overlay. Note: Gio
// draws only on demand, so "fps" counts frames actually drawn in the last
// second (0-1 when idle), not a refresh rate. Run with -spin to measure
// throughput.
type Stats struct {
	times  []time.Time
	builds []time.Duration
	build  time.Duration // view CPU time of the last frame (layout + record)
	submit time.Duration // backend submit time of the previous frame
	misses int
}

func (s *Stats) frame(now time.Time, build, submit time.Duration, misses int) {
	s.times = append(s.times, now)
	s.builds = append(s.builds, build)
	cut := 0
	for cut < len(s.times) && now.Sub(s.times[cut]) > time.Second {
		cut++
	}
	s.times, s.builds = s.times[cut:], s.builds[cut:]
	s.build, s.submit, s.misses = build, submit, misses
}

func (s *Stats) worst() time.Duration {
	var w time.Duration
	for _, b := range s.builds {
		w = max(w, b)
	}
	return w
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (s *Stats) String() string {
	return fmt.Sprintf("%d fps · build %.2f ms (worst %.2f) · submit %.2f ms · %d shaped",
		len(s.times), ms(s.build), ms(s.worst()), ms(s.submit), s.misses)
}
