package auth

import "testing"

func TestHashRefreshToken_Deterministic(t *testing.T) {
	first, second := HashRefreshToken("abc"), HashRefreshToken("abc")
	if first != second {
		t.Error("HashRefreshToken returned different hashes for the same input")
	}
}

func TestHashRefreshToken_DifferentInputsDifferentHashes(t *testing.T) {
	if HashRefreshToken("abc") == HashRefreshToken("xyz") {
		t.Error("HashRefreshToken returned the same hash for different inputs")
	}
}

func TestGenerateRefreshToken_PlainNotStoredAsHash(t *testing.T) {
	plain, hash, err := GenerateRefreshToken()
	if err != nil {
		t.Fatalf("GenerateRefreshToken returned error: %v", err)
	}

	if plain == "" || hash == "" {
		t.Fatalf("plain or hash was empty: plain=%q hash=%q", plain, hash)
	}
	if plain == hash {
		t.Error("plain equals hash, want the hash to differ from the plaintext token")
	}
	if HashRefreshToken(plain) != hash {
		t.Error("HashRefreshToken(plain) does not match the returned hash")
	}
}

func TestGenerateRefreshToken_Unique(t *testing.T) {
	plainA, _, err := GenerateRefreshToken()
	if err != nil {
		t.Fatalf("GenerateRefreshToken returned error: %v", err)
	}
	plainB, _, err := GenerateRefreshToken()
	if err != nil {
		t.Fatalf("GenerateRefreshToken returned error: %v", err)
	}

	if plainA == plainB {
		t.Error("two calls to GenerateRefreshToken returned the same token")
	}
}
