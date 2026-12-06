package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

func HashRefreshToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

func GenerateRefreshToken() (plain, hash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}

	plain = hex.EncodeToString(buf)
	hash = HashRefreshToken(plain)
	return plain, hash, nil
}
