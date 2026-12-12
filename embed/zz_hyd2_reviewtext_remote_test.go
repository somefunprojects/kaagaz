package embed

import (
	"crypto/sha256"
	"encoding/hex"
)

func hyd2RemoteHash12(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}
