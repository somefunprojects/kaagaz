package gitlist

// maxDeletedChecked was the ignored-file check's cap (fix round 2). Ruling
// S (2026-11-26) replaced that check with one Lstat per path, so the cap
// is gone from the package; a reviewer test (zz_rev2) still sizes its
// case by it, so the name stays here, in tests only.
const maxDeletedChecked = 5000
