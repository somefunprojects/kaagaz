package buffer_test

import (
	"iter"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/marker"
)

// deade3rQuery is the position query under test (on editor d04aab8d the
// golden was written with s.Markers().Query).
func deade3rQuery(s *buffer.Snapshot, l marker.Layer, a, b int) iter.Seq[marker.Mark] {
	return s.QueryMarkers(l, a, b)
}
