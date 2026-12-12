package fileid

import (
	"os"
	"path/filepath"
	"testing"
)

// EntryOf uses evalSymlinks without canonicalizing directory entry spellings,
// so two spellings of the exact same directory entry (different case or
// NFC/NFD on macOS APFS) produce different Entry values.
func TestZZNeon3R102IDEntryOfCanonicalizesCaseAndUnicode(t *testing.T) {
	t.Run("case_folding", func(t *testing.T) {
		root := t.TempDir()
		write(t, filepath.Join(root, "a.go"), "x\n")
		if !New(root).folds {
			t.Skip("case-sensitive volume")
		}
		eLower, ok1 := EntryOf(filepath.Join(root, "a.go"))
		eUpper, ok2 := EntryOf(filepath.Join(root, "A.go"))
		if !ok1 || !ok2 {
			t.Fatalf("EntryOf failed: lower=%v upper=%v", ok1, ok2)
		}
		if eLower != eUpper {
			t.Fatalf("EntryOf differs by case for one entry: lower=%+v upper=%+v", eLower, eUpper)
		}
	})

	t.Run("nfc_nfd", func(t *testing.T) {
		root := t.TempDir()
		nfc, nfd := "\u00e9.go", "e\u0301.go"
		write(t, filepath.Join(root, nfc), "y\n")
		if _, err := os.Stat(filepath.Join(root, nfd)); err != nil {
			t.Skip("volume does not fold NFC/NFD")
		}
		eNFC, ok1 := EntryOf(filepath.Join(root, nfc))
		eNFD, ok2 := EntryOf(filepath.Join(root, nfd))
		if !ok1 || !ok2 {
			t.Fatalf("EntryOf failed: nfc=%v nfd=%v", ok1, ok2)
		}
		if eNFC != eNFD {
			t.Fatalf("EntryOf differs by NFC/NFD for one entry: nfc=%+v nfd=%+v", eNFC, eNFD)
		}
	})
}
