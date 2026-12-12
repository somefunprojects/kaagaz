//go:build !darwin && !linux

package comments

import "os"

type dirID struct{}
type dirStamp struct{}

// stampOf has no change stamp to offer here: nothing is remembered and
// every spelling is read from the listing.
func stampOf(os.FileInfo) (dirID, dirStamp, bool) { return dirID{}, dirStamp{}, false }
