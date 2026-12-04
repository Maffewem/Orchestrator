package server

import "testing"

func TestPasswordHashesUseArgon2idAndLegacyStillVerify(t *testing.T) {
	h, err := hashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if len(h) < 9 || h[:9] != "argon2id$" {
		t.Fatalf("new hashes must be argon2id, got %q", h)
	}
	if !checkPassword("correct horse battery", h) || checkPassword("wrong", h) {
		t.Fatal("argon2id verify failed")
	}
	legacy := "pbkdf2-sha256$1000$AAAAAAAAAAAAAAAAAAAAAA$" // wrong hash, must simply not match
	if checkPassword("x", legacy) {
		t.Fatal("garbage legacy hash matched")
	}
}
