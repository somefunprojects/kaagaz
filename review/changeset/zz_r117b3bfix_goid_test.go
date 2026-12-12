package changeset_test

import "testing"

// R117 B 3b fix review: goID computes git's blob id in Go when it guesses
// git's clean leaves the bytes alone ("not known, no filter driver, UTF-8,
// no CR, no $Id"). A working-tree-encoding attribute is none of those, and
// git re-encodes the file on its way in: a plain mv of such a file into a
// new folder must still pair exactly (the ruling: same blob = renamed).
func TestZZR117b3bFixWorkingTreeEncodingMovedPairs(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitattributes", "*.lat text working-tree-encoding=ISO-8859-1\n")
	f.write("keep.txt", "k\n")
	// "café" in UTF-8 bytes: valid UTF-8, so goID takes it as git's blob;
	// git reads it as ISO-8859-1 and stores "cafÃ©" re-encoded
	f.write("old/menu.lat", "caf\xc3\xa9 au lait\nsecond line here\nthird line here\n")
	f.commit()
	f.move("old/menu.lat", "new/menu.lat")
	wantRows(t, f.load(), "renamed old/menu.lat -> new/menu.lat 100%")
}
