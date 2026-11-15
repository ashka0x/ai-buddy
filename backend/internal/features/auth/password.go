package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"fmt"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
)

const passwordIterations = 600_000

func derivePassword(password string, salt []byte) ([]byte, error) {
	hash, err := pbkdf2.Key(
		sha256.New,
		password,
		salt,
		passwordIterations,
		32,
	)
	if err != nil {
		return nil, fmt.Errorf("derive password hash: %w", err)
	}
	return hash, nil
}

// HashPassword нужен для создания тестовых аккаунтов.
func HashPassword(password string) ([16]byte, [32]byte, error) {
	var salt [16]byte
	var hash [32]byte

	if password == "" || len(password) > 1024 {
		return salt, hash, apperr.ErrInvalidArgument
	}

	if _, err := rand.Read(salt[:]); err != nil {
		return salt, hash, fmt.Errorf("generate password salt: %w", err)
	}

	derived, err := derivePassword(password, salt[:])
	if err != nil {
		return salt, hash, err
	}

	copy(hash[:], derived)
	return salt, hash, nil
}
