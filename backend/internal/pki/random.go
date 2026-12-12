package pki

import (
	"crypto/rand"
	"encoding/hex"
)

// RandomToken returns 32 random bytes as hex.
func RandomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
