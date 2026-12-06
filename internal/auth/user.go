package auth

// NewUserCredentials builds the two password representations stored for a
// user: a bcrypt hash for native API login and a reversibly encrypted copy
// so the Subsonic token handshake can recover the plaintext.
func NewUserCredentials(secret, password string) (hashed, subsonicEncrypted []byte, err error) {
	hashed, err = HashPassword(password)
	if err != nil {
		return nil, nil, err
	}
	subsonicEncrypted, err = EncryptReversible(secret, password)
	if err != nil {
		return nil, nil, err
	}
	return hashed, subsonicEncrypted, nil
}
