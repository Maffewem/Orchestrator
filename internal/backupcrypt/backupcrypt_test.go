package backupcrypt

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"testing"
)

func init() { Iterations = 1000; Argon2MemoryKiB = 256; Argon2Passes = 1 }

func seal(t *testing.T, data []byte, pw string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, pw)
	if err != nil {
		t.Fatal(err)
	}
	// Write in odd-sized pieces to exercise chunking.
	for rest := data; len(rest) > 0; {
		n := min(len(rest), 40_000)
		if _, err := w.Write(rest[:n]); err != nil {
			t.Fatal(err)
		}
		rest = rest[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRoundTrip(t *testing.T) {
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 5} {
		data := make([]byte, size)
		rand.Read(data)
		enc := seal(t, data, "hunter2hunter2")
		// short plaintexts (1 byte) can appear in the ciphertext by chance
		if size >= 16 && bytes.Contains(enc, data[:min(size, 32)]) {
			t.Fatalf("size %d: plaintext visible", size)
		}
		r, err := NewReader(bytes.NewReader(enc), "hunter2hunter2")
		if err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("size %d: err=%v equal=%v", size, err, bytes.Equal(got, data))
		}
	}
}

func TestWrongPasswordAndTampering(t *testing.T) {
	data := make([]byte, 3*chunkSize)
	rand.Read(data)
	enc := seal(t, data, "right-password")

	if _, err := NewReader(bytes.NewReader(enc), "wrong-password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := NewReader(bytes.NewReader([]byte("not a backup at all, just text")), "x"); !errors.Is(err, ErrNotEncrypted) {
		t.Fatalf("plain input: %v", err)
	}

	// Cutting off the end must fail, not yield a shorter archive.
	cut := enc[:len(enc)-chunkSize]
	r, err := NewReader(bytes.NewReader(cut), "right-password")
	if err == nil {
		_, err = io.ReadAll(r)
	}
	if err == nil {
		t.Fatal("truncated backup decrypted without error")
	}
	// So must a flipped bit in the middle.
	bad := append([]byte(nil), enc...)
	bad[len(bad)/2] ^= 1
	r, err = NewReader(bytes.NewReader(bad), "right-password")
	if err == nil {
		_, err = io.ReadAll(r)
	}
	if err == nil {
		t.Fatal("tampered backup decrypted without error")
	}
}

// legacySeal writes the old PBKDF2 format so we can prove existing backups still open.
func legacySeal(t *testing.T, data []byte, pw string) []byte {
	t.Helper()
	salt := bytes.Repeat([]byte{7}, saltSize)
	aead, err := newAEADv1(pw, salt, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString(magicV1)
	out.Write([]byte{0, 0, 0x03, 0xe8})
	out.Write(salt)
	ct := aead.Seal(nil, nonce(0), data, []byte{1})
	out.Write([]byte{byte(len(ct) >> 24), byte(len(ct) >> 16), byte(len(ct) >> 8), byte(len(ct))})
	out.Write(ct)
	return out.Bytes()
}

func TestReadsLegacyPBKDF2Backups(t *testing.T) {
	enc := legacySeal(t, []byte("old backup"), "pw-pw-pw-pw")
	r, err := NewReader(bytes.NewReader(enc), "pw-pw-pw-pw")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	if string(got) != "old backup" {
		t.Fatalf("got %q", got)
	}
}

func TestNewFilesUseArgon2id(t *testing.T) {
	enc := seal(t, []byte("x"), "pw-pw-pw-pw")
	if !bytes.HasPrefix(enc, []byte("ORCHBK02")) {
		t.Fatalf("new backups must use the Argon2id format, got %q", enc[:8])
	}
}
