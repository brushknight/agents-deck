package server

import (
	"os"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// RandomToken is pki.RandomToken.
func RandomToken() string { return pki.RandomToken() }

// LoadOrCreateSecret reads a 0600 secret file, creating it when missing.
func LoadOrCreateSecret(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	return RotateSecret(path)
}

func RotateSecret(path string) (string, error) {
	t := RandomToken()
	return t, filestore.Write(path, []byte(t+"\n"))
}
